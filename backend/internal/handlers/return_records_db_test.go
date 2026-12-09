package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"ordermgmt/internal/auth"
	appmw "ordermgmt/internal/middleware"
)

// Runs only with TEST_DATABASE_URL (see liveTestDB): the 3PL return import against a real database.
func TestReturnImportAgainstDatabase(t *testing.T) {
	db := liveTestDB(t)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())
	var user, chain, prod int
	db.QueryRow(ctx, `INSERT INTO pickup_chains (name) VALUES ('RT-'||$1) RETURNING id`, sfx).Scan(&chain)
	db.QueryRow(ctx, `INSERT INTO products (name) VALUES ('RT product') RETURNING id`).Scan(&prod)
	db.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&user)
	if user == 0 {
		db.QueryRow(ctx, `INSERT INTO users (name,email,password_hash,role_id) VALUES ('rt','rt-`+sfx+`@x.y','x',(SELECT id FROM roles LIMIT 1)) RETURNING id`).Scan(&user)
	}
	variant := func(sku string) int {
		var id int
		if err := db.QueryRow(ctx, `INSERT INTO product_variants (product_id, sku, price) VALUES ($1,$2,100) RETURNING id`, prod, sku+"-"+sfx).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	red, blk := variant("RT1-RED-FREESIZE"), variant("RT1-BLK-FREESIZE")
	customer := func(phone string) int {
		var id int
		db.QueryRow(ctx, `INSERT INTO customers (name, phone) VALUES ('RT cust', $1) RETURNING id`, phone).Scan(&id)
		return id
	}
	order := func(no, status, tracking string, cust int, variants ...int) int {
		var id int
		if err := db.QueryRow(ctx, `INSERT INTO orders (order_no, customer_id, pickup_chain_id, status, tracking_number) VALUES ($1,$2,$3,$4,NULLIF($5,'')) RETURNING id`, no, cust, chain, status, tracking).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, v := range variants {
			db.Exec(ctx, `INSERT INTO order_items (order_id, variant_id, qty, price_at_order) VALUES ($1,$2,1,100)`, id, v)
		}
		return id
	}
	statusOf := func(id int) string {
		var s string
		db.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1`, id).Scan(&s)
		return s
	}
	c1 := customer("0911" + sfx[len(sfx)-6:])
	okOrder := order("RT-OK-"+sfx, "shipped", "TRK-OK-"+sfx, c1, red, blk)
	shortOrder := order("RT-SHORT-"+sfx, "shipped", "TRK-SHORT-"+sfx, c1, red, blk)
	pendingOrder := order("RT-PEND-"+sfx, "pending", "TRK-PEND-"+sfx, c1, red)
	phone2 := "0922" + sfx[len(sfx)-6:]
	c2 := customer(phone2)
	multiA := order("RT-MA-"+sfx, "delivered", "", c2, red)
	multiB := order("RT-MB-"+sfx, "shipped", "", c2, red)
	phone3 := "0933" + sfx[len(sfx)-6:]
	soloOrder := order("RT-SOLO-"+sfx, "shipped", "", customer(phone3), red)

	var stockBefore int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM stock_movements`).Scan(&stockBefore)

	h := &ReturnRecordHandler{DB: db}
	call := func(handler http.HandlerFunc, method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, path, &buf)
		r = r.WithContext(context.WithValue(r.Context(), appmw.ClaimsKey, &auth.Claims{UserID: user, Name: "Tester", Role: "super_user"}))
		rc := chi.NewRouteContext()
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	row := func(no, phone, sku string, exp, recv int) returnImportRow {
		return returnImportRow{ReturnNo: no, Phone: phone, Name: "x", SKU: sku, ProductName: "n", Expected: exp, Received: recv, CreatedAt: "2026-11-17 23:50:00"}
	}
	rows := []returnImportRow{
		row("TRK-OK-"+sfx, "0900000000", "RT1REDFREESIZE-"+sfx, 1, 1), row("TRK-OK-"+sfx, "0900000000", "RT1BLKFREESIZE-"+sfx, 1, 1),
		row("TRK-SHORT-"+sfx, "0900000000", "RT1REDFREESIZE-"+sfx, 1, 1),
		row("TRK-PEND-"+sfx, "0900000000", "RT1REDFREESIZE-"+sfx, 1, 1),
		row("RET-MULTI-"+sfx, phone2, "RT1REDFREESIZE-"+sfx, 1, 1),
		row("RET-SOLO-"+sfx, phone3, "RT1REDFREESIZE-"+sfx, 1, 1),
		row("RET-NONE-"+sfx, "0900111222", "RT1REDFREESIZE-"+sfx, 1, 1),
	}
	imp := func() returnImportResult {
		w := call(h.Import, "POST", "/return-records/import", returnImportRequest{Rows: rows})
		if w.Code != 200 {
			t.Fatalf("import: %d %s", w.Code, w.Body)
		}
		var res returnImportResult
		json.Unmarshal(w.Body.Bytes(), &res)
		return res
	}
	res := imp()
	if res.TotalReturns != 6 || res.Returned != 2 || res.Exceptions != 3 || len(res.Unmatched) != 1 {
		t.Fatalf("first import: %+v", res)
	}
	if statusOf(okOrder) != "return" || statusOf(soloOrder) != "return" {
		t.Fatal("clean returns must mark the order Returned")
	}
	if statusOf(shortOrder) != "shipped" || statusOf(pendingOrder) != "pending" || statusOf(multiA) != "delivered" {
		t.Fatal("exceptions must leave the order alone")
	}
	var date string
	db.QueryRow(ctx, `SELECT to_char(return_date,'YYYY-MM-DD') FROM return_records WHERE return_no=$1`, "TRK-OK-"+sfx).Scan(&date)
	if date != "2026-11-17" {
		t.Fatalf("return date keeps the Taiwan date as written: %s", date)
	}
	var stockAfter int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM stock_movements`).Scan(&stockAfter)
	if stockAfter != stockBefore {
		t.Fatal("returns must not move stock")
	}

	// the same file again: resolved returns are skipped, exceptions are only re-checked
	res = imp()
	if res.Skipped != 2 || res.Rechecked != 3 || res.Returned != 0 {
		t.Fatalf("second import: %+v", res)
	}

	// the pending order ships; re-importing re-checks the exception and now returns it
	db.Exec(ctx, `UPDATE orders SET status='shipped' WHERE id=$1`, pendingOrder)
	res = imp()
	if res.Returned != 1 || statusOf(pendingOrder) != "return" {
		t.Fatalf("re-import after shipping: %+v / %s", res, statusOf(pendingOrder))
	}

	// multiple orders on one phone: a person chooses, then resolves
	var multiID, shortID int
	db.QueryRow(ctx, `SELECT id FROM return_records WHERE return_no=$1`, "RET-MULTI-"+sfx).Scan(&multiID)
	db.QueryRow(ctx, `SELECT id FROM return_records WHERE return_no=$1`, "TRK-SHORT-"+sfx).Scan(&shortID)
	resolveWith := func(id int, handler http.HandlerFunc, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		json.NewEncoder(&buf).Encode(body)
		r := httptest.NewRequest("POST", path, &buf)
		r = r.WithContext(context.WithValue(r.Context(), appmw.ClaimsKey, &auth.Claims{UserID: user, Name: "Tester", Role: "super_user"}))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", fmt.Sprint(id))
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	if w := resolveWith(multiID, h.Resolve, "/x", map[string]string{}); w.Code != http.StatusConflict {
		t.Fatalf("no order chosen yet: %d %s", w.Code, w.Body)
	}
	if w := resolveWith(multiID, h.ChooseOrder, "/x", map[string]int{"order_id": multiB}); w.Code != 200 {
		t.Fatalf("choose: %d %s", w.Code, w.Body)
	}
	if w := resolveWith(multiID, h.Resolve, "/x", map[string]string{"note": "checked"}); w.Code != 200 {
		t.Fatalf("resolve: %d %s", w.Code, w.Body)
	}
	if statusOf(multiB) != "return" || statusOf(multiA) != "delivered" {
		t.Fatal("only the chosen order is marked Returned")
	}
	// an exception with a discrepancy: resolve keeps the discrepancy, note and operator
	if w := resolveWith(shortID, h.Resolve, "/x", map[string]string{"note": "partial parcel"}); w.Code != 200 {
		t.Fatalf("resolve short: %d %s", w.Code, w.Body)
	}
	var reasons, note, result string
	var by *int
	db.QueryRow(ctx, `SELECT array_to_string(reasons,','), note, resolved_by, comparison::text FROM return_records WHERE id=$1`, shortID).Scan(&reasons, &note, &by, &result)
	if reasons != "item_mismatch" || note != "partial parcel" || by == nil || result == "[]" {
		t.Fatalf("resolution keeps the original discrepancies: %s %s %v %s", reasons, note, by, result)
	}
	// re-import never reopens a resolved exception
	res = imp()
	if res.Skipped != 5 || res.Exceptions != 0 {
		t.Fatalf("third import: %+v", res)
	}

	// Return History and the cards
	var sum map[string]int
	w := call(h.Summary, "GET", "/return-records/summary?date_from=2026-11-01&date_to=2026-11-30&channel=live", nil)
	json.Unmarshal(w.Body.Bytes(), &sum)
	if w.Code != 200 || sum["total_returns"] < 5 {
		t.Fatalf("summary: %d %s", w.Code, w.Body)
	}
	for _, q := range []string{"TRK-OK-" + sfx, phone3, "RT-OK-" + sfx, "RT1REDFREESIZE-" + sfx, "RT1-RED-FREESIZE-" + sfx} {
		w = call(h.List, "GET", "/return-records?tab=history&q="+q, nil)
		var page struct {
			Total int `json:"total"`
		}
		json.Unmarshal(w.Body.Bytes(), &page)
		if w.Code != 200 || page.Total < 1 {
			t.Fatalf("search %q: %d %s", q, w.Code, w.Body)
		}
	}
	w = call(h.List, "GET", "/return-records?tab=exceptions", nil)
	if w.Code != 200 {
		t.Fatalf("exceptions list: %d %s", w.Code, w.Body)
	}
}

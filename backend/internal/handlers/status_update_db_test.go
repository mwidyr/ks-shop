package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"ordermgmt/internal/auth"
	appmw "ordermgmt/internal/middleware"
)

func TestPlatformStatusTarget(t *testing.T) {
	cases := []struct{ provider, raw, want string }{
		{"cvs_711", "備貨\n(12/11 12:54)\n", "ready_to_ship"},
		{"cvs_711", "已寄件\n(12/10 12:07)\n", "shipped"},
		{"cvs_711", "已送達\n(12/11 15:17)\n", "arrived"},
		{"cvs_711", "已取件\n(12/11 20:14)\n", "delivered"},
		{"cvs_711", "取消訂單\n(12/10 18:50)\n", "new"},
		{"cvs_711", "逾期未取件\n(12/01 00:00)\n", "return"},
		{"cvs_711", "退貨異常\n(12/01 00:00)\n", ""},
		{"cvs_711", "退貨取消", ""},
		{"cvs_familymart", "處理中", "new"},
		{"cvs_familymart", "出貨中", "ready_to_ship"},
		{"cvs_familymart", "已出貨", "shipped"},
		{"cvs_familymart", "完成", "delivered"},
		{"cvs_familymart", "退回", "return"},
		{"cvs_familymart", "取消", "new"},
		{"cvs_familymart", "已送達", ""}, // a 7-ELEVEN word is not a FamilyMart status
		{"courier", "完成", ""},
	}
	for _, c := range cases {
		if got := platformStatusTarget(c.provider, c.raw); got != c.want {
			t.Errorf("%s %q: got %q want %q", c.provider, c.raw, got, c.want)
		}
	}
}

func TestLabelChecks(t *testing.T) {
	cur := &candidateOrder{PlatformOrderNo: "CM1", ShippingNo: "G1"}
	if previousLabel(cur, importRecord{PlatformOrderNo: "CM1", ShippingNo: "G1"}) {
		t.Error("same label flagged as previous")
	}
	if !previousLabel(cur, importRecord{PlatformOrderNo: "CM0", ShippingNo: "G1"}) {
		t.Error("other platform no. must be a previous label")
	}
	if !previousLabel(cur, importRecord{PlatformOrderNo: "CM1", ShippingNo: "G0"}) {
		t.Error("other shipping no. must be a previous label")
	}
	if previousLabel(&candidateOrder{}, importRecord{PlatformOrderNo: "CM1"}) {
		t.Error("an order with no numbers cannot contradict the row")
	}
	if !previousLabel(&candidateOrder{LabelExpired: true}, importRecord{PlatformOrderNo: "CM1"}) {
		t.Error("an order waiting for new numbers ignores old rows")
	}
	if !currentLabel(cur, importRecord{PlatformOrderNo: "cm1", ShippingNo: "g1"}) {
		t.Error("both numbers match: current label")
	}
	if currentLabel(cur, importRecord{PlatformOrderNo: "CM1"}) {
		t.Error("a cancellation without the shipping no. cannot be verified")
	}
	if currentLabel(cur, importRecord{ShippingNo: "G1"}) {
		t.Error("a cancellation without the platform no. cannot be verified")
	}
}

// Runs only with TEST_DATABASE_URL (see liveTestDB): the Order Status Update import.
func TestOrderStatusUpdateAgainstDatabase(t *testing.T) {
	db := liveTestDB(t)
	ctx := context.Background()
	sfx := strconv.FormatInt(time.Now().UnixNano()%1000000000, 10)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var userID, product, variant, cust, c711, cFM, batch711, batchFM int
	must(db.QueryRow(ctx, `SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&userID))
	must(db.QueryRow(ctx, `INSERT INTO products (name) VALUES ('T-OSU product') RETURNING id`).Scan(&product))
	must(db.QueryRow(ctx, `INSERT INTO product_variants (product_id, sku, price) VALUES ($1,$2,100) RETURNING id`, product, "T-OSU-"+sfx).Scan(&variant))
	_, err := db.Exec(ctx, `INSERT INTO stock_buckets (variant_id, available_stock) VALUES ($1, 10) ON CONFLICT (variant_id) DO UPDATE SET available_stock = 10`, variant)
	must(err)
	must(db.QueryRow(ctx, `INSERT INTO customers (name, phone) VALUES ('TOsu',$1) RETURNING id`, "09"+sfx).Scan(&cust))
	must(db.QueryRow(ctx, `SELECT id FROM pickup_chains WHERE chain_type='cvs_711' LIMIT 1`).Scan(&c711))
	must(db.QueryRow(ctx, `SELECT id FROM pickup_chains WHERE chain_type='cvs_familymart' LIMIT 1`).Scan(&cFM))
	must(db.QueryRow(ctx, `INSERT INTO shipping_batches (batch_no, provider) VALUES ($1,'cvs_711') RETURNING id`, "T-OSU7-"+sfx).Scan(&batch711))
	must(db.QueryRow(ctx, `INSERT INTO shipping_batches (batch_no, provider) VALUES ($1,'cvs_familymart') RETURNING id`, "T-OSUF-"+sfx).Scan(&batchFM))

	var orders []int
	newOrder := func(chain, batch int, status, platformNo, shippingNo string) (id int, no string) {
		no = "T-OSU-" + sfx + "-" + strconv.Itoa(len(orders))
		must(db.QueryRow(ctx, `INSERT INTO orders (order_no, customer_id, pickup_chain_id, pickup_store_code, status, shipping_address, sales_channel, shipping_fee, exported_at, platform_order_no, tracking_number)
			VALUES ($1,$2,$3,'123456',$4,'x','normal',0,now(),NULLIF($5,''),NULLIF($6,'')) RETURNING id`, no, cust, chain, status, platformNo, shippingNo).Scan(&id))
		orders = append(orders, id)
		_, err := db.Exec(ctx, `INSERT INTO order_items (order_id, variant_id, qty, price_at_order) VALUES ($1,$2,2,100)`, id, variant)
		must(err)
		_, err = db.Exec(ctx, `INSERT INTO shipping_batch_orders (batch_id, order_id, seq, create_result) VALUES ($1,$2,$3,'created')`, batch, id, len(orders))
		must(err)
		return
	}
	t.Cleanup(func() {
		for _, o := range orders {
			db.Exec(ctx, `DELETE FROM shipping_import_issues WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM shipping_batch_removals WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM stock_movements WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM activity_log WHERE entity_type='order' AND entity_id=$1`, o)
			db.Exec(ctx, `DELETE FROM shipping_batch_orders WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM order_status_log WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM order_items WHERE order_id=$1`, o)
			db.Exec(ctx, `DELETE FROM orders WHERE id=$1`, o)
		}
		db.Exec(ctx, `DELETE FROM shipping_import_log WHERE file_hash LIKE $1`, "t-osu-"+sfx+"%")
		db.Exec(ctx, `DELETE FROM shipping_batches WHERE id = ANY($1)`, []int{batch711, batchFM})
		db.Exec(ctx, `DELETE FROM activity_log WHERE entity_type='customer' AND entity_id=$1`, cust)
		db.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cust)
		db.Exec(ctx, `DELETE FROM product_variants WHERE id=$1`, variant)
		db.Exec(ctx, `DELETE FROM products WHERE id=$1`, product)
	})

	h := &ShippingWorkbenchHandler{DB: db}
	r := chi.NewRouter()
	r.Post("/imports", h.Import)
	seq := 0
	importStatus := func(provider string, records ...map[string]any) importSummary {
		t.Helper()
		seq++
		b, _ := json.Marshal(map[string]any{"kind": "order_status", "provider": provider, "file_name": "t.xlsx", "file_hash": "t-osu-" + sfx + strconv.Itoa(seq), "records": records})
		req := httptest.NewRequest(http.MethodPost, "/imports", bytes.NewReader(b))
		req = req.WithContext(context.WithValue(req.Context(), appmw.ClaimsKey, &auth.Claims{UserID: userID, Name: "Tester", Role: "warehouse"}))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Summary importSummary `json:"summary"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		return out.Summary
	}
	type snap struct {
		status, platform, shipping string
		inBatch                    bool
	}
	state := func(id int) (s snap) {
		db.QueryRow(ctx, `SELECT o.status, COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), EXISTS (SELECT 1 FROM shipping_batch_orders WHERE order_id=o.id)
			FROM orders o WHERE o.id=$1`, id).Scan(&s.status, &s.platform, &s.shipping, &s.inBatch)
		return
	}
	actual := func() (n int) {
		db.QueryRow(ctx, `SELECT available_stock FROM stock_buckets WHERE variant_id=$1`, variant).Scan(&n)
		return
	}
	row := func(n int, no, platform, shipping, status string) map[string]any {
		return map[string]any{"row": n, "order_no": no, "platform_order_no": platform, "shipping_no": shipping, "status_text": status}
	}
	want := func(label string, got, exp snap) {
		t.Helper()
		if got != exp {
			t.Errorf("%s: got %+v want %+v", label, got, exp)
		}
	}

	// 7-ELEVEN
	pickup, pickupNo := newOrder(c711, batch711, "ready_to_ship", "CM"+sfx+"1", "G"+sfx+"1")
	cancelOK, cancelOKNo := newOrder(c711, batch711, "ready_to_ship", "CM"+sfx+"2", "G"+sfx+"2")
	cancelOld, cancelOldNo := newOrder(c711, batch711, "ready_to_ship", "CM"+sfx+"3", "G"+sfx+"3")
	completed, completedNo := newOrder(c711, batch711, "delivered", "CM"+sfx+"4", "G"+sfx+"4")
	unclaimed, unclaimedNo := newOrder(c711, batch711, "shipped", "CM"+sfx+"5", "G"+sfx+"5")
	early, earlyNo := newOrder(c711, batch711, "ready_to_ship", "CM"+sfx+"6", "G"+sfx+"6")
	shippedCancel, shippedCancelNo := newOrder(c711, batch711, "shipped", "CM"+sfx+"7", "G"+sfx+"7")
	_, err = db.Exec(ctx, `INSERT INTO stock_movements (variant_id, order_id, bucket_from, bucket_to, qty, event_type) VALUES ($1,$2,'available_stock','(shipped)',2,'shipment_deducted')`, variant, shippedCancel)
	must(err)
	actualBefore := actual()
	var movementsBefore int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM stock_movements WHERE order_id = ANY($1)`, orders).Scan(&movementsBefore)

	file := []map[string]any{
		row(1, pickupNo, "CM"+sfx+"1", "G"+sfx+"1", "已寄件\n(12/10 12:07)\n"),
		row(2, cancelOKNo, "CM"+sfx+"2", "G"+sfx+"2", "取消訂單\n(12/10 18:50)\n"),
		// the cancellation of a PREVIOUS label of the same order: both numbers differ from the current record
		row(3, cancelOldNo, "CMold"+sfx, "Gold"+sfx, "取消訂單\n(11/30 02:05)\n"),
		// the platform number matches but the shipping number does not
		row(4, cancelOldNo, "CM"+sfx+"3", "Gother"+sfx, "取消訂單"),
		// an old "delivered" row must never pull a Completed order back to Arrived
		row(5, completedNo, "CM"+sfx+"4", "G"+sfx+"4", "已送達\n(12/11 15:56)\n"),
		row(6, unclaimedNo, "CM"+sfx+"5", "G"+sfx+"5", "逾期未取件\n(12/01 00:00)\n"),
		row(7, earlyNo, "CM"+sfx+"6", "G"+sfx+"6", "備貨"),
		row(8, "NOPE-"+sfx, "CMnone", "Gnone", "已寄件"),
		row(9, pickupNo, "CM"+sfx+"1", "G"+sfx+"1", "退貨異常"),
		row(10, shippedCancelNo, "CM"+sfx+"7", "G"+sfx+"7", "取消訂單"),
	}
	s := importStatus("cvs_711", file...)
	if s.Total != 10 || s.Matched != 8 || s.Unmatched != 1 || s.Ignored != 1 {
		t.Errorf("summary 1: %+v", s)
	}
	if s.Shipped != 1 || s.Cancelled != 2 || s.Returned != 1 || s.Stale != 2 {
		t.Errorf("summary 1 counts: %+v", s)
	}
	want("pickup shipped", state(pickup), snap{"shipped", "CM" + sfx + "1", "G" + sfx + "1", true})
	want("cancel ok -> New", state(cancelOK), snap{"pending", "", "", false})
	want("previous label ignored", state(cancelOld), snap{"ready_to_ship", "CM" + sfx + "3", "G" + sfx + "3", true})
	want("completed stays", state(completed), snap{"delivered", "CM" + sfx + "4", "G" + sfx + "4", true})
	want("unclaimed -> Returned", state(unclaimed), snap{"return", "CM" + sfx + "5", "G" + sfx + "5", true})
	want("ready stays ready", state(early), snap{"ready_to_ship", "CM" + sfx + "6", "G" + sfx + "6", true})
	want("shipped cancel -> New", state(shippedCancel), snap{"pending", "", "", false})
	if got := actual(); got != actualBefore {
		t.Errorf("Actual Stock changed: %d -> %d", actualBefore, got)
	}
	var voided int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM stock_movements WHERE order_id=$1 AND event_type='shipment_voided'`, shippedCancel).Scan(&voided)
	if voided != 1 {
		t.Errorf("the shipment of the cancelled shipped order was not voided (%d)", voided)
	}

	// the same file again changes nothing
	s = importStatus("cvs_711", file...)
	if s.Updated != 0 || s.Shipped != 0 || s.Cancelled != 0 || s.Returned != 0 {
		t.Errorf("repeat changed something: %+v", s)
	}
	want("repeat: pickup", state(pickup), snap{"shipped", "CM" + sfx + "1", "G" + sfx + "1", true})
	var logs int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM order_status_log WHERE order_id = ANY($1)`, orders).Scan(&logs)

	// forward one step at a time: Shipped -> Arrived -> Completed, never back
	for _, step := range []struct{ text, status string }{{"已送達", "arrived"}, {"備貨", "arrived"}, {"已取件", "delivered"}, {"已寄件", "delivered"}} {
		s = importStatus("cvs_711", row(1, pickupNo, "CM"+sfx+"1", "G"+sfx+"1", step.text))
		if got := state(pickup).status; got != step.status {
			t.Errorf("after %s: status %s want %s", step.text, got, step.status)
		}
	}
	var lastCompleted int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM order_status_log WHERE order_id=$1 AND status_to='delivered'`, pickup).Scan(&lastCompleted)
	if lastCompleted != 1 {
		t.Errorf("completed logged %d times", lastCompleted)
	}
	if got := actual(); got != actualBefore {
		t.Errorf("Actual Stock changed by the forward moves: %d -> %d", actualBefore, got)
	}

	// an order that skipped steps (3PL file never imported) is walked through every step
	jump, jumpNo := newOrder(c711, batch711, "ready_to_ship", "CM"+sfx+"8", "G"+sfx+"8")
	importStatus("cvs_711", row(1, jumpNo, "CM"+sfx+"8", "G"+sfx+"8", "已取件"))
	want("jumped to completed", state(jump), snap{"delivered", "CM" + sfx + "8", "G" + sfx + "8", true})
	var path int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM order_status_log WHERE order_id=$1 AND status_to IN ('shipped','arrived','delivered')`, jump).Scan(&path)
	if path != 3 {
		t.Errorf("expected 3 status steps, got %d", path)
	}

	// FamilyMart: 處理中 (shipping deadline expired) is a cancellation
	fmExpired, fmExpiredNo := newOrder(cFM, batchFM, "ready_to_ship", "L"+sfx+"1", "F"+sfx+"1")
	fmOld, fmOldNo := newOrder(cFM, batchFM, "ready_to_ship", "L"+sfx+"2", "F"+sfx+"2")
	fmDone, fmDoneNo := newOrder(cFM, batchFM, "shipped", "L"+sfx+"3", "F"+sfx+"3")
	s = importStatus("cvs_familymart",
		row(1, fmExpiredNo, "L"+sfx+"1", "F"+sfx+"1", "處理中"),
		row(2, fmOldNo, "Lold"+sfx, "Fold"+sfx, "處理中"),
		row(3, fmDoneNo, "L"+sfx+"3", "F"+sfx+"3", "完成"),
	)
	if s.Cancelled != 1 || s.Stale != 1 || s.Completed != 1 {
		t.Errorf("FamilyMart summary: %+v", s)
	}
	want("FM expired -> New", state(fmExpired), snap{"pending", "", "", false})
	want("FM old label ignored", state(fmOld), snap{"ready_to_ship", "L" + sfx + "2", "F" + sfx + "2", true})
	want("FM completed", state(fmDone), snap{"delivered", "L" + sfx + "3", "F" + sfx + "3", true})

	// the file of the other platform must not touch these orders
	s = importStatus("cvs_familymart", row(1, pickupNo, "CM"+sfx+"1", "G"+sfx+"1", "完成"))
	if s.Matched != 0 || s.Unmatched != 1 {
		t.Errorf("a FamilyMart file matched a 7-ELEVEN order: %+v", s)
	}
	_ = cancelOldNo
	_ = completed
	_ = movementsBefore
	_ = logs
}

package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"ordermgmt/internal/auth"
	appmw "ordermgmt/internal/middleware"
)

// Runs only with TEST_DATABASE_URL (see liveTestDB): Reopen Receiving undoes a Confirm that was not exported yet.
func TestReopenReceivingAgainstDatabase(t *testing.T) {
	db := liveTestDB(t)
	ctx := context.Background()
	h := &ReceivingHandler{DB: db}
	r := chi.NewRouter()
	r.Post("/receiving/{id}/purchases/{purchaseId}/save", h.SaveReceiving)
	r.Post("/receiving/{id}/purchases/{purchaseId}/confirm", h.ConfirmReceiving)
	r.Post("/receiving/{id}/purchases/{purchaseId}/reopen", h.ReopenReceiving)

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
		req = req.WithContext(context.WithValue(req.Context(), appmw.ClaimsKey, &auth.Claims{UserID: 1, Name: "Tester", Role: "super_user"}))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	var supplierID, productID, v1, v2, purchaseID, item1, item2, cnID, twID int
	must(db.QueryRow(ctx, `INSERT INTO suppliers (name) VALUES ('T-Reopen supplier') RETURNING id`).Scan(&supplierID))
	must(db.QueryRow(ctx, `INSERT INTO products (name) VALUES ('T-Reopen product') RETURNING id`).Scan(&productID))
	must(db.QueryRow(ctx, `INSERT INTO product_variants (product_id, sku, price) VALUES ($1,$2,10) RETURNING id`, productID, "T-RO-A-"+strconv.Itoa(productID)).Scan(&v1))
	must(db.QueryRow(ctx, `INSERT INTO product_variants (product_id, sku, price) VALUES ($1,$2,10) RETURNING id`, productID, "T-RO-B-"+strconv.Itoa(productID)).Scan(&v2))
	for _, v := range []int{v1, v2} {
		_, err := db.Exec(ctx, `INSERT INTO stock_buckets (variant_id, incoming_stock) VALUES ($1, 100) ON CONFLICT (variant_id) DO UPDATE SET incoming_stock = 100`, v)
		must(err)
	}
	must(db.QueryRow(ctx, `INSERT INTO purchases (supplier_id, order_date, po_number, status) VALUES ($1, current_date, $2, 'ordered') RETURNING id`, supplierID, "T-RO-"+strconv.Itoa(productID)).Scan(&purchaseID))
	must(db.QueryRow(ctx, `INSERT INTO purchase_items (purchase_id, variant_id, qty, unit_cost) VALUES ($1,$2,20,5) RETURNING id`, purchaseID, v1).Scan(&item1))
	must(db.QueryRow(ctx, `INSERT INTO purchase_items (purchase_id, variant_id, qty, unit_cost) VALUES ($1,$2,5,5) RETURNING id`, purchaseID, v2).Scan(&item2))
	must(db.QueryRow(ctx, `INSERT INTO tw_shipments (tw_number) VALUES ($1) RETURNING id`, "TW-RO-"+strconv.Itoa(productID)).Scan(&twID))
	must(db.QueryRow(ctx, `INSERT INTO cn_packages (cn_number, tw_shipment_id) VALUES ($1,$2) RETURNING id`, "CN-RO-"+strconv.Itoa(productID), twID).Scan(&cnID))
	_, err := db.Exec(ctx, `INSERT INTO purchase_cn_packages (purchase_id, cn_package_id) VALUES ($1,$2)`, purchaseID, cnID)
	must(err)
	t.Cleanup(func() {
		db.Exec(ctx, `DELETE FROM cost_layers WHERE variant_id IN ($1,$2)`, v1, v2)
		db.Exec(ctx, `DELETE FROM purchases WHERE id=$1`, purchaseID)
		db.Exec(ctx, `DELETE FROM cn_packages WHERE id=$1`, cnID)
		db.Exec(ctx, `DELETE FROM tw_shipments WHERE id=$1`, twID)
		db.Exec(ctx, `DELETE FROM stock_movements WHERE variant_id IN ($1,$2)`, v1, v2)
		db.Exec(ctx, `DELETE FROM stock_buckets WHERE variant_id IN ($1,$2)`, v1, v2)
		db.Exec(ctx, `DELETE FROM product_variants WHERE product_id=$1`, productID)
		db.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		db.Exec(ctx, `DELETE FROM suppliers WHERE id=$1`, supplierID)
	})

	base := "/receiving/" + strconv.Itoa(twID) + "/purchases/" + strconv.Itoa(purchaseID)
	incoming := func(v int) (n int) {
		db.QueryRow(ctx, `SELECT incoming_stock FROM stock_buckets WHERE variant_id=$1`, v).Scan(&n)
		return
	}
	received := func(item int) (n int) {
		db.QueryRow(ctx, `SELECT COALESCE(received_qty,0) FROM purchase_items WHERE id=$1`, item).Scan(&n)
		return
	}
	state := func() (status string, confirmed bool, exported bool, batches int) {
		db.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1`, purchaseID).Scan(&status)
		db.QueryRow(ctx, `SELECT confirmed_at IS NOT NULL, exported_at IS NOT NULL FROM receiving_confirmations WHERE purchase_id=$1 AND tw_shipment_id=$2`, purchaseID, twID).Scan(&confirmed, &exported)
		db.QueryRow(ctx, `SELECT COUNT(*) FROM purchase_item_batches WHERE purchase_item_id IN ($1,$2)`, item1, item2).Scan(&batches)
		return
	}
	only1 := `{"items":[{"purchase_item_id":` + strconv.Itoa(item1) + `,"qty":20}]}`
	both := `{"items":[{"purchase_item_id":` + strconv.Itoa(item1) + `,"qty":20},{"purchase_item_id":` + strconv.Itoa(item2) + `,"qty":5}]}`

	// The 3PL confirms with only one SKU filled in: the record is locked.
	if rec := post(base+"/confirm", only1); rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if st, conf, _, b := state(); st != "partially_received" || !conf || b != 1 || received(item1) != 20 || incoming(v1) != 80 || incoming(v2) != 100 {
		t.Fatalf("after confirm: status=%s confirmed=%v batches=%d recv=%d incoming=%d/%d", st, conf, b, received(item1), incoming(v1), incoming(v2))
	}
	if rec := post(base+"/save", both); rec.Code != http.StatusConflict {
		t.Fatalf("a confirmed receiving must refuse a plain save, got %d", rec.Code)
	}

	// Reopen: everything Confirm recorded is undone and the typed quantity stays as a draft.
	if rec := post(base+"/reopen", ""); rec.Code != http.StatusOK {
		t.Fatalf("reopen: %d %s", rec.Code, rec.Body)
	}
	if st, conf, _, b := state(); st != "ordered" || conf || b != 0 || received(item1) != 0 || incoming(v1) != 100 || incoming(v2) != 100 {
		t.Fatalf("after reopen: status=%s confirmed=%v batches=%d recv=%d incoming=%d/%d", st, conf, b, received(item1), incoming(v1), incoming(v2))
	}
	var draft int
	db.QueryRow(ctx, `SELECT qty FROM receiving_confirmation_items i JOIN receiving_confirmations rc ON rc.id=i.confirmation_id WHERE rc.purchase_id=$1 AND i.purchase_item_id=$2`, purchaseID, item1).Scan(&draft)
	if draft != 20 {
		t.Fatalf("the typed quantity must stay as a draft, got %d", draft)
	}
	if rec := post(base+"/reopen", ""); rec.Code != http.StatusConflict {
		t.Fatalf("reopening an unconfirmed receiving must be refused, got %d", rec.Code)
	}

	// Confirm again with every SKU.
	if rec := post(base+"/confirm", both); rec.Code != http.StatusOK {
		t.Fatalf("second confirm: %d %s", rec.Code, rec.Body)
	}
	if _, conf, _, b := state(); !conf || b != 2 || received(item1) != 20 || received(item2) != 5 || incoming(v1) != 80 || incoming(v2) != 95 {
		t.Fatalf("after second confirm: confirmed=%v batches=%d recv=%d/%d incoming=%d/%d", conf, b, received(item1), received(item2), incoming(v1), incoming(v2))
	}

	if st, _, _, _ := state(); st != "received" {
		t.Fatalf("every package confirmed in full completes the order, got %s", st)
	}
	// Exported to the WMS: locked.
	_, err = db.Exec(ctx, `UPDATE receiving_confirmations SET exported_at=now() WHERE purchase_id=$1`, purchaseID)
	must(err)
	if rec := post(base+"/reopen", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "exported") {
		t.Fatalf("an exported receiving must stay locked: %d %s", rec.Code, rec.Body)
	}
	_, err = db.Exec(ctx, `UPDATE receiving_confirmations SET exported_at=NULL WHERE purchase_id=$1`, purchaseID)
	must(err)

	// A FIFO layer already used by an order blocks the reopen and nothing changes.
	var batch1 int
	must(db.QueryRow(ctx, `SELECT id FROM purchase_item_batches WHERE purchase_item_id=$1`, item1).Scan(&batch1))
	_, err = db.Exec(ctx, `INSERT INTO cost_layers (variant_id, source, purchase_item_batch_id, qty_in, qty_remaining, unit_cost_rmb, exchange_rate, unit_cost_twd) VALUES ($1,'receipt',$2,20,15,5,4.5,22.5)`, v1, batch1)
	must(err)
	if rec := post(base+"/reopen", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "FIFO") {
		t.Fatalf("a used FIFO layer must block the reopen: %d %s", rec.Code, rec.Body)
	}
	if _, conf, _, b := state(); !conf || b != 2 || incoming(v1) != 80 {
		t.Fatalf("a refused reopen must change nothing: confirmed=%v batches=%d incoming=%d", conf, b, incoming(v1))
	}

	// An untouched layer is removed with the receipt, and a confirmation from before batch_id existed is still found.
	_, err = db.Exec(ctx, `UPDATE cost_layers SET qty_remaining=20 WHERE purchase_item_batch_id=$1`, batch1)
	must(err)
	_, err = db.Exec(ctx, `UPDATE receiving_confirmation_items SET batch_id=NULL WHERE confirmation_id IN (SELECT id FROM receiving_confirmations WHERE purchase_id=$1)`, purchaseID)
	must(err)
	if rec := post(base+"/reopen", ""); rec.Code != http.StatusOK { // the Completed order is reopened too
		t.Fatalf("legacy reopen: %d %s", rec.Code, rec.Body)
	}
	var layers int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM cost_layers WHERE variant_id IN ($1,$2)`, v1, v2).Scan(&layers)
	if st, conf, _, b := state(); st != "ordered" || conf || b != 0 || layers != 0 || incoming(v1) != 100 || incoming(v2) != 100 || received(item1) != 0 || received(item2) != 0 {
		t.Fatalf("after legacy reopen: status=%s confirmed=%v batches=%d layers=%d incoming=%d/%d", st, conf, b, layers, incoming(v1), incoming(v2))
	}
}

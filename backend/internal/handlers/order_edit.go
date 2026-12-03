package handlers

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	appmw "ordermgmt/internal/middleware"
)

// Full order edit (Order Management). An order can be edited as long as it has NOT been exported through
// the Shipping Workbench (orders.exported_at IS NULL) and is still New (pending): customer, delivery
// method / store / address, items, discount, extra charge and shipping fee. Once exported the order is
// locked (order_lock.go). Being in a batch does not lock it, but then the batch stays consistent: the
// provider (7-ELEVEN / FamilyMart / POS) cannot change and the stock allocated to the batch cannot go negative.

type editOrderItem struct {
	ID        *int     `json:"id"` // existing line; nil = new line
	VariantID int      `json:"variant_id"`
	Qty       int      `json:"qty"`
	HostID    int      `json:"host_id"`
	Price     *float64 `json:"price"` // nil: keep the line's price (new line: the variant's price)
}

// editClaims is the slice of the caller's claims the edit core needs.
type editClaims struct {
	Role   string
	UserID int
}

type editOrderRequest struct {
	Customer struct {
		Name  string `json:"name"`
		Phone string `json:"phone"`
		Email string `json:"email"`
		// the customer's name / phone is corrected on the customer record itself (all their orders show it) instead
		// of moving this order to a new record; needed when its siblings must stay mergeable with it
		ApplyToAll bool `json:"apply_to_all"`
	} `json:"customer"`
	ShippingAddress     string          `json:"shipping_address"`
	PickupChainID       int             `json:"pickup_chain_id"`
	PickupStoreName     string          `json:"pickup_store_name"`
	PickupStoreCode     string          `json:"pickup_store_code"`
	Items               []editOrderItem `json:"items"`
	DiscountAmount      float64         `json:"discount_amount"`
	AdditionalAmount    float64         `json:"additional_amount"`
	ShippingFeeOverride *float64        `json:"shipping_fee_override"`
	// ConfirmRemoveFromBatch: staff confirmed that changing the shipping method takes the order out of its batch.
	ConfirmRemoveFromBatch bool `json:"confirm_remove_from_batch"`
}

// canEditBatchOrder: the lock override (users.can_edit_shipped_orders / super admin), or Management / SPV / Warehouse
// for an order that sits in a shipping batch (a data mistake found in the batch is fixed in place, then the corrected
// file is exported again; removing the order from the batch is a separate action).
func canEditBatchOrder(ctx context.Context, q rowQuerier, role string, userID, orderID int) bool {
	if canOverrideLock(ctx, q, role, userID) {
		return true
	}
	if role != "management" && role != "spv" && role != "warehouse" {
		return false
	}
	var inBatch bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shipping_batch_orders WHERE order_id=$1)`, orderID).Scan(&inBatch)
	return inBatch
}

// Changing the shipping method of an order that sits in a shipping batch takes it out of the batch (it returns to
// Pending and is processed again with the new method). Only for the roles that may use "Remove from batch", only while
// the order does not exist on the platform yet (no platform number / shipping number / "created" result) - otherwise
// a duplicate parcel would stay on 7-11 / FamilyMart - and only after the staff confirmed.
const batchRemovalConfirmMsg = "Changing the shipping method will remove this order from the current batch. Do you want to continue?"

// confirmBatchRemovalCode is the `code` of the 409 asking the client to confirm, see respondEditError.
const confirmBatchRemovalCode = "confirm_batch_removal"

func canRemoveFromBatchRole(role string) bool {
	return role == "management" || role == "spv" || role == "warehouse" || role == "super_user"
}

// respondEditError writes a refusal; the "please confirm" one carries a code so the form can show its popup and resend.
func respondEditError(w http.ResponseWriter, code int, msg string) {
	if msg == batchRemovalConfirmMsg {
		respondJSON(w, code, map[string]string{"error": msg, "code": confirmBatchRemovalCode})
		return
	}
	respondError(w, code, msg)
}

// methodChangeFromBatch handles the order's batch when its delivery provider is about to change. removed = the order
// was taken out of its batch (carry on as a Pending order); (false, 0, "") = nothing to do here (not in a batch, same
// provider, or a role that may not do it: the usual rules answer); a message with its HTTP status is a refusal.
func methodChangeFromBatch(ctx context.Context, tx pgx.Tx, role string, userID, orderID, newChainID int, confirm bool) (removed bool, code int, msg string) {
	provider := batchProvider(ctx, tx, orderID)
	if provider == "" || !canRemoveFromBatchRole(role) {
		return false, 0, ""
	}
	var newType string
	if err := tx.QueryRow(ctx, `SELECT chain_type FROM pickup_chains WHERE id=$1`, newChainID).Scan(&newType); err != nil || newType == provider {
		return false, 0, ""
	}
	var status, platformNo, trackingNo, result string
	if err := tx.QueryRow(ctx, `
		SELECT o.status, COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), COALESCE(sbo.create_result,'')
		FROM orders o JOIN shipping_batch_orders sbo ON sbo.order_id = o.id WHERE o.id=$1 FOR UPDATE OF o`, orderID).
		Scan(&status, &platformNo, &trackingNo, &result); err != nil {
		return false, 0, ""
	}
	if platformNo != "" || trackingNo != "" || result == "created" {
		return false, http.StatusConflict, "order ini sudah dibuat di platform (7-11 / FamilyMart), jadi metode pengiriman tidak bisa diganti. Batalkan dulu pesanannya di sisi platform, lalu hubungi Admin"
	}
	if status != "pending" && status != "processing" {
		return false, http.StatusConflict, "metode pengiriman hanya bisa diganti selama order belum Ready to Ship (status saat ini: " + status + ")"
	}
	if !confirm {
		return false, http.StatusConflict, batchRemovalConfirmMsg
	}
	uid := userID
	refusal, err := releaseFromBatch(ctx, tx, orderID, &uid, "shipping method changed", false)
	if err != nil {
		return false, http.StatusInternalServerError, "failed to remove the order from its batch"
	}
	if refusal != "" {
		return false, http.StatusConflict, refusal
	}
	return true, 0, ""
}

// releaseFailedFromBatch takes an order whose platform creation failed out of its batch (see releaseFromBatch).
func releaseFailedFromBatch(ctx context.Context, tx pgx.Tx, orderID int, userID *int) (string, error) {
	return releaseFromBatch(ctx, tx, orderID, userID, "failed order edited", true)
}

// releaseFromBatch takes an order out of its batch: the batch row goes (the removal is kept in
// shipping_batch_removals), the order returns to Pending / un-exported with its reserved FIFO cost given back.
// Merged siblings travel with it so the group is never split across batches. onlyFailed: the order must be a failed
// one (the Remove-from-batch action); otherwise any order of a batch that was not created on the platform yet.
// A non-empty message is a refusal (nothing changed).
func releaseFromBatch(ctx context.Context, tx pgx.Tx, orderID int, userID *int, reason string, onlyFailed bool) (string, error) {
	var batchID int
	var batchNo, lastErr string
	if err := tx.QueryRow(ctx, `
		SELECT b.id, b.batch_no, COALESCE(sbo.last_error,'') FROM shipping_batch_orders sbo
		JOIN shipping_batches b ON b.id = sbo.batch_id
		WHERE sbo.order_id=$1 AND ($2 = false OR sbo.create_result='failed')`, orderID, onlyFailed).Scan(&batchID, &batchNo, &lastErr); err != nil {
		if onlyFailed {
			return "order ini bukan order gagal di sebuah batch", nil
		}
		return "order ini tidak ada di sebuah batch", nil
	}
	ids := []int{orderID}
	grows, err := tx.Query(ctx, `
		SELECT m2.order_id FROM order_shipment_group_members m1
		JOIN order_shipment_group_members m2 ON m2.group_id = m1.group_id AND m2.order_id <> m1.order_id
		WHERE m1.order_id=$1`, orderID)
	if err != nil {
		return "", err
	}
	for grows.Next() {
		var sid int
		if grows.Scan(&sid) == nil {
			ids = append(ids, sid)
		}
	}
	grows.Close()
	for _, oid := range ids {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1 FOR UPDATE`, oid).Scan(&status); err != nil {
			return "", err
		}
		if status != "pending" && status != "processing" {
			return "order belum bisa dikeluarkan dari batch (status: " + status + ")", nil
		}
		if status == "processing" {
			if err := releaseOrderCostTx(ctx, tx, oid); err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET status='pending' WHERE id=$1`, oid); err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO order_status_log (order_id, status_from, status_to, changed_by, reason)
				VALUES ($1,'processing','pending',$2,$3)`, oid, userID, "removed from batch "+batchNo+" ("+reason+")"); err != nil {
				return "", err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO shipping_batch_removals (batch_id, order_id, removed_by, last_error)
			SELECT batch_id, order_id, $2, last_error FROM shipping_batch_orders WHERE order_id=$1`, oid, userID); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM shipping_batch_orders WHERE order_id=$1`, oid); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET exported_at=NULL, platform_order_no=NULL, tracking_number=NULL, updated_at=now() WHERE id=$1`, oid); err != nil {
			return "", err
		}
		logActivity(ctx, tx, "order", oid, "removed_from_batch", userID, batchNo+" - "+reason)
	}
	return "", nil
}

// batchProvider returns the provider (chain_type) of the batch the order belongs to, "" when it is in none.
func batchProvider(ctx context.Context, q rowQuerier, orderID int) string {
	var p string
	if err := q.QueryRow(ctx, `
		SELECT b.provider FROM shipping_batch_orders sbo JOIN shipping_batches b ON b.id = sbo.batch_id
		WHERE sbo.order_id = $1 LIMIT 1`, orderID).Scan(&p); err != nil {
		return ""
	}
	return p
}

// pickupBatchConflict refuses a delivery-method change that would move a batched order to another provider.
func pickupBatchConflict(ctx context.Context, q rowQuerier, orderID, chainID int) string {
	provider := batchProvider(ctx, q, orderID)
	if provider == "" {
		return ""
	}
	var chainType string
	if err := q.QueryRow(ctx, `SELECT chain_type FROM pickup_chains WHERE id=$1`, chainID).Scan(&chainType); err != nil {
		return ""
	}
	if chainType != provider {
		return "order sudah masuk batch pengiriman " + provider + ": metode pengiriman hanya bisa diganti ke jenis yang sama (" + provider + ")"
	}
	return ""
}

// Edit handles PUT /orders/{id}: one atomic save of every editable detail.
func (h *OrderHandler) Edit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid order id")
		return
	}
	var req editOrderRequest
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Customer.Name = strings.TrimSpace(req.Customer.Name)
	req.Customer.Phone = strings.TrimSpace(req.Customer.Phone)
	req.Customer.Email = strings.TrimSpace(req.Customer.Email)
	if req.Customer.Name == "" || req.Customer.Phone == "" {
		respondError(w, http.StatusBadRequest, "nama dan telepon pelanggan wajib diisi")
		return
	}
	if req.Customer.Email != "" && !validInvoiceEmail(req.Customer.Email) {
		respondError(w, http.StatusBadRequest, "invalid customer email")
		return
	}
	if req.PickupChainID == 0 {
		respondError(w, http.StatusBadRequest, "pickup_chain_id is required")
		return
	}
	if len(req.Items) == 0 {
		respondError(w, http.StatusBadRequest, "at least one item is required")
		return
	}
	if req.DiscountAmount < 0 || req.AdditionalAmount < 0 {
		respondError(w, http.StatusBadRequest, "discount_amount and additional_amount cannot be negative")
		return
	}
	for _, it := range req.Items {
		if it.Qty <= 0 || it.VariantID == 0 || (it.Price != nil && *it.Price < 0) {
			respondError(w, http.StatusBadRequest, "each item requires variant_id and a positive qty")
			return
		}
	}

	ctx := r.Context()
	claims := appmw.GetClaims(r)
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	if code, msg := editOrderTx(ctx, tx, claims.Role, claims.UserID, id, req, false); code != 0 {
		respondEditError(w, code, msg)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// editOrderTx applies one validated edit to an order inside the caller's transaction and returns (0, "") on
// success or the HTTP status and message of the refusal. viaGroup: the edit comes from the merged shipment's
// editor, which owns the shared delivery data, so changing the customer / store / address of a member is allowed.
func editOrderTx(ctx context.Context, tx pgx.Tx, role string, userID, id int, req editOrderRequest, viaGroup bool) (int, string) {
	claims := &editClaims{Role: role, UserID: userID}
	var changes []string // one human-readable line per edited field, written to the order history / Log Audit
	var status, channel string
	var customerID, curChain int
	var exported, curOverride, inGroup, feeHolder bool
	var curFee, promoDiscount, curDiscount, curAdditional float64
	var curStore, curAddress string
	if err := tx.QueryRow(ctx, `
		SELECT o.status, o.sales_channel, o.customer_id, o.pickup_chain_id, o.exported_at IS NOT NULL, o.free_shipping_override,
		       o.shipping_fee, o.promotion_discount_amount, COALESCE(o.pickup_store_code,''), COALESCE(o.shipping_address,''),
		       o.discount_amount, o.additional_amount,
		       EXISTS (SELECT 1 FROM order_shipment_group_members gm WHERE gm.order_id = o.id),
		       COALESCE((SELECT g.shipping_fee_order_id = o.id FROM order_shipment_group_members gm
		                 JOIN order_shipment_groups g ON g.id = gm.group_id WHERE gm.order_id = o.id), true)
		FROM orders o WHERE o.id=$1 FOR UPDATE`, id).
		Scan(&status, &channel, &customerID, &curChain, &exported, &curOverride, &curFee, &promoDiscount, &curStore, &curAddress, &curDiscount, &curAdditional, &inGroup, &feeHolder); err != nil {
		return http.StatusNotFound, "order not found"
	}
	// An order that was exported / is past Pending is locked for everybody except a user who may override the lock
	// (users.can_edit_shipped_orders, or super admin). Such an edit only touches the recipient and delivery data:
	// items, amounts, fee and the delivery provider stay as exported, so stock, FIFO cost and the COD amount at
	// the 3PL stay consistent, and the status does not move.
	// A shipping-method change on an order in a batch: authorized staff confirm, the order leaves the batch and is
	// then edited like any Pending order (see methodChangeFromBatch).
	if req.PickupChainID != curChain && !inGroup {
		removed, code, msg := methodChangeFromBatch(ctx, tx, role, userID, id, req.PickupChainID, req.ConfirmRemoveFromBatch)
		if msg != "" {
			return code, msg
		}
		if removed {
			exported, status = false, "pending"
		}
	}
	afterShip := false
	if exported || status != "pending" {
		if !canEditBatchOrder(ctx, tx, claims.Role, claims.UserID, id) {
			if exported {
				return http.StatusConflict, orderLockedMsg
			}
			return http.StatusConflict, "order hanya bisa diedit selama statusnya New/pending (status saat ini: " + status + ")"
		}
		switch status {
		case "pending", "processing", "ready_to_ship", "shipped":
			afterShip = true
		default:
			return http.StatusConflict, "order dengan status " + status + " tidak bisa diedit"
		}
		if req.PickupChainID != curChain {
			return http.StatusConflict, "setelah di-export, provider pengiriman tidak bisa diganti (hanya data penerima, toko, dan alamat)"
		}
	}

	// Delivery: same validation as Create Order / the pickup editor. The new method replaces the old one completely.
	req.PickupStoreName, req.PickupStoreCode, req.ShippingAddress = cleanDelivery(ctx, tx, req.PickupChainID, curChain, req.PickupStoreName, req.PickupStoreCode, req.ShippingAddress, curAddress)
	finalAddress, bad := resolvePickupAddress(ctx, tx, req.PickupChainID, req.PickupStoreCode, req.PickupStoreName, req.ShippingAddress)
	if bad != "" {
		return http.StatusBadRequest, bad
	}
	pickupChanged := req.PickupChainID != curChain || req.PickupStoreCode != curStore || finalAddress != curAddress
	if req.PickupChainID != curChain {
		changes = append(changes, changeLine("Metode pengiriman", chainLabel(ctx, tx, curChain), chainLabel(ctx, tx, req.PickupChainID)))
	}
	if req.PickupStoreCode != curStore {
		changes = append(changes, changeLine("Kode toko", curStore, req.PickupStoreCode))
	}
	if finalAddress != curAddress {
		changes = append(changes, changeLine("Alamat", curAddress, finalAddress))
	}
	if pickupChanged {
		if inGroup && !viaGroup {
			return http.StatusConflict, "order ini digabung dengan order lain (satu pengiriman): pisahkan penggabungan dulu sebelum mengganti metode / toko / alamat"
		}
		if msg := pickupBatchConflict(ctx, tx, id, req.PickupChainID); msg != "" {
			return http.StatusConflict, msg
		}
	}
	if msg := validateExportFields(ctx, tx, req.PickupChainID, req.Customer.Name, finalAddress); msg != "" {
		return http.StatusBadRequest, msg
	}

	// Customer. The customers row is shared with the customer's other orders, so a changed name/phone is
	// saved on that row only when this is the customer's only order; otherwise this order moves to a new
	// customer record (the other orders keep their data, which may already be at the carrier).
	var curName, curPhone string
	_ = tx.QueryRow(ctx, `SELECT name, phone FROM customers WHERE id=$1`, customerID).Scan(&curName, &curPhone)
	if curName != req.Customer.Name {
		changes = append(changes, changeLine("Nama penerima", curName, req.Customer.Name))
	}
	if curPhone != req.Customer.Phone {
		changes = append(changes, changeLine("Telepon", curPhone, req.Customer.Phone))
	}
	if curName != req.Customer.Name || curPhone != req.Customer.Phone {
		if inGroup && !viaGroup {
			return http.StatusConflict, "order ini digabung dengan order lain: pisahkan penggabungan dulu sebelum mengganti pelanggan"
		}
		var others int
		_ = tx.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE customer_id=$1 AND id<>$2`, customerID, id).Scan(&others)
		if others == 0 || req.Customer.ApplyToAll {
			if _, err := tx.Exec(ctx, `UPDATE customers SET name=$2, phone=$3 WHERE id=$1`, customerID, req.Customer.Name, req.Customer.Phone); err != nil {
				return http.StatusInternalServerError, "failed to update customer"
			}
		} else {
			var newID int
			if err := tx.QueryRow(ctx, `INSERT INTO customers (name, phone, address, email)
				SELECT $2, $3, COALESCE(address,''), email FROM customers WHERE id=$1 RETURNING id`,
				customerID, req.Customer.Name, req.Customer.Phone).Scan(&newID); err != nil {
				return http.StatusInternalServerError, "failed to create customer"
			}
			customerID = newID
		}
	}
	if req.Customer.Email != "" {
		_, _ = tx.Exec(ctx, `UPDATE customers SET email=$2 WHERE id=$1`, customerID, req.Customer.Email)
	}

	// Items: compare with the current lines.
	type curItem struct {
		variantID, qty, picked, hostID int
		price                          float64
	}
	cur := map[int]curItem{}
	curQtyByVariant := map[int]int{}
	irows, err := tx.Query(ctx, `SELECT id, variant_id, qty, picked_qty, price_at_order, COALESCE(host_id,0) FROM order_items WHERE order_id=$1 AND NOT is_gift`, id)
	if err != nil {
		return http.StatusInternalServerError, "failed to load items"
	}
	for irows.Next() {
		var itemID int
		var c curItem
		if irows.Scan(&itemID, &c.variantID, &c.qty, &c.picked, &c.price, &c.hostID) == nil {
			cur[itemID] = c
			curQtyByVariant[c.variantID] += c.qty
		}
	}
	irows.Close()

	if afterShip {
		frozen := len(req.Items) == len(cur) && req.DiscountAmount == curDiscount && req.AdditionalAmount == curAdditional &&
			(req.ShippingFeeOverride == nil || *req.ShippingFeeOverride == curFee)
		for _, it := range req.Items {
			var c curItem
			ok := false
			if it.ID != nil {
				c, ok = cur[*it.ID]
			}
			if !ok || it.VariantID != c.variantID || it.Qty != c.qty || (it.Price != nil && *it.Price != c.price) || (it.HostID != 0 && it.HostID != c.hostID) {
				frozen = false
			}
		}
		if !frozen {
			return http.StatusConflict, "setelah di-export, produk, qty, harga, diskon, dan ongkir tidak bisa diubah: hanya data penerima, toko, dan alamat"
		}
	}

	keep := map[int]bool{}
	newQtyByVariant := map[int]int{}
	for _, it := range req.Items {
		newQtyByVariant[it.VariantID] += it.Qty
		if it.ID != nil {
			c, ok := cur[*it.ID]
			if !ok {
				return http.StatusBadRequest, "item does not belong to this order"
			}
			if it.VariantID != c.variantID {
				return http.StatusBadRequest, "produk sebuah baris tidak bisa diganti: hapus baris lalu tambahkan produk baru"
			}
			keep[*it.ID] = true
		} else if channel == "live" && it.HostID == 0 {
			return http.StatusBadRequest, "each item requires host_id for a LIVE order"
		}
	}

	// Stock: only the quantities that go UP need room (the order's current quantities already count as ordered).
	var extra []createOrderItem
	var variantIDs []int
	for v, q := range newQtyByVariant {
		if q > curQtyByVariant[v] {
			extra = append(extra, createOrderItem{VariantID: v, Qty: q - curQtyByVariant[v]})
			variantIDs = append(variantIDs, v)
		}
	}
	if len(extra) > 0 {
		if msg, err := checkOversellLimitsTx(ctx, tx, extra); err != nil {
			return http.StatusInternalServerError, "failed to check stock"
		} else if msg != "" {
			return http.StatusConflict, msg
		}
	}

	{
		var removed []int
		for itemID := range cur {
			if !keep[itemID] {
				removed = append(removed, itemID)
			}
		}
		sort.Ints(removed)
		for _, itemID := range removed {
			c := cur[itemID]
			changes = append(changes, fmt.Sprintf("Produk dihapus: %s ×%d @ %s", variantLabel(ctx, tx, c.variantID), c.qty, rupiahText(c.price)))
		}
		for _, it := range req.Items {
			if it.ID == nil {
				price := 0.0
				if it.Price != nil {
					price = *it.Price
				} else {
					_ = tx.QueryRow(ctx, `SELECT price FROM product_variants WHERE id=$1`, it.VariantID).Scan(&price)
				}
				changes = append(changes, fmt.Sprintf("Produk ditambah: %s ×%d @ %s", variantLabel(ctx, tx, it.VariantID), it.Qty, rupiahText(price)))
				continue
			}
			c := cur[*it.ID]
			label := variantLabel(ctx, tx, c.variantID)
			if it.Qty != c.qty {
				changes = append(changes, changeLine("Qty "+label, fmt.Sprint(c.qty), fmt.Sprint(it.Qty)))
			}
			if it.Price != nil && *it.Price != c.price {
				changes = append(changes, changeLine("Harga "+label, rupiahText(c.price), rupiahText(*it.Price)))
			}
			if it.HostID != 0 && it.HostID != c.hostID {
				changes = append(changes, changeLine("Host "+label, hostLabel(ctx, tx, c.hostID), hostLabel(ctx, tx, it.HostID)))
			}
		}
	}
	for itemID := range cur {
		if !keep[itemID] {
			if _, err := tx.Exec(ctx, `DELETE FROM order_items WHERE id=$1`, itemID); err != nil {
				return http.StatusConflict, "baris item tidak bisa dihapus (sudah dipakai proses lain)"
			}
		}
	}
	var subtotal float64
	for _, it := range req.Items {
		var hostID interface{}
		if it.HostID > 0 {
			hostID = it.HostID
		}
		if it.ID != nil {
			c := cur[*it.ID]
			if it.Qty < c.picked {
				return http.StatusConflict, "qty tidak boleh di bawah jumlah yang sudah di-pick"
			}
			price := c.price
			if it.Price != nil {
				price = *it.Price
			}
			subtotal += price * float64(it.Qty)
			if _, err := tx.Exec(ctx, `UPDATE order_items SET qty=$2, price_at_order=$3, host_id=COALESCE($4, host_id) WHERE id=$1`, *it.ID, it.Qty, price, hostID); err != nil {
				return http.StatusInternalServerError, "failed to update item"
			}
			continue
		}
		var price float64
		if err := tx.QueryRow(ctx, `SELECT price FROM product_variants WHERE id=$1`, it.VariantID).Scan(&price); err != nil {
			return http.StatusBadRequest, "variant not found"
		}
		if it.Price != nil {
			price = *it.Price
		}
		subtotal += price * float64(it.Qty)
		if _, err := tx.Exec(ctx, `INSERT INTO order_items (order_id, variant_id, qty, price_at_order, host_id) VALUES ($1,$2,$3,$4,$5)`, id, it.VariantID, it.Qty, price, hostID); err != nil {
			return http.StatusInternalServerError, "failed to add item"
		}
	}

	// Batched order: the stock allocated to its batch must still cover every batched order.
	if batchProvider(ctx, tx, id) != "" && len(variantIDs) > 0 {
		remaining, skus, err := allocatableStock(ctx, tx, variantIDs, nil)
		if err != nil {
			return http.StatusInternalServerError, "failed to check batch stock"
		}
		var short []string
		for _, v := range variantIDs {
			if remaining[v] < 0 {
				short = append(short, skus[v])
			}
		}
		if len(short) > 0 {
			sort.Strings(short)
			return http.StatusConflict, "stok fisik tidak cukup untuk batch yang sudah dibuat: " + strings.Join(short, ", ")
		}
	}

	// Shipping fee. Merged shipment: the fee lives on the group's fee holder, so another member keeps its
	// stored fee untouched (a typed fee is refused). Otherwise: a typed fee wins; else recompute when the
	// delivery method or the item subtotal changed.
	fee := curFee
	freeOverride := curOverride
	var oldSubtotal float64
	for _, c := range cur {
		oldSubtotal += c.price * float64(c.qty)
	}
	switch {
	case inGroup && !feeHolder:
		if req.ShippingFeeOverride != nil && *req.ShippingFeeOverride != curFee {
			return http.StatusConflict, "ongkir order gabungan ada di order pemegang ongkir; ubah dari order tersebut"
		}
	case req.ShippingFeeOverride != nil && *req.ShippingFeeOverride != curFee:
		def, derr := ComputeShippingFee(ctx, tx, req.PickupChainID, subtotal, false)
		if derr != nil {
			return http.StatusInternalServerError, "failed to compute shipping fee"
		}
		fee = *req.ShippingFeeOverride
		freeOverride = fee == 0 && def > 0
	case !inGroup && (req.PickupChainID != curChain || subtotal != oldSubtotal):
		// A fee that staff set by hand (it differs from what the rules gave for the old items/method) is kept
		// when only the items change; it is recomputed when the delivery method changes or the fee was automatic.
		oldDefault, derr := ComputeShippingFee(ctx, tx, curChain, oldSubtotal, curOverride)
		if derr != nil {
			return http.StatusInternalServerError, "failed to compute shipping fee"
		}
		if req.PickupChainID != curChain || curFee == oldDefault {
			fee, err = ComputeShippingFee(ctx, tx, req.PickupChainID, subtotal, curOverride)
			if err != nil {
				return http.StatusInternalServerError, "failed to compute shipping fee"
			}
		}
	}
	if subtotal-req.DiscountAmount+req.AdditionalAmount+fee > exportTotalMax {
		return http.StatusBadRequest, fmt.Sprintf("total pesanan melebihi batas platform pengiriman (maks. NT$%d)", exportTotalMax)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE orders SET customer_id=$2, shipping_address=$3, pickup_chain_id=$4, pickup_store_name=$5, pickup_store_code=$6,
		       discount_amount=$7, additional_amount=$8, shipping_fee=$9, free_shipping_override=$10,
		       customer_email=CASE WHEN $11 = '' THEN customer_email ELSE $11 END, updated_at=now()
		WHERE id=$1`,
		id, customerID, finalAddress, req.PickupChainID, req.PickupStoreName, req.PickupStoreCode,
		req.DiscountAmount, req.AdditionalAmount, fee, freeOverride, req.Customer.Email); err != nil {
		return http.StatusInternalServerError, "failed to update order"
	}
	// The promotions follow the items: an add-on, combo, gift or percentage discount is decided again with the new cart
	// (the same choices CS made before). Free gifts are generated by the promotions, never edited as lines.
	itemsChanged := subtotal != oldSubtotal || len(newQtyByVariant) != len(curQtyByVariant)
	for v, q := range newQtyByVariant {
		itemsChanged = itemsChanged || q != curQtyByVariant[v]
	}
	if !afterShip && itemsChanged {
		if code, msg := recomputeOrderPromotions(ctx, tx, id, &claims.UserID); msg != "" {
			return code, msg
		}
	}
	action := "order_edited"
	if afterShip {
		action = "order_edited_after_shipped"
	}
	if req.DiscountAmount != curDiscount {
		changes = append(changes, changeLine("Diskon", rupiahText(curDiscount), rupiahText(req.DiscountAmount)))
	}
	if req.AdditionalAmount != curAdditional {
		changes = append(changes, changeLine("Biaya tambahan", rupiahText(curAdditional), rupiahText(req.AdditionalAmount)))
	}
	if fee != curFee {
		changes = append(changes, changeLine("Ongkir", rupiahText(curFee), rupiahText(fee)))
	}
	if len(changes) == 0 {
		changes = append(changes, "Disimpan tanpa perubahan data")
	}
	logActivity(ctx, tx, "order", id, action, &claims.UserID, joinChanges(changes))
	return 0, ""
}

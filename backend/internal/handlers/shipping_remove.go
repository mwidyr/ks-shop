package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	appmw "ordermgmt/internal/middleware"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type removeOrdersRequest struct {
	OrderIDs []int `json:"order_ids"`
	All      bool  `json:"all"`
}

type removeSkip struct {
	OrderNo string `json:"order_no"`
	Reason  string `json:"reason"`
}

// RemoveOrdersFromBatch handles POST /shipping-workbench/batches/{id}/remove-orders: takes the chosen
// orders (or every order, all=true) out of the batch and back to Pending. Stock (stock_buckets) and the
// final FIFO cost are never changed.
//   - New / Processing / Ready to Ship: the order was only holding stock; its RESERVED FIFO cost goes
//     back to the layers, like Remove from batch.
//   - Shipped (the 3PL file was handed over): the shipment is voided - its shipment_deducted movement is
//     renamed shipment_voided (kept for the audit trail), so the order counts as unshipped again: it is
//     Ordered again and the stock check at the next export covers it. Its final cost stays booked once.
//
// Merged siblings travel together; a group with a member in a status this cannot move (delivered,
// returned, cancelled) is skipped whole and reported. Only for Management / SPV / Warehouse (and Admin).
func (h *ShippingWorkbenchHandler) RemoveOrdersFromBatch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	var req removeOrdersRequest
	if err := decodeJSON(r, &req); err != nil || (!req.All && len(req.OrderIDs) == 0) {
		respondError(w, http.StatusBadRequest, "order_ids or all is required")
		return
	}
	claims := appmw.GetClaims(r)
	if claims.Role != "management" && claims.Role != "spv" && claims.Role != "warehouse" && claims.Role != "super_user" {
		respondError(w, http.StatusForbidden, "hanya Management, SPV, dan Warehouse yang bisa mengeluarkan order dari batch")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var batchNo string
	if err := tx.QueryRow(ctx, `SELECT batch_no FROM shipping_batches WHERE id=$1`, id).Scan(&batchNo); err != nil {
		respondError(w, http.StatusNotFound, "batch not found")
		return
	}

	rows, err := tx.Query(ctx, `SELECT order_id FROM shipping_batch_orders WHERE batch_id=$1 ORDER BY seq`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	inBatch := map[int]bool{}
	var batchOrders []int
	for rows.Next() {
		var oid int
		if rows.Scan(&oid) == nil {
			inBatch[oid] = true
			batchOrders = append(batchOrders, oid)
		}
	}
	rows.Close()
	targets := batchOrders
	if !req.All {
		targets = nil
		for _, oid := range uniqueInts(req.OrderIDs) {
			if !inBatch[oid] {
				respondError(w, http.StatusBadRequest, fmt.Sprintf("order %d is not in this batch", oid))
				return
			}
			targets = append(targets, oid)
		}
	}

	done := map[int]bool{}
	removed, voided := 0, 0
	skipped := []removeSkip{}
	for _, oid := range targets {
		if done[oid] {
			continue
		}
		group := []int{oid}
		grows, err := tx.Query(ctx, `
			SELECT m2.order_id FROM order_shipment_group_members m1
			JOIN order_shipment_group_members m2 ON m2.group_id = m1.group_id AND m2.order_id <> m1.order_id
			WHERE m1.order_id=$1`, oid)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to load orders")
			return
		}
		for grows.Next() {
			var sid int
			if grows.Scan(&sid) == nil {
				group = append(group, sid)
			}
		}
		grows.Close()

		// check the whole group first, so a refusal changes nothing of it
		status := map[int]string{}
		orderNo := map[int]string{}
		reason := ""
		for _, gid := range group {
			var st, no string
			if err := tx.QueryRow(ctx, `SELECT status, order_no FROM orders WHERE id=$1 FOR UPDATE`, gid).Scan(&st, &no); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to load orders")
				return
			}
			status[gid], orderNo[gid] = st, no
			switch st {
			case "pending", "processing", "ready_to_ship", "shipped":
			default:
				reason = fmt.Sprintf("%s is %s", no, st)
			}
		}
		for _, gid := range group {
			done[gid] = true
		}
		if reason != "" {
			skipped = append(skipped, removeSkip{OrderNo: orderNo[oid], Reason: reason})
			continue
		}

		for _, gid := range group {
			var memberBatch int
			if tx.QueryRow(ctx, `SELECT batch_id FROM shipping_batch_orders WHERE order_id=$1`, gid).Scan(&memberBatch) != nil {
				continue // not in a batch (any more)
			}
			wasShipped, err := releaseToNewOrder(ctx, tx, gid, status[gid], batchNo, &claims.UserID, "removed from batch "+batchNo+" (manual, no stock or cost change)", batchNo+" - manual removal")
			if err != nil {
				respondError(w, http.StatusInternalServerError, "failed to remove order from batch: "+err.Error())
				return
			}
			if wasShipped {
				voided++
			}
			removed++
		}
	}
	logActivity(ctx, tx, "shipping_batch", id, "orders_removed", &claims.UserID, fmt.Sprintf("%s: %d removed (%d shipments voided), %d skipped", batchNo, removed, voided, len(skipped)))
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateShippingCache()
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]any{"removed": removed, "shipments_voided": voided, "skipped": skipped})
}

// releaseToNewOrder takes one order out of its batch and puts it back to New (pending): the shipping identifiers are
// cleared, the batch membership goes (kept in shipping_batch_removals) and, depending on how far the order got,
//   - New / Processing / Ready to Ship: its reserved FIFO cost goes back to the layers;
//   - Shipped: the shipment is voided (shipment_deducted becomes shipment_voided, kept for the audit trail) so the order
//     counts as unshipped again; its final cost stays booked once.
//
// Stock buckets are never changed. The order row must already be locked. Used by Remove from batch and by the order
// status import (a cancelled / expired platform label).
func releaseToNewOrder(ctx context.Context, tx pgx.Tx, orderID int, status, batchNo string, userID *int, statusNote, activityNote string) (voided bool, err error) {
	if status == "shipped" {
		if _, err = tx.Exec(ctx, `
			UPDATE stock_movements SET event_type='shipment_voided', note = COALESCE(note,'') || ' [voided: removed from batch ' || $2 || ']'
			WHERE order_id=$1 AND event_type='shipment_deducted'`, orderID, batchNo); err != nil {
			return false, err
		}
		voided = true
	} else if err = releaseOrderCostTx(ctx, tx, orderID); err != nil {
		return false, err
	}
	if status != "pending" {
		if _, err = tx.Exec(ctx, `UPDATE orders SET status='pending' WHERE id=$1`, orderID); err != nil {
			return voided, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO order_status_log (order_id, status_from, status_to, changed_by, reason) VALUES ($1,$2,'pending',$3,$4)`,
			orderID, status, userID, statusNote); err != nil {
			return voided, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO shipping_batch_removals (batch_id, order_id, removed_by, last_error)
		SELECT batch_id, order_id, $2, last_error FROM shipping_batch_orders WHERE order_id=$1`, orderID, userID); err != nil {
		return voided, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM shipping_batch_orders WHERE order_id=$1`, orderID); err != nil {
		return voided, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE orders SET exported_at=NULL, platform_order_no=NULL, tracking_number=NULL, expired_platform_no=NULL, expired_shipping_no=NULL,
		       label_expired_at=NULL, label_reissued_at=NULL, updated_at=now() WHERE id=$1`, orderID); err != nil {
		return voided, err
	}
	logActivity(ctx, tx, "order", orderID, "removed_from_batch", userID, activityNote)
	return voided, nil
}

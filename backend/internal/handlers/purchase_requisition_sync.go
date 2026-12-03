package handlers

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// A requisition is editable while it is a Draft or Ordered (status "order"); only Completed is locked.
func requisitionEditable(status string) bool { return status == "draft" || status == "order" }

// purchaseNumberSQL is the system-generated Procurement Order Number, used while a group has no Order Number.
const purchaseNumberSQL = `'PO-' || LPAD(id::text, 5, '0')`

// setPurchaseNumberTx makes the PO's number the supplier's Order Number (or the generated one when it is blank).
// A number another PO already uses is refused with a message.
func setPurchaseNumberTx(ctx context.Context, tx pgx.Tx, purchaseID int, orderNumber string) string {
	orderNumber = strings.TrimSpace(orderNumber)
	var err error
	if orderNumber == "" {
		_, err = tx.Exec(ctx, `UPDATE purchases SET po_number = `+purchaseNumberSQL+` WHERE id=$1 AND po_number <> `+purchaseNumberSQL, purchaseID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE purchases SET po_number = $2 WHERE id=$1 AND po_number <> $2`, purchaseID, orderNumber)
	}
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Sprintf("Order Number %q is already used by another Procurement Order", orderNumber)
		}
		return "failed to set the order number"
	}
	return ""
}

// syncRequisitionGroupTx carries a requisition supplier group into its Procurement Order, so every later change to an
// Ordered requisition (items, quantities, unit costs, adjustments, order number) lands in the PO and in Incoming.
// A Draft requisition has no PO yet: nothing happens. A group with items but no PO yet (added after the order was
// confirmed) gets its PO now. Returns a user-facing message ("" on success); the caller rolls back on a message.
func syncRequisitionGroupTx(ctx context.Context, tx pgx.Tx, groupID, userID int) (string, error) {
	var supplierID int
	var purchaseID *int
	var orderNumber, reqStatus, reqNote string
	var adj purchaseAdjustments
	if err := tx.QueryRow(ctx, `
		SELECT prs.supplier_id, prs.purchase_id, COALESCE(prs.order_number,''), prs.exchange_rate, prs.discount_amount,
		       prs.shipping_amount, prs.extra_amount, pr.status, COALESCE(pr.note,'')
		FROM purchase_requisition_suppliers prs JOIN purchase_requisitions pr ON pr.id = prs.requisition_id
		WHERE prs.id=$1 FOR UPDATE OF prs`, groupID).
		Scan(&supplierID, &purchaseID, &orderNumber, &adj.ExchangeRate, &adj.DiscountAmount, &adj.ShippingAmount, &adj.ExtraAmount, &reqStatus, &reqNote); err != nil {
		return "", err
	}
	if reqStatus != "order" {
		return "", nil
	}

	rows, err := tx.Query(ctx, `SELECT variant_id, planned_qty, COALESCE(unit_cost, 0) FROM purchase_requisition_items WHERE requisition_supplier_id=$1`, groupID)
	if err != nil {
		return "", err
	}
	var items []createPurchaseItem
	want := map[int]createPurchaseItem{}
	for rows.Next() {
		var it createPurchaseItem
		if rows.Scan(&it.VariantID, &it.Qty, &it.UnitCost) == nil {
			items = append(items, it)
			want[it.VariantID] = it
		}
	}
	rows.Close()

	if purchaseID == nil {
		if len(items) == 0 {
			return "", nil
		}
		notes := "Created from Purchase Requisition"
		if reqNote != "" {
			notes = reqNote
		}
		var today string
		tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE 'Asia/Jakarta')::date::text`).Scan(&today)
		id, err := createPurchaseTx(ctx, tx, supplierID, today, "", notes, userID, items, adj)
		if err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE purchase_requisition_suppliers SET purchase_id=$1 WHERE id=$2`, id, groupID); err != nil {
			return "", err
		}
		return setPurchaseNumberTx(ctx, tx, id, orderNumber), nil
	}

	var poStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 FOR UPDATE`, *purchaseID).Scan(&poStatus); err != nil {
		return "", err
	}
	if !isOpenPurchaseStatus(poStatus) {
		return fmt.Sprintf("the linked Procurement Order is already %s - it can no longer be changed", poStatus), nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE purchases SET exchange_rate=$2, discount_amount=$3, shipping_amount=$4, extra_amount=$5 WHERE id=$1`,
		*purchaseID, adj.ExchangeRate, adj.DiscountAmount, adj.ShippingAmount, adj.ExtraAmount); err != nil {
		return "", err
	}
	if msg := setPurchaseNumberTx(ctx, tx, *purchaseID, orderNumber); msg != "" {
		return msg, nil
	}

	type poLine struct{ id, variantID, qty, received int }
	lineRows, err := tx.Query(ctx, `SELECT id, variant_id, qty, COALESCE(received_qty,0) FROM purchase_items WHERE purchase_id=$1`, *purchaseID)
	if err != nil {
		return "", err
	}
	have := map[int]poLine{}
	for lineRows.Next() {
		var l poLine
		if lineRows.Scan(&l.id, &l.variantID, &l.qty, &l.received) == nil {
			have[l.variantID] = l
		}
	}
	lineRows.Close()

	for _, it := range items {
		line, ok := have[it.VariantID]
		if !ok {
			if err := addPurchaseItemTx(ctx, tx, *purchaseID, supplierID, it, userID); err != nil {
				return "", err
			}
			continue
		}
		if msg := setPurchaseItemQtyTx(ctx, tx, *purchaseID, it.VariantID, it.Qty, userID, "changed from Purchase Requisition"); msg != "" {
			return msg, nil
		}
		if _, err := tx.Exec(ctx, `UPDATE purchase_items SET unit_cost=$1 WHERE id=$2 AND unit_cost <> $1`, it.UnitCost, line.id); err != nil {
			return "", err
		}
		if err := syncProductCostTx(ctx, tx, it.VariantID, it.UnitCost, *purchaseID, userID); err != nil {
			return "", err
		}
	}
	// lines the requisition no longer has: dropped when nothing arrived yet, otherwise closed at what arrived
	for variantID, line := range have {
		if _, still := want[variantID]; still {
			continue
		}
		if line.received == 0 {
			if _, err := tx.Exec(ctx, `UPDATE stock_buckets SET incoming_stock = incoming_stock - $1 WHERE variant_id=$2`, line.qty, variantID); err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM purchase_items WHERE id=$1`, line.id); err != nil {
				return "", err
			}
			continue
		}
		if msg := setPurchaseItemQtyTx(ctx, tx, *purchaseID, variantID, line.received, userID, "removed from Purchase Requisition"); msg != "" {
			return msg, nil
		}
	}

	var lines int
	tx.QueryRow(ctx, `SELECT COUNT(*) FROM purchase_items WHERE purchase_id=$1`, *purchaseID).Scan(&lines)
	if lines == 0 {
		_, err = tx.Exec(ctx, `UPDATE purchases SET status='cancelled' WHERE id=$1`, *purchaseID)
		return "", err
	}
	_, err = recomputePurchaseStatus(ctx, tx, *purchaseID)
	return "", err
}

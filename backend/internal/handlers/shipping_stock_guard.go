package handlers

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// shippedSinceSyncSQL is, for the variant expression, the units shipped (minus units returned to
// stock) after the latest 3PL inventory import. While the 3PL owns Actual those units are not in
// Actual yet, so they must still come off the allocatable stock. Empty when Actual moves on its own.
func shippedSinceSyncSQL(variantExpr string) string {
	if !actualFrom3PL() {
		return "0"
	}
	return `COALESCE((SELECT SUM(CASE WHEN sm.event_type = 'shipment_deducted' THEN sm.qty ELSE -sm.qty END)
		FROM stock_movements sm
		WHERE sm.variant_id = ` + variantExpr + ` AND sm.event_type IN ('shipment_deducted','return_restocked')
		  AND sm.created_at > (SELECT COALESCE(MAX(applied_at), '-infinity') FROM inventory_sync_log)), 0)`
}

// exportGuardKinds are the export files that commit stock: the platform file (orders leave New)
// and the 3PL packing file (orders ship). Re-downloads and the other kinds never re-check.
func exportGuardKinds(kind string) bool { return kind == "initial" || kind == "3pl_packing" }

type blockedShipment struct {
	OrderID   int            `json:"order_id"`
	OrderIDs  []int          `json:"order_ids"`
	OrderNo   string         `json:"order_no"`
	Shortages []shortageView `json:"shortages"`
}

// exportStockShortages re-checks Actual Stock right now for the shipments about to be exported.
// A shipment is whole-or-nothing: if any item is short, nothing of it may be exported. Stock held by
// other unshipped batch orders (outside this export) is already spoken for; the shipments themselves
// are served oldest first. Orders that already shipped are ignored (their stock is booked).
func exportStockShortages(ctx context.Context, db queryer, rows []shippingExportRow) ([]blockedShipment, error) {
	var ids []int
	for _, row := range rows {
		ids = append(ids, row.OrderIDs...)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	lineRows, err := db.Query(ctx, `
		SELECT oi.order_id, oi.variant_id, oi.qty FROM order_items oi JOIN orders o ON o.id = oi.order_id
		WHERE oi.order_id = ANY($1) AND o.status IN `+orderedStatusesSQL+` AND `+notYetDeductedSQL("o"), ids)
	if err != nil {
		return nil, err
	}
	linesByOrder := map[int][]allocLine{}
	seen := map[int]bool{}
	var variants []int
	for lineRows.Next() {
		var oid int
		var l allocLine
		if err := lineRows.Scan(&oid, &l.VariantID, &l.Qty); err != nil {
			lineRows.Close()
			return nil, err
		}
		linesByOrder[oid] = append(linesByOrder[oid], l)
		if !seen[l.VariantID] {
			seen[l.VariantID] = true
			variants = append(variants, l.VariantID)
		}
	}
	lineRows.Close()
	if err := lineRows.Err(); err != nil {
		return nil, err
	}
	if len(variants) == 0 {
		return nil, nil
	}
	remaining, skus, err := allocatableStock(ctx, db, variants, ids)
	if err != nil {
		return nil, err
	}
	var candidates []allocOrder
	byKey := map[int]shippingExportRow{}
	for _, row := range rows {
		ao := allocOrder{Key: row.OrderID, Created: row.earliestCreated}
		for _, id := range row.OrderIDs {
			ao.Lines = append(ao.Lines, linesByOrder[id]...)
		}
		if len(ao.Lines) == 0 {
			continue
		}
		candidates = append(candidates, ao)
		byKey[row.OrderID] = row
	}
	shortages := allocateOrders(candidates, remaining)
	var blocked []blockedShipment
	for key, short := range shortages {
		if len(short) == 0 {
			continue
		}
		row := byKey[key]
		b := blockedShipment{OrderID: row.OrderID, OrderIDs: row.OrderIDs, OrderNo: row.OrderNo, Shortages: []shortageView{}}
		for _, s := range short {
			b.Shortages = append(b.Shortages, shortageView{SKU: skus[s.VariantID], Need: s.Need, Have: s.Have})
		}
		blocked = append(blocked, b)
	}
	sort.Slice(blocked, func(i, j int) bool { return blocked[i].OrderID < blocked[j].OrderID })
	return blocked, nil
}

// blockedSummary is the one-line reason used in an error response.
func blockedSummary(blocked []blockedShipment) string {
	var parts []string
	for i, b := range blocked {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("+%d more", len(blocked)-3))
			break
		}
		var items []string
		for _, s := range b.Shortages {
			items = append(items, fmt.Sprintf("%s need %d, Actual %d", s.SKU, s.Need, s.Have))
		}
		parts = append(parts, b.OrderNo+" ("+strings.Join(items, "; ")+")")
	}
	return strings.Join(parts, ", ")
}

// guardExportStock loads the shipments of the given orders and re-checks their stock (RecordExport).
func guardExportStock(r *http.Request, db queryer, orderIDs []int) ([]blockedShipment, error) {
	rows, err := loadShipmentRows(r, db, ` WHERE o.id = ANY($1)`, orderIDs)
	if err != nil {
		return nil, err
	}
	return exportStockShortages(r.Context(), db, rows)
}

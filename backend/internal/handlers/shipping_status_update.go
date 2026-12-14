package handlers

import (
	"slices"
	"strings"
)

// Order Status Update (Shipping Workbench): one export per platform carries every order with its latest status, so a
// single upload moves each matched order to the status the platform reports. Rules (see the client's "Order Status
// Update" spec):
//
//   - Match like every other import (our order no., platform order no., shipping no.). Rows that match no order, or an
//     order that is not in a batch, are skipped.
//   - A row that carries a platform / shipping number that contradicts the order's CURRENT shipping record belongs to a
//     previous label (a new label may have been created for the same order) and is ignored.
//   - Forward statuses only move an order forward (Ready to Ship -> Shipped -> Arrived -> Completed), one step at a time
//     so every step keeps its side effects. Nothing ever moves backwards, so repeating a file changes nothing.
//   - A cancelled / expired label sends the order back to New, with the same identifier removal and batch handling as
//     Remove from batch - but only when BOTH identifiers match the current record.
//   - An unclaimed parcel becomes Returned. Actual Stock is never touched by any of this.
//
// Statuses that are not listed are ignored.

// platformStatusNew is the target of a cancelled / expired label (the order goes back to New).
const platformStatusNew = "new"

// status text -> target, per platform. 7-ELEVEN reads column E 狀態, FamilyMart column AR 訂單狀態.
var statusMap711 = map[string]string{
	"備貨":    "ready_to_ship",
	"已寄件":   "shipped",
	"已送達":   "arrived",
	"已取件":   "delivered",
	"取消訂單":  platformStatusNew,
	"逾期未取件": "return",
}

var statusMapFamilyMart = map[string]string{
	"處理中": platformStatusNew, // the shipping deadline expired: treated exactly like a cancellation
	"出貨中": "ready_to_ship",
	"已出貨": "shipped",
	"完成":  "delivered",
	"退回":  "return",
	"取消":  platformStatusNew,
}

// statusText keeps only the status word: 7-ELEVEN writes "已送達\n(12/11 15:17)\n".
func statusText(raw string) string {
	t := strings.TrimSpace(raw)
	if i := strings.IndexAny(t, "\n(（"); i >= 0 {
		t = t[:i]
	}
	return strings.Join(strings.Fields(t), "")
}

// platformStatusTarget is the status an order should reach for a platform status text ("" = not listed, ignore).
func platformStatusTarget(provider, raw string) string {
	switch provider {
	case "cvs_711":
		return statusMap711[statusText(raw)]
	case "cvs_familymart":
		return statusMapFamilyMart[statusText(raw)]
	}
	return ""
}

func sameID(a, b string) bool  { return a != "" && b != "" && strings.EqualFold(a, b) }
func clashID(a, b string) bool { return a != "" && b != "" && !strings.EqualFold(a, b) }

// previousLabel: the row's identifiers contradict the order's current shipping record (or the order is waiting for new
// numbers after its label expired), so the row describes an earlier label and must not touch the order.
func previousLabel(c *candidateOrder, rec importRecord) bool {
	if c.LabelExpired && c.PlatformOrderNo == "" {
		return true
	}
	return clashID(c.PlatformOrderNo, rec.PlatformOrderNo) || clashID(c.ShippingNo, rec.ShippingNo)
}

// currentLabel is the strict check a cancellation needs: the platform order number must be the order's current one and
// the shipping number must match it too (an order that never stored a shipping number cannot contradict it).
func currentLabel(c *candidateOrder, rec importRecord) bool {
	return sameID(c.PlatformOrderNo, rec.PlatformOrderNo) && (c.ShippingNo == "" || sameID(c.ShippingNo, rec.ShippingNo))
}

// recordStatus applies one row of an order status file.
func (a *importApplier) recordStatus(rec importRecord) error {
	a.sum.Total++
	target := platformStatusTarget(a.provider, rec.StatusText)
	if target == "" {
		a.sum.Ignored++
		a.sum.Skipped++
		return nil
	}
	m := a.idx.match(rec)
	if m.Conflict {
		a.sum.Conflicts++
		a.issue(rec, "conflict", 0, map[string]any{"message": "identifiers point at different orders"})
		return nil
	}
	if len(m.Unit) == 0 {
		a.sum.Unmatched++
		return nil
	}
	var ids []int
	for _, id := range a.members[m.Unit[0].unitKey()] {
		if a.state[id].Status != "cancelled" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		a.sum.Unmatched++
		return nil
	}
	for _, id := range ids {
		if a.state[id].BatchID == 0 {
			a.sum.Unmatched++ // not in a batch: not part of a shipment (an order that was sent back to New also lands here)
			return nil
		}
	}
	a.sum.Matched++
	first := a.state[ids[0]]
	if previousLabel(first, rec) || (target == platformStatusNew && !currentLabel(first, rec)) {
		a.sum.Stale++
		a.sum.Skipped++
		return nil
	}

	var n int
	var err error
	switch target {
	case platformStatusNew:
		n, err = a.statusRevert(ids, rec)
	case "return":
		n, err = a.statusReturn(ids, rec)
	default:
		n, err = a.statusForward(ids, first, target, rec)
	}
	if err != nil {
		return err
	}
	if n > 0 {
		a.sum.Updated += n
	} else {
		a.sum.Skipped++
	}
	return nil
}

// statusForward walks every order of the shipment up to the target status. Orders that are already there (or further)
// and orders that were never exported (still New) are left alone.
func (a *importApplier) statusForward(ids []int, first *candidateOrder, target string, rec importRecord) (int, error) {
	if first.Status == "processing" || first.Status == "ready_to_ship" {
		// the platform file carries the numbers an order still waits for: store them and mark the order created, exactly
		// like the platform result files do
		if _, err := a.applyIdentifiers(rec, ids, first); err != nil {
			return 0, err
		}
	}
	to := slices.Index(statusChain, target)
	moved := 0
	for _, id := range ids {
		c := a.state[id]
		from := slices.Index(statusChain, c.Status)
		if from <= 0 || to <= from { // New, Returned, Cancelled or already there
			continue
		}
		for i := from + 1; i <= to; i++ {
			if err := applyStatusChange(a.ctx, a.tx, id, c.Status, statusChain[i], &a.userID, "system: order status update ("+a.provider+": "+statusText(rec.StatusText)+")"); err != nil {
				return moved, err
			}
			c.Status = statusChain[i]
		}
		moved++
		switch target {
		case "ready_to_ship":
			a.sum.ReadyToShip++
		case "shipped":
			a.sum.Shipped++
		case "arrived":
			a.sum.Arrived++
		case "delivered":
			a.sum.Completed++
		}
	}
	return moved, nil
}

// statusReturn marks shipped / arrived / completed orders Returned. Stock is not touched (the goods are put back through
// Return Management / the 3PL inventory import); the customer is blacklisted by phone like before.
func (a *importApplier) statusReturn(ids []int, rec importRecord) (int, error) {
	moved := 0
	for _, id := range ids {
		c := a.state[id]
		switch c.Status {
		case "return":
			continue
		case "shipped", "arrived", "delivered":
		default:
			a.issue(rec, "exception_status", id, map[string]any{"status": c.Status})
			continue
		}
		if err := applyStatusChange(a.ctx, a.tx, id, c.Status, "return", &a.userID, "system: order status update ("+a.provider+": "+statusText(rec.StatusText)+")"); err != nil {
			return moved, err
		}
		c.Status = "return"
		a.sum.Returned++
		moved++
		name, added, err := blacklistOrderCustomer(a.ctx, a.tx, id, &a.userID)
		if err != nil {
			return moved, err
		}
		if added {
			a.sum.Blacklisted++
			a.note("%s: %s", c.OrderNo, name)
		}
	}
	return moved, nil
}

// statusRevert sends the orders of a shipment whose label the platform cancelled (or let expire) back to New, with the
// same identifier removal and batch handling as Remove from batch.
func (a *importApplier) statusRevert(ids []int, rec importRecord) (int, error) {
	moved := 0
	for _, id := range ids {
		c := a.state[id]
		switch c.Status {
		case "pending":
			continue
		case "processing", "ready_to_ship", "shipped":
		default:
			a.issue(rec, "exception_status", id, map[string]any{"status": c.Status})
			continue
		}
		var batchNo string
		if err := a.tx.QueryRow(a.ctx, `SELECT b.batch_no FROM shipping_batch_orders sbo JOIN shipping_batches b ON b.id = sbo.batch_id WHERE sbo.order_id=$1`, id).Scan(&batchNo); err != nil {
			return moved, err
		}
		reason := "system: platform label cancelled (" + a.provider + ": " + statusText(rec.StatusText) + ")"
		if _, err := releaseToNewOrder(a.ctx, a.tx, id, c.Status, batchNo, &a.userID, reason, batchNo+" - "+reason); err != nil {
			return moved, err
		}
		c.Status, c.BatchID, c.PlatformOrderNo, c.ShippingNo, c.CreateResult, c.LabelExpired = "pending", 0, "", "", "", false
		a.sum.Cancelled++
		moved++
	}
	return moved, nil
}

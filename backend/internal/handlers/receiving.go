package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appmw "ordermgmt/internal/middleware"
)

// ReceivingHandler is the Receiving Workbench (Procurement & Receiving Workflow Redesign): the 3PL receives goods per
// TW tracking number, each CN package is saved and confirmed on its own, and a confirmed package moves Incoming down
// (never Actual - the 3PL inventory import owns that). It never returns procurement cost: only Order Number, tracking
// numbers, products and quantities, plus the supplier name for roles that may see procurement data.
type ReceivingHandler struct {
	DB *pgxpool.Pool
}

// canSeeProcurement: only roles with access to the Purchases tab (Admin, Management...) see supplier information.
// The 3PL role has the Receiving tab only.
func (h *ReceivingHandler) canSeeProcurement(r *http.Request) bool {
	c := appmw.GetClaims(r)
	if c == nil {
		return false
	}
	lvl, err := appmw.TabLevel(r, h.DB, c.Role, "purchases")
	return err == nil && (lvl == "view" || lvl == "edit")
}

const (
	twPending       = "pending"
	twInProgress    = "in_progress"
	twPendingExport = "pending_export"
	twCompleted     = "completed"
)

// packageDiscrepancySQL: a confirmed package whose actual quantities differ from the expected ones, not yet resolved.
// $alias = cn_packages alias.
func packageDiscrepancySQL(a string) string {
	return `(` + a + `.confirmed_at IS NOT NULL AND ` + a + `.discrepancy_resolved_at IS NULL AND EXISTS (
		SELECT 1 FROM cn_package_items di WHERE di.cn_package_id = ` + a + `.id AND COALESCE(di.actual_qty, 0) <> di.expected_qty))`
}

type twRow struct {
	ID                int     `json:"id"`
	TWNumber          string  `json:"tw_number"`
	CNPackageCount    int     `json:"cn_package_count"`
	ConfirmedPackages int     `json:"confirmed_packages"`
	OrderCount        int     `json:"procurement_order_count"`
	ExpectedQty       int     `json:"expected_qty"`
	ReceivedQty       int     `json:"received_qty"`
	Status            string  `json:"status"`
	HasDiscrepancy    bool    `json:"has_discrepancy"`
	ExportedAt        *string `json:"exported_at"`
}

// loadTWRows lists TW shipments with their derived status. search matches Order Number, CN / TW Tracking Number and
// Product Code / SKU; whatever matched, the result is always grouped by TW.
func (h *ReceivingHandler) loadTWRows(ctx context.Context, search string) ([]twRow, error) {
	pat := likePattern(search)
	rows, err := h.DB.Query(ctx, `
		WITH s AS (
			SELECT cp.tw_shipment_id AS tw_id,
			       COUNT(*) AS total,
			       COUNT(*) FILTER (WHERE cp.confirmed_at IS NOT NULL) AS confirmed,
			       COUNT(*) FILTER (WHERE cp.confirmed_at IS NULL AND (cp.note <> '' OR EXISTS (
			           SELECT 1 FROM cn_package_items si WHERE si.cn_package_id = cp.id AND si.actual_qty IS NOT NULL))) AS started,
			       COUNT(*) FILTER (WHERE `+packageDiscrepancySQL("cp")+`) AS disc,
			       COALESCE(SUM((SELECT SUM(ei.expected_qty) FROM cn_package_items ei WHERE ei.cn_package_id = cp.id)), 0) AS expected,
			       COALESCE(SUM((SELECT SUM(COALESCE(ai.actual_qty, 0)) FROM cn_package_items ai WHERE ai.cn_package_id = cp.id)), 0) AS actual
			FROM cn_packages cp WHERE cp.tw_shipment_id IS NOT NULL GROUP BY cp.tw_shipment_id
		), po AS (
			SELECT cp.tw_shipment_id AS tw_id, COUNT(DISTINCT pcp.purchase_id) AS n
			FROM cn_packages cp JOIN purchase_cn_packages pcp ON pcp.cn_package_id = cp.id
			WHERE cp.tw_shipment_id IS NOT NULL GROUP BY cp.tw_shipment_id
		)
		SELECT t.id, t.tw_number, s.total, s.confirmed, COALESCE(po.n, 0), s.expected::int, s.actual::int, s.disc > 0, t.exported_at::text,
		       CASE WHEN t.exported_at IS NOT NULL THEN 'completed'
		            WHEN s.total > 0 AND s.confirmed = s.total THEN 'pending_export'
		            WHEN s.confirmed > 0 OR s.started > 0 THEN 'in_progress'
		            ELSE 'pending' END
		FROM tw_shipments t JOIN s ON s.tw_id = t.id LEFT JOIN po ON po.tw_id = t.id
		WHERE ($1 = '' OR t.tw_number ILIKE $1 OR EXISTS (
		    SELECT 1 FROM cn_packages cp2 WHERE cp2.tw_shipment_id = t.id AND (
		        cp2.cn_number ILIKE $1
		        OR EXISTS (SELECT 1 FROM purchase_cn_packages x JOIN purchases p ON p.id = x.purchase_id
		                   WHERE x.cn_package_id = cp2.id AND p.po_number ILIKE $1)
		        OR EXISTS (SELECT 1 FROM cn_package_items i JOIN purchase_items pi ON pi.id = i.purchase_item_id
		                   JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
		                   WHERE i.cn_package_id = cp2.id AND (pv.sku ILIKE $1 OR pr.sku ILIKE $1)))))
		ORDER BY t.created_at DESC, t.id DESC`, pat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []twRow{}
	for rows.Next() {
		var t twRow
		if err := rows.Scan(&t.ID, &t.TWNumber, &t.CNPackageCount, &t.ConfirmedPackages, &t.OrderCount, &t.ExpectedQty, &t.ReceivedQty,
			&t.HasDiscrepancy, &t.ExportedAt, &t.Status); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// List handles GET /receiving?status=&q=. Status cards: pending, in_progress, pending_export, discrepancies. Exported
// (completed) records stay out of the default list and the card counts but remain searchable (q) and in
// status=completed (history); a record with an unresolved discrepancy always stays under the discrepancies card.
func (h *ReceivingHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	status := r.URL.Query().Get("status")
	all, err := h.loadTWRows(ctx, "")
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load receiving list")
		return
	}
	cards := map[string]int{twPending: 0, twInProgress: 0, twPendingExport: 0, "discrepancies": 0}
	for _, t := range all {
		if t.Status != twCompleted {
			cards[t.Status]++
		}
		if t.HasDiscrepancy {
			cards["discrepancies"]++
		}
	}
	rows := all
	if q != "" {
		if rows, err = h.loadTWRows(ctx, q); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to search receiving list")
			return
		}
	}
	list := []twRow{}
	for _, t := range rows {
		switch status {
		case "":
			if t.Status == twCompleted && q == "" {
				continue
			}
		case "discrepancies":
			if !t.HasDiscrepancy {
				continue
			}
		case twCompleted:
			if t.Status != twCompleted {
				continue
			}
		default:
			if t.Status != status {
				continue
			}
		}
		list = append(list, t)
	}
	respondJSON(w, http.StatusOK, map[string]any{"cards": cards, "rows": list})
}

type receivingItemView struct {
	ID          int     `json:"id"`
	PurchaseID  int     `json:"purchase_id"`
	OrderNumber string  `json:"order_number"`
	ImageURL    *string `json:"image_url"`
	ProductCode string  `json:"product_code"`
	SKU         string  `json:"sku"`
	ProductName string  `json:"product_name"`
	Color       string  `json:"color"`
	Size        string  `json:"size"`
	Expected    int     `json:"expected_qty"`
	Actual      *int    `json:"actual_qty"`
	Difference  int     `json:"difference"`
}

type receivingPhotoView struct {
	ID  int    `json:"id"`
	URL string `json:"url"`
}

type receivingPackageView struct {
	ID              int                  `json:"id"`
	CNNumber        string               `json:"cn_number"`
	Note            string               `json:"note"`
	ConfirmedAt     *string              `json:"confirmed_at"`
	Discrepancy     bool                 `json:"discrepancy"`
	DiscrepancyNote string               `json:"discrepancy_note"`
	DiscrepancyDone bool                 `json:"discrepancy_resolved"`
	Items           []receivingItemView  `json:"items"`
	Photos          []receivingPhotoView `json:"photos"`
}

type receivingOrderLine struct {
	ImageURL    *string `json:"image_url"`
	ProductCode string  `json:"product_code"`
	SKU         string  `json:"sku"`
	ProductName string  `json:"product_name"`
	Color       string  `json:"color"`
	Size        string  `json:"size"`
	Ordered     int     `json:"order_qty"`
	Received    int     `json:"received_qty"`
	Closed      int     `json:"closed_qty"`
	Remaining   int     `json:"remaining_qty"`
}

type receivingOrderView struct {
	ID          int                  `json:"id"`
	OrderNumber string               `json:"order_number"`
	OrderDate   string               `json:"order_date"`
	Status      string               `json:"status"`
	SourcePR    *string              `json:"source_pr"`
	Supplier    *string              `json:"supplier,omitempty"` // hidden from the 3PL
	CNNumbers   []string             `json:"cn_numbers"`
	TWNumbers   []string             `json:"tw_numbers"`
	Lines       []receivingOrderLine `json:"lines"`
}

const productImageSQL = `COALESCE(NULLIF(pr.image_url,''), (SELECT pim.url FROM product_images pim WHERE pim.product_id = pr.id ORDER BY pim.sort_order, pim.id LIMIT 1))`

// ensurePackageItemsTx gives a CN package a line for every PO line it carries that has none yet. A PO line's expected
// quantity goes to its first package in full and to later packages as what is still unassigned (the 1688 file does not
// say which items are in which parcel); staff with procurement access can correct the figures.
func ensurePackageItemsTx(ctx context.Context, tx pgx.Tx, packageID, purchaseID int) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO cn_package_items (cn_package_id, purchase_item_id, expected_qty)
		SELECT $1, pi.id, GREATEST(pi.qty - COALESCE((
		    SELECT SUM(o.expected_qty) FROM cn_package_items o WHERE o.purchase_item_id = pi.id AND o.cn_package_id <> $1), 0), 0)
		FROM purchase_items pi WHERE pi.purchase_id = $2
		ON CONFLICT (cn_package_id, purchase_item_id) DO NOTHING`, packageID, purchaseID)
	return err
}

// Detail handles GET /receiving/{id}: one TW shipment with all its CN packages and Procurement Orders.
func (h *ReceivingHandler) Detail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := r.Context()
	see := h.canSeeProcurement(r)

	// lines added to a PO after a package was linked still show up
	if tx, err := h.DB.Begin(ctx); err == nil {
		pr, qerr := tx.Query(ctx, `
			SELECT cp.id, pcp.purchase_id FROM cn_packages cp JOIN purchase_cn_packages pcp ON pcp.cn_package_id = cp.id
			WHERE cp.tw_shipment_id=$1 AND cp.confirmed_at IS NULL`, id)
		if qerr == nil {
			type pair struct{ pkg, po int }
			var pairs []pair
			for pr.Next() {
				var p pair
				if pr.Scan(&p.pkg, &p.po) == nil {
					pairs = append(pairs, p)
				}
			}
			pr.Close()
			for _, p := range pairs {
				ensurePackageItemsTx(ctx, tx, p.pkg, p.po)
			}
			tx.Commit(ctx)
		} else {
			tx.Rollback(ctx)
		}
	}

	var tw twRow
	rows, err := h.loadTWRows(ctx, "")
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load shipment")
		return
	}
	found := false
	for _, t := range rows {
		if t.ID == id {
			tw, found = t, true
		}
	}
	if !found {
		respondError(w, http.StatusNotFound, "shipment not found")
		return
	}

	pkgRows, err := h.DB.Query(ctx, `
		SELECT cp.id, cp.cn_number, cp.note, cp.confirmed_at::text, `+packageDiscrepancySQL("cp")+`,
		       cp.discrepancy_resolved_at IS NOT NULL, cp.discrepancy_note
		FROM cn_packages cp WHERE cp.tw_shipment_id=$1 ORDER BY cp.id`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load packages")
		return
	}
	packages := []*receivingPackageView{}
	byID := map[int]*receivingPackageView{}
	var pkgIDs []int
	for pkgRows.Next() {
		p := &receivingPackageView{Items: []receivingItemView{}, Photos: []receivingPhotoView{}}
		if pkgRows.Scan(&p.ID, &p.CNNumber, &p.Note, &p.ConfirmedAt, &p.Discrepancy, &p.DiscrepancyDone, &p.DiscrepancyNote) == nil {
			packages = append(packages, p)
			byID[p.ID] = p
			pkgIDs = append(pkgIDs, p.ID)
		}
	}
	pkgRows.Close()

	itemRows, err := h.DB.Query(ctx, `
		SELECT i.cn_package_id, i.id, pu.id, pu.po_number, `+productImageSQL+`, COALESCE(pr.sku,''), pv.sku, `+productNameSQL(r, "pr")+`,
		       COALESCE(pv.color,''), COALESCE(pv.size,''), i.expected_qty, i.actual_qty
		FROM cn_package_items i
		JOIN purchase_items pi ON pi.id = i.purchase_item_id
		JOIN purchases pu ON pu.id = pi.purchase_id
		JOIN product_variants pv ON pv.id = pi.variant_id
		JOIN products pr ON pr.id = pv.product_id
		WHERE i.cn_package_id = ANY($1) ORDER BY i.cn_package_id, pu.po_number, pr.sku, pv.sku`, pkgIDs)
	if err == nil {
		for itemRows.Next() {
			var pkgID int
			var it receivingItemView
			if itemRows.Scan(&pkgID, &it.ID, &it.PurchaseID, &it.OrderNumber, &it.ImageURL, &it.ProductCode, &it.SKU, &it.ProductName,
				&it.Color, &it.Size, &it.Expected, &it.Actual) == nil {
				if it.Actual != nil {
					it.Difference = *it.Actual - it.Expected
				}
				if p := byID[pkgID]; p != nil {
					p.Items = append(p.Items, it)
				}
			}
		}
		itemRows.Close()
	}
	if photoRows, err := h.DB.Query(ctx, `SELECT cn_package_id, id, url FROM cn_package_photos WHERE cn_package_id = ANY($1) ORDER BY id`, pkgIDs); err == nil {
		for photoRows.Next() {
			var pkgID int
			var ph receivingPhotoView
			if photoRows.Scan(&pkgID, &ph.ID, &ph.URL) == nil {
				if p := byID[pkgID]; p != nil {
					p.Photos = append(p.Photos, ph)
				}
			}
		}
		photoRows.Close()
	}

	orders := []*receivingOrderView{}
	ordByID := map[int]*receivingOrderView{}
	var poIDs []int
	poRows, err := h.DB.Query(ctx, `
		SELECT DISTINCT pu.id, pu.po_number, pu.order_date::text, pu.status, pq.requisition_no, s.name
		FROM purchase_cn_packages pcp JOIN cn_packages cp ON cp.id = pcp.cn_package_id
		JOIN purchases pu ON pu.id = pcp.purchase_id JOIN suppliers s ON s.id = pu.supplier_id
		LEFT JOIN purchase_requisition_suppliers prs ON prs.purchase_id = pu.id
		LEFT JOIN purchase_requisitions pq ON pq.id = prs.requisition_id
		WHERE cp.tw_shipment_id=$1 ORDER BY pu.po_number`, id)
	if err == nil {
		for poRows.Next() {
			o := &receivingOrderView{CNNumbers: []string{}, TWNumbers: []string{}, Lines: []receivingOrderLine{}}
			var supplier string
			if poRows.Scan(&o.ID, &o.OrderNumber, &o.OrderDate, &o.Status, &o.SourcePR, &supplier) == nil {
				if see {
					o.Supplier = &supplier
				}
				orders = append(orders, o)
				ordByID[o.ID] = o
				poIDs = append(poIDs, o.ID)
			}
		}
		poRows.Close()
	}
	if lineRows, err := h.DB.Query(ctx, `
		SELECT pi.purchase_id, `+productImageSQL+`, COALESCE(pr.sku,''), pv.sku, `+productNameSQL(r, "pr")+`, COALESCE(pv.color,''), COALESCE(pv.size,''),
		       pi.qty, COALESCE(pi.received_qty,0), pi.closed_qty
		FROM purchase_items pi JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
		WHERE pi.purchase_id = ANY($1) ORDER BY pi.purchase_id, pi.id`, poIDs); err == nil {
		for lineRows.Next() {
			var pid int
			var l receivingOrderLine
			if lineRows.Scan(&pid, &l.ImageURL, &l.ProductCode, &l.SKU, &l.ProductName, &l.Color, &l.Size, &l.Ordered, &l.Received, &l.Closed) == nil {
				l.Remaining = max(l.Ordered-l.Received-l.Closed, 0)
				if o := ordByID[pid]; o != nil {
					o.Lines = append(o.Lines, l)
				}
			}
		}
		lineRows.Close()
	}
	if trk, err := h.DB.Query(ctx, `
		SELECT pcp.purchase_id, cp.cn_number, COALESCE(t.tw_number,'') FROM purchase_cn_packages pcp
		JOIN cn_packages cp ON cp.id = pcp.cn_package_id LEFT JOIN tw_shipments t ON t.id = cp.tw_shipment_id
		WHERE pcp.purchase_id = ANY($1) ORDER BY cp.id`, poIDs); err == nil {
		for trk.Next() {
			var pid int
			var cn, twn string
			if trk.Scan(&pid, &cn, &twn) == nil {
				if o := ordByID[pid]; o != nil {
					o.CNNumbers = append(o.CNNumbers, cn)
					if twn != "" {
						o.TWNumbers = appendUniqueStr(o.TWNumbers, twn)
					}
				}
			}
		}
		trk.Close()
	}
	respondJSON(w, http.StatusOK, map[string]any{"shipment": tw, "packages": packages, "orders": orders, "can_edit_expected": see})
}

func appendUniqueStr(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

type packageItemInput struct {
	ID          int  `json:"id"`
	ActualQty   *int `json:"actual_qty"`
	ExpectedQty *int `json:"expected_qty"`
}

type savePackageRequest struct {
	Items []packageItemInput `json:"items"`
	Note  *string            `json:"note"`
}

// savePackageTx writes the actual quantities (and, for procurement roles, expected ones) and the note of an
// unconfirmed package. Returns a user-facing message on refusal.
func (h *ReceivingHandler) savePackageTx(ctx context.Context, tx pgx.Tx, packageID int, req savePackageRequest, mayEditExpected bool) (string, error) {
	var confirmed bool
	if err := tx.QueryRow(ctx, `SELECT confirmed_at IS NOT NULL FROM cn_packages WHERE id=$1 FOR UPDATE`, packageID).Scan(&confirmed); err != nil {
		return "package not found", nil
	}
	if confirmed {
		return "this package is already confirmed", nil
	}
	for _, it := range req.Items {
		if it.ActualQty != nil && *it.ActualQty < 0 || it.ExpectedQty != nil && *it.ExpectedQty < 0 {
			return "quantities must not be negative", nil
		}
		ct, err := tx.Exec(ctx, `UPDATE cn_package_items SET actual_qty = $1 WHERE id=$2 AND cn_package_id=$3`, it.ActualQty, it.ID, packageID)
		if err != nil {
			return "", err
		}
		if ct.RowsAffected() == 0 {
			return "unknown item in this package", nil
		}
		if it.ExpectedQty != nil && mayEditExpected {
			if _, err := tx.Exec(ctx, `UPDATE cn_package_items SET expected_qty = $1 WHERE id=$2 AND cn_package_id=$3`, *it.ExpectedQty, it.ID, packageID); err != nil {
				return "", err
			}
		}
	}
	if req.Note != nil {
		if _, err := tx.Exec(ctx, `UPDATE cn_packages SET note=$1 WHERE id=$2`, strings.TrimSpace(*req.Note), packageID); err != nil {
			return "", err
		}
	}
	return "", nil
}

// SavePackage handles PATCH /receiving/packages/{id}: save without confirming.
func (h *ReceivingHandler) SavePackage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req savePackageRequest
	if err != nil || decodeJSON(r, &req) != nil {
		respondError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	msg, err := h.savePackageTx(ctx, tx, id, req, h.canSeeProcurement(r))
	if err != nil || msg != "" {
		syncFailed(w, msg, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ConfirmPackage handles POST /receiving/packages/{id}/confirm: saves the figures sent with it, then confirms the
// package on its own. A difference between expected and actual does not block it - the package is flagged as a Receiving
// Discrepancy instead. Each received line becomes an actual receiving record (a delivery batch, so the FIFO cost layer
// and the stock movement are written exactly as before): Incoming goes down by the actual quantity. Actual Stock is not
// raised here while the 3PL inventory import owns it (see actualFrom3PL).
func (h *ReceivingHandler) ConfirmPackage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req savePackageRequest
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid request")
		return
	}
	_ = decodeJSON(r, &req) // an empty body just confirms what is saved
	claims := appmw.GetClaims(r)
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)

	if len(req.Items) > 0 || req.Note != nil {
		if msg, err := h.savePackageTx(ctx, tx, id, req, h.canSeeProcurement(r)); err != nil || msg != "" {
			syncFailed(w, msg, err)
			return
		}
	}
	var confirmed bool
	if err := tx.QueryRow(ctx, `SELECT confirmed_at IS NOT NULL FROM cn_packages WHERE id=$1 FOR UPDATE`, id).Scan(&confirmed); err != nil {
		respondError(w, http.StatusNotFound, "package not found")
		return
	}
	if confirmed {
		respondError(w, http.StatusConflict, "this package is already confirmed")
		return
	}

	type line struct{ itemID, purchaseItemID, purchaseID, actual int }
	lineRows, err := tx.Query(ctx, `
		SELECT i.id, i.purchase_item_id, pi.purchase_id, i.actual_qty
		FROM cn_package_items i JOIN purchase_items pi ON pi.id = i.purchase_item_id
		WHERE i.cn_package_id=$1 ORDER BY pi.purchase_id, i.id`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load package")
		return
	}
	var lines []line
	for lineRows.Next() {
		var l line
		var actual *int
		if lineRows.Scan(&l.itemID, &l.purchaseItemID, &l.purchaseID, &actual) != nil {
			continue
		}
		if actual == nil {
			lineRows.Close()
			respondError(w, http.StatusBadRequest, "enter the actual quantity of every item before confirming (0 if none arrived)")
			return
		}
		l.actual = *actual
		lines = append(lines, l)
	}
	lineRows.Close()
	if len(lines) == 0 {
		respondError(w, http.StatusBadRequest, "this package has no items to receive")
		return
	}

	locked := map[int]bool{}
	var purchases []int
	for _, l := range lines {
		if !locked[l.purchaseID] {
			var status string
			if err := tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 FOR UPDATE`, l.purchaseID).Scan(&status); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to lock the Procurement Order")
				return
			}
			if !isOpenPurchaseStatus(status) {
				respondError(w, http.StatusConflict, fmt.Sprintf("a Procurement Order of this package is %s - it cannot receive goods", status))
				return
			}
			locked[l.purchaseID] = true
			purchases = append(purchases, l.purchaseID)
		}
	}
	for _, l := range lines {
		if l.actual == 0 {
			continue
		}
		var batchID int
		if err := tx.QueryRow(ctx, `
			INSERT INTO purchase_item_batches (purchase_item_id, batch_no, planned_qty, cn_package_id)
			SELECT $1, COALESCE(MAX(batch_no), 0) + 1, $2, $3 FROM purchase_item_batches WHERE purchase_item_id=$1
			RETURNING id`, l.purchaseItemID, l.actual, id).Scan(&batchID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to record the receipt")
			return
		}
		if msg := confirmBatchTx(ctx, tx, batchID, l.actual, claims.UserID); msg != "" {
			respondError(w, http.StatusConflict, msg)
			return
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE cn_packages SET confirmed_at=now(), confirmed_by=$2 WHERE id=$1`, id, claims.UserID); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to confirm the package")
		return
	}
	for _, pid := range purchases {
		if err := finishPurchaseIfDoneTx(ctx, tx, pid); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to update the Procurement Order")
			return
		}
	}
	logActivity(ctx, tx, "cn_package", id, "receiving_confirmed", &claims.UserID, "")
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "confirmed"})
}

// finishPurchaseIfDoneTx recomputes a Procurement Order's status after receiving or closing, and when it became
// Completed, completes its Purchase Requisition once every one of its orders is.
func finishPurchaseIfDoneTx(ctx context.Context, tx pgx.Tx, purchaseID int) error {
	if _, err := recomputePurchaseStatus(ctx, tx, purchaseID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE purchase_requisitions pq SET status='completed', completed_at=now()
		WHERE pq.status='order' AND pq.id = (SELECT requisition_id FROM purchase_requisition_suppliers WHERE purchase_id=$1 LIMIT 1)
		  AND NOT EXISTS (
		      SELECT 1 FROM purchase_requisition_suppliers prs JOIN purchases p ON p.id = prs.purchase_id
		      WHERE prs.requisition_id = pq.id AND p.status NOT IN ('received', 'cancelled'))`, purchaseID)
	return err
}

type resolveRequest struct {
	Note string `json:"note"`
}

// ResolveDiscrepancy handles POST /receiving/packages/{id}/resolve-discrepancy: marks a package's differences as
// Resolved by hand. The quantities themselves are not changed.
func (h *ReceivingHandler) ResolveDiscrepancy(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req resolveRequest
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	_ = decodeJSON(r, &req)
	claims := appmw.GetClaims(r)
	ct, err := h.DB.Exec(r.Context(), `
		UPDATE cn_packages SET discrepancy_resolved_at=now(), discrepancy_resolved_by=$2, discrepancy_note=$3
		WHERE id=$1 AND confirmed_at IS NOT NULL AND discrepancy_resolved_at IS NULL`, id, claims.UserID, strings.TrimSpace(req.Note))
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to resolve")
		return
	}
	if ct.RowsAffected() == 0 {
		respondError(w, http.StatusConflict, "nothing to resolve for this package")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type photoRequest struct {
	URL string `json:"url"`
}

func (h *ReceivingHandler) AddPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req photoRequest
	if err != nil || decodeJSON(r, &req) != nil || strings.TrimSpace(req.URL) == "" {
		respondError(w, http.StatusBadRequest, "url is required")
		return
	}
	claims := appmw.GetClaims(r)
	var pid int
	if err := h.DB.QueryRow(r.Context(), `
		INSERT INTO cn_package_photos (cn_package_id, url, created_by)
		SELECT $1, $2, $3 WHERE EXISTS (SELECT 1 FROM cn_packages WHERE id=$1) RETURNING id`, id, strings.TrimSpace(req.URL), claims.UserID).Scan(&pid); err != nil {
		respondError(w, http.StatusNotFound, "package not found")
		return
	}
	respondJSON(w, http.StatusCreated, map[string]int{"id": pid})
}

func (h *ReceivingHandler) DeletePhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "photoId"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	h.DB.Exec(r.Context(), `DELETE FROM cn_package_photos WHERE id=$1`, id)
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type exportRow struct {
	OrderNumber string `json:"order_number"`
	CNNumber    string `json:"cn_number"`
	ProductCode string `json:"product_code"`
	SKU         string `json:"sku"`
	ProductName string `json:"product_name"`
	Color       string `json:"color"`
	Size        string `json:"size"`
	Qty         int    `json:"qty"`
}

// ExportRows handles GET /receiving/{id}/export: the WMS inbound (進貨單) lines of a TW shipment, built from the
// CONFIRMED actual quantities, one line per received SKU. Only once every package is confirmed. Cost is never part of it.
// Downloading again just returns the same lines: the export is only recorded once (see MarkExported).
func (h *ReceivingHandler) ExportRows(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := r.Context()
	var total, confirmed int
	var twNumber string
	var exportedAt *string
	if err := h.DB.QueryRow(ctx, `
		SELECT t.tw_number, t.exported_at::text, COUNT(cp.id), COUNT(cp.id) FILTER (WHERE cp.confirmed_at IS NOT NULL)
		FROM tw_shipments t LEFT JOIN cn_packages cp ON cp.tw_shipment_id = t.id WHERE t.id=$1 GROUP BY t.id`, id).
		Scan(&twNumber, &exportedAt, &total, &confirmed); err != nil {
		respondError(w, http.StatusNotFound, "shipment not found")
		return
	}
	if total == 0 || confirmed != total {
		respondError(w, http.StatusConflict, "confirm every CN package before exporting")
		return
	}
	rows, err := h.DB.Query(ctx, `
		SELECT pu.po_number, cp.cn_number, COALESCE(pr.sku,''), pv.sku, `+chineseNameSQL("pr")+`, COALESCE(pv.color,''), COALESCE(pv.size,''), i.actual_qty
		FROM cn_package_items i
		JOIN cn_packages cp ON cp.id = i.cn_package_id
		JOIN purchase_items pi ON pi.id = i.purchase_item_id
		JOIN purchases pu ON pu.id = pi.purchase_id
		JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
		WHERE cp.tw_shipment_id=$1 AND COALESCE(i.actual_qty,0) > 0 ORDER BY cp.id, pu.po_number, pv.sku`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to build the export")
		return
	}
	defer rows.Close()
	out := []exportRow{}
	for rows.Next() {
		var e exportRow
		if rows.Scan(&e.OrderNumber, &e.CNNumber, &e.ProductCode, &e.SKU, &e.ProductName, &e.Color, &e.Size, &e.Qty) == nil {
			out = append(out, e)
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"tw_number": twNumber, "exported_at": exportedAt, "rows": out})
}

// MarkExported handles POST /receiving/{id}/exported: the first call completes the shipment (it leaves the default
// list); later calls change nothing, so a re-download never creates a second record.
func (h *ReceivingHandler) MarkExported(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	claims := appmw.GetClaims(r)
	ct, err := h.DB.Exec(r.Context(), `
		UPDATE tw_shipments t SET exported_at=now(), exported_by=$2
		WHERE t.id=$1 AND t.exported_at IS NULL
		  AND EXISTS (SELECT 1 FROM cn_packages WHERE tw_shipment_id=t.id)
		  AND NOT EXISTS (SELECT 1 FROM cn_packages WHERE tw_shipment_id=t.id AND confirmed_at IS NULL)`, id, claims.UserID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to record the export")
		return
	}
	respondJSON(w, http.StatusOK, map[string]bool{"recorded": ct.RowsAffected() == 1})
}

type closeRemainingRequest struct {
	ItemIDs []int `json:"item_ids"` // empty = every line of the order
}

// CloseRemaining handles POST /receiving/purchases/{id}/close-remaining: the quantity still outstanding on the
// Procurement Order (or on the chosen lines) is closed by hand and taken out of Incoming. When nothing is left, the
// order - and, when all its orders are, the requisition - becomes Completed. Admin, Warehouse and 3PL (the Receiving tab).
func (h *ReceivingHandler) CloseRemaining(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req closeRemainingRequest
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	_ = decodeJSON(r, &req)
	claims := appmw.GetClaims(r)
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 FOR UPDATE`, id).Scan(&status); err != nil {
		respondError(w, http.StatusNotFound, "Procurement Order not found")
		return
	}
	if !isOpenPurchaseStatus(status) {
		respondError(w, http.StatusConflict, "this Procurement Order is already "+status)
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT id, variant_id, GREATEST(qty - COALESCE(received_qty,0) - closed_qty, 0) FROM purchase_items
		WHERE purchase_id=$1 AND ($2::int[] IS NULL OR cardinality($2::int[]) = 0 OR id = ANY($2::int[]))`, id, req.ItemIDs)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load the order lines")
		return
	}
	type line struct{ id, variantID, remaining int }
	var lines []line
	for rows.Next() {
		var l line
		if rows.Scan(&l.id, &l.variantID, &l.remaining) == nil && l.remaining > 0 {
			lines = append(lines, l)
		}
	}
	rows.Close()
	closed := 0
	for _, l := range lines {
		if _, err := tx.Exec(ctx, `UPDATE purchase_items SET closed_qty = closed_qty + $1 WHERE id=$2`, l.remaining, l.id); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to close the remaining quantity")
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_buckets SET incoming_stock = incoming_stock - $1 WHERE variant_id=$2`, l.remaining, l.variantID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to update incoming stock")
			return
		}
		tx.Exec(ctx, `INSERT INTO purchase_change_log (purchase_id, field_name, old_value, new_value, changed_by, reason) VALUES ($1,'closed_qty','0',$2,$3,'remaining quantity closed')`,
			id, strconv.Itoa(l.remaining), claims.UserID)
		closed += l.remaining
	}
	if closed == 0 {
		respondError(w, http.StatusConflict, "nothing is left to close on this order")
		return
	}
	if err := finishPurchaseIfDoneTx(ctx, tx, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the Procurement Order")
		return
	}
	logActivity(ctx, tx, "purchase", id, "remaining_closed", &claims.UserID, fmt.Sprintf("%d units", closed))
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]int{"closed_qty": closed})
}

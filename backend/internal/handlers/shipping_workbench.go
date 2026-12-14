package handlers

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"ordermgmt/internal/cache"
	appmw "ordermgmt/internal/middleware"
)

// batchSummary is everything the list and header of a batch need. All numbers are computed from
// the orders' CURRENT statuses on every request - there are no stored counters to drift.
type batchSummary struct {
	ID         int         `json:"id"`
	BatchNo    string      `json:"batch_no"`
	Provider   string      `json:"provider"`
	CreatedAt  string      `json:"created_at"`
	CreatedBy  string      `json:"created_by"`
	Counts     batchCounts `json:"counts"`
	Unresolved int         `json:"unresolved"`
	Stage      string      `json:"stage"`
	Status     string      `json:"status"`
	// Matched: orders whose creation on the platform was confirmed (a milestone, not a status).
	Matched int `json:"matched"`
	// Failed: orders the platform rejected (or staff confirmed as not created), still Processing.
	Failed int `json:"failed"`
	// MissingShippingNo: matched orders still without a shipping number.
	MissingShippingNo int `json:"missing_shipping_no"`
	// AwaitingResults: exported orders no result file has mentioned yet (Pending Verification once
	// at least one result file has been imported, plain "awaiting" before).
	AwaitingResults    int     `json:"awaiting_results"`
	ResultsImported    bool    `json:"results_imported"`
	HasProblems        bool    `json:"has_problems"`
	OldestUnresolvedAt *string `json:"oldest_unresolved_at"`
}

func (b *batchSummary) finish() {
	b.Unresolved = b.Counts.Unresolved()
	b.Stage = b.Counts.Stage()
	b.Status = b.Counts.BatchStatus()
	b.HasProblems = b.Failed > 0 || b.MissingShippingNo > 0 || (b.ResultsImported && b.AwaitingResults > 0)
}

// loadBatchSummaries aggregates batches (filtered by a WHERE over shipping_batches b) in one query.
func loadBatchSummaries(ctx context.Context, db queryer, where string, args ...any) ([]batchSummary, error) {
	rows, err := db.Query(ctx, `
		SELECT b.id, b.batch_no, b.provider, b.created_at, COALESCE(u.name,''),
		       o.status,
		       COUNT(*),
		       COUNT(*) FILTER (WHERE sbo.create_result = 'created'),
		       COUNT(*) FILTER (WHERE sbo.create_result = 'failed' AND o.status IN ('pending','processing')),
		       COUNT(*) FILTER (WHERE sbo.create_result = 'created' AND COALESCE(o.tracking_number,'') = ''
		                        AND o.status IN ('processing','ready_to_ship')),
		       COUNT(*) FILTER (WHERE sbo.create_result IS NULL AND o.status = 'processing'),
		       MIN(o.created_at) FILTER (WHERE o.status IN ('pending','processing','ready_to_ship','shipped','arrived')),
		       EXISTS (SELECT 1 FROM shipping_import_log l WHERE l.batch_id = b.id
		               AND l.kind IN ('711_validation','711_export','fm_result','hct_result'))
		FROM shipping_batches b
		JOIN shipping_batch_orders sbo ON sbo.batch_id = b.id
		JOIN orders o ON o.id = sbo.order_id
		LEFT JOIN users u ON u.id = b.created_by `+where+`
		GROUP BY b.id, u.name, o.status
		ORDER BY b.created_at DESC, b.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[int]*batchSummary{}
	var order []int
	for rows.Next() {
		var id, n, matched, failed, missing, awaiting int
		var batchNo, provider, createdBy, status string
		var created time.Time
		var oldest *time.Time
		var resultsImported bool
		if err := rows.Scan(&id, &batchNo, &provider, &created, &createdBy, &status, &n, &matched, &failed, &missing, &awaiting, &oldest, &resultsImported); err != nil {
			return nil, err
		}
		b, ok := byID[id]
		if !ok {
			b = &batchSummary{ID: id, BatchNo: batchNo, Provider: provider, CreatedBy: createdBy,
				CreatedAt: created.Format(time.RFC3339), ResultsImported: resultsImported}
			byID[id] = b
			order = append(order, id)
		}
		for i := 0; i < n; i++ {
			b.Counts.add(status)
		}
		b.Matched += matched
		b.Failed += failed
		b.MissingShippingNo += missing
		b.AwaitingResults += awaiting
		if oldest != nil {
			v := oldest.Format(time.RFC3339)
			if b.OldestUnresolvedAt == nil || v < *b.OldestUnresolvedAt {
				b.OldestUnresolvedAt = &v
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]batchSummary, 0, len(order))
	for _, id := range order {
		b := byID[id]
		b.finish()
		out = append(out, *b)
	}
	return out, nil
}

type batchStageCards struct {
	PendingMatching int `json:"pending_order_matching"`
	Awaiting3PL     int `json:"awaiting_3pl_shipment"`
	ShippedAwaiting int `json:"shipped_awaiting_completion"`
	Closed          int `json:"closed"`
}

// ListBatches handles GET /shipping-workbench/batches?provider=&filter=pending|closed|all&q=
func (h *ShippingWorkbenchHandler) ListBatches(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	if provider != "" && !validProvider(provider) {
		respondError(w, http.StatusBadRequest, "invalid provider")
		return
	}
	filter := r.URL.Query().Get("filter")
	if filter == "" {
		filter = "pending"
	}
	// Every batch's progress is aggregated from its orders, which costs more as batches pile up, so the
	// aggregate is kept for a few seconds (dropped on every change, see invalidateShippingCache) and
	// searching, sorting and paging are served from it.
	all, err := cache.Get("shipping:batches:"+provider, overviewTTL, func() ([]batchSummary, error) {
		return loadBatchSummaries(context.Background(), h.DB, ` WHERE ($1 = '' OR b.provider = $1)`, provider)
	})
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load batches")
		return
	}
	var cards batchStageCards
	for _, b := range all {
		switch b.Stage {
		case stagePendingMatching:
			cards.PendingMatching++
		case stageAwaiting3PL:
			cards.Awaiting3PL++
		case stageShippedAwaiting:
			cards.ShippedAwaiting++
		default:
			cards.Closed++
		}
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	list := []batchSummary{}
	for _, b := range all {
		if filter == "pending" && b.Status != batchStatusPending || filter == "closed" && b.Status != batchStatusClosed {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(b.BatchNo), q) {
			continue
		}
		list = append(list, b)
	}
	// batches with problems first, then newest first (or oldest first with ?sort=oldest)
	oldestFirst := r.URL.Query().Get("sort") == "oldest"
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].HasProblems != list[j].HasProblems {
			return list[i].HasProblems
		}
		if oldestFirst {
			return list[i].ID < list[j].ID
		}
		return list[i].ID > list[j].ID
	})
	if !isPaged(r) {
		respondJSON(w, http.StatusOK, map[string]any{"cards": cards, "batches": list})
		return
	}
	pg := parsePage(r, 20, 100)
	from := min(pg.Offset, len(list))
	to := min(from+pg.Size, len(list))
	resp := pageResponse(list[from:to], len(list), pg)
	resp["batches"] = resp["items"]
	resp["cards"] = cards
	respondJSON(w, http.StatusOK, resp)
}

type batchOrderView struct {
	OrderID         int    `json:"order_id"`
	OrderNo         string `json:"order_no"`
	Seq             int    `json:"seq"`
	ShipmentNo      int    `json:"shipment_no"`
	Status          string `json:"status"`
	CustomerName    string `json:"customer_name"`
	StoreName       string `json:"store_name"`
	StoreCode       string `json:"store_code"`
	PlatformOrderNo string `json:"platform_order_no"`
	ShippingNo      string `json:"shipping_no"`
	CreateResult    string `json:"create_result"`
	LastError       string `json:"last_error"`
	// Verification: created | failed | pending_verification | awaiting_results
	Verification string `json:"verification"`
	// LikelyFailing: FamilyMart stops importing at the first rejected row, so after a partial
	// import the first order without a result is the likely culprit.
	LikelyFailing bool    `json:"likely_failing"`
	StatusSince   string  `json:"status_since"`
	ShippedAt     *string `json:"shipped_at"` // when the shipment was confirmed (last move to Shipped), nil if never shipped
	PackingAt     *string `json:"packing_exported_at"`
	StickerAt     *string `json:"sticker_exported_at"`
	ExportedAt    *string `json:"exported_at"`
	// 7-ELEVEN expired label (see shipping_exceptions.go): waiting for new numbers / new numbers imported, 3PL file due
	LabelExpiredAt  *string `json:"label_expired_at"`
	LabelReissuedAt *string `json:"label_reissued_at"`
}

type exportHistoryItem struct {
	Kind       string `json:"kind"`
	ExportedAt string `json:"exported_at"`
	User       string `json:"user"`
	Orders     int    `json:"orders"`
	Reexport   bool   `json:"reexport"`
}

type importHistoryItem struct {
	ID        int            `json:"id"`
	Kind      string         `json:"kind"`
	FileName  string         `json:"file_name"`
	User      string         `json:"user"`
	CreatedAt string         `json:"created_at"`
	Summary   map[string]any `json:"summary"`
}

type batchIssueView struct {
	ID        int            `json:"id"`
	Kind      string         `json:"kind"` // the import kind that raised it
	Issue     string         `json:"issue"`
	Ref       string         `json:"ref"`
	Detail    map[string]any `json:"detail"`
	CreatedAt string         `json:"created_at"`
}

// GetBatch handles GET /shipping-workbench/batches/{id}: the header numbers, every order with its
// verification state, and the export / import history.
func (h *ShippingWorkbenchHandler) GetBatch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	ctx := r.Context()
	sums, err := loadBatchSummaries(ctx, h.DB, ` WHERE b.id = $1`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load batch")
		return
	}
	if len(sums) == 0 {
		respondError(w, http.StatusNotFound, "batch not found")
		return
	}
	sum := sums[0]

	orows, err := h.DB.Query(ctx, `
		SELECT o.id, o.order_no, sbo.seq, o.status, c.name, COALESCE(o.pickup_store_name,''), COALESCE(o.pickup_store_code,''),
		       COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), COALESCE(sbo.create_result,''), COALESCE(sbo.last_error,''),
		       COALESCE((SELECT MAX(l.created_at) FROM order_status_log l WHERE l.order_id = o.id AND l.status_to = o.status), o.created_at),
		       o.exported_at,
		       (SELECT MAX(l.created_at) FROM order_status_log l WHERE l.order_id = o.id AND l.status_to = 'shipped'),
		       (SELECT MAX(x.exported_at) FROM order_export_log x WHERE x.order_id = o.id AND x.kind = '3pl_packing'),
		       (SELECT MAX(x.exported_at) FROM order_export_log x WHERE x.order_id = o.id AND x.kind = '3pl_sticker'),
		       (SELECT gm.group_id FROM order_shipment_group_members gm WHERE gm.order_id = o.id),
		       o.label_expired_at, o.label_reissued_at
		FROM shipping_batch_orders sbo
		JOIN orders o ON o.id = sbo.order_id
		JOIN customers c ON c.id = o.customer_id
		WHERE sbo.batch_id = $1 ORDER BY sbo.seq`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load batch orders")
		return
	}
	orders := []batchOrderView{}
	shipments := 0
	groupShipment := map[int]int{}
	for orows.Next() {
		var v batchOrderView
		var since time.Time
		var exp, shipped, pack, stick, lExp, lRe *time.Time
		var groupID *int
		if err := orows.Scan(&v.OrderID, &v.OrderNo, &v.Seq, &v.Status, &v.CustomerName, &v.StoreName, &v.StoreCode,
			&v.PlatformOrderNo, &v.ShippingNo, &v.CreateResult, &v.LastError, &since, &exp, &shipped, &pack, &stick, &groupID, &lExp, &lRe); err != nil {
			orows.Close()
			respondError(w, http.StatusInternalServerError, "failed to read batch orders")
			return
		}
		// merged orders ship as one parcel (one row in the exported files): they share one shipment number
		if groupID != nil && groupShipment[*groupID] > 0 {
			v.ShipmentNo = groupShipment[*groupID]
		} else {
			shipments++
			v.ShipmentNo = shipments
			if groupID != nil {
				groupShipment[*groupID] = shipments
			}
		}
		v.StatusSince = since.Format(time.RFC3339)
		v.ExportedAt, v.PackingAt, v.StickerAt = fmtTimePtr(exp), fmtTimePtr(pack), fmtTimePtr(stick)
		v.ShippedAt = fmtTimePtr(shipped)
		v.LabelExpiredAt, v.LabelReissuedAt = fmtTimePtr(lExp), fmtTimePtr(lRe)
		switch {
		case lExp != nil:
			v.Verification = "label_expired" // handled in the Expired Label Reprocessing section, not as a failed order
		case v.CreateResult == "created":
			v.Verification = "created"
		case v.CreateResult == "failed":
			v.Verification = "failed"
		case v.Status == "processing" && sum.ResultsImported:
			v.Verification = "pending_verification"
		case v.Status == "processing":
			v.Verification = "awaiting_results"
		}
		orders = append(orders, v)
	}
	orows.Close()

	if sum.Provider == "cvs_familymart" && sum.ResultsImported && sum.Matched > 0 {
		for i := range orders {
			if orders[i].Verification == "pending_verification" {
				orders[i].LikelyFailing = true
				break
			}
		}
	}

	exports := []exportHistoryItem{}
	erows, err := h.DB.Query(ctx, `
		SELECT x.kind, x.exported_at, COALESCE(u.name,''), COUNT(*), bool_and(x.is_reexport)
		FROM order_export_log x LEFT JOIN users u ON u.id = x.user_id
		WHERE x.batch_id = $1 GROUP BY x.kind, x.exported_at, u.name ORDER BY x.exported_at DESC`, id)
	if err == nil {
		for erows.Next() {
			var e exportHistoryItem
			var at time.Time
			if erows.Scan(&e.Kind, &at, &e.User, &e.Orders, &e.Reexport) == nil {
				e.ExportedAt = at.Format(time.RFC3339Nano)
				exports = append(exports, e)
			}
		}
		erows.Close()
	}

	imports := []importHistoryItem{}
	irows, err := h.DB.Query(ctx, `
		SELECT l.id, l.kind, l.file_name, COALESCE(u.name,''), l.created_at, l.summary
		FROM shipping_import_log l LEFT JOIN users u ON u.id = l.user_id
		WHERE l.batch_id = $1 ORDER BY l.created_at DESC LIMIT 100`, id)
	if err == nil {
		for irows.Next() {
			var it importHistoryItem
			var at time.Time
			if irows.Scan(&it.ID, &it.Kind, &it.FileName, &it.User, &at, &it.Summary) == nil {
				it.CreatedAt = at.Format(time.RFC3339)
				imports = append(imports, it)
			}
		}
		irows.Close()
	}

	issues := []batchIssueView{}
	xrows, err := h.DB.Query(ctx, `
		SELECT i.id, l.kind, i.issue, i.ref, i.detail, i.created_at FROM shipping_import_issues i
		JOIN shipping_import_log l ON l.id = i.import_id
		WHERE i.resolved_at IS NULL AND l.batch_id = $1 ORDER BY i.created_at DESC LIMIT 200`, id)
	if err == nil {
		for xrows.Next() {
			var it batchIssueView
			var at time.Time
			if xrows.Scan(&it.ID, &it.Kind, &it.Issue, &it.Ref, &it.Detail, &at) == nil {
				it.CreatedAt = at.Format(time.RFC3339)
				issues = append(issues, it)
			}
		}
		xrows.Close()
	}

	// orders taken out of this batch (failed orders that were edited): kept for tracking
	type removedView struct {
		OrderID   int    `json:"order_id"`
		OrderNo   string `json:"order_no"`
		RemovedBy string `json:"removed_by"`
		RemovedAt string `json:"removed_at"`
		LastError string `json:"last_error"`
	}
	removed := []removedView{}
	rrows, err := h.DB.Query(ctx, `
		SELECT rm.order_id, o.order_no, COALESCE(u.name,''), rm.removed_at, COALESCE(rm.last_error,'')
		FROM shipping_batch_removals rm JOIN orders o ON o.id = rm.order_id LEFT JOIN users u ON u.id = rm.removed_by
		WHERE rm.batch_id = $1 ORDER BY rm.removed_at DESC`, id)
	if err == nil {
		for rrows.Next() {
			var v removedView
			var at time.Time
			if rrows.Scan(&v.OrderID, &v.OrderNo, &v.RemovedBy, &at, &v.LastError) == nil {
				v.RemovedAt = at.Format(time.RFC3339)
				removed = append(removed, v)
			}
		}
		rrows.Close()
	}

	respondJSON(w, http.StatusOK, map[string]any{
		"batch": sum, "shipments": shipments, "orders": orders, "exports": exports, "imports": imports, "issues": issues,
		"removed": removed,
	})
}

type shippingSearchHit struct {
	OrderID         int    `json:"order_id"`
	OrderNo         string `json:"order_no"`
	PlatformOrderNo string `json:"platform_order_no"`
	ShippingNo      string `json:"shipping_no"`
	Status          string `json:"status"`
	Provider        string `json:"provider"`
	BatchID         *int   `json:"batch_id"`
	BatchNo         string `json:"batch_no"`
	CreateResult    string `json:"create_result"`
	Removed         bool   `json:"removed"` // no longer in that batch (taken out after failing)
}

// Search handles GET /shipping-workbench/search?q=: finds an order (or a batch) by our order number, the
// platform order number (CM... / FamilyMart 訂單編號), the shipping number (7-ELEVEN 配送單編號 / FamilyMart
// 寄件編號, also the number the 3PL returns) or the batch number, across every provider and batch.
func (h *ShippingWorkbenchHandler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		respondJSON(w, http.StatusOK, map[string]any{"hits": []shippingSearchHit{}})
		return
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
	rows, err := h.DB.Query(r.Context(), `
		SELECT o.id, o.order_no, COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), o.status,
		       COALESCE(b.provider, pc.chain_type, ''), b.id, COALESCE(b.batch_no,''), COALESCE(sbo.create_result,''), false
		FROM orders o
		LEFT JOIN shipping_batch_orders sbo ON sbo.order_id = o.id
		LEFT JOIN shipping_batches b ON b.id = sbo.batch_id
		LEFT JOIN pickup_chains pc ON pc.id = o.pickup_chain_id
		WHERE o.order_no ILIKE $1 OR o.platform_order_no ILIKE $1 OR o.tracking_number ILIKE $1 OR b.batch_no ILIKE $1
		UNION ALL
		SELECT o.id, o.order_no, COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), o.status,
		       b.provider, b.id, b.batch_no, '', true
		FROM shipping_batch_removals rm JOIN orders o ON o.id = rm.order_id JOIN shipping_batches b ON b.id = rm.batch_id
		WHERE o.order_no ILIKE $1 OR b.batch_no ILIKE $1
		ORDER BY 1 DESC LIMIT 60`, like)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "search failed")
		return
	}
	defer rows.Close()
	hits := []shippingSearchHit{}
	for rows.Next() {
		var h shippingSearchHit
		if rows.Scan(&h.OrderID, &h.OrderNo, &h.PlatformOrderNo, &h.ShippingNo, &h.Status, &h.Provider, &h.BatchID, &h.BatchNo, &h.CreateResult, &h.Removed) == nil {
			hits = append(hits, h)
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := t.Format(time.RFC3339Nano)
	return &v
}

// Export kinds recorded in order_export_log.
var exportKinds = map[string]bool{"initial": true, "retry": true, "3pl_packing": true, "3pl_sticker": true, "expired": true, "3pl_reship": true}

// ExportRows handles GET /shipping-workbench/batches/{id}/export-rows?kind=&exported_at=
// It returns the shipment rows to put in the file; the browser builds the Excel and then reports
// the export with RecordExport. With exported_at it returns exactly the rows of an earlier export
// (re-download / reprint) instead of the not-yet-exported ones.
func (h *ShippingWorkbenchHandler) ExportRows(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	kind := r.URL.Query().Get("kind")
	// "batch": every live order of the batch in any status, for a re-downloadable file that is never logged
	// (so it changes nothing); only offered for POS / 郵寄 batches. Not a recordable kind (see RecordExport).
	if !exportKinds[kind] && kind != "batch" {
		respondError(w, http.StatusBadRequest, "invalid export kind")
		return
	}
	ctx := r.Context()
	var provider string
	if err := h.DB.QueryRow(ctx, `SELECT provider FROM shipping_batches WHERE id=$1`, id).Scan(&provider); err != nil {
		respondError(w, http.StatusNotFound, "batch not found")
		return
	}

	if kind == "batch" && provider != "courier" {
		respondError(w, http.StatusBadRequest, "this file is only available for POS / 郵寄 batches")
		return
	}

	var cond string
	args := []any{id}
	if kind == "batch" {
		cond = ` AND o.status NOT IN ('cancelled')`
	} else if at := r.URL.Query().Get("exported_at"); at != "" {
		ts, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid exported_at")
			return
		}
		cond = ` AND EXISTS (SELECT 1 FROM order_export_log x WHERE x.order_id = o.id AND x.batch_id = $1 AND x.kind = $2 AND x.exported_at = $3)`
		args = append(args, kind, ts)
	} else {
		switch kind {
		case "initial":
			// the original membership; a re-download reproduces the same file
			cond = ` AND o.status IN ('pending','processing','ready_to_ship')`
		case "retry":
			cond = ` AND o.status = 'processing' AND sbo.create_result = 'failed'`
		case "expired":
			// expired labels that still need a new platform number (Expired Label Reprocessing)
			cond = ` AND o.label_expired_at IS NOT NULL AND COALESCE(o.platform_order_no,'') = '' AND o.status IN ('processing','ready_to_ship','shipped')`
		case "3pl_reship":
			// priority 3PL file: new numbers were imported, the 3PL must ship these parcels again
			cond = ` AND o.label_reissued_at IS NOT NULL AND o.status IN ('ready_to_ship','shipped')`
		default:
			// 3PL files: verified orders not yet sent with this kind of file. POS / 郵寄 (courier) orders go
			// straight to the 3PL: there is no logistics platform to verify them on first.
			statuses := `= 'ready_to_ship'`
			if provider == "courier" {
				statuses = `IN ('pending','processing','ready_to_ship')`
			}
			cond = ` AND o.status ` + statuses + ` AND o.label_expired_at IS NULL AND o.label_reissued_at IS NULL AND NOT EXISTS (SELECT 1 FROM order_export_log x WHERE x.order_id = o.id AND x.kind = '` + kind + `' AND (x.batch_id IS NULL OR x.batch_id = sbo.batch_id))`
		}
	}
	idRows, err := h.DB.Query(ctx, `
		SELECT o.id, sbo.seq FROM shipping_batch_orders sbo JOIN orders o ON o.id = sbo.order_id
		WHERE sbo.batch_id = $1`+cond+` ORDER BY sbo.seq`, args...)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	var ids []int
	seqOf := map[int]int{}
	for idRows.Next() {
		var oid, seq int
		if idRows.Scan(&oid, &seq) == nil {
			ids = append(ids, oid)
			seqOf[oid] = seq
		}
	}
	idRows.Close()
	rows := []shippingExportRow{}
	if len(ids) > 0 {
		rows, err = loadShipmentRows(r, h.DB, ` WHERE o.id = ANY($1)`, ids)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to build export rows")
			return
		}
		minSeq := func(row shippingExportRow) int {
			m := 1 << 30
			for _, oid := range row.OrderIDs {
				if s, ok := seqOf[oid]; ok && s < m {
					m = s
				}
			}
			return m
		}
		sort.SliceStable(rows, func(i, j int) bool { return minSeq(rows[i]) < minSeq(rows[j]) })
	}
	// Actual Stock is checked again at export time: a shipment with any short item is held back whole.
	blocked := []blockedShipment{}
	if exportGuardKinds(kind) && r.URL.Query().Get("exported_at") == "" && len(rows) > 0 {
		blocked, err = exportStockShortages(ctx, h.DB, rows)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to check stock")
			return
		}
		if len(blocked) > 0 {
			hold := map[int]bool{}
			for _, b := range blocked {
				hold[b.OrderID] = true
			}
			ok := rows[:0:0]
			for _, row := range rows {
				if !hold[row.OrderID] {
					ok = append(ok, row)
				}
			}
			rows = ok
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"kind": kind, "provider": provider, "rows": rows, "blocked": blocked})
}

type recordExportRequest struct {
	Kind     string `json:"kind"`
	OrderIDs []int  `json:"order_ids"`
}

// RecordExport handles POST /shipping-workbench/batches/{id}/exports, called once the browser has
// generated a file. It logs which orders went into it and, for the first INITIAL export, moves the
// orders from New to Processing and locks them. The first 3PL file moves its Ready to Ship orders to
// Shipped: the 3PL sends no confirmation back, so handing the file over is the shipment (Actual stock
// and the FIFO cost are booked then, exactly as the old confirmation import did). A repeated download
// is logged as a re-export and changes nothing else.
func (h *ShippingWorkbenchHandler) RecordExport(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	var req recordExportRequest
	if err := decodeJSON(r, &req); err != nil || !exportKinds[req.Kind] || len(req.OrderIDs) == 0 {
		respondError(w, http.StatusBadRequest, "kind and order_ids are required")
		return
	}
	claims := appmw.GetClaims(r)
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var provider string
	if err := tx.QueryRow(ctx, `SELECT provider FROM shipping_batches WHERE id=$1`, id).Scan(&provider); err != nil {
		respondError(w, http.StatusNotFound, "batch not found")
		return
	}
	direct3PL := provider == "courier" // POS / 郵寄 orders are sent to the 3PL directly

	type member struct {
		id                int
		status            string
		expired, reissued bool
	}
	rows, err := tx.Query(ctx, `
		SELECT o.id, o.status, o.label_expired_at IS NOT NULL, o.label_reissued_at IS NOT NULL FROM shipping_batch_orders sbo JOIN orders o ON o.id = sbo.order_id
		WHERE sbo.batch_id = $1 AND o.id = ANY($2) ORDER BY o.id FOR UPDATE OF o`, id, req.OrderIDs)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	var members []member
	for rows.Next() {
		var m member
		if rows.Scan(&m.id, &m.status, &m.expired, &m.reissued) == nil {
			members = append(members, m)
		}
	}
	rows.Close()
	if len(members) != len(uniqueInts(req.OrderIDs)) {
		respondError(w, http.StatusBadRequest, "some orders do not belong to this batch")
		return
	}
	for _, m := range members {
		ok := false
		switch req.Kind {
		case "initial", "retry":
			ok = m.status == "pending" || m.status == "processing" || (req.Kind == "initial" && m.status == "ready_to_ship")
		case "expired":
			ok = m.expired && (m.status == "processing" || m.status == "ready_to_ship" || m.status == "shipped")
		case "3pl_reship":
			ok = m.reissued && (m.status == "ready_to_ship" || m.status == "shipped")
		default:
			ok = m.status == "ready_to_ship" || m.status == "shipped" || m.status == "arrived" || m.status == "delivered" ||
				(direct3PL && (m.status == "pending" || m.status == "processing"))
		}
		if !ok {
			respondError(w, http.StatusConflict, fmt.Sprintf("order %d (%s) cannot be part of a %s export", m.id, m.status, req.Kind))
			return
		}
	}

	if exportGuardKinds(req.Kind) {
		blocked, err := guardExportStock(r, tx, req.OrderIDs)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to check stock")
			return
		}
		if len(blocked) > 0 {
			respondError(w, http.StatusConflict, "not enough Actual Stock to export: "+blockedSummary(blocked))
			return
		}
	}

	var exportedAt time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&exportedAt); err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO order_export_log (order_id, provider, exported_at, user_id, is_reexport, batch_id, kind)
		SELECT o.id, pc.chain_type, $3, $4,
		       EXISTS (SELECT 1 FROM order_export_log p WHERE p.order_id = o.id AND p.kind = $5),
		       $2, $5
		FROM orders o JOIN pickup_chains pc ON pc.id = o.pickup_chain_id WHERE o.id = ANY($1)`,
		req.OrderIDs, id, exportedAt, claims.UserID, req.Kind); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to log export")
		return
	}
	moved := 0
	if req.Kind == "initial" {
		for _, m := range members {
			if m.status != "pending" {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET exported_at = COALESCE(exported_at, $2) WHERE id=$1`, m.id, exportedAt); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to lock order")
				return
			}
			if err := applyStatusChange(ctx, tx, m.id, "pending", "processing", &claims.UserID, "system: initial shipping Excel exported"); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to update order status")
				return
			}
			moved++
		}
	}
	shipped := 0
	if req.Kind == "3pl_reship" {
		// the priority file hands these parcels to the 3PL again: a Ready to Ship order is shipped now (stock and cost
		// are booked exactly once), an order that was already shipped changes nothing but its flag
		for _, m := range members {
			if m.status == "ready_to_ship" {
				if err := applyStatusChange(ctx, tx, m.id, "ready_to_ship", "shipped", &claims.UserID, "system: sent to 3PL (priority file after label reissue)"); err != nil {
					respondError(w, http.StatusInternalServerError, "failed to update order status")
					return
				}
				shipped++
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET label_reissued_at = NULL, updated_at = now() WHERE id=$1`, m.id); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to update order")
				return
			}
		}
	}
	if req.Kind == "3pl_packing" {
		for _, m := range members {
			status := m.status
			if direct3PL && status == "pending" {
				// never exported to a platform: lock the order and reserve its cost first, as the initial export would
				if _, err := tx.Exec(ctx, `UPDATE orders SET exported_at = COALESCE(exported_at, $2) WHERE id=$1`, m.id, exportedAt); err != nil {
					respondError(w, http.StatusInternalServerError, "failed to lock order")
					return
				}
				if err := applyStatusChange(ctx, tx, m.id, "pending", "processing", &claims.UserID, "system: 3PL file exported (direct to 3PL)"); err != nil {
					respondError(w, http.StatusInternalServerError, "failed to update order status")
					return
				}
				status = "processing"
			}
			if status != "ready_to_ship" && !(direct3PL && status == "processing") {
				continue
			}
			if err := applyStatusChange(ctx, tx, m.id, status, "shipped", &claims.UserID, "system: sent to 3PL (3PL file exported)"); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to update order status")
				return
			}
			shipped++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateShippingCache()
	respondJSON(w, http.StatusOK, map[string]any{"exported_at": exportedAt.Format(time.RFC3339Nano), "moved_to_processing": moved, "moved_to_shipped": shipped})
}

func uniqueInts(in []int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// ConfirmFailed handles POST /shipping-workbench/batches/{id}/orders/{orderId}/confirm-failed:
// warehouse staff confirm an order missing from the platform results was NOT created there, which
// makes it eligible for a retry export. Never done automatically.
func (h *ShippingWorkbenchHandler) ConfirmFailed(w http.ResponseWriter, r *http.Request) {
	id, err1 := strconv.Atoi(chi.URLParam(r, "id"))
	orderID, err2 := strconv.Atoi(chi.URLParam(r, "orderId"))
	if err1 != nil || err2 != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	claims := appmw.GetClaims(r)
	ct, err := h.DB.Exec(r.Context(), `
		UPDATE shipping_batch_orders sbo SET create_result = 'failed', last_error = 'Confirmed by staff: not created on the platform'
		FROM orders o
		WHERE sbo.batch_id = $1 AND sbo.order_id = $2 AND o.id = sbo.order_id
		  AND sbo.create_result IS NULL AND o.status = 'processing'`, id, orderID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update order")
		return
	}
	if ct.RowsAffected() == 0 {
		respondError(w, http.StatusConflict, "order is not waiting for verification")
		return
	}
	logActivity(r.Context(), h.DB, "order", orderID, "shipping_confirmed_not_created", &claims.UserID, fmt.Sprintf("batch %d", id))
	invalidateShippingCache()
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ResolveIssue handles POST /shipping-workbench/issues/{id}/resolve.
func (h *ShippingWorkbenchHandler) ResolveIssue(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if _, err := h.DB.Exec(r.Context(), `UPDATE shipping_import_issues SET resolved_at = now() WHERE id=$1 AND resolved_at IS NULL`, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to resolve issue")
		return
	}
	invalidateShippingCache()
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ConfirmAllNotCreated handles POST /shipping-workbench/batches/{id}/confirm-all-failed: after a
// partial platform import (FamilyMart stops at the first rejected row) every order that no result
// file mentioned can be confirmed as "not created" in one go, which makes them all retry-eligible.
// Still an explicit staff action, never automatic; only possible once a result file was imported.
func (h *ShippingWorkbenchHandler) ConfirmAllNotCreated(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	claims := appmw.GetClaims(r)
	ct, err := h.DB.Exec(r.Context(), `
		UPDATE shipping_batch_orders sbo SET create_result = 'failed', last_error = 'Confirmed by staff: not created on the platform'
		FROM orders o
		WHERE sbo.batch_id = $1 AND o.id = sbo.order_id AND sbo.create_result IS NULL AND o.status = 'processing'
		  AND EXISTS (SELECT 1 FROM shipping_import_log l WHERE l.batch_id = $1
		              AND l.kind IN ('711_validation','711_export','fm_result','hct_result'))`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update orders")
		return
	}
	logActivity(r.Context(), h.DB, "shipping_batch", id, "confirmed_not_created", &claims.UserID, fmt.Sprintf("%d orders", ct.RowsAffected()))
	invalidateShippingCache()
	respondJSON(w, http.StatusOK, map[string]int64{"confirmed": ct.RowsAffected()})
}

// RemoveFromBatch handles POST /shipping-workbench/batches/{id}/orders/{orderId}/remove: takes a FAILED order (and its
// merged siblings) out of the batch and back to Pending. Only for Management / SPV / Warehouse (and Admin). It is a
// separate action from editing the order: a plain data mistake is fixed with Edit + export again, this is only for
// when the order really must leave the batch (e.g. wrong provider).
func (h *ShippingWorkbenchHandler) RemoveFromBatch(w http.ResponseWriter, r *http.Request) {
	id, err1 := strconv.Atoi(chi.URLParam(r, "id"))
	orderID, err2 := strconv.Atoi(chi.URLParam(r, "orderId"))
	if err1 != nil || err2 != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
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
	var inThisBatch bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shipping_batch_orders WHERE batch_id=$1 AND order_id=$2)`, id, orderID).Scan(&inThisBatch)
	if !inThisBatch {
		respondError(w, http.StatusNotFound, "order is not in this batch")
		return
	}
	msg, err := releaseFailedFromBatch(ctx, tx, orderID, &claims.UserID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to remove order from batch")
		return
	}
	if msg != "" {
		respondError(w, http.StatusConflict, msg)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateShippingCache()
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// BulkCompleteOrders handles POST /shipping-workbench/batches/{id}/bulk-complete: staff-selected orders of a
// POS / 郵寄 batch are marked Completed (status delivered). Nothing is completed automatically by elapsed
// days. The latest status from Order Management is re-read under a row lock, so only orders that are still
// Shipped move; cancelled, returned or already completed orders are left alone and counted as skipped.
func (h *ShippingWorkbenchHandler) BulkCompleteOrders(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req struct {
		OrderIDs []int `json:"order_ids"`
	}
	if err != nil || decodeJSON(r, &req) != nil || len(req.OrderIDs) == 0 {
		respondError(w, http.StatusBadRequest, "order_ids are required")
		return
	}
	claims := appmw.GetClaims(r)
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var provider string
	if err := tx.QueryRow(ctx, `SELECT provider FROM shipping_batches WHERE id=$1`, id).Scan(&provider); err != nil {
		respondError(w, http.StatusNotFound, "batch not found")
		return
	}
	if provider != "courier" {
		respondError(w, http.StatusBadRequest, "bulk completion is only available for POS / 郵寄 batches")
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT o.id, o.status FROM shipping_batch_orders sbo JOIN orders o ON o.id = sbo.order_id
		WHERE sbo.batch_id = $1 AND o.id = ANY($2) ORDER BY o.id FOR UPDATE OF o`, id, req.OrderIDs)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	status := map[int]string{}
	var ids []int
	for rows.Next() {
		var oid int
		var st string
		if err := rows.Scan(&oid, &st); err != nil {
			rows.Close()
			respondError(w, http.StatusInternalServerError, "failed to read orders")
			return
		}
		status[oid] = st
		ids = append(ids, oid)
	}
	rows.Close()
	completed := 0
	for _, oid := range ids {
		if status[oid] != "shipped" {
			continue
		}
		if err := applyStatusChange(ctx, tx, oid, "shipped", "delivered", &claims.UserID, "manual: bulk completed from POS batch"); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to complete order")
			return
		}
		completed++
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateShippingCache()
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]int{"completed": completed, "skipped": len(req.OrderIDs) - completed})
}

type expiredOrderView struct {
	OrderID         int     `json:"order_id"`
	OrderNo         string  `json:"order_no"`
	CustomerName    string  `json:"customer_name"`
	Status          string  `json:"status"`
	PlatformOrderNo string  `json:"platform_order_no"`
	ExpiredAt       *string `json:"label_expired_at"`
	ReissuedAt      *string `json:"label_reissued_at"`
}

type expiredBatchView struct {
	BatchID  int                `json:"batch_id"`
	BatchNo  string             `json:"batch_no"`
	Provider string             `json:"provider"`
	Orders   []expiredOrderView `json:"orders"`
}

// Expired handles GET /shipping-workbench/expired: every order whose 7-ELEVEN label expired (waiting for new numbers) or was
// reissued (waiting for the priority 3PL file), grouped by its original batch.
func (h *ShippingWorkbenchHandler) Expired(w http.ResponseWriter, r *http.Request) {
	rows, err := h.DB.Query(r.Context(), `
		SELECT b.id, b.batch_no, b.provider, o.id, o.order_no, c.name, o.status, COALESCE(o.platform_order_no,''),
		       o.label_expired_at, o.label_reissued_at
		FROM orders o
		JOIN shipping_batch_orders sbo ON sbo.order_id = o.id
		JOIN shipping_batches b ON b.id = sbo.batch_id
		JOIN customers c ON c.id = o.customer_id
		WHERE o.label_expired_at IS NOT NULL OR o.label_reissued_at IS NOT NULL
		ORDER BY b.created_at DESC, b.id DESC, sbo.seq`)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load expired labels")
		return
	}
	defer rows.Close()
	out := []expiredBatchView{}
	idx := map[int]int{}
	for rows.Next() {
		var bid int
		var bno, prov string
		var o expiredOrderView
		var exp, re *time.Time
		if rows.Scan(&bid, &bno, &prov, &o.OrderID, &o.OrderNo, &o.CustomerName, &o.Status, &o.PlatformOrderNo, &exp, &re) != nil {
			continue
		}
		o.ExpiredAt, o.ReissuedAt = fmtTimePtr(exp), fmtTimePtr(re)
		i, ok := idx[bid]
		if !ok {
			i = len(out)
			idx[bid] = i
			out = append(out, expiredBatchView{BatchID: bid, BatchNo: bno, Provider: prov, Orders: []expiredOrderView{}})
		}
		out[i].Orders = append(out[i].Orders, o)
	}
	respondJSON(w, http.StatusOK, map[string]any{"batches": out})
}

// RemoveExpiredFromBatch handles POST /shipping-workbench/batches/{id}/expired/remove-all (Expired Label Reprocessing): every
// order of this batch that is waiting for a new 7-ELEVEN number or for the priority 3PL file leaves the batch and goes
// back to Pending, in one go. Inventory is not touched: nothing is added to or taken from stock. An order that had already
// shipped keeps its stock deduction and its final FIFO cost (both are booked once per order, so shipping it again later
// books nothing twice); one that had not shipped gives its reserved FIFO cost back, like Remove from batch. Merged
// siblings travel together; a group with a member that is no longer in a status this can move is skipped whole.
// Only for Management / SPV / Warehouse (and Admin), like Remove from batch.
func (h *ShippingWorkbenchHandler) RemoveExpiredFromBatch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid batch id")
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
	rows, err := tx.Query(ctx, `
		SELECT o.id FROM shipping_batch_orders sbo JOIN orders o ON o.id = sbo.order_id
		WHERE sbo.batch_id = $1 AND (o.label_expired_at IS NOT NULL OR o.label_reissued_at IS NOT NULL) ORDER BY sbo.seq`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	var targets []int
	for rows.Next() {
		var oid int
		if rows.Scan(&oid) == nil {
			targets = append(targets, oid)
		}
	}
	rows.Close()

	done := map[int]bool{}
	removed := 0
	skipped := []string{}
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
		ok := true
		for _, gid := range group {
			var st, no string
			if err := tx.QueryRow(ctx, `SELECT status, order_no FROM orders WHERE id=$1 FOR UPDATE`, gid).Scan(&st, &no); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to load orders")
				return
			}
			status[gid], orderNo[gid] = st, no
			if st != "processing" && st != "ready_to_ship" && st != "shipped" {
				ok = false
			}
		}
		for _, gid := range group {
			done[gid] = true
		}
		if !ok {
			skipped = append(skipped, orderNo[oid])
			continue
		}
		for _, gid := range group {
			if status[gid] != "shipped" {
				// not shipped: its reserved FIFO cost goes back to the layers
				if err := releaseOrderCostTx(ctx, tx, gid); err != nil {
					respondError(w, http.StatusInternalServerError, "failed to release order cost")
					return
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET status='pending' WHERE id=$1`, gid); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to update order")
				return
			}
			if _, err := tx.Exec(ctx, `INSERT INTO order_status_log (order_id, status_from, status_to, changed_by, reason) VALUES ($1,$2,'pending',$3,$4)`,
				gid, status[gid], &claims.UserID, "removed from batch "+batchNo+" (expired label reprocessing, no stock change)"); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to log status")
				return
			}
			if _, err := tx.Exec(ctx, `INSERT INTO shipping_batch_removals (batch_id, order_id, removed_by, last_error)
				SELECT batch_id, order_id, $2, last_error FROM shipping_batch_orders WHERE order_id=$1`, gid, &claims.UserID); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to record removal")
				return
			}
			if _, err := tx.Exec(ctx, `DELETE FROM shipping_batch_orders WHERE order_id=$1`, gid); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to remove order from batch")
				return
			}
			if _, err := tx.Exec(ctx, `
				UPDATE orders SET exported_at=NULL, platform_order_no=NULL, tracking_number=NULL, expired_platform_no=NULL, expired_shipping_no=NULL,
				       label_expired_at=NULL, label_reissued_at=NULL, updated_at=now() WHERE id=$1`, gid); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to update order")
				return
			}
			logActivity(ctx, tx, "order", gid, "removed_from_batch", &claims.UserID, batchNo+" - expired label reprocessing")
			removed++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateShippingCache()
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]any{"removed": removed, "skipped": skipped})
}

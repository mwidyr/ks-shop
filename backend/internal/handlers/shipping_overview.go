package handlers

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"ordermgmt/internal/cache"
)

type providerOverview struct {
	Provider      string `json:"provider"`
	ReadyToExport int    `json:"ready_to_export"`
	Insufficient  int    `json:"insufficient_stock"`
	// CreatedToday: pending orders created today (Taiwan time); they become batchable tomorrow.
	CreatedToday int `json:"created_today"`
	// Held: pending orders not batchable yet because of their keep (hold) date.
	Held        int `json:"held"`
	Processing  int `json:"processing"`
	ReadyToShip int `json:"ready_to_ship"`
	// Shipped: status shipped. Convenience-store chains show Arrived at Store apart; HCT has no store
	// arrival, so its Shipped keeps counting any arrived order and its Arrived stays 0 (hidden in the UI).
	Shipped int `json:"shipped"`
	Arrived int `json:"arrived"`
	// Completed: delivered orders of this provider's chain.
	Completed int `json:"completed"`
	// CancelledReturned: cancelled or returned orders of this provider's chain; the rate is
	// CancelledReturned / (Completed + CancelledReturned) in percent, two decimals, 0 when both are 0.
	CancelledReturned     int     `json:"cancelled_returned"`
	CancelledReturnedRate float64 `json:"cancelled_returned_rate"`
}

// cancelledReturnedRate is the share of cancelled/returned orders among the finished ones (completed +
// cancelled/returned); orders still in progress are left out. Rounded to two decimals.
func cancelledReturnedRate(completed, cancelled int) float64 {
	if completed+cancelled == 0 {
		return 0
	}
	return math.Round(float64(cancelled)/float64(completed+cancelled)*10000) / 100
}

// dateWindow is the optional creation-date filter of the overview (Jakarta calendar days, inclusive).
type dateWindow struct{ from, to string }

func (w dateWindow) active() bool { return w.from != "" || w.to != "" }

// contains reports whether t falls inside the window (always true for an empty one).
func (w dateWindow) contains(t time.Time) bool {
	if !w.active() {
		return true
	}
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	d := t.In(loc).Format("2006-01-02")
	return (w.from == "" || d >= w.from) && (w.to == "" || d <= w.to)
}

// sql returns the AND-clause narrowing orders alias o to the window, numbering its args from n.
func (w dateWindow) sql(n int) (string, []any) {
	var clause string
	var args []any
	if w.from != "" {
		args = append(args, w.from)
		clause += fmt.Sprintf(" AND o.created_at >= ($%d::date)::timestamp AT TIME ZONE 'Asia/Jakarta'", n+len(args)-1)
	}
	if w.to != "" {
		args = append(args, w.to)
		clause += fmt.Sprintf(" AND o.created_at < ($%d::date + 1)::timestamp AT TIME ZONE 'Asia/Jakarta'", n+len(args)-1)
	}
	return clause, args
}

func countOrders(rows []eligibleRow, category string) int {
	n := 0
	for _, r := range rows {
		if r.Category == category {
			n += len(r.OrderIDs)
		}
	}
	return n
}

// overviewTTL: the homepage figures are cached for a few seconds and dropped whenever a batch, export,
// import or order status changes (invalidateShippingCache), so they never lag behind an action staff
// just took; the TTL only covers stock changes made elsewhere (purchases, stock edits).
const overviewTTL = 10 * time.Second

func invalidateShippingCache() { cache.Invalidate("shipping:") }

// invalidateOrderCaches drops every cached aggregate built from orders and customers. Call it after a
// change to an order, a customer or a customer label has been committed.
func invalidateOrderCaches() {
	cache.Invalidate("shipping:")
	cache.Invalidate("customers:")
	cache.Invalidate("report:")
	cache.Invalidate("inventory:")
}

// loadOverview computes the five figures of one provider card.
func (h *ShippingWorkbenchHandler) loadOverview(r *http.Request, p string, win dateWindow) (providerOverview, error) {
	ov := providerOverview{Provider: p}
	elig, err := computeEligible(r, h.DB, p, time.Now())
	if err != nil {
		return ov, err
	}
	// Stock was allocated over every shipment (oldest first); the window only narrows what is counted.
	var inWin []eligibleRow
	for _, row := range elig.Rows {
		if win.contains(row.earliestCreated) {
			inWin = append(inWin, row)
		}
	}
	ov.ReadyToExport = countOrders(inWin, catReady)
	ov.Insufficient = countOrders(inWin, catInsufficient)
	for _, c := range elig.todayCreated {
		if win.contains(c.at) {
			ov.CreatedToday += c.n
		}
	}
	winSQL, winArgs := win.sql(2)
	var pending int
	if err = h.DB.QueryRow(r.Context(), `
		SELECT COUNT(*) FROM orders o JOIN pickup_chains pc ON pc.id = o.pickup_chain_id
		WHERE o.status = 'pending' AND pc.chain_type = $1
		  AND NOT EXISTS (SELECT 1 FROM shipping_batch_orders sbo WHERE sbo.order_id = o.id)`+winSQL, append([]any{p}, winArgs...)...).Scan(&pending); err != nil {
		return ov, err
	}
	for _, row := range inWin {
		pending -= len(row.OrderIDs)
	}
	ov.Held = max(pending-ov.CreatedToday, 0)
	err = h.DB.QueryRow(r.Context(), `
		SELECT COUNT(*) FILTER (WHERE o.status = 'processing'),
		       COUNT(*) FILTER (WHERE o.status = 'ready_to_ship'),
		       COUNT(*) FILTER (WHERE o.status = 'shipped' OR (o.status = 'arrived' AND $1 = 'courier')),
		       COUNT(*) FILTER (WHERE o.status = 'arrived' AND $1 <> 'courier')
		FROM shipping_batch_orders sbo
		JOIN shipping_batches b ON b.id = sbo.batch_id
		JOIN orders o ON o.id = sbo.order_id
		WHERE b.provider = $1`+winSQL, append([]any{p}, winArgs...)...).Scan(&ov.Processing, &ov.ReadyToShip, &ov.Shipped, &ov.Arrived)
	if err != nil {
		return ov, err
	}
	err = h.DB.QueryRow(r.Context(), `
		SELECT COUNT(*) FILTER (WHERE o.status = 'delivered'),
		       COUNT(*) FILTER (WHERE o.status IN ('cancelled','return'))
		FROM orders o JOIN pickup_chains pc ON pc.id = o.pickup_chain_id
		WHERE pc.chain_type = $1`+winSQL, append([]any{p}, winArgs...)...).Scan(&ov.Completed, &ov.CancelledReturned)
	ov.CancelledReturnedRate = cancelledReturnedRate(ov.Completed, ov.CancelledReturned)
	return ov, err
}

// Overview handles GET /shipping-workbench/overview: the five figures per provider card. The three
// providers are computed in parallel (they are independent) and the result is cached briefly.
func (h *ShippingWorkbenchHandler) Overview(w http.ResponseWriter, r *http.Request) {
	win := dateWindow{from: r.URL.Query().Get("date_from"), to: r.URL.Query().Get("date_to")}
	for _, d := range []string{win.from, win.to} {
		if d != "" {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				respondError(w, http.StatusBadRequest, "invalid date")
				return
			}
		}
	}
	out, err := cache.Get("shipping:overview:"+win.from+":"+win.to, overviewTTL, func() ([]providerOverview, error) {
		providers := []string{"cvs_711", "cvs_familymart", "courier"}
		res := make([]providerOverview, len(providers))
		errs := make([]error, len(providers))
		var wg sync.WaitGroup
		for i, p := range providers {
			wg.Add(1)
			go func(i int, p string) {
				defer wg.Done()
				res[i], errs[i] = h.loadOverview(r, p, win)
			}(i, p)
		}
		wg.Wait()
		for _, e := range errs {
			if e != nil {
				return nil, e
			}
		}
		return res, nil
	})
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load overview")
		return
	}
	respondJSON(w, http.StatusOK, out)
}

type alertSettings struct {
	ProcessingHours float64 `json:"processing_hours"`
	ReadyHours      float64 `json:"ready_hours"`
}

func loadAlertSettings(ctx context.Context, db queryer) alertSettings {
	s := alertSettings{ProcessingHours: 24, ReadyHours: 48}
	rows, err := db.Query(ctx, `SELECT key, value::float8 FROM app_settings WHERE key IN ('ship_alert_processing_hours','ship_alert_ready_hours')`)
	if err != nil {
		return s
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var v float64
		if rows.Scan(&k, &v) == nil {
			if k == "ship_alert_processing_hours" {
				s.ProcessingHours = v
			} else {
				s.ReadyHours = v
			}
		}
	}
	return s
}

// GetSettings handles GET /shipping-workbench/settings.
func (h *ShippingWorkbenchHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, loadAlertSettings(r.Context(), h.DB))
}

// UpdateSettings handles PUT /shipping-workbench/settings (super_user only).
func (h *ShippingWorkbenchHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req alertSettings
	if err := decodeJSON(r, &req); err != nil || req.ProcessingHours <= 0 || req.ReadyHours <= 0 {
		respondError(w, http.StatusBadRequest, "hours must be positive numbers")
		return
	}
	for k, v := range map[string]float64{"ship_alert_processing_hours": req.ProcessingHours, "ship_alert_ready_hours": req.ReadyHours} {
		if _, err := h.DB.Exec(r.Context(), `
			INSERT INTO app_settings (key, value) VALUES ($1,$2)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, k, v); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save settings")
			return
		}
	}
	respondJSON(w, http.StatusOK, req)
}

type pendingIssue struct {
	Type          string `json:"type"`
	Provider      string `json:"provider"`
	OrderID       *int   `json:"order_id"`
	OrderNo       string `json:"order_no"`
	BatchID       *int   `json:"batch_id"`
	BatchNo       string `json:"batch_no"`
	Message       string `json:"message"`
	Since         string `json:"since"`
	ImportIssueID *int   `json:"import_issue_id"`
}

// Issues handles GET /shipping-workbench/issues?limit=&offset=: a live, centralised list of what
// needs attention across all providers. Derived from the orders' current state (so an issue
// disappears the moment its cause is fixed), plus the open import issues (unmatched / conflicting
// rows). Oldest first.
func (h *ShippingWorkbenchHandler) Issues(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 5
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	set := loadAlertSettings(r.Context(), h.DB)
	const base = `
		WITH bo AS (
			SELECT o.id AS order_id, o.order_no, o.status, b.id AS batch_id, b.batch_no, b.provider,
			       sbo.create_result, COALESCE(sbo.last_error,'') AS last_error,
			       COALESCE(o.tracking_number,'') AS tracking, COALESCE(o.platform_order_no,'') AS platform,
			       COALESCE((SELECT MAX(l.created_at) FROM order_status_log l WHERE l.order_id = o.id AND l.status_to = o.status), o.created_at) AS since,
			       EXISTS (SELECT 1 FROM shipping_import_log il WHERE il.batch_id = b.id
			               AND il.kind IN ('711_validation','711_export','fm_result','hct_result')) AS results_imported
			FROM shipping_batch_orders sbo
			JOIN orders o ON o.id = sbo.order_id
			JOIN shipping_batches b ON b.id = sbo.batch_id
			WHERE o.status IN ('processing','ready_to_ship')
		), iss AS (
			SELECT 'create_failed' AS type, provider, order_id, order_no, batch_id, batch_no, last_error AS message, since, NULL::int AS import_issue_id FROM bo
			  WHERE status = 'processing' AND create_result = 'failed'
			UNION ALL
			SELECT 'pending_verification', provider, order_id, order_no, batch_id, batch_no, 'Not in the platform results - verify before retrying', since, NULL FROM bo
			  WHERE status = 'processing' AND create_result IS NULL AND results_imported
			UNION ALL
			SELECT 'missing_shipping_no', provider, order_id, order_no, batch_id, batch_no, 'Missing shipping number', since, NULL FROM bo
			  WHERE create_result = 'created' AND tracking = '' AND status IN ('processing','ready_to_ship')
			UNION ALL
			SELECT 'processing_too_long', provider, order_id, order_no, batch_id, batch_no, 'Processing for too long', since, NULL FROM bo
			  WHERE status = 'processing' AND since < now() - make_interval(secs => $1::float8 * 3600)
			UNION ALL
			SELECT 'ready_too_long', provider, order_id, order_no, batch_id, batch_no, 'Ready to Ship for too long', since, NULL FROM bo
			  WHERE status = 'ready_to_ship' AND since < now() - make_interval(secs => $2::float8 * 3600)
			UNION ALL
			SELECT 'import_' || i.issue, COALESCE(i.provider,''), i.order_id, COALESCE(o.order_no, i.ref), l.batch_id, COALESCE(b.batch_no,''),
			       i.issue || ': ' || i.ref, i.created_at, i.id
			FROM shipping_import_issues i
			JOIN shipping_import_log l ON l.id = i.import_id
			LEFT JOIN shipping_batches b ON b.id = l.batch_id
			LEFT JOIN orders o ON o.id = i.order_id
			WHERE i.resolved_at IS NULL
			  -- overlapping / repeated imports are normal: a row for an order that is in no batch or in
			  -- another batch stays in that batch's import history, it is not a global issue
			  AND i.issue NOT IN ('not_in_batch', 'other_batch')
		)`
	// One evaluation of the (large) CTE: the page and the total come from the same pass.
	rows, err := h.DB.Query(r.Context(), base+`
		SELECT type, provider, order_id, order_no, batch_id, batch_no, message, since, import_issue_id, COUNT(*) OVER() AS total
		FROM iss ORDER BY since ASC, order_id LIMIT $3 OFFSET $4`, set.ProcessingHours, set.ReadyHours, limit, offset)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load issues")
		return
	}
	defer rows.Close()
	items := []pendingIssue{}
	total := 0
	for rows.Next() {
		var it pendingIssue
		var since time.Time
		if err := rows.Scan(&it.Type, &it.Provider, &it.OrderID, &it.OrderNo, &it.BatchID, &it.BatchNo, &it.Message, &since, &it.ImportIssueID, &total); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to read issues")
			return
		}
		it.Since = since.Format(time.RFC3339)
		items = append(items, it)
	}
	if len(items) == 0 && offset > 0 {
		// a page past the end has no rows to carry the window count: count separately (rare)
		h.DB.QueryRow(r.Context(), base+` SELECT COUNT(*) FROM iss`, set.ProcessingHours, set.ReadyHours).Scan(&total)
	}
	respondJSON(w, http.StatusOK, map[string]any{"total": total, "items": items})
}

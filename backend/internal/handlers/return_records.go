package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appmw "ordermgmt/internal/middleware"
)

// ReturnRecordHandler is Return Management: the 3PL's return Excel is imported, every return is matched to its order and
// its items compared with the order's items. A clean return marks the order Returned; anything else waits in Pending
// Exceptions for a person. Marking an order Returned never touches stock (inventory is synchronised with the 3PL by hand).
type ReturnRecordHandler struct {
	DB *pgxpool.Pool
	// Notify, when set, is told about the exceptions an import created (the Telegram bot posts it to the global chat).
	Notify func(text string)
}

type returnQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ---- import ----

type returnImportRow struct {
	ReturnNo    string `json:"return_no"`
	Phone       string `json:"phone"`
	Name        string `json:"name"`
	Tracking    string `json:"tracking"`
	SKU         string `json:"sku"`
	ProductName string `json:"product_name"`
	Expected    int    `json:"expected"`
	Received    int    `json:"received"`
	CreatedAt   string `json:"created_at"`
}

type returnImportRequest struct {
	Rows []returnImportRow `json:"rows"`
}

type returnUnmatched struct {
	ReturnNo string `json:"return_no"`
	Phone    string `json:"phone"`
	Name     string `json:"name"`
	Reason   string `json:"reason"`
}

type returnImportResult struct {
	TotalReturns int               `json:"total_returns"`
	Returned     int               `json:"returned"`   // matched in full: order marked Returned
	Exceptions   int               `json:"exceptions"` // new Pending Exceptions
	Rechecked    int               `json:"rechecked"`  // unresolved exceptions checked again
	Skipped      int               `json:"skipped"`    // duplicates (already in Return History)
	Unmatched    []returnUnmatched `json:"unmatched"`
}

// findReturnOrders looks the return up: by Shipping No. first, then Platform Order No., then the internal order number;
// without a hit, by the returner's phone. Several orders sharing one merged shipment are one order set; any other
// ambiguity comes back as candidates (a person chooses).
func findReturnOrders(ctx context.Context, q returnQuerier, key, phone string) (ids []int, method string, candidates []int, err error) {
	key = strings.TrimSpace(key)
	for _, f := range []struct{ col, method string }{{"tracking_number", "shipping_no"}, {"platform_order_no", "platform_no"}, {"order_no", "order_no"}} {
		got, err := queryIDs(ctx, q, `SELECT id FROM orders WHERE upper(`+f.col+`) = upper($1) ORDER BY id`, key)
		if err != nil {
			return nil, "", nil, err
		}
		if len(got) > 0 {
			ids, method = got, f.method
			break
		}
	}
	if len(ids) == 0 {
		n := normPhone(phone)
		if n == "" {
			return nil, "", nil, nil
		}
		variants := []string{n}
		if strings.HasPrefix(n, "0") {
			variants = append(variants, "886"+n[1:], n[1:])
		}
		got, err := queryIDs(ctx, q, `
			SELECT o.id FROM orders o JOIN customers c ON c.id = o.customer_id
			WHERE o.status IN ('shipped','arrived','delivered','return')
			  AND regexp_replace(c.phone, '\D', '', 'g') = ANY($1)
			  AND NOT EXISTS (SELECT 1 FROM return_records rr WHERE o.id = ANY(rr.order_ids))
			ORDER BY o.id`, variants)
		if err != nil {
			return nil, "", nil, err
		}
		ids, method = got, "phone"
	}
	if len(ids) == 0 {
		return nil, "", nil, nil
	}
	expanded, err := expandShipmentGroups(ctx, q, ids)
	if err != nil {
		return nil, "", nil, err
	}
	// every merged shipment is one parcel, so it counts once however many of its orders matched
	var units int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(DISTINCT COALESCE('g' || m.group_id::text, 'o' || o.id::text))
		FROM orders o LEFT JOIN order_shipment_group_members m ON m.order_id = o.id WHERE o.id = ANY($1)`, expanded).Scan(&units); err != nil {
		return nil, "", nil, err
	}
	if units == 1 {
		return expanded, method, nil, nil
	}
	return nil, method, expanded, nil // a person chooses; a merged shipment's orders are listed together
}

func queryIDs(ctx context.Context, q returnQuerier, sql string, args ...any) ([]int, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// expandShipmentGroups adds the other orders of every merged shipment the orders belong to.
func expandShipmentGroups(ctx context.Context, q returnQuerier, ids []int) ([]int, error) {
	return queryIDs(ctx, q, `
		SELECT id FROM (
			SELECT unnest($1::int[]) AS id
			UNION SELECT m2.order_id FROM order_shipment_group_members m JOIN order_shipment_group_members m2 ON m2.group_id = m.group_id WHERE m.order_id = ANY($1)
		) x ORDER BY id`, ids)
}

// evaluateReturn works out why a return needs a person (none = every item matched an order that has shipped). The
// orders are locked while their status is read.
func evaluateReturn(ctx context.Context, q returnQuerier, orderIDs, candidates []int, lines []returnLine) (reasons []string, cmp []compareRow, err error) {
	if len(orderIDs) == 0 {
		if len(candidates) > 0 {
			reasons = append(reasons, "multiple_orders")
		}
		return reasons, []compareRow{}, nil
	}
	rows, err := q.Query(ctx, `SELECT status FROM orders WHERE id = ANY($1) ORDER BY id FOR UPDATE`, orderIDs)
	if err != nil {
		return nil, nil, err
	}
	notShipped := false
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if !shippedForReturn(st) {
			notShipped = true
		}
	}
	rows.Close()
	if notShipped {
		reasons = append(reasons, "not_shipped")
	}
	items, err := q.Query(ctx, `SELECT pv.sku, oi.qty FROM order_items oi JOIN product_variants pv ON pv.id = oi.variant_id WHERE oi.order_id = ANY($1)`, orderIDs)
	if err != nil {
		return nil, nil, err
	}
	var order []orderLine
	for items.Next() {
		var l orderLine
		if err := items.Scan(&l.SKU, &l.Qty); err != nil {
			items.Close()
			return nil, nil, err
		}
		order = append(order, l)
	}
	items.Close()
	cmp, ok := compareReturn(order, lines)
	if !ok {
		reasons = append(reasons, "item_mismatch")
	}
	return reasons, cmp, nil
}

// markOrdersReturned sets every shipped / delivered order to Returned (status and log only; no stock movement).
func markOrdersReturned(ctx context.Context, tx pgx.Tx, orderIDs []int, userID *int, returnNo string) error {
	for _, id := range orderIDs {
		var st string
		if err := tx.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1 FOR UPDATE`, id).Scan(&st); err != nil {
			return err
		}
		if st == "shipped" || st == "arrived" || st == "delivered" {
			if err := applyStatusChange(ctx, tx, id, st, "return", userID, "Return "+returnNo+" (3PL return)"); err != nil {
				return err
			}
		}
	}
	return nil
}

type returnGroup struct {
	no    string
	rows  []returnImportRow
	lines []returnLine
}

func groupReturnRows(rows []returnImportRow) []*returnGroup {
	var out []*returnGroup
	idx := map[string]*returnGroup{}
	for _, r := range rows {
		no := strings.TrimSpace(r.ReturnNo)
		if no == "" {
			continue
		}
		k := strings.ToUpper(no)
		g := idx[k]
		if g == nil {
			g = &returnGroup{no: no}
			idx[k] = g
			out = append(out, g)
		}
		g.rows = append(g.rows, r)
		g.lines = append(g.lines, returnLine{SKU: strings.TrimSpace(r.SKU), Name: strings.TrimSpace(r.ProductName), Expected: r.Expected, Received: r.Received})
	}
	return out
}

// Import reads the rows of the 3PL return Excel (parsed in the browser) and processes each return number in its own
// transaction, so one bad return never blocks the rest.
func (h *ReturnRecordHandler) Import(w http.ResponseWriter, r *http.Request) {
	var req returnImportRequest
	if err := decodeJSON(r, &req); err != nil || len(req.Rows) == 0 {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	claims := appmw.GetClaims(r)
	groups := groupReturnRows(req.Rows)
	if len(groups) == 0 {
		respondError(w, http.StatusBadRequest, "no return numbers found in the file")
		return
	}
	res := returnImportResult{Unmatched: []returnUnmatched{}}
	var newExceptions []string
	for _, g := range groups {
		res.TotalReturns++
		outcome, why, err := h.processReturn(r.Context(), claims.UserID, g)
		if err != nil {
			log.Printf("return import %s: %v", g.no, err)
			res.Unmatched = append(res.Unmatched, returnUnmatched{ReturnNo: g.no, Phone: g.rows[0].Phone, Name: g.rows[0].Name, Reason: "error"})
			continue
		}
		switch outcome {
		case "returned":
			res.Returned++
		case "exception":
			res.Exceptions++
			newExceptions = append(newExceptions, g.no)
		case "rechecked":
			res.Rechecked++
		case "rechecked_returned":
			res.Rechecked++
			res.Returned++
		case "skipped":
			res.Skipped++
		case "unmatched":
			res.Unmatched = append(res.Unmatched, returnUnmatched{ReturnNo: g.no, Phone: g.rows[0].Phone, Name: g.rows[0].Name, Reason: why})
		}
	}
	if res.Returned > 0 {
		invalidateOrderCaches()
	}
	if len(newExceptions) > 0 && h.Notify != nil {
		go h.Notify(fmt.Sprintf("Return Management: %d return(s) need review in Pending Exceptions after the latest Excel import (%s).", len(newExceptions), strings.Join(firstN(newExceptions, 10), ", ")))
	}
	respondJSON(w, http.StatusOK, res)
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), "...")
	}
	return s
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// processReturn returns returned / exception / rechecked / rechecked_returned / skipped / unmatched (why = the reason).
func (h *ReturnRecordHandler) processReturn(ctx context.Context, userID int, g *returnGroup) (outcome, why string, err error) {
	date := ""
	for _, r := range g.rows {
		if date = returnDate(r.CreatedAt); date != "" {
			break
		}
	}
	if date == "" {
		return "unmatched", "no_date", nil
	}
	first := g.rows[0]
	tracking := ""
	for _, r := range g.rows {
		if strings.TrimSpace(r.Tracking) != "" {
			tracking = strings.TrimSpace(r.Tracking)
			break
		}
	}

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	var exID int
	var exStatus string
	var exManual bool
	var exOrders, exCands []int
	var exMethod string
	exErr := tx.QueryRow(ctx, `SELECT id, status, manual_order, order_ids, candidate_order_ids, match_method FROM return_records WHERE upper(return_no) = upper($1) FOR UPDATE`, g.no).
		Scan(&exID, &exStatus, &exManual, &exOrders, &exCands, &exMethod)
	exists := exErr == nil
	if exErr != nil && !errors.Is(exErr, pgx.ErrNoRows) {
		return "", "", exErr
	}
	if exists && exStatus == "returned" {
		return "skipped", "", nil // a resolved return is never reopened
	}

	var ids, cands []int
	method := ""
	if exists && exManual {
		ids, cands, method = exOrders, exCands, exMethod // a person already chose the order
	} else if ids, method, cands, err = findReturnOrders(ctx, tx, g.no, first.Phone); err != nil {
		return "", "", err
	}
	if len(ids) == 0 && len(cands) == 0 {
		return "unmatched", "no_order", nil
	}
	reasons, cmp, err := evaluateReturn(ctx, tx, ids, cands, g.lines)
	if err != nil {
		return "", "", err
	}
	status, resolution := "exception", ""
	if len(reasons) == 0 {
		status, resolution = "returned", "auto"
		if err := markOrdersReturned(ctx, tx, ids, &userID, g.no); err != nil {
			return "", "", err
		}
	}
	if ids == nil {
		ids = []int{}
	}
	if cands == nil {
		cands = []int{}
	}
	if reasons == nil {
		reasons = []string{}
	}
	if exists {
		_, err = tx.Exec(ctx, `
			UPDATE return_records SET return_tracking=$2, return_date=$3::date, customer_name=$4, customer_phone=$5, order_ids=$6, candidate_order_ids=$7,
			       match_method=$8, status=$9, resolution=NULLIF($10,''), reasons=$11, lines=$12::jsonb, comparison=$13::jsonb,
			       resolved_at = CASE WHEN $14 THEN now() END, updated_at=now()
			WHERE id=$1`,
			exID, tracking, date, strings.TrimSpace(first.Name), strings.TrimSpace(first.Phone), ids, cands, method, status, resolution, reasons, jsonString(g.lines), jsonString(cmp), status == "returned")
	} else {
		tag, execErr := tx.Exec(ctx, `
			INSERT INTO return_records (return_no, return_tracking, return_date, customer_name, customer_phone, order_ids, candidate_order_ids, match_method,
			                            status, resolution, reasons, lines, comparison, resolved_at, imported_by)
			VALUES ($1,$2,$3::date,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12::jsonb,$13::jsonb, CASE WHEN $15 THEN now() END, $14)
			ON CONFLICT DO NOTHING`,
			g.no, tracking, date, strings.TrimSpace(first.Name), strings.TrimSpace(first.Phone), ids, cands, method, status, resolution, reasons, jsonString(g.lines), jsonString(cmp), userID, status == "returned")
		if execErr == nil && tag.RowsAffected() == 0 {
			return "skipped", "", nil // another import created it first
		}
		err = execErr
	}
	if err != nil {
		return "", "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	switch {
	case exists && status == "returned":
		return "rechecked_returned", "", nil
	case exists:
		return "rechecked", "", nil
	case status == "returned":
		return "returned", "", nil
	}
	return "exception", "", nil
}

// ---- views ----

type returnOrderView struct {
	ID              int    `json:"id"`
	OrderNo         string `json:"order_no"`
	Status          string `json:"status"`
	PlatformOrderNo string `json:"platform_order_no"`
	TrackingNumber  string `json:"tracking_number"`
	CustomerName    string `json:"customer_name"`
	CustomerPhone   string `json:"customer_phone"`
	PickupChainName string `json:"pickup_chain_name"`
	PickupStoreName string `json:"pickup_store_name"`
	SalesChannel    string `json:"sales_channel"`
	ItemQty         int    `json:"item_qty"`
	GroupID         int    `json:"group_id,omitempty"` // merged shipment the order belongs to
}

type returnRecordView struct {
	ID             int               `json:"id"`
	ReturnNo       string            `json:"return_no"`
	ReturnTracking string            `json:"return_tracking"`
	ReturnDate     string            `json:"return_date"`
	CustomerName   string            `json:"customer_name"`
	CustomerPhone  string            `json:"customer_phone"`
	Status         string            `json:"status"`
	Resolution     string            `json:"resolution"`
	Reasons        []string          `json:"reasons"`
	MatchMethod    string            `json:"match_method"`
	Note           string            `json:"note"`
	ResolvedAt     string            `json:"resolved_at"`
	ResolvedBy     string            `json:"resolved_by"`
	Orders         []returnOrderView `json:"orders"`
	Candidates     []returnOrderView `json:"candidates,omitempty"`
	Comparison     json.RawMessage   `json:"comparison,omitempty"`
	orderIDs       []int
	candidateIDs   []int
}

const returnRecordSelect = `
	SELECT rr.id, rr.return_no, rr.return_tracking, to_char(rr.return_date,'YYYY-MM-DD'), rr.customer_name, rr.customer_phone,
	       rr.status, COALESCE(rr.resolution,''), rr.reasons, rr.match_method, rr.note, rr.resolved_at, COALESCE(u.name,''),
	       rr.order_ids, rr.candidate_order_ids, rr.comparison
	FROM return_records rr LEFT JOIN users u ON u.id = rr.resolved_by`

func scanReturnRecord(row interface{ Scan(...any) error }) (returnRecordView, error) {
	var v returnRecordView
	var at *time.Time
	if err := row.Scan(&v.ID, &v.ReturnNo, &v.ReturnTracking, &v.ReturnDate, &v.CustomerName, &v.CustomerPhone, &v.Status, &v.Resolution,
		&v.Reasons, &v.MatchMethod, &v.Note, &at, &v.ResolvedBy, &v.orderIDs, &v.candidateIDs, &v.Comparison); err != nil {
		return v, err
	}
	if at != nil {
		v.ResolvedAt = at.UTC().Format(time.RFC3339)
	}
	if v.Reasons == nil {
		v.Reasons = []string{}
	}
	return v, nil
}

func loadReturnOrders(ctx context.Context, q returnQuerier, ids []int) (map[int]returnOrderView, error) {
	out := map[int]returnOrderView{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT o.id, o.order_no, o.status, COALESCE(o.platform_order_no,''), COALESCE(o.tracking_number,''), c.name, c.phone, COALESCE(pc.name,''),
		       COALESCE(o.pickup_store_name,''), o.sales_channel, COALESCE((SELECT SUM(oi.qty) FROM order_items oi WHERE oi.order_id = o.id),0),
		       COALESCE((SELECT gm.group_id FROM order_shipment_group_members gm WHERE gm.order_id = o.id LIMIT 1),0)
		FROM orders o JOIN customers c ON c.id = o.customer_id LEFT JOIN pickup_chains pc ON pc.id = o.pickup_chain_id
		WHERE o.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o returnOrderView
		if err := rows.Scan(&o.ID, &o.OrderNo, &o.Status, &o.PlatformOrderNo, &o.TrackingNumber, &o.CustomerName, &o.CustomerPhone, &o.PickupChainName, &o.PickupStoreName, &o.SalesChannel, &o.ItemQty, &o.GroupID); err != nil {
			return nil, err
		}
		out[o.ID] = o
	}
	return out, rows.Err()
}

func fillReturnOrders(ctx context.Context, q returnQuerier, views []returnRecordView, withCandidates bool) error {
	if withCandidates {
		// a merged shipment is always listed whole, also on returns saved before that was the rule
		for i := range views {
			if len(views[i].candidateIDs) > 0 {
				exp, err := expandShipmentGroups(ctx, q, views[i].candidateIDs)
				if err != nil {
					return err
				}
				views[i].candidateIDs = exp
			}
		}
	}
	var all []int
	for _, v := range views {
		all = append(all, v.orderIDs...)
		if withCandidates {
			all = append(all, v.candidateIDs...)
		}
	}
	m, err := loadReturnOrders(ctx, q, all)
	if err != nil {
		return err
	}
	for i := range views {
		views[i].Orders = []returnOrderView{}
		for _, id := range views[i].orderIDs {
			if o, ok := m[id]; ok {
				views[i].Orders = append(views[i].Orders, o)
			}
		}
		if withCandidates {
			for _, id := range views[i].candidateIDs {
				if o, ok := m[id]; ok {
					views[i].Candidates = append(views[i].Candidates, o)
				}
			}
		}
	}
	return nil
}

// returnFilter builds the WHERE clause. Pending Exceptions ignore the channel and date filters; a search looks through
// all history (the date filter only applies while the search box is empty, like the Orders list).
func returnFilter(q map[string]string, tab string) (string, []any) {
	args := []any{}
	add := func(a any) string { args = append(args, a); return "$" + strconv.Itoa(len(args)) }
	where := " WHERE 1=1"
	if tab == "history" {
		where += " AND rr.status = 'returned'"
		searching := strings.TrimSpace(q["q"]) != ""
		if from := q["date_from"]; from != "" && !searching {
			where += " AND rr.return_date >= " + add(from) + "::date"
		}
		if to := q["date_to"]; to != "" && !searching {
			where += " AND rr.return_date <= " + add(to) + "::date"
		}
		if ch := q["channel"]; ch == "live" || ch == "website" {
			where += " AND EXISTS (SELECT 1 FROM orders oc WHERE oc.id = ANY(rr.order_ids) AND oc.sales_channel = " + add(ch) + ")"
		}
	} else {
		where += " AND rr.status = 'exception'"
	}
	if s := strings.TrimSpace(q["q"]); s != "" {
		p := add(likePattern(s))
		where += " AND (rr.return_no ILIKE " + p + " OR rr.return_tracking ILIKE " + p + " OR rr.customer_phone ILIKE " + p + " OR rr.lines::text ILIKE " + p +
			" OR EXISTS (SELECT 1 FROM orders os JOIN customers cs ON cs.id = os.customer_id WHERE (os.id = ANY(rr.order_ids) OR os.id = ANY(rr.candidate_order_ids)) AND (" +
			"os.order_no ILIKE " + p + " OR COALESCE(os.platform_order_no,'') ILIKE " + p + " OR COALESCE(os.tracking_number,'') ILIKE " + p + " OR cs.phone ILIKE " + p +
			" OR EXISTS (SELECT 1 FROM order_items oi JOIN product_variants pv ON pv.id = oi.variant_id WHERE oi.order_id = os.id AND pv.sku ILIKE " + p + "))))"
	}
	return where, args
}

func queryMap(r *http.Request) map[string]string {
	m := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			m[k] = v[0]
		}
	}
	return m
}

// Summary feeds the two cards: Total Returns follows the channel and date filters, Pending Exceptions never does.
func (h *ReturnRecordHandler) Summary(w http.ResponseWriter, r *http.Request) {
	where, args := returnFilter(map[string]string{"channel": r.URL.Query().Get("channel"), "date_from": r.URL.Query().Get("date_from"), "date_to": r.URL.Query().Get("date_to")}, "history")
	var total, pending int
	if err := h.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM return_records rr`+where, args...).Scan(&total); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load returns")
		return
	}
	if err := h.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM return_records WHERE status='exception'`).Scan(&pending); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load returns")
		return
	}
	respondJSON(w, http.StatusOK, map[string]int{"total_returns": total, "pending_exceptions": pending})
}

// List answers tab=exceptions (default) or tab=history, paged.
func (h *ReturnRecordHandler) List(w http.ResponseWriter, r *http.Request) {
	tab := "exceptions"
	if r.URL.Query().Get("tab") == "history" {
		tab = "history"
	}
	where, args := returnFilter(queryMap(r), tab)
	var total int
	if err := h.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM return_records rr`+where, args...).Scan(&total); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load returns")
		return
	}
	pg := parsePage(r, 20, 100)
	args = append(args, pg.Size, pg.Offset)
	rows, err := h.DB.Query(r.Context(), returnRecordSelect+where+` ORDER BY rr.return_date DESC, rr.id DESC LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load returns")
		return
	}
	items := []returnRecordView{}
	for rows.Next() {
		v, err := scanReturnRecord(rows)
		if err != nil {
			rows.Close()
			respondError(w, http.StatusInternalServerError, "failed to load returns")
			return
		}
		v.Comparison = nil // the list does not carry the item comparison
		items = append(items, v)
	}
	rows.Close()
	if err := fillReturnOrders(r.Context(), h.DB, items, false); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load returns")
		return
	}
	respondJSON(w, http.StatusOK, pageResponse(items, total, pg))
}

func (h *ReturnRecordHandler) loadOne(ctx context.Context, q returnQuerier, id int) (returnRecordView, error) {
	v, err := scanReturnRecord(q.QueryRow(ctx, returnRecordSelect+` WHERE rr.id=$1`, id))
	if err != nil {
		return v, err
	}
	list := []returnRecordView{v}
	if err := fillReturnOrders(ctx, q, list, true); err != nil {
		return v, err
	}
	return list[0], nil
}

func (h *ReturnRecordHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	v, err := h.loadOne(r.Context(), h.DB, id)
	if errors.Is(err, pgx.ErrNoRows) {
		respondError(w, http.StatusNotFound, "return not found")
		return
	} else if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load return")
		return
	}
	respondJSON(w, http.StatusOK, v)
}

// ---- exception handling ----

// ChooseOrder lets staff pick the right order when several matched the returner's phone. The item comparison is redone
// against it; the return stays in Pending Exceptions until a person resolves it.
func (h *ReturnRecordHandler) ChooseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req struct {
		OrderID  int   `json:"order_id"`
		OrderIDs []int `json:"order_ids"`
	}
	if err != nil || decodeJSON(r, &req) != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	chosen := req.OrderIDs
	if req.OrderID != 0 {
		chosen = append(chosen, req.OrderID)
	}
	if len(chosen) == 0 {
		respondError(w, http.StatusBadRequest, "choose at least one order")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var status string
	var cands []int
	var linesJSON []byte
	if err := tx.QueryRow(ctx, `SELECT status, candidate_order_ids, lines FROM return_records WHERE id=$1 FOR UPDATE`, id).Scan(&status, &cands, &linesJSON); err != nil {
		respondError(w, http.StatusNotFound, "return not found")
		return
	}
	if status != "exception" {
		respondError(w, http.StatusConflict, "this return is already resolved")
		return
	}
	// the candidates plus the other orders of their merged shipments (returns saved before merged shipments were listed
	// together only hold the orders that matched the phone number)
	pool, err := expandShipmentGroups(ctx, tx, cands)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	for _, c := range chosen {
		if !slices.Contains(pool, c) {
			respondError(w, http.StatusBadRequest, "that order is not one of the matching orders")
			return
		}
	}
	var lines []returnLine
	_ = json.Unmarshal(linesJSON, &lines)
	// a merged shipment travels as one parcel: choosing one of its orders chooses them all
	ids, err := expandShipmentGroups(ctx, tx, chosen)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load order")
		return
	}
	reasons, cmp, err := evaluateReturn(ctx, tx, ids, nil, lines)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to compare items")
		return
	}
	if reasons == nil {
		reasons = []string{}
	}
	if _, err := tx.Exec(ctx, `UPDATE return_records SET order_ids=$2, manual_order=true, reasons=$3, comparison=$4::jsonb, updated_at=now() WHERE id=$1`,
		id, ids, reasons, jsonString(cmp)); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to save")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	v, err := h.loadOne(ctx, h.DB, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load return")
		return
	}
	respondJSON(w, http.StatusOK, v)
}

// Resolve marks the order(s) Returned and moves the return to Return History. The discrepancies stay as they were, with
// the note, the operator and the time. An order that has not shipped cannot be marked Returned.
func (h *ReturnRecordHandler) Resolve(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req struct {
		Note string `json:"note"`
	}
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
	var status, returnNo string
	var ids []int
	if err := tx.QueryRow(ctx, `SELECT status, return_no, order_ids FROM return_records WHERE id=$1 FOR UPDATE`, id).Scan(&status, &returnNo, &ids); err != nil {
		respondError(w, http.StatusNotFound, "return not found")
		return
	}
	if status != "exception" {
		respondError(w, http.StatusConflict, "this return is already resolved")
		return
	}
	if len(ids) == 0 {
		respondError(w, http.StatusConflict, "choose the matching order first")
		return
	}
	rows, err := tx.Query(ctx, `SELECT order_no, status FROM orders WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	var blocked []string
	for rows.Next() {
		var no, st string
		if err := rows.Scan(&no, &st); err != nil {
			rows.Close()
			respondError(w, http.StatusInternalServerError, "failed to load orders")
			return
		}
		if !shippedForReturn(st) {
			blocked = append(blocked, no+" ("+st+")")
		}
	}
	rows.Close()
	if len(blocked) > 0 {
		respondError(w, http.StatusConflict, "these orders have not shipped, so they cannot be marked Returned: "+strings.Join(blocked, ", "))
		return
	}
	if err := markOrdersReturned(ctx, tx, ids, &claims.UserID, returnNo); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the order status")
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE return_records SET status='returned', resolution='manual', note=$2, resolved_by=$3, resolved_at=now(), updated_at=now() WHERE id=$1`,
		id, strings.TrimSpace(req.Note), claims.UserID); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to save")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	invalidateOrderCaches()
	respondJSON(w, http.StatusOK, map[string]string{"status": "returned"})
}

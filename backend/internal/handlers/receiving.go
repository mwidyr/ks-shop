package handlers

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appmw "ordermgmt/internal/middleware"
)

// ReceivingHandler is the Receiving Workbench. Receiving is by Procurement Order: the TW tracking number only identifies
// the physical shipment, the PO is the basis for quantities and status. Confirming a PO inside a TW shipment records what
// arrived (a delivery batch, so FIFO and the stock movement are written as before): Incoming goes down, Actual Stock is
// left to the 3PL inventory import. It never returns procurement cost: only Order Number, tracking numbers, products and
// quantities, plus supplier / REQ for roles that may see procurement data.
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

// products.image_url was dropped in migration 010: the image is the first row of product_images.
const productImageSQL = `(SELECT pim.url FROM product_images pim WHERE pim.product_id = pr.id ORDER BY pim.sort_order, pim.id LIMIT 1)`

// packageReceivedSQL: a CN package whose TW shipment has a confirmed receiving of one of the orders it carries.
// cp = cn_packages alias.
func packageReceivedSQL(cp string) string {
	return `(` + cp + `.tw_shipment_id IS NOT NULL AND EXISTS (
		SELECT 1 FROM purchase_cn_packages x JOIN receiving_confirmations rc ON rc.purchase_id = x.purchase_id
		    AND rc.tw_shipment_id = ` + cp + `.tw_shipment_id AND rc.confirmed_at IS NOT NULL
		WHERE x.cn_package_id = ` + cp + `.id))`
}

const (
	twPending       = "pending"
	twInProgress    = "in_progress"
	twPendingExport = "pending_export"
	twCompleted     = "completed"
)

// ---- purchase-order view of the workbench (dashboard cards) ----

type twRef struct {
	ID     int    `json:"id"`
	Number string `json:"number"`
}

type receivingPO struct {
	ID           int     `json:"id"`
	PONumber     string  `json:"po_number"`
	OrderDate    string  `json:"order_date"`
	ReqNo        *string `json:"req_no,omitempty"`
	Supplier     *string `json:"supplier,omitempty"` // hidden from the 3PL
	Status       string  `json:"status"`             // in_progress | exception | completed
	Reshipment   bool    `json:"reshipment"`
	CNCount      int     `json:"cn_count"`
	MissingTW    int     `json:"missing_tw"`
	Unreceived   int     `json:"unreceived_packages"`
	OrderedQty   int     `json:"ordered_qty"`
	ReceivedQty  int     `json:"received_qty"`
	TWs          []twRef `json:"tws"`
	Unexported   bool    `json:"pending_export"`
	LastExported *string `json:"last_exported"` // Jakarta date
	open         bool
}

func (h *ReceivingHandler) loadPOs(ctx context.Context, withProcurement bool) ([]receivingPO, error) {
	rows, err := h.DB.Query(ctx, `
		SELECT p.id, p.po_number, p.order_date::text, p.status, p.reshipment_at IS NOT NULL, `+purchaseDisplayStatusSQL("p")+`,
		       (SELECT pq.requisition_no FROM purchase_requisition_suppliers prs
		        JOIN purchase_requisitions pq ON pq.id = prs.requisition_id WHERE prs.purchase_id = p.id LIMIT 1), s.name,
		       (SELECT COUNT(*) FROM purchase_cn_packages x WHERE x.purchase_id = p.id),
		       (SELECT COUNT(*) FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id
		        WHERE x.purchase_id = p.id AND cp.tw_shipment_id IS NULL),
		       (SELECT COUNT(*) FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id
		        WHERE x.purchase_id = p.id AND (cp.tw_shipment_id IS NULL OR NOT EXISTS (
		            SELECT 1 FROM receiving_confirmations rc WHERE rc.purchase_id = p.id AND rc.tw_shipment_id = cp.tw_shipment_id AND rc.confirmed_at IS NOT NULL))),
		       COALESCE((SELECT SUM(qty) FROM purchase_items WHERE purchase_id = p.id), 0),
		       COALESCE((SELECT SUM(COALESCE(received_qty,0)) FROM purchase_items WHERE purchase_id = p.id), 0),
		       EXISTS (SELECT 1 FROM receiving_confirmations rc WHERE rc.purchase_id = p.id AND rc.confirmed_at IS NOT NULL AND rc.exported_at IS NULL),
		       (SELECT MAX((rc.exported_at AT TIME ZONE 'Asia/Jakarta')::date)::text FROM receiving_confirmations rc
		        WHERE rc.purchase_id = p.id AND rc.exported_at IS NOT NULL)
		FROM purchases p JOIN suppliers s ON s.id = p.supplier_id
		WHERE p.status <> 'cancelled'
		ORDER BY p.created_at DESC, p.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []receivingPO
	idx := map[int]int{}
	for rows.Next() {
		var p receivingPO
		var status, supplier string
		if err := rows.Scan(&p.ID, &p.PONumber, &p.OrderDate, &status, &p.Reshipment, &p.Status, &p.ReqNo, &supplier, &p.CNCount, &p.MissingTW,
			&p.Unreceived, &p.OrderedQty, &p.ReceivedQty, &p.Unexported, &p.LastExported); err != nil {
			return nil, err
		}
		p.open = isOpenPurchaseStatus(status)
		p.TWs = []twRef{}
		if withProcurement {
			p.Supplier = &supplier
		} else {
			p.ReqNo = nil
		}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	tw, err := h.DB.Query(ctx, `
		SELECT DISTINCT x.purchase_id, t.id, t.tw_number FROM purchase_cn_packages x
		JOIN cn_packages cp ON cp.id = x.cn_package_id JOIN tw_shipments t ON t.id = cp.tw_shipment_id ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer tw.Close()
	for tw.Next() {
		var pid int
		var ref twRef
		if tw.Scan(&pid, &ref.ID, &ref.Number) == nil {
			if i, ok := idx[pid]; ok {
				out[i].TWs = append(out[i].TWs, ref)
			}
		}
	}
	return out, tw.Err()
}

// Dashboard cards - each counts Procurement Orders, never tracking numbers.
const (
	cardMissingCN        = "missing_cn"
	cardMissingTW        = "missing_tw"
	cardSplit            = "split_shipments"
	cardPendingReceiving = "pending_receiving"
	cardDiscrepancies    = "discrepancies"
	cardPendingExport    = "pending_export"
	cardHistory          = "history"
)

var receivingCards = []string{cardMissingCN, cardMissingTW, cardSplit, cardPendingReceiving, cardDiscrepancies, cardPendingExport, cardHistory}

// inCard: does the order belong under the card? from/to (Jakarta dates, inclusive) only apply to History.
func (p receivingPO) inCard(card, from, to string) bool {
	switch card {
	case cardMissingCN:
		return p.open && p.CNCount == 0
	case cardMissingTW:
		return p.open && p.CNCount > 0 && p.MissingTW > 0
	case cardSplit:
		return p.open && p.CNCount >= 2 && p.Unreceived > 0
	case cardPendingReceiving:
		return p.open && p.CNCount > 0 && p.MissingTW == 0 && p.Unreceived > 0
	case cardDiscrepancies:
		return p.Status == "exception"
	case cardPendingExport:
		return p.Unexported
	case cardHistory:
		return p.LastExported != nil && (from == "" || *p.LastExported >= from) && (to == "" || *p.LastExported <= to)
	}
	return false
}

// searchPOIDs: orders matching a global search - order number, REQ number, supplier, CN / TW tracking numbers, product
// code and SKU.
func (h *ReceivingHandler) searchPOIDs(ctx context.Context, q string) (map[int]bool, error) {
	rows, err := h.DB.Query(ctx, `
		SELECT p.id FROM purchases p JOIN suppliers s ON s.id = p.supplier_id
		WHERE p.po_number ILIKE $1 OR s.name ILIKE $1
		   OR EXISTS (SELECT 1 FROM purchase_requisition_suppliers prs JOIN purchase_requisitions pq ON pq.id = prs.requisition_id
		              WHERE prs.purchase_id = p.id AND pq.requisition_no ILIKE $1)
		   OR EXISTS (SELECT 1 FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id
		              LEFT JOIN tw_shipments t ON t.id = cp.tw_shipment_id
		              WHERE x.purchase_id = p.id AND (cp.cn_number ILIKE $1 OR t.tw_number ILIKE $1))
		   OR EXISTS (SELECT 1 FROM purchase_items pi JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
		              WHERE pi.purchase_id = p.id AND (pv.sku ILIKE $1 OR pr.sku ILIKE $1 OR COALESCE(pi.supplier_product_code,'') ILIKE $1 OR COALESCE(pr.vendor_sku,'') ILIKE $1))`, likePattern(q))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out, rows.Err()
}

// ---- TW view ----

type twRow struct {
	ID              int     `json:"id"`
	TWNumber        string  `json:"tw_number"`
	CNPackageCount  int     `json:"cn_package_count"`
	OrderCount      int     `json:"procurement_order_count"`
	ConfirmedOrders int     `json:"confirmed_orders"`
	ReceivedQty     int     `json:"received_qty"`
	Status          string  `json:"status"`
	ExportedAt      *string `json:"exported_at"`
}

func (h *ReceivingHandler) loadTWRows(ctx context.Context) ([]twRow, error) {
	rows, err := h.DB.Query(ctx, `
		WITH t AS (
			SELECT tw_shipment_id AS tw_id, COUNT(*) AS pkgs FROM cn_packages WHERE tw_shipment_id IS NOT NULL GROUP BY tw_shipment_id
		), po AS (
			SELECT cp.tw_shipment_id AS tw_id, x.purchase_id FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id
			WHERE cp.tw_shipment_id IS NOT NULL GROUP BY cp.tw_shipment_id, x.purchase_id
		), pc AS (
			SELECT po.tw_id, COUNT(*) AS orders,
			       COUNT(rc.id) FILTER (WHERE rc.confirmed_at IS NOT NULL) AS confirmed,
			       COUNT(rc.id) FILTER (WHERE rc.confirmed_at IS NULL) AS drafts,
			       COUNT(rc.id) FILTER (WHERE rc.confirmed_at IS NOT NULL AND rc.exported_at IS NULL) AS unexported,
			       COALESCE(SUM((SELECT SUM(i.qty) FROM receiving_confirmation_items i WHERE i.confirmation_id = rc.id)) FILTER (WHERE rc.confirmed_at IS NOT NULL), 0) AS received
			FROM po LEFT JOIN receiving_confirmations rc ON rc.purchase_id = po.purchase_id AND rc.tw_shipment_id = po.tw_id
			GROUP BY po.tw_id
		)
		SELECT tw.id, tw.tw_number, t.pkgs, pc.orders, pc.confirmed, pc.received::int,
		       CASE WHEN pc.confirmed = pc.orders AND pc.unexported = 0 THEN 'completed'
		            WHEN pc.confirmed = pc.orders THEN 'pending_export'
		            WHEN pc.confirmed > 0 OR pc.drafts > 0 THEN 'in_progress'
		            ELSE 'pending' END
		FROM tw_shipments tw JOIN t ON t.tw_id = tw.id JOIN pc ON pc.tw_id = tw.id
		ORDER BY tw.created_at DESC, tw.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []twRow{}
	for rows.Next() {
		var t twRow
		if err := rows.Scan(&t.ID, &t.TWNumber, &t.CNPackageCount, &t.OrderCount, &t.ConfirmedOrders, &t.ReceivedQty, &t.Status); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func jakartaDate(offsetDays int) string {
	return time.Now().UTC().Add(7*time.Hour).AddDate(0, 0, offsetDays).Format("2006-01-02")
}

// List handles GET /receiving?card=&q=&from=&to=.
// No card: the TW tracking number list (finished TW numbers stay out of it). A card replaces it with the Procurement
// Order list of that card. A search (q) ignores the card's filter and the date range and matches across everything; the
// view (TW list or PO list) still follows the card selection. History defaults to the last 30 days.
func (h *ReceivingHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qs := r.URL.Query()
	q := strings.TrimSpace(qs.Get("q"))
	card := qs.Get("card")
	from, to := qs.Get("from"), qs.Get("to")
	if from == "" && to == "" {
		from = jakartaDate(-30)
	}
	pos, err := h.loadPOs(ctx, h.canSeeProcurement(r))
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load receiving list")
		return
	}
	cards := map[string]int{}
	for _, c := range receivingCards {
		cards[c] = 0
	}
	defFrom := jakartaDate(-30)
	for _, p := range pos {
		for _, c := range receivingCards {
			if p.inCard(c, defFrom, "") {
				cards[c]++
			}
		}
	}
	var matched map[int]bool
	if q != "" {
		if matched, err = h.searchPOIDs(ctx, q); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to search")
			return
		}
	}

	if card != "" {
		list := []receivingPO{}
		for _, p := range pos {
			if q != "" {
				if !matched[p.ID] {
					continue
				}
			} else if !p.inCard(card, from, to) {
				continue
			}
			list = append(list, p)
		}
		respondJSON(w, http.StatusOK, map[string]any{"cards": cards, "view": "po", "rows": list})
		return
	}

	tws, err := h.loadTWRows(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load receiving list")
		return
	}
	list := []twRow{}
	if q == "" {
		for _, t := range tws {
			if t.Status != twCompleted {
				list = append(list, t)
			}
		}
	} else {
		hit := map[int]bool{}
		for _, p := range pos {
			if matched[p.ID] {
				for _, t := range p.TWs {
					hit[t.ID] = true
				}
			}
		}
		for _, t := range tws {
			if hit[t.ID] {
				list = append(list, t)
			}
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"cards": cards, "view": "tw", "rows": list})
}

// ---- TW detail: one section per Procurement Order ----

type receivingLine struct {
	ItemID       int     `json:"purchase_item_id"`
	ImageURL     *string `json:"image_url"`
	ProductCode  string  `json:"product_code"`
	SupplierCode string  `json:"supplier_code"`
	SKU          string  `json:"sku"`
	ProductName  string  `json:"product_name"`
	Color        string  `json:"color"`
	Size         string  `json:"size"`
	Ordered      int     `json:"ordered_qty"`
	Previous     int     `json:"previous_qty"` // received before this shipment
	Received     *int    `json:"received_qty"` // this shipment: draft or confirmed, null until typed
	Difference   *int    `json:"difference"`   // cumulative (previous + this) - ordered; null while nothing is typed
}

type receivingCN struct {
	ID       int    `json:"id"`
	CNNumber string `json:"cn_number"`
	TWNumber string `json:"tw_number"`
	InThisTW bool   `json:"in_this_tw"`
}

type receivingSection struct {
	PurchaseID   int             `json:"purchase_id"`
	PONumber     string          `json:"po_number"`
	OrderDate    string          `json:"order_date"`
	ReqNo        *string         `json:"req_no,omitempty"`
	Supplier     *string         `json:"supplier,omitempty"`
	Status       string          `json:"status"`
	Split        bool            `json:"split"`
	CNs          []receivingCN   `json:"cn_numbers"`
	ConfirmedAt  *string         `json:"confirmed_at"`
	ExportedAt   *string         `json:"exported_at"`
	Note         string          `json:"note"`
	Lines        []receivingLine `json:"lines"`
	confirmedRaw *time.Time
	confID       int
}

// Detail handles GET /receiving/{id}.
func (h *ReceivingHandler) Detail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := r.Context()
	see := h.canSeeProcurement(r)
	var tw twRow
	tws, err := h.loadTWRows(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load shipment")
		return
	}
	found := false
	for _, t := range tws {
		if t.ID == id {
			tw, found = t, true
		}
	}
	if !found {
		respondError(w, http.StatusNotFound, "shipment not found")
		return
	}
	h.DB.QueryRow(ctx, `SELECT exported_at::text FROM tw_shipments WHERE id=$1`, id).Scan(&tw.ExportedAt)

	secRows, err := h.DB.Query(ctx, `
		SELECT p.id, p.po_number, p.order_date::text, `+purchaseDisplayStatusSQL("p")+`, s.name,
		       (SELECT pq.requisition_no FROM purchase_requisition_suppliers prs
		        JOIN purchase_requisitions pq ON pq.id = prs.requisition_id WHERE prs.purchase_id = p.id LIMIT 1),
		       COALESCE(rc.id, 0), rc.confirmed_at, rc.exported_at::text, COALESCE(rc.note, '')
		FROM purchases p JOIN suppliers s ON s.id = p.supplier_id
		LEFT JOIN receiving_confirmations rc ON rc.purchase_id = p.id AND rc.tw_shipment_id = $1
		WHERE p.id IN (SELECT x.purchase_id FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id WHERE cp.tw_shipment_id = $1)
		ORDER BY p.po_number`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load orders")
		return
	}
	var sections []*receivingSection
	byPO := map[int]*receivingSection{}
	var ids []int
	for secRows.Next() {
		sec := &receivingSection{CNs: []receivingCN{}, Lines: []receivingLine{}}
		var supplier string
		if err := secRows.Scan(&sec.PurchaseID, &sec.PONumber, &sec.OrderDate, &sec.Status, &supplier, &sec.ReqNo, &sec.confID, &sec.confirmedRaw, &sec.ExportedAt, &sec.Note); err != nil {
			secRows.Close()
			respondError(w, http.StatusInternalServerError, "failed to load orders")
			return
		}
		if sec.confirmedRaw != nil {
			s := sec.confirmedRaw.Format(time.RFC3339)
			sec.ConfirmedAt = &s
		}
		if see {
			sec.Supplier = &supplier
		} else {
			sec.ReqNo = nil
		}
		sections = append(sections, sec)
		byPO[sec.PurchaseID] = sec
		ids = append(ids, sec.PurchaseID)
	}
	secRows.Close()

	if len(ids) > 0 {
		cnRows, err := h.DB.Query(ctx, `
			SELECT x.purchase_id, cp.id, cp.cn_number, COALESCE(t.tw_number,''), COALESCE(cp.tw_shipment_id = $2, false)
			FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id LEFT JOIN tw_shipments t ON t.id = cp.tw_shipment_id
			WHERE x.purchase_id = ANY($1) ORDER BY cp.id`, ids, id)
		if err == nil {
			for cnRows.Next() {
				var pid int
				var c receivingCN
				if cnRows.Scan(&pid, &c.ID, &c.CNNumber, &c.TWNumber, &c.InThisTW) == nil {
					byPO[pid].CNs = append(byPO[pid].CNs, c)
				}
			}
			cnRows.Close()
		}
		for _, sec := range sections {
			sec.Split = len(sec.CNs) >= 2
		}

		// quantities already received through confirmed shipments (to take "previous" off the cumulative received_qty)
		type confQty struct {
			at  time.Time
			qty int
		}
		confByItem := map[int][]confQty{}
		cqRows, err := h.DB.Query(ctx, `
			SELECT i.purchase_item_id, rc.confirmed_at, i.qty FROM receiving_confirmation_items i
			JOIN receiving_confirmations rc ON rc.id = i.confirmation_id
			JOIN purchase_items pi ON pi.id = i.purchase_item_id
			WHERE pi.purchase_id = ANY($1) AND rc.confirmed_at IS NOT NULL`, ids)
		if err == nil {
			for cqRows.Next() {
				var itemID int
				var c confQty
				if cqRows.Scan(&itemID, &c.at, &c.qty) == nil {
					confByItem[itemID] = append(confByItem[itemID], c)
				}
			}
			cqRows.Close()
		}
		thisQty := map[int]int{} // purchase_item_id -> qty of this TW's confirmation (draft or confirmed)
		tqRows, err := h.DB.Query(ctx, `
			SELECT i.purchase_item_id, i.qty FROM receiving_confirmation_items i
			JOIN receiving_confirmations rc ON rc.id = i.confirmation_id WHERE rc.tw_shipment_id = $1`, id)
		if err == nil {
			for tqRows.Next() {
				var itemID, q int
				if tqRows.Scan(&itemID, &q) == nil {
					thisQty[itemID] = q
				}
			}
			tqRows.Close()
		}

		lineRows, err := h.DB.Query(ctx, `
			SELECT pi.purchase_id, pi.id, `+productImageSQL+`, COALESCE(pr.sku,''), COALESCE(NULLIF(pi.supplier_product_code,''), NULLIF(pr.vendor_sku,''), ''), pv.sku,
			       `+productNameSQL(r, "pr")+`, COALESCE(pv.color,''), COALESCE(pv.size,''), pi.qty, COALESCE(pi.received_qty,0)
			FROM purchase_items pi JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
			WHERE pi.purchase_id = ANY($1) ORDER BY pi.purchase_id, pi.id`, ids)
		if err != nil {
			log.Printf("receiving workbench tw=%d: load order lines: %v", id, err)
			respondError(w, http.StatusInternalServerError, "failed to load order lines")
			return
		}
		for lineRows.Next() {
			var pid, total int
			var l receivingLine
			if err := lineRows.Scan(&pid, &l.ItemID, &l.ImageURL, &l.ProductCode, &l.SupplierCode, &l.SKU, &l.ProductName, &l.Color, &l.Size, &l.Ordered, &total); err != nil {
				lineRows.Close()
				log.Printf("receiving workbench tw=%d: scan order line: %v", id, err)
				respondError(w, http.StatusInternalServerError, "failed to load order lines")
				return
			}
			sec := byPO[pid]
			l.Previous = total
			if sec.confirmedRaw != nil {
				for _, c := range confByItem[l.ItemID] {
					if !c.at.Before(*sec.confirmedRaw) {
						l.Previous -= c.qty
					}
				}
				l.Previous = max(l.Previous, 0)
			}
			if q, ok := thisQty[l.ItemID]; ok && sec.confID != 0 {
				qq := q
				l.Received = &qq
			}
			if l.Received != nil {
				d := l.Previous + *l.Received - l.Ordered
				l.Difference = &d
			}
			sec.Lines = append(sec.Lines, l)
		}
		lineRows.Close()
	}
	respondJSON(w, http.StatusOK, map[string]any{"shipment": tw, "sections": sections, "can_see_procurement": see})
}

// ---- receiving a Procurement Order inside a TW shipment ----

type receivingItemInput struct {
	PurchaseItemID int  `json:"purchase_item_id"`
	Qty            *int `json:"qty"`
}

type receivingRequest struct {
	Items []receivingItemInput `json:"items"`
	Note  string               `json:"note"`
}

// saveReceivingTx writes the draft (or the final quantities) of the order's confirmation in this TW shipment. The
// confirmation row is locked and returned. msg is a user-facing refusal.
func (h *ReceivingHandler) saveReceivingTx(ctx context.Context, tx pgx.Tx, twID, purchaseID int, req receivingRequest) (confID int, msg string, err error) {
	var status string
	if err = tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 FOR UPDATE`, purchaseID).Scan(&status); err != nil {
		return 0, "Procurement Order not found", nil
	}
	if !isOpenPurchaseStatus(status) {
		return 0, fmt.Sprintf("this Procurement Order is %s - it cannot receive goods", status), nil
	}
	var carried bool
	if err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM purchase_cn_packages x JOIN cn_packages cp ON cp.id = x.cn_package_id
		               WHERE x.purchase_id=$1 AND cp.tw_shipment_id=$2)`, purchaseID, twID).Scan(&carried); err != nil {
		return 0, "", err
	}
	if !carried {
		return 0, "this Procurement Order has no CN package in this TW shipment", nil
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO receiving_confirmations (purchase_id, tw_shipment_id) VALUES ($1,$2) ON CONFLICT (purchase_id, tw_shipment_id) DO NOTHING`, purchaseID, twID); err != nil {
		return 0, "", err
	}
	var confirmed bool
	if err = tx.QueryRow(ctx, `
		SELECT id, confirmed_at IS NOT NULL FROM receiving_confirmations WHERE purchase_id=$1 AND tw_shipment_id=$2 FOR UPDATE`, purchaseID, twID).Scan(&confID, &confirmed); err != nil {
		return 0, "", err
	}
	if confirmed {
		return 0, "receiving of this order is already confirmed for this TW shipment", nil
	}
	valid := map[int]bool{}
	rows, err := tx.Query(ctx, `SELECT id FROM purchase_items WHERE purchase_id=$1`, purchaseID)
	if err != nil {
		return 0, "", err
	}
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			valid[id] = true
		}
	}
	rows.Close()
	if _, err = tx.Exec(ctx, `DELETE FROM receiving_confirmation_items WHERE confirmation_id=$1`, confID); err != nil {
		return 0, "", err
	}
	for _, it := range req.Items {
		if it.Qty == nil {
			continue
		}
		if !valid[it.PurchaseItemID] || *it.Qty < 0 {
			return 0, "invalid quantity", nil
		}
		if _, err = tx.Exec(ctx, `INSERT INTO receiving_confirmation_items (confirmation_id, purchase_item_id, qty) VALUES ($1,$2,$3)
			ON CONFLICT (confirmation_id, purchase_item_id) DO UPDATE SET qty = EXCLUDED.qty`, confID, it.PurchaseItemID, *it.Qty); err != nil {
			return 0, "", err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE receiving_confirmations SET note=$2 WHERE id=$1`, confID, strings.TrimSpace(req.Note)); err != nil {
		return 0, "", err
	}
	return confID, "", nil
}

func receivingIDs(r *http.Request) (twID, purchaseID int, ok bool) {
	a, e1 := strconv.Atoi(chi.URLParam(r, "id"))
	b, e2 := strconv.Atoi(chi.URLParam(r, "purchaseId"))
	return a, b, e1 == nil && e2 == nil
}

// SaveReceiving handles POST /receiving/{id}/purchases/{purchaseId}/save: keeps the typed quantities and note as a draft.
func (h *ReceivingHandler) SaveReceiving(w http.ResponseWriter, r *http.Request) {
	twID, pid, ok := receivingIDs(r)
	var req receivingRequest
	if !ok || decodeJSON(r, &req) != nil {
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
	if _, msg, err := h.saveReceivingTx(ctx, tx, twID, pid, req); err != nil || msg != "" {
		syncFailed(w, msg, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

// ConfirmReceiving handles POST /receiving/{id}/purchases/{purchaseId}/confirm. Each line with a quantity becomes an
// actual receiving record (delivery batch -> Incoming down, FIFO layer, stock movement). A difference to the order never
// blocks it, nor the WMS export: when every CN package of the order is in and the cumulative quantity differs from the
// order, the order becomes an Exception (shortage or overage); a short shipment of a split order simply stays In Progress.
func (h *ReceivingHandler) ConfirmReceiving(w http.ResponseWriter, r *http.Request) {
	twID, pid, ok := receivingIDs(r)
	var req receivingRequest
	if !ok || decodeJSON(r, &req) != nil {
		respondError(w, http.StatusBadRequest, "invalid request")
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
	confID, msg, err := h.saveReceivingTx(ctx, tx, twID, pid, req)
	if err != nil || msg != "" {
		syncFailed(w, msg, err)
		return
	}
	rows, err := tx.Query(ctx, `SELECT purchase_item_id, qty FROM receiving_confirmation_items WHERE confirmation_id=$1 AND qty > 0 ORDER BY purchase_item_id`, confID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load the receiving")
		return
	}
	type line struct{ itemID, qty int }
	var lines []line
	for rows.Next() {
		var l line
		if rows.Scan(&l.itemID, &l.qty) == nil {
			lines = append(lines, l)
		}
	}
	rows.Close()
	for _, l := range lines {
		var batchID int
		if err := tx.QueryRow(ctx, `
			INSERT INTO purchase_item_batches (purchase_item_id, batch_no, planned_qty)
			SELECT $1, COALESCE(MAX(batch_no), 0) + 1, $2 FROM purchase_item_batches WHERE purchase_item_id=$1
			RETURNING id`, l.itemID, l.qty).Scan(&batchID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to record the receipt")
			return
		}
		if m := confirmBatchCoreTx(ctx, tx, batchID, l.qty, claims.UserID, true); m != "" {
			respondError(w, http.StatusConflict, m)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE receiving_confirmation_items SET batch_id=$1 WHERE confirmation_id=$2 AND purchase_item_id=$3`, batchID, confID, l.itemID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to record the receipt")
			return
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE receiving_confirmations SET confirmed_at=now(), confirmed_by=$2 WHERE id=$1`, confID, claims.UserID); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to confirm the receiving")
		return
	}
	if err := finishPurchaseIfDoneTx(ctx, tx, pid); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the Procurement Order")
		return
	}
	logActivity(ctx, tx, "purchase", pid, "receiving_confirmed", &claims.UserID, fmt.Sprintf("TW shipment #%d", twID))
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

// ---- WMS export (TW level or one PO), over the same confirmation records ----

type exportRow struct {
	OrderNumber string `json:"order_number"`
	ProductCode string `json:"product_code"`
	SKU         string `json:"sku"`
	ProductName string `json:"product_name"`
	Color       string `json:"color"`
	Size        string `json:"size"`
	Qty         int    `json:"qty"`
}

// ExportRows handles GET /receiving/{id}/export[?purchase_id=]: the WMS inbound (進貨單) lines of the confirmed and
// not yet exported receiving under the TW number, or of one order only. The response lists the confirmations it covers;
// MarkExported records exactly those, so a TW-level and a PO-level export can never export the same quantity twice.
// Cost is never part of it.
func (h *ReceivingHandler) ExportRows(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	pid, _ := strconv.Atoi(r.URL.Query().Get("purchase_id"))
	ctx := r.Context()
	var twNumber string
	if err := h.DB.QueryRow(ctx, `SELECT tw_number FROM tw_shipments WHERE id=$1`, id).Scan(&twNumber); err != nil {
		respondError(w, http.StatusNotFound, "shipment not found")
		return
	}
	confRows, err := h.DB.Query(ctx, `
		SELECT id FROM receiving_confirmations
		WHERE tw_shipment_id=$1 AND confirmed_at IS NOT NULL AND exported_at IS NULL AND ($2 = 0 OR purchase_id = $2) ORDER BY id`, id, pid)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to build the export")
		return
	}
	confIDs := []int{}
	for confRows.Next() {
		var c int
		if confRows.Scan(&c) == nil {
			confIDs = append(confIDs, c)
		}
	}
	confRows.Close()
	if len(confIDs) == 0 {
		respondError(w, http.StatusConflict, "nothing confirmed is waiting to be exported")
		return
	}
	rows, err := h.DB.Query(ctx, `
		SELECT pu.po_number, COALESCE(pr.sku,''), pv.sku, `+chineseNameSQL("pr")+`, COALESCE(pv.color,''), COALESCE(pv.size,''), i.qty
		FROM receiving_confirmation_items i
		JOIN purchase_items pi ON pi.id = i.purchase_item_id JOIN purchases pu ON pu.id = pi.purchase_id
		JOIN product_variants pv ON pv.id = pi.variant_id JOIN products pr ON pr.id = pv.product_id
		WHERE i.confirmation_id = ANY($1) AND i.qty > 0 ORDER BY pu.po_number, pv.sku`, confIDs)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to build the export")
		return
	}
	defer rows.Close()
	out := []exportRow{}
	for rows.Next() {
		var e exportRow
		if rows.Scan(&e.OrderNumber, &e.ProductCode, &e.SKU, &e.ProductName, &e.Color, &e.Size, &e.Qty) == nil {
			out = append(out, e)
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"tw_number": twNumber, "confirmation_ids": confIDs, "rows": out})
}

type markExportedRequest struct {
	ConfirmationIDs []int `json:"confirmation_ids"`
}

// MarkExported handles POST /receiving/{id}/exported: records the downloaded confirmations as exported.
func (h *ReceivingHandler) MarkExported(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req markExportedRequest
	if err != nil || decodeJSON(r, &req) != nil || len(req.ConfirmationIDs) == 0 {
		respondError(w, http.StatusBadRequest, "invalid request")
		return
	}
	claims := appmw.GetClaims(r)
	ct, err := h.DB.Exec(r.Context(), `
		UPDATE receiving_confirmations SET exported_at=now(), exported_by=$3
		WHERE tw_shipment_id=$1 AND id = ANY($2) AND confirmed_at IS NOT NULL AND exported_at IS NULL`, id, req.ConfirmationIDs, claims.UserID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to record the export")
		return
	}
	h.DB.Exec(r.Context(), `
		UPDATE tw_shipments t SET exported_at=now(), exported_by=$2 WHERE t.id=$1 AND t.exported_at IS NULL AND NOT EXISTS (
		    SELECT 1 FROM receiving_confirmations rc WHERE rc.tw_shipment_id=t.id AND (rc.confirmed_at IS NULL OR rc.exported_at IS NULL))`, id, claims.UserID)
	respondJSON(w, http.StatusOK, map[string]int64{"recorded": ct.RowsAffected()})
}

// ---- Exception Handling (Procurement Order page) ----

func (h *ReceivingHandler) lockException(ctx context.Context, tx pgx.Tx, id int) (msg string) {
	var display string
	if err := tx.QueryRow(ctx, `SELECT `+purchaseDisplayStatusSQL("p")+` FROM purchases p WHERE p.id=$1 FOR UPDATE`, id).Scan(&display); err != nil {
		return "Procurement Order not found"
	}
	if display != "exception" {
		return "this Procurement Order is not in Exception Handling"
	}
	return ""
}

// SupplierReshipment handles POST /purchases/{id}/supplier-reshipment: parks the exception in the Pending Reshipment tab
// (record keeping - the order keeps its Exception Handling status until it is closed).
func (h *ReceivingHandler) SupplierReshipment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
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
	if msg := h.lockException(ctx, tx, id); msg != "" {
		respondError(w, http.StatusConflict, msg)
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE purchases SET reshipment_at=COALESCE(reshipment_at, now()) WHERE id=$1`, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the order")
		return
	}
	logActivity(ctx, tx, "purchase", id, "supplier_reshipment", &claims.UserID, "")
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// CloseOrder handles POST /purchases/{id}/close-order: completes an Exception order. A shortage is closed (taken out of
// Incoming); the ordered quantity, received quantity and difference stay as they are.
func (h *ReceivingHandler) CloseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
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
	if msg := h.lockException(ctx, tx, id); msg != "" {
		respondError(w, http.StatusConflict, msg)
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT id, variant_id, GREATEST(qty - COALESCE(received_qty,0) - closed_qty, 0) FROM purchase_items WHERE purchase_id=$1`, id)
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
		tx.Exec(ctx, `INSERT INTO purchase_change_log (purchase_id, field_name, old_value, new_value, changed_by, reason) VALUES ($1,'closed_qty','0',$2,$3,'order closed with a shortage')`,
			id, strconv.Itoa(l.remaining), claims.UserID)
		closed += l.remaining
	}
	if _, err := tx.Exec(ctx, `UPDATE purchases SET status='received', received_at=COALESCE(received_at, now()), exception_closed_at=now() WHERE id=$1`, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to close the order")
		return
	}
	if err := finishPurchaseIfDoneTx(ctx, tx, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the Purchase Requisition")
		return
	}
	logActivity(ctx, tx, "purchase", id, "order_closed", &claims.UserID, fmt.Sprintf("%d units short", closed))
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]int{"closed_qty": closed})
}

func appendUniqueStr(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// ReopenReceiving handles POST /receiving/{id}/purchases/{purchaseId}/reopen (super_user): undoes a Confirm that has not been
// exported to the WMS yet, so the quantities can be typed again (e.g. the 3PL confirmed with only one SKU filled in). It
// reverses what Confirm recorded - the delivery batch, Incoming, the FIFO cost layer and the order line's received qty - and
// puts the confirmation back to a draft that keeps the typed quantities (a Completed order is open again). Refused once
// exported, when the order is Cancelled or was closed with an exception, or when a FIFO layer of the receipt was already
// used by an order.
func (h *ReceivingHandler) ReopenReceiving(w http.ResponseWriter, r *http.Request) {
	twID, pid, ok := receivingIDs(r)
	if !ok {
		respondError(w, http.StatusBadRequest, "invalid request")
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
	if msg := reopenReceivingTx(ctx, tx, twID, pid, claims.UserID); msg != "" {
		syncFailed(w, msg, nil)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "reopened"})
}

// reopenReceivingTx does the work of ReopenReceiving; a non-empty msg is the user-facing refusal (the caller rolls back).
func reopenReceivingTx(ctx context.Context, tx pgx.Tx, twID, pid, userID int) string {
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 FOR UPDATE`, pid).Scan(&status); err != nil {
		return "Procurement Order not found"
	}
	if !isOpenPurchaseStatus(status) && status != "received" {
		return fmt.Sprintf("this Procurement Order is %s - its receiving can no longer be reopened", status)
	}
	if status == "received" {
		// Completed by receiving: fine. Completed by Close Order (a shortage was written off) is not reversible here.
		var closed int
		tx.QueryRow(ctx, `SELECT COALESCE(SUM(closed_qty),0) FROM purchase_items WHERE purchase_id=$1`, pid).Scan(&closed)
		if closed > 0 {
			return "this Procurement Order was closed with an exception - its receiving can no longer be reopened"
		}
	}
	var confID int
	var confirmedAt *time.Time
	var exportedAt *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT id, confirmed_at, exported_at FROM receiving_confirmations WHERE purchase_id=$1 AND tw_shipment_id=$2 FOR UPDATE`, pid, twID).
		Scan(&confID, &confirmedAt, &exportedAt); err != nil {
		return "no receiving record for this order in this TW shipment"
	}
	if confirmedAt == nil {
		return "this receiving is not confirmed - nothing to reopen"
	}
	if exportedAt != nil {
		return "this receiving was already exported to the WMS and is locked"
	}
	type line struct {
		itemID, itemQty, variantID, qty int
		batchID                         *int
		sku                             string
	}
	rows, err := tx.Query(ctx, `
		SELECT i.purchase_item_id, pi.qty, pi.variant_id, i.qty, i.batch_id, pv.sku
		FROM receiving_confirmation_items i
		JOIN purchase_items pi ON pi.id = i.purchase_item_id JOIN product_variants pv ON pv.id = pi.variant_id
		WHERE i.confirmation_id=$1 AND i.qty > 0 ORDER BY i.purchase_item_id`, confID)
	if err != nil {
		return "failed to load the receiving"
	}
	var lines []line
	for rows.Next() {
		var l line
		if rows.Scan(&l.itemID, &l.itemQty, &l.variantID, &l.qty, &l.batchID, &l.sku) == nil {
			lines = append(lines, l)
		}
	}
	rows.Close()
	receivedTo := "available_stock"
	if actualFrom3PL() {
		receivedTo = "(received)"
	}
	for _, l := range lines {
		batchID := 0
		if l.batchID != nil {
			batchID = *l.batchID
		} else if err := tx.QueryRow(ctx, `
			SELECT id FROM purchase_item_batches
			WHERE purchase_item_id=$1 AND is_received AND received_at=$2 AND received_qty=$3 ORDER BY id DESC LIMIT 1`,
			l.itemID, *confirmedAt, l.qty).Scan(&batchID); err != nil {
			return "cannot find the receipt record of " + l.sku + " - it cannot be reopened automatically"
		}
		var receivedAt time.Time
		if err := tx.QueryRow(ctx, `SELECT received_at FROM purchase_item_batches WHERE id=$1 FOR UPDATE`, batchID).Scan(&receivedAt); err != nil {
			return "cannot find the receipt record of " + l.sku + " - it cannot be reopened automatically"
		}
		var layerID int64
		var qtyIn, qtyRemaining int
		switch err := tx.QueryRow(ctx, `SELECT id, qty_in, qty_remaining FROM cost_layers WHERE purchase_item_batch_id=$1 FOR UPDATE`, batchID).Scan(&layerID, &qtyIn, &qtyRemaining); {
		case err == nil:
			if qtyRemaining < qtyIn {
				return "units of " + l.sku + " from this receipt were already used by orders (FIFO cost) - it cannot be reopened"
			}
			if _, err := tx.Exec(ctx, `DELETE FROM cost_layers WHERE id=$1`, layerID); err != nil {
				return "failed to remove the FIFO cost layer"
			}
		case err != pgx.ErrNoRows:
			return "failed to read the FIFO cost layer"
		}
		// Confirm lowered Incoming only by what was still outstanding on the line at that time (see confirmBatchCoreTx).
		var before int
		tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(received_qty),0) FROM purchase_item_batches
			WHERE purchase_item_id=$1 AND is_received AND id<>$2 AND (received_at < $3 OR (received_at = $3 AND id < $2))`,
			l.itemID, batchID, receivedAt).Scan(&before)
		restore := l.qty
		if remaining := l.itemQty - before; l.qty > remaining {
			restore = max(remaining, 0)
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_buckets SET incoming_stock = incoming_stock + $1 WHERE variant_id=$2`, restore, l.variantID); err != nil {
			return "failed to restore Incoming stock"
		}
		if err := adjustActualTx(ctx, tx, l.variantID, -l.qty); err != nil {
			return "failed to restore stock"
		}
		if _, err := tx.Exec(ctx, `DELETE FROM purchase_item_batches WHERE id=$1`, batchID); err != nil {
			return "failed to remove the receipt record"
		}
		if _, err := tx.Exec(ctx, `
			UPDATE purchase_items SET received_qty = (SELECT COALESCE(SUM(received_qty),0) FROM purchase_item_batches WHERE purchase_item_id=$1 AND is_received) WHERE id=$1`, l.itemID); err != nil {
			return "failed to update the received qty"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO stock_movements (variant_id, bucket_from, bucket_to, qty, event_type, user_id, note)
			VALUES ($1,$5,'incoming_stock',$2,'purchase_receipt_reopened',$3,$4)`,
			l.variantID, l.qty, userID, fmt.Sprintf("purchase #%d receiving reopened (TW shipment #%d)", pid, twID), receivedTo); err != nil {
			return "failed to record the stock movement"
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE receiving_confirmations SET confirmed_at=NULL, confirmed_by=NULL WHERE id=$1`, confID); err != nil {
		return "failed to reopen the receiving"
	}
	var anyReceived bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM purchase_items WHERE purchase_id=$1 AND COALESCE(received_qty,0) > 0)`, pid).Scan(&anyReceived); err != nil {
		return "failed to update the Procurement Order"
	}
	// The order goes back to where receiving stood: some goods in, or none (it was Completed or Partially Received).
	if status == "received" || status == "partially_received" {
		back := "ordered"
		if anyReceived {
			back = "partially_received"
		}
		if _, err := tx.Exec(ctx, `UPDATE purchases SET status=$2, received_at=NULL WHERE id=$1`, pid, back); err != nil {
			return "failed to update the Procurement Order"
		}
	}
	// A Purchase Requisition completed by this order's receiving is open again.
	if _, err := tx.Exec(ctx, `
		UPDATE purchase_requisitions pq SET status='order', completed_at=NULL
		WHERE pq.status='completed' AND pq.id = (SELECT requisition_id FROM purchase_requisition_suppliers WHERE purchase_id=$1 LIMIT 1)`, pid); err != nil {
		return "failed to update the Purchase Requisition"
	}
	logActivity(ctx, tx, "purchase", pid, "receiving_reopened", &userID, fmt.Sprintf("TW shipment #%d", twID))
	return ""
}

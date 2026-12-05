package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	appmw "ordermgmt/internal/middleware"
)

// Tracking numbers are text everywhere: trimmed, never parsed as numbers (a 19-digit 1688 order number or a 10-digit
// TW number must survive Excel untouched).
func cleanTracking(s string) string { return strings.TrimSpace(s) }

type importCNRow struct {
	OrderNumber string `json:"order_number"`
	CNNumber    string `json:"cn_number"`
}

type importCNRequest struct {
	Rows []importCNRow `json:"rows"`
}

type trackingImportWarning struct {
	Kind   string `json:"kind"`
	Order  string `json:"order_number,omitempty"`
	CN     string `json:"cn_number,omitempty"`
	TW     string `json:"tw_number,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type trackingImportSummary struct {
	Matched    int                     `json:"matched"`    // tracking numbers newly attached
	Duplicates int                     `json:"duplicates"` // already there, skipped without touching them
	Warnings   []trackingImportWarning `json:"warnings"`
}

// linkPackageToPurchaseTx attaches a CN package to a Procurement Order. attached=false: it was already attached.
func linkPackageToPurchaseTx(ctx context.Context, tx pgx.Tx, packageID, purchaseID int) (attached bool, err error) {
	ct, err := tx.Exec(ctx, `INSERT INTO purchase_cn_packages (purchase_id, cn_package_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, purchaseID, packageID)
	if err != nil {
		return false, err
	}
	if ct.RowsAffected() == 0 {
		return false, nil
	}
	return true, nil
}

// upsertPackageTx finds or creates the CN package of a tracking number.
func upsertPackageTx(ctx context.Context, tx pgx.Tx, cn string) (id int, err error) {
	err = tx.QueryRow(ctx, `
		INSERT INTO cn_packages (cn_number) VALUES ($1)
		ON CONFLICT (cn_number) DO UPDATE SET cn_number = EXCLUDED.cn_number RETURNING id`, cn).Scan(&id)
	return
}

// ImportCN handles POST /receiving/import/cn: the 1688 export, already read by the browser as text (merged order cells
// filled down). Each row's order number is matched to a Procurement Order Number and its tracking number (运单号)
// attached. Duplicates are skipped and never overwrite; an order without a tracking number is only a warning (not shipped
// yet); unknown orders are warnings too. Nothing here interrupts the import.
func (h *ReceivingHandler) ImportCN(w http.ResponseWriter, r *http.Request) {
	var req importCNRequest
	if err := decodeJSON(r, &req); err != nil || len(req.Rows) == 0 {
		respondError(w, http.StatusBadRequest, "rows are required")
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
	sum := trackingImportSummary{Warnings: []trackingImportWarning{}}
	orderIDs := map[string]int{}
	warned := map[string]bool{}
	seen := map[string]bool{}
	for _, row := range req.Rows {
		order, cn := cleanTracking(row.OrderNumber), cleanTracking(row.CNNumber)
		if order == "" {
			continue
		}
		pid, known := orderIDs[order]
		if !known {
			if err := tx.QueryRow(ctx, `SELECT id FROM purchases WHERE po_number=$1`, order).Scan(&pid); err != nil {
				pid = 0
			}
			orderIDs[order] = pid
		}
		if pid == 0 {
			if !warned["u"+order] {
				warned["u"+order] = true
				sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "order_not_found", Order: order})
			}
			continue
		}
		if cn == "" {
			if !warned["n"+order] {
				warned["n"+order] = true
				sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "not_shipped", Order: order})
			}
			continue
		}
		key := order + "\x00" + cn
		if seen[key] { // the same pair repeated inside the file
			sum.Duplicates++
			continue
		}
		seen[key] = true
		pkgID, err := upsertPackageTx(ctx, tx, cn)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save a tracking number")
			return
		}
		attached, err := linkPackageToPurchaseTx(ctx, tx, pkgID, pid)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to link a tracking number")
			return
		}
		if attached {
			sum.Matched++
		} else {
			sum.Duplicates++
		}
	}
	logActivity(ctx, tx, "receiving", 0, "import_cn", &claims.UserID, strconv.Itoa(sum.Matched)+" matched")
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, sum)
}

type importTWRow struct {
	CNNumber string `json:"cn_number"`
	TWNumber string `json:"tw_number"`
}

type importTWRequest struct {
	Rows []importTWRow `json:"rows"`
}

// ImportTW handles POST /receiving/import/tw: each CN tracking number (快遞單號) is put under its TW tracking number
// (新竹單號, merged cells already filled down). Several CN numbers may share one TW number. A package already under a TW
// number is never moved; an unknown or missing CN number is a warning only.
func (h *ReceivingHandler) ImportTW(w http.ResponseWriter, r *http.Request) {
	var req importTWRequest
	if err := decodeJSON(r, &req); err != nil || len(req.Rows) == 0 {
		respondError(w, http.StatusBadRequest, "rows are required")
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
	sum := trackingImportSummary{Warnings: []trackingImportWarning{}}
	for _, row := range req.Rows {
		cn, tw := cleanTracking(row.CNNumber), cleanTracking(row.TWNumber)
		if cn == "" && tw == "" {
			continue
		}
		if cn == "" {
			sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "cn_missing", TW: tw})
			continue
		}
		if tw == "" {
			sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "tw_missing", CN: cn})
			continue
		}
		var pkgID int
		var currentTW *string
		if err := tx.QueryRow(ctx, `
			SELECT cp.id, t.tw_number FROM cn_packages cp LEFT JOIN tw_shipments t ON t.id = cp.tw_shipment_id
			WHERE cp.cn_number=$1 FOR UPDATE OF cp`, cn).Scan(&pkgID, &currentTW); err != nil {
			sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "cn_not_found", CN: cn, TW: tw})
			continue
		}
		if currentTW != nil {
			if *currentTW == tw {
				sum.Duplicates++
			} else {
				sum.Warnings = append(sum.Warnings, trackingImportWarning{Kind: "already_assigned", CN: cn, TW: tw, Detail: *currentTW})
			}
			continue
		}
		var twID int
		if err := tx.QueryRow(ctx, `
			INSERT INTO tw_shipments (tw_number) VALUES ($1)
			ON CONFLICT (tw_number) DO UPDATE SET tw_number = EXCLUDED.tw_number RETURNING id`, tw).Scan(&twID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save a TW tracking number")
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE cn_packages SET tw_shipment_id=$1 WHERE id=$2`, twID, pkgID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to link a tracking number")
			return
		}
		sum.Matched++
	}
	logActivity(ctx, tx, "receiving", 0, "import_tw", &claims.UserID, strconv.Itoa(sum.Matched)+" matched")
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, sum)
}

type trackingInput struct {
	Number string `json:"number"`
}

// AddCN handles POST /receiving/purchases/{id}/cn: type a CN tracking number onto a Procurement Order by hand.
func (h *ReceivingHandler) AddCN(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req trackingInput
	if err != nil || decodeJSON(r, &req) != nil || cleanTracking(req.Number) == "" {
		respondError(w, http.StatusBadRequest, "a tracking number is required")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var exists bool
	tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM purchases WHERE id=$1)`, pid).Scan(&exists)
	if !exists {
		respondError(w, http.StatusNotFound, "Procurement Order not found")
		return
	}
	pkgID, err := upsertPackageTx(ctx, tx, cleanTracking(req.Number))
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to save the tracking number")
		return
	}
	attached, err := linkPackageToPurchaseTx(ctx, tx, pkgID, pid)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to link the tracking number")
		return
	}
	if !attached {
		respondError(w, http.StatusConflict, "this tracking number is already on the order")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusCreated, map[string]int{"id": pkgID})
}

// RemoveCN handles DELETE /receiving/purchases/{id}/cn/{pkgId}: detach a CN number from the order; a package nobody
// carries any more is deleted. A confirmed package cannot be removed (goods were received against it).
func (h *ReceivingHandler) RemoveCN(w http.ResponseWriter, r *http.Request) {
	pid, err1 := strconv.Atoi(chi.URLParam(r, "id"))
	pkgID, err2 := strconv.Atoi(chi.URLParam(r, "pkgId"))
	if err1 != nil || err2 != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)
	var confirmed bool
	if err := tx.QueryRow(ctx, `SELECT `+packageReceivedSQL("cp")+` FROM cn_packages cp WHERE cp.id=$1 FOR UPDATE`, pkgID).Scan(&confirmed); err != nil {
		respondError(w, http.StatusNotFound, "tracking number not found")
		return
	}
	if confirmed {
		respondError(w, http.StatusConflict, "goods were already received on this package - it cannot be removed")
		return
	}
	tx.Exec(ctx, `DELETE FROM purchase_cn_packages WHERE purchase_id=$1 AND cn_package_id=$2`, pid, pkgID)
	tx.Exec(ctx, `DELETE FROM cn_packages cp WHERE cp.id=$1 AND NOT EXISTS (SELECT 1 FROM purchase_cn_packages WHERE cn_package_id=cp.id)`, pkgID)
	// the last unreceived package is gone: the order may now be fully received
	if err := finishPurchaseIfDoneTx(ctx, tx, pid); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update the Procurement Order")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// RenameCN handles PATCH /receiving/packages/{id}/cn: correct a CN number typed or imported wrongly.
func (h *ReceivingHandler) RenameCN(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req trackingInput
	if err != nil || decodeJSON(r, &req) != nil || cleanTracking(req.Number) == "" {
		respondError(w, http.StatusBadRequest, "a tracking number is required")
		return
	}
	ct, err := h.DB.Exec(r.Context(), `UPDATE cn_packages cp SET cn_number=$1 WHERE cp.id=$2 AND NOT `+packageReceivedSQL("cp"), cleanTracking(req.Number), id)
	if err != nil {
		if isUniqueViolation(err) {
			respondError(w, http.StatusConflict, "this CN tracking number already exists")
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to rename")
		return
	}
	if ct.RowsAffected() == 0 {
		respondError(w, http.StatusConflict, "this package is confirmed or does not exist")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// SetTW handles PATCH /receiving/packages/{id}/tw: put a CN package under a TW tracking number by hand (an empty
// number takes it out again). A confirmed package stays where it is.
func (h *ReceivingHandler) SetTW(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req trackingInput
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
	var confirmed bool
	var oldTW *int
	if err := tx.QueryRow(ctx, `SELECT `+packageReceivedSQL("cp")+`, cp.tw_shipment_id FROM cn_packages cp WHERE cp.id=$1 FOR UPDATE`, id).Scan(&confirmed, &oldTW); err != nil {
		respondError(w, http.StatusNotFound, "package not found")
		return
	}
	if confirmed {
		respondError(w, http.StatusConflict, "goods were already received on this package")
		return
	}
	var newTW *int
	if tw := cleanTracking(req.Number); tw != "" {
		var twID int
		if err := tx.QueryRow(ctx, `
			INSERT INTO tw_shipments (tw_number) VALUES ($1) ON CONFLICT (tw_number) DO UPDATE SET tw_number = EXCLUDED.tw_number RETURNING id`, tw).Scan(&twID); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save the TW tracking number")
			return
		}
		newTW = &twID
	}
	if _, err := tx.Exec(ctx, `UPDATE cn_packages SET tw_shipment_id=$1 WHERE id=$2`, newTW, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to update")
		return
	}
	tx.Exec(ctx, `DELETE FROM tw_shipments t WHERE NOT EXISTS (SELECT 1 FROM cn_packages WHERE tw_shipment_id=t.id) AND t.exported_at IS NULL`)
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// PurchaseTracking handles GET /receiving/purchases/{id}/tracking: the CN / TW numbers of one Procurement Order (for
// its detail page).
func (h *ReceivingHandler) PurchaseTracking(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		SELECT cp.id, cp.cn_number, COALESCE(t.tw_number,''), `+packageReceivedSQL("cp")+`
		FROM purchase_cn_packages pcp JOIN cn_packages cp ON cp.id = pcp.cn_package_id
		LEFT JOIN tw_shipments t ON t.id = cp.tw_shipment_id
		WHERE pcp.purchase_id=$1 ORDER BY cp.id`, pid)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load tracking numbers")
		return
	}
	defer rows.Close()
	type pkg struct {
		ID        int    `json:"id"`
		CNNumber  string `json:"cn_number"`
		TWNumber  string `json:"tw_number"`
		Confirmed bool   `json:"confirmed"`
	}
	out := []pkg{}
	for rows.Next() {
		var p pkg
		if rows.Scan(&p.ID, &p.CNNumber, &p.TWNumber, &p.Confirmed) == nil {
			out = append(out, p)
		}
	}
	respondJSON(w, http.StatusOK, out)
}

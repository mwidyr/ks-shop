package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SupplierSourceHandler manages the Supplier Source options (the Source dropdown of the Supplier Profile and the
// Source chosen when a Purchase Requisition is created).
type SupplierSourceHandler struct {
	DB *pgxpool.Pool
}

type supplierSourceView struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	SupplierCount int    `json:"supplier_count"`
}

// List handles GET /supplier-sources.
func (h *SupplierSourceHandler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.DB.Query(r.Context(), `
		SELECT ss.id, ss.name, (SELECT COUNT(*) FROM suppliers s WHERE s.source = ss.name)
		FROM supplier_sources ss ORDER BY ss.name`)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load sources")
		return
	}
	defer rows.Close()
	out := []supplierSourceView{}
	for rows.Next() {
		var s supplierSourceView
		if rows.Scan(&s.ID, &s.Name, &s.SupplierCount) == nil {
			out = append(out, s)
		}
	}
	respondJSON(w, http.StatusOK, out)
}

type supplierSourceRequest struct {
	Name string `json:"name"`
}

// Create handles POST /supplier-sources.
func (h *SupplierSourceHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req supplierSourceRequest
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		respondError(w, http.StatusBadRequest, "a source name (max 100 characters) is required")
		return
	}
	var id int
	if err := h.DB.QueryRow(r.Context(), `INSERT INTO supplier_sources (name) VALUES ($1) RETURNING id`, name).Scan(&id); err != nil {
		if isUniqueViolation(err) {
			respondError(w, http.StatusConflict, "this source already exists")
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to add the source")
		return
	}
	respondJSON(w, http.StatusCreated, supplierSourceView{ID: id, Name: name})
}

// Delete handles DELETE /supplier-sources/{id}. A Source still used by suppliers or requisitions is kept.
func (h *SupplierSourceHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var name string
	var suppliers, requisitions int
	if err := h.DB.QueryRow(r.Context(), `
		SELECT ss.name, (SELECT COUNT(*) FROM suppliers s WHERE s.source = ss.name),
		       (SELECT COUNT(*) FROM purchase_requisitions pr WHERE pr.supplier_source = ss.name)
		FROM supplier_sources ss WHERE ss.id=$1`, id).Scan(&name, &suppliers, &requisitions); err != nil {
		respondError(w, http.StatusNotFound, "source not found")
		return
	}
	if suppliers > 0 {
		respondError(w, http.StatusConflict, "this source is still used by "+strconv.Itoa(suppliers)+" supplier(s) - move them to another source first")
		return
	}
	if requisitions > 0 {
		respondError(w, http.StatusConflict, "this source is used by existing purchase requisitions and cannot be deleted")
		return
	}
	if _, err := h.DB.Exec(r.Context(), `DELETE FROM supplier_sources WHERE id=$1`, id); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to delete the source")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// sourceExists: the name is one of the managed Source options.
func sourceExists(db *pgxpool.Pool, r *http.Request, name string) bool {
	var ok bool
	db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM supplier_sources WHERE name=$1)`, name).Scan(&ok)
	return ok
}

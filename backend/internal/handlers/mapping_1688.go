package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appmw "ordermgmt/internal/middleware"
)

// Mapping1688Handler is the 1688 bulk ordering integration: the SKU mapping (which 1688 listing and specification each
// system SKU is), the shared shipping information, the data of the "Export 1688 Excel" file and the import of the 1688
// order results. None of it touches products, SKUs, stock, prices or cost.
type Mapping1688Handler struct {
	DB *pgxpool.Pool
}

const source1688 = "1688"

// ---- shipping information (one record for the whole system) ----

type shipping1688 struct {
	RecipientName string `json:"recipient_name"`
	Phone         string `json:"phone"`
	Address       string `json:"address"`
}

func (h *Mapping1688Handler) loadShipping(ctx context.Context) shipping1688 {
	var s shipping1688
	h.DB.QueryRow(ctx, `SELECT recipient_name, phone, address FROM shipping_1688 WHERE id=1`).Scan(&s.RecipientName, &s.Phone, &s.Address)
	return s
}

// GetShipping handles GET .../shipping-1688.
func (h *Mapping1688Handler) GetShipping(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, h.loadShipping(r.Context()))
}

// SaveShipping handles PUT .../shipping-1688.
func (h *Mapping1688Handler) SaveShipping(w http.ResponseWriter, r *http.Request) {
	var req shipping1688
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	claims := appmw.GetClaims(r)
	if _, err := h.DB.Exec(r.Context(), `
		UPDATE shipping_1688 SET recipient_name=$1, phone=$2, address=$3, updated_by=$4, updated_at=now() WHERE id=1`,
		strings.TrimSpace(req.RecipientName), strings.TrimSpace(req.Phone), strings.TrimSpace(req.Address), claims.UserID); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to save the shipping information")
		return
	}
	respondJSON(w, http.StatusOK, h.loadShipping(r.Context()))
}

// ---- product mapping page ----

type mappingProduct struct {
	ID          int    `json:"id"`
	ProductCode string `json:"product_code"`
	Name        string `json:"name"`
	Total       int    `json:"total"`
	Mapped      int    `json:"mapped"`
	Status      string `json:"status"` // full | partial | unmapped
}

// the products of suppliers whose Source is 1688 (a variant linked to such a supplier, or the product's own supplier)
const products1688SQL = `
	SELECT pr.id FROM products pr WHERE
	    EXISTS (SELECT 1 FROM product_variants v JOIN variant_suppliers vs ON vs.variant_id = v.id JOIN suppliers s ON s.id = vs.supplier_id
	            WHERE v.product_id = pr.id AND s.source = '1688')
	 OR EXISTS (SELECT 1 FROM suppliers s WHERE s.id = pr.supplier_id AND s.source = '1688')`

// Products handles GET /mapping-1688/products?q=&status=: products grouped by Product Code with their mapping progress.
func (h *Mapping1688Handler) Products(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	status := r.URL.Query().Get("status")
	rows, err := h.DB.Query(r.Context(), `
		SELECT pr.id, COALESCE(pr.sku,''), `+chineseNameSQL("pr")+`, COUNT(pv.id),
		       COUNT(pv.id) FILTER (WHERE COALESCE(m.item_ref,'') <> '')
		FROM products pr JOIN product_variants pv ON pv.product_id = pr.id
		LEFT JOIN sku_1688_mappings m ON m.variant_id = pv.id
		WHERE pr.id IN (`+products1688SQL+`)
		  AND ($1 = '' OR pr.sku ILIKE $1 OR `+chineseNameSQL("pr")+` ILIKE $1 OR EXISTS (SELECT 1 FROM product_variants x WHERE x.product_id = pr.id AND x.sku ILIKE $1)
		       OR EXISTS (SELECT 1 FROM variant_suppliers vs JOIN suppliers s ON s.id = vs.supplier_id JOIN product_variants x ON x.id = vs.variant_id
		                  WHERE x.product_id = pr.id AND s.name ILIKE $1))
		GROUP BY pr.id ORDER BY pr.sku`, likePattern(q))
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load products")
		return
	}
	defer rows.Close()
	out := []mappingProduct{}
	for rows.Next() {
		var p mappingProduct
		if rows.Scan(&p.ID, &p.ProductCode, &p.Name, &p.Total, &p.Mapped) != nil {
			continue
		}
		switch {
		case p.Mapped == 0:
			p.Status = "unmapped"
		case p.Mapped >= p.Total:
			p.Status = "full"
		default:
			p.Status = "partial"
		}
		if status != "" && status != p.Status {
			continue
		}
		out = append(out, p)
	}
	respondJSON(w, http.StatusOK, out)
}

type mappingSKU struct {
	VariantID int    `json:"variant_id"`
	SKU       string `json:"sku"`
	Color     string `json:"color"`
	Size      string `json:"size"`
	ItemRef   string `json:"item_ref"`
	Spec1     string `json:"spec1"`
	Spec2     string `json:"spec2"`
}

// SKUs handles GET /mapping-1688/products/{id}/skus.
func (h *Mapping1688Handler) SKUs(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var code, name string
	if err := h.DB.QueryRow(r.Context(), `SELECT COALESCE(pr.sku,''), `+chineseNameSQL("pr")+` FROM products pr WHERE pr.id=$1`, id).Scan(&code, &name); err != nil {
		respondError(w, http.StatusNotFound, "product not found")
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		SELECT pv.id, pv.sku, COALESCE(pv.color,''), COALESCE(pv.size,''), COALESCE(m.item_ref,''), COALESCE(m.spec1,''), COALESCE(m.spec2,'')
		FROM product_variants pv LEFT JOIN sku_1688_mappings m ON m.variant_id = pv.id
		WHERE pv.product_id=$1 ORDER BY pv.id`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load SKUs")
		return
	}
	defer rows.Close()
	skus := []mappingSKU{}
	for rows.Next() {
		var s mappingSKU
		if rows.Scan(&s.VariantID, &s.SKU, &s.Color, &s.Size, &s.ItemRef, &s.Spec1, &s.Spec2) == nil {
			skus = append(skus, s)
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"product_code": code, "name": name, "skus": skus})
}

type saveMappingRequest struct {
	SKUs []mappingSKU `json:"skus"`
}

// SaveSKUs handles PUT /mapping-1688/products/{id}/skus: every SKU of the product is saved at once (a row with nothing
// in it clears the mapping). Specifications are kept exactly as typed (they must match 1688 character for character).
func (h *Mapping1688Handler) SaveSKUs(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req saveMappingRequest
	if err != nil || decodeJSON(r, &req) != nil {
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
	valid := map[int]bool{}
	rows, err := tx.Query(ctx, `SELECT id FROM product_variants WHERE product_id=$1`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load SKUs")
		return
	}
	for rows.Next() {
		var v int
		if rows.Scan(&v) == nil {
			valid[v] = true
		}
	}
	rows.Close()
	for _, s := range req.SKUs {
		if !valid[s.VariantID] {
			respondError(w, http.StatusBadRequest, "a SKU does not belong to this product")
			return
		}
		ref, s1, s2 := strings.TrimSpace(s.ItemRef), strings.TrimSpace(s.Spec1), strings.TrimSpace(s.Spec2)
		if ref == "" && s1 == "" && s2 == "" {
			_, err = tx.Exec(ctx, `DELETE FROM sku_1688_mappings WHERE variant_id=$1`, s.VariantID)
		} else {
			_, err = tx.Exec(ctx, `
				INSERT INTO sku_1688_mappings (variant_id, item_ref, spec1, spec2, updated_by) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (variant_id) DO UPDATE SET item_ref=EXCLUDED.item_ref, spec1=EXCLUDED.spec1, spec2=EXCLUDED.spec2,
				    updated_by=EXCLUDED.updated_by, updated_at=now()`, s.VariantID, ref, s1, s2, claims.UserID)
		}
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save the mapping")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---- Export 1688 Excel (data) ----

type export1688Row struct {
	SKU     string `json:"sku"`
	ItemRef string `json:"item_ref"`
	Spec1   string `json:"spec1"`
	Spec2   string `json:"spec2"`
	Qty     int    `json:"qty"`
}

type unmapped1688 struct {
	SKU         string `json:"sku"`
	ProductCode string `json:"product_code"`
	ProductName string `json:"product_name"`
}

// ExportData handles GET /purchase-requisitions/{id}/export-1688: every item of the requisition (all suppliers, one row
// per SKU, the requisition's quantity) with its latest saved mapping, the unmapped SKUs (the export is refused while any)
// and the latest shipping information. Only requisitions whose Source is 1688.
func (h *Mapping1688Handler) ExportData(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := r.Context()
	var src *string
	var no string
	if err := h.DB.QueryRow(ctx, `SELECT supplier_source, requisition_no FROM purchase_requisitions WHERE id=$1`, id).Scan(&src, &no); err != nil {
		respondError(w, http.StatusNotFound, "requisition not found")
		return
	}
	if sourceOrEmpty(src) != source1688 {
		respondError(w, http.StatusConflict, "only requisitions with the 1688 Supplier Source can be exported to 1688")
		return
	}
	rows, err := h.DB.Query(ctx, `
		SELECT pv.sku, COALESCE(pr.sku,''), `+chineseNameSQL("pr")+`, pri.planned_qty,
		       COALESCE(m.item_ref,''), COALESCE(m.spec1,''), COALESCE(m.spec2,'')
		FROM purchase_requisition_items pri
		JOIN purchase_requisition_suppliers prs ON prs.id = pri.requisition_supplier_id
		JOIN product_variants pv ON pv.id = pri.variant_id JOIN products pr ON pr.id = pv.product_id
		LEFT JOIN sku_1688_mappings m ON m.variant_id = pv.id
		WHERE prs.requisition_id=$1 AND pri.planned_qty > 0 ORDER BY prs.id, pri.id`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to build the export")
		return
	}
	defer rows.Close()
	out := []export1688Row{}
	missing := []unmapped1688{}
	for rows.Next() {
		var e export1688Row
		var code, name string
		if rows.Scan(&e.SKU, &code, &name, &e.Qty, &e.ItemRef, &e.Spec1, &e.Spec2) != nil {
			continue
		}
		if e.ItemRef == "" {
			missing = append(missing, unmapped1688{SKU: e.SKU, ProductCode: code, ProductName: name})
		}
		out = append(out, e)
	}
	respondJSON(w, http.StatusOK, map[string]any{"requisition_no": no, "rows": out, "unmapped": missing, "shipping": h.loadShipping(ctx)})
}

// ---- Import 1688 order results ----

type import1688Row struct {
	SKU         string `json:"sku"`          // column R: the System SKU we exported in column O
	OrderNumber string `json:"order_number"` // column C: 1688主单号
}

type import1688Request struct {
	Rows []import1688Row `json:"rows"`
}

type import1688Warning struct {
	Kind        string `json:"kind"` // sku_not_found | no_order_number | conflict | order_number_taken | locked
	SKU         string `json:"sku,omitempty"`
	OrderNumber string `json:"order_number,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

// ImportResults handles POST /purchase-requisitions/{id}/import-1688. Each row's System SKU is matched to an item of this
// requisition, which gives its supplier section (PO); the 1688 main order number becomes that section's Order Number
// (an existing one is overwritten) and, for an Ordered requisition, the PO's number. The same number repeated for one
// PO is recorded once. A SKU that cannot be matched is a warning and assigns nothing.
func (h *Mapping1688Handler) ImportResults(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	var req import1688Request
	if err != nil || decodeJSON(r, &req) != nil {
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
	var src *string
	var status string
	if err := tx.QueryRow(ctx, `SELECT supplier_source, status FROM purchase_requisitions WHERE id=$1 FOR UPDATE`, id).Scan(&src, &status); err != nil {
		respondError(w, http.StatusNotFound, "requisition not found")
		return
	}
	if sourceOrEmpty(src) != source1688 {
		respondError(w, http.StatusConflict, "only requisitions with the 1688 Supplier Source can import 1688 results")
		return
	}
	if !requisitionEditable(status) {
		respondError(w, http.StatusConflict, "requisition is completed - it can no longer be changed")
		return
	}
	groupBySKU := map[string]int{}
	rows, err := tx.Query(ctx, `
		SELECT UPPER(pv.sku), prs.id FROM purchase_requisition_items pri
		JOIN purchase_requisition_suppliers prs ON prs.id = pri.requisition_supplier_id
		JOIN product_variants pv ON pv.id = pri.variant_id WHERE prs.requisition_id=$1`, id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load the requisition")
		return
	}
	for rows.Next() {
		var sku string
		var gid int
		if rows.Scan(&sku, &gid) == nil {
			groupBySKU[sku] = gid
		}
	}
	rows.Close()

	warnings := []import1688Warning{}
	numberOf := map[int]string{} // group -> the order number to set
	var order []int
	for _, row := range req.Rows {
		sku := strings.TrimSpace(row.SKU)
		num := strings.TrimSpace(row.OrderNumber)
		if sku == "" && num == "" {
			continue
		}
		gid, ok := groupBySKU[strings.ToUpper(sku)]
		if !ok {
			warnings = append(warnings, import1688Warning{Kind: "sku_not_found", SKU: sku, OrderNumber: num})
			continue
		}
		if num == "" {
			warnings = append(warnings, import1688Warning{Kind: "no_order_number", SKU: sku})
			continue
		}
		if len(num) > 30 {
			warnings = append(warnings, import1688Warning{Kind: "no_order_number", SKU: sku, OrderNumber: num, Detail: "too long"})
			continue
		}
		if cur, seen := numberOf[gid]; seen {
			if cur != num {
				warnings = append(warnings, import1688Warning{Kind: "conflict", SKU: sku, OrderNumber: num, Detail: "section already got " + cur})
			}
			continue
		}
		numberOf[gid] = num
		order = append(order, gid)
	}
	assigned := 0
	for _, gid := range order {
		num := numberOf[gid]
		sp, err := tx.Begin(ctx)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "db error")
			return
		}
		if _, err := sp.Exec(ctx, `UPDATE purchase_requisition_suppliers SET order_number=$1 WHERE id=$2`, num, gid); err != nil {
			sp.Rollback(ctx)
			warnings = append(warnings, import1688Warning{Kind: "order_number_taken", OrderNumber: num, Detail: "could not be saved"})
			continue
		}
		if msg, err := syncRequisitionGroupTx(ctx, sp, gid, claims.UserID); err != nil || msg != "" {
			sp.Rollback(ctx)
			detail := msg
			if detail == "" {
				detail = fmt.Sprint(err)
			}
			warnings = append(warnings, import1688Warning{Kind: "order_number_taken", OrderNumber: num, Detail: detail})
			continue
		}
		if err := sp.Commit(ctx); err != nil {
			respondError(w, http.StatusInternalServerError, "db error")
			return
		}
		assigned++
	}
	tx.Exec(ctx, `UPDATE purchase_requisitions SET updated_at=now() WHERE id=$1`, id)
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"assigned": assigned, "warnings": warnings})
}

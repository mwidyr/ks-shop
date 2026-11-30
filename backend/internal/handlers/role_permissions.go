package handlers

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"ordermgmt/internal/auth"
	appmw "ordermgmt/internal/middleware"
)

// RolePermissionHandler manages the tab-based role access matrix (Manajemen Pengguna's
// Permission Matrix). Unlike the earlier action-based version, "tabs" are exactly the sidebar
// nav item keys from frontend/src/components/AppShell.jsx's navGroups, so the frontend nav
// structure and this table share one vocabulary. Real enforcement lives in
// internal/middleware/tabaccess.go, wired per-route in main.go.
type RolePermissionHandler struct {
	DB *pgxpool.Pool
}

// tabKeys mirrors AppShell.jsx's navGroups item keys plus the two standalone links
// (dashboard, settings). Keep in sync if the sidebar changes.
var tabKeys = []string{
	"dashboard",
	"panel_siaran", "orders", "shipping", "shipping_workbench", "chat", "customers", "reviews",
	"products", "categories", "colors", "inventory", "warehouses", "suppliers", "purchases", "purchase_requisitions", "replenishment_planning", "purchase_alert",
	"returns", "refunds",
	"promotions", "campaigns", "advertising",
	"sales_analytics", "website_analytics", "product_analytics", "product_trend", "product_performance", "product_color_pair", "host_category_leaderboard",
	"performance_dashboard", "host_performance_analytics", "heatmap", "performance_comparison", "profit",
	"transactions", "payouts", "fees", "reports",
	"store_profile", "shipping_settings", "hosts", "affiliates", "store_design", "team",
	"tiktok_accounts", "cek_views", "cek_views_settings", "employee_list", "shift_schedule", "payroll", "bonus_ranking",
	"website_home", "website_categories", "website_hosts", "website_live", "website_content", "website_seo", "theme", "members",
	"notifications", "integrations", "roles", "audit_logs",
	"settings",
}

// configurableRoles are every real role except super_user (Admin), which always has full
// access and isn't a configurable cell.
var configurableRoles = []string{"management", "spv", "sales", "cs", "warehouse", "host"}

// hostTabs are the only tabs a Host account can be given (view only): the pages whose data is pinned
// to the host's own numbers (or, for Dashboard and LIVE Data Portal, to the host's location) by middleware.HostScope. Any other cell saved for host is dropped, because
// the API would answer 403 for it anyway.
var hostTabs = map[string]bool{
	"host_performance_analytics": true, "product_analytics": true, "product_trend": true,
	"product_performance": true, "product_color_pair": true,
	"performance_dashboard": true, "panel_siaran": true,
}

// Tabs returns the static tab list - no DB read needed, it's just the sidebar vocabulary.
func (h *RolePermissionHandler) Tabs(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, tabKeys)
}

// MyAccess returns the caller's own tab -> access_level map, so the frontend can hide/grey nav
// items it has no access to - deliberately NOT gated behind the "roles" tab permission (a
// restricted role still needs to know its own access to render its own sidebar). super_user
// gets an empty map back; the frontend already treats super_user as always-full-access.
func (h *RolePermissionHandler) MyAccess(w http.ResponseWriter, r *http.Request) {
	claims := appmw.GetClaims(r)
	access := map[string]string{}
	if claims != nil && claims.Role != "super_user" {
		rows, err := h.DB.Query(r.Context(), `SELECT tab_key, access_level FROM role_tab_access WHERE role_name=$1`, claims.Role)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var tab, level string
				if rows.Scan(&tab, &level) == nil {
					access[tab] = level
				}
			}
		}
	}
	// may edit orders after they were exported / shipped (per-user flag; super admin always)
	canEditShipped := claims != nil && canOverrideLock(r.Context(), h.DB, claims.Role, claims.UserID)
	respondJSON(w, http.StatusOK, map[string]interface{}{"role": claimsRole(claims), "access": access, "can_edit_shipped_orders": canEditShipped})
}

func claimsRole(c *auth.Claims) string {
	if c == nil {
		return ""
	}
	return c.Role
}

// Matrix returns every configurable role and, for each, its tab -> access_level map (missing
// entries mean "none").
func (h *RolePermissionHandler) Matrix(w http.ResponseWriter, r *http.Request) {
	rows, err := h.DB.Query(r.Context(), `SELECT role_name, tab_key, access_level FROM role_tab_access`)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch role tab access")
		return
	}
	defer rows.Close()

	matrix := map[string]map[string]string{}
	for _, role := range configurableRoles {
		matrix[role] = map[string]string{}
	}
	for rows.Next() {
		var role, tab, level string
		if err := rows.Scan(&role, &tab, &level); err != nil {
			continue
		}
		if matrix[role] == nil {
			matrix[role] = map[string]string{}
		}
		matrix[role][tab] = level
	}
	respondJSON(w, http.StatusOK, map[string]interface{}{"roles": configurableRoles, "matrix": matrix, "host_tabs": hostTabs})
}

type updateTabAccessRequest struct {
	Matrix map[string]map[string]string `json:"matrix"`
}

// UpdateMatrix replaces the full role -> tab -> access_level assignment for every configurable
// role. Cells omitted (or set to anything other than "view"/"edit") mean "none" and get no row.
func (h *RolePermissionHandler) UpdateMatrix(w http.ResponseWriter, r *http.Request) {
	var req updateTabAccessRequest
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "db error")
		return
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM role_tab_access`); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to reset matrix")
		return
	}
	for role, tabs := range req.Matrix {
		for tab, level := range tabs {
			if level != "view" && level != "edit" {
				continue
			}
			if role == "host" && (!hostTabs[tab] || level != "view") {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO role_tab_access (role_name, tab_key, access_level) VALUES ($1,$2,$3)
				ON CONFLICT (role_name, tab_key) DO UPDATE SET access_level = $3`,
				role, tab, level); err != nil {
				respondError(w, http.StatusInternalServerError, "failed to save matrix")
				return
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		respondError(w, http.StatusInternalServerError, "db commit failed")
		return
	}
	appmw.InvalidateTabAccess() // the new matrix applies immediately, not after the cache expires
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

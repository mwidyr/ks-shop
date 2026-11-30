package handlers

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SEO Settings (admin: Website > SEO Settings). Stored in store_settings under these keys; every value is optional
// and an empty one falls back to the built-in default, so the site works exactly as before until someone fills it in.
var seoSettingKeys = []string{
	"seo_site_name", "seo_alt_site_name", "seo_meta_title", "seo_meta_description", "seo_favicon_url",
	"seo_og_site_name", "seo_og_title", "seo_og_description", "seo_og_image_url", "seo_default_lang",
}

const defaultSiteName = "ralulu"

type seoSettings struct {
	SiteName        string `json:"site_name"`
	AltSiteName     string `json:"alt_site_name"`
	MetaTitle       string `json:"meta_title"`
	MetaDescription string `json:"meta_description"`
	FaviconURL      string `json:"favicon_url"`
	OGSiteName      string `json:"og_site_name"`
	OGTitle         string `json:"og_title"`
	OGDescription   string `json:"og_description"`
	OGImageURL      string `json:"og_image_url"`
	DefaultLang     string `json:"default_lang"`
}

func (s *seoSettings) fields() map[string]*string {
	return map[string]*string{
		"seo_site_name": &s.SiteName, "seo_alt_site_name": &s.AltSiteName, "seo_meta_title": &s.MetaTitle,
		"seo_meta_description": &s.MetaDescription, "seo_favicon_url": &s.FaviconURL, "seo_og_site_name": &s.OGSiteName,
		"seo_og_title": &s.OGTitle, "seo_og_description": &s.OGDescription, "seo_og_image_url": &s.OGImageURL,
		"seo_default_lang": &s.DefaultLang,
	}
}

func loadSEOSettings(ctx context.Context, db *pgxpool.Pool) seoSettings {
	var s seoSettings
	fields := s.fields()
	if db == nil {
		return s
	}
	if rows, err := db.Query(ctx, `SELECT key, value FROM store_settings WHERE key = ANY($1)`, seoSettingKeys); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				if p, ok := fields[k]; ok {
					*p = strings.TrimSpace(v)
				}
			}
		}
	}
	return s
}

// resolved fills the defaults the public pages use.
func (s seoSettings) resolved() seoSettings {
	if s.SiteName == "" {
		s.SiteName = defaultSiteName
	}
	if s.OGSiteName == "" {
		s.OGSiteName = s.SiteName
	}
	ok := false
	for _, l := range siteLangs {
		ok = ok || l == s.DefaultLang
	}
	if !ok {
		s.DefaultLang = "id"
	}
	return s
}

// validate trims the values and checks lengths, image addresses and the language.
func (s *seoSettings) validate() string {
	limits := []struct {
		v     *string
		max   int
		label string
	}{
		{&s.SiteName, 80, "site name"}, {&s.AltSiteName, 80, "alternate site name"}, {&s.MetaTitle, 120, "meta title"},
		{&s.MetaDescription, 320, "meta description"}, {&s.OGSiteName, 80, "Open Graph site name"},
		{&s.OGTitle, 120, "Open Graph title"}, {&s.OGDescription, 320, "Open Graph description"},
	}
	for _, l := range limits {
		*l.v = strings.TrimSpace(*l.v)
		if utf8.RuneCountInString(*l.v) > l.max {
			return l.label + " is too long"
		}
	}
	s.FaviconURL, s.OGImageURL, s.DefaultLang = strings.TrimSpace(s.FaviconURL), strings.TrimSpace(s.OGImageURL), strings.TrimSpace(s.DefaultLang)
	if !validLogoURL(s.FaviconURL) || !validLogoURL(s.OGImageURL) {
		return "images must be an uploaded file or an http(s) address"
	}
	if s.DefaultLang != "" {
		ok := false
		for _, l := range siteLangs {
			ok = ok || l == s.DefaultLang
		}
		if !ok {
			return "unknown default SEO language"
		}
	}
	return ""
}

// GetSEO serves GET /admin/seo-settings.
func (h *SiteAdminHandler) GetSEO(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, loadSEOSettings(r.Context(), h.DB))
}

// SaveSEO serves PUT /admin/seo-settings with the full set of values; an empty value goes back to the default.
func (h *SiteAdminHandler) SaveSEO(w http.ResponseWriter, r *http.Request) {
	var s seoSettings
	if err := decodeJSON(r, &s); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := s.validate(); msg != "" {
		respondError(w, http.StatusBadRequest, msg)
		return
	}
	for k, p := range s.fields() {
		if _, err := h.DB.Exec(r.Context(), `INSERT INTO store_settings (key, value) VALUES ($1,$2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, k, *p); err != nil {
			respondError(w, http.StatusInternalServerError, "failed to save")
			return
		}
	}
	respondJSON(w, http.StatusOK, s)
}

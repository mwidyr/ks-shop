package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSiteNoIndexSwitch(t *testing.T) {
	h := &SiteHandler{}
	get := func() string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/public/store/robots.txt", nil)
		req.Header.Set("X-Forwarded-Host", "ralulu.com")
		h.Robots(rec, req)
		return rec.Body.String()
	}
	t.Setenv("SITE_NOINDEX", "true")
	if got := get(); !strings.Contains(got, "Disallow: /\n") || strings.Contains(got, "Sitemap") {
		t.Fatalf("pre-launch robots.txt must block everything: %q", got)
	}
	rec := httptest.NewRecorder()
	h.Sitemap(rec, httptest.NewRequest("GET", "/public/store/sitemap.xml", nil))
	if strings.Contains(rec.Body.String(), "<url>") {
		t.Fatalf("pre-launch sitemap must be empty: %s", rec.Body.String())
	}
	t.Setenv("SITE_NOINDEX", "")
	if got := get(); !strings.Contains(got, "Allow: /") || !strings.Contains(got, "https://ralulu.com/sitemap.xml") {
		t.Fatalf("launched robots.txt must allow crawling and point to the sitemap: %q", got)
	} else if !strings.Contains(got, "Allow: /api/public/\n") || !strings.Contains(got, "Allow: /api/theme/\n") {
		t.Fatalf("Googlebot renders the SPA, so the public API and theme CSS must stay crawlable: %q", got)
	}
}

func TestSEORenderUsesSettings(t *testing.T) {
	cfg := seoSettings{SiteName: "Acme", MetaTitle: "Acme - Home", OGTitle: "OG home", OGSiteName: "Acme OG", FaviconURL: "/uploads/f.png", MetaDescription: "desc"}.resolved()
	out := seoMeta{IsHome: true, Description: "desc", Canonical: "https://x/", Index: true}.render("id", cfg, "https://x")
	for _, want := range []string{"<title>Acme - Home</title>", `og:title" content="OG home"`, `og:site_name" content="Acme OG"`, `rel="icon" href="https://x/uploads/f.png"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	page := seoMeta{Title: "Hosts", Canonical: "https://x/hosts", Index: true}.render("id", cfg, "https://x")
	if !strings.Contains(page, "<title>Hosts | Acme</title>") {
		t.Errorf("page title: %s", page)
	}
	if s := (&seoSettings{OGImageURL: "javascript:alert(1)"}); s.validate() == "" {
		t.Error("javascript: image URL accepted")
	}
}

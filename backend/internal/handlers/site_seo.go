package handlers

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// SEO serves GET /public/store/seo?path=/p/12: the <head> fragment (title, description, canonical,
// robots, Open Graph, JSON-LD) for a storefront URL. The storefront's nginx pulls it into index.html
// with an SSI include, so crawlers and link previews see real tags without running JavaScript; the
// SPA then keeps them current on navigation (src/lib/seo.js). Pages that must not be indexed
// (search, cart, checkout, account, filtered lists) get noindex.
func (h *SiteHandler) SEO(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	// These fragments are pulled into index.html by nginx SSI, which cannot decompress a subrequest's answer: an
	// explicit Content-Encoding makes the compression middleware leave the body alone (gzip bytes would show up as junk).
	w.Header().Set("Content-Encoding", "identity")

	q := r.URL.Query()
	path := q.Get("path")
	extraParams := false
	for k := range q {
		if k != "path" && k != "lang" {
			extraParams = true
		}
	}
	if i := strings.Index(path, "?"); i >= 0 {
		path, extraParams = path[:i], true
	}
	if path == "" {
		path = "/"
	}
	cfg := loadSEOSettings(r.Context(), h.DB).resolved()
	lang := siteLang(r)
	if q.Get("lang") == "" {
		if r.Header.Get("X-Lang") == "" {
			lang = cfg.DefaultLang // admin's "Default SEO Language" for visitors/crawlers that state none
		}
		al := strings.ToLower(r.Header.Get("Accept-Language"))
		switch {
		case strings.HasPrefix(al, "zh"):
			lang = "zh"
		case strings.HasPrefix(al, "en"):
			lang = "en"
		}
	}
	base := publicBaseURL(r)
	m := seoMeta{Title: "ralulu", Description: firstNonEmpty(cfg.MetaDescription, seoDefaultDesc[lang]), Canonical: base + path, Index: !extraParams && !siteNoIndex()}
	ctx := r.Context()

	parts := strings.Split(strings.Trim(path, "/"), "/")
	artSlug := articleSlugFromPath(parts)
	switch {
	case path == "/":
		m.Title, m.IsHome = "", true
		site := map[string]interface{}{"@context": "https://schema.org", "@type": "WebSite", "name": cfg.SiteName, "url": base + "/"}
		if cfg.AltSiteName != "" {
			site["alternateName"] = cfg.AltSiteName
		}
		m.JSONLD = append(m.JSONLD, site)
	case parts[0] == "p" && len(parts) == 2:
		id, _ := strconv.Atoi(parts[1])
		var name, desc, image, sku string
		var price float64
		var inStock bool
		err := h.DB.QueryRow(ctx, `
			SELECT p.name, COALESCE(p.description,''), COALESCE((SELECT url FROM product_images WHERE product_id=p.id ORDER BY sort_order LIMIT 1),''), COALESCE(p.sku,''),
			       COALESCE((SELECT MIN(v.price) FROM product_variants v WHERE v.product_id=p.id AND v.is_active),0),
			       EXISTS (SELECT 1 FROM product_variants pv JOIN stock_buckets sb ON sb.variant_id=pv.id WHERE pv.product_id=p.id AND pv.is_active AND `+sellableSQL+` > 0)
			FROM products p WHERE p.id=$1 AND p.is_active AND p.deleted_at IS NULL`, id).Scan(&name, &desc, &image, &sku, &price, &inStock)
		if err != nil {
			m.Index = false
			m.Title = "404"
			break
		}
		// localized name via the same SQL helper as the API
		_ = h.DB.QueryRow(ctx, `SELECT `+productNameSQLLang(lang, "p")+` FROM products p WHERE p.id=$1`, id).Scan(&name)
		m.Title = name
		m.Description = firstNonEmpty(truncateRunes(oneLine(desc), 160), fmt.Sprintf("%s · NT$%.0f", name, price))
		image = absoluteURL(base, image)
		m.Image = image
		m.OGType, m.PriceAmount, m.Currency = "product", price, "TWD"
		avail := "https://schema.org/OutOfStock"
		if inStock {
			avail = "https://schema.org/InStock"
		}
		m.JSONLD = append(m.JSONLD, map[string]interface{}{
			"@context": "https://schema.org", "@type": "Product", "name": name, "sku": sku, "image": nonEmptyList(image), "description": m.Description,
			"offers": map[string]interface{}{"@type": "Offer", "priceCurrency": "TWD", "price": price, "availability": avail, "url": m.Canonical},
		}, breadcrumb(base, []crumb{{"Home", "/"}, {name, path}}))
	case parts[0] == "hosts" && len(parts) == 2:
		var name, bio, avatar, seoT, seoD string
		if err := h.DB.QueryRow(ctx, `SELECT name, COALESCE(bio,''), COALESCE(avatar_url,''), COALESCE(seo_title,''), COALESCE(seo_description,'') FROM hosts WHERE lower(slug)=$1 AND is_active AND is_public`, strings.ToLower(parts[1])).Scan(&name, &bio, &avatar, &seoT, &seoD); err != nil {
			m.Index = false
			m.Title = "404"
			break
		}
		m.Title = firstNonEmpty(seoT, name)
		m.Description = firstNonEmpty(seoD, truncateRunes(bio, 160), name)
		avatar = absoluteURL(base, avatar)
		m.Image = avatar
		m.JSONLD = append(m.JSONLD, map[string]interface{}{"@context": "https://schema.org", "@type": "Person", "name": name, "description": bio, "image": avatar, "url": m.Canonical},
			breadcrumb(base, []crumb{{"Home", "/"}, {"Hosts", "/hosts"}, {name, path}}))
	case artSlug != "":
		var typ, artLang, authorSlug string
		var title, summary map[string]string
		var body map[string][]map[string]interface{}
		var cover, author string
		var indexed bool
		var published *string
		if err := h.DB.QueryRow(ctx, `
			SELECT c.type, c.lang, c.title, c.summary, c.body, COALESCE(c.cover_url,''), c.is_indexed,
			       COALESCE(NULLIF(c.author_name,''), ah.name, ''), COALESCE(ah.slug,''), to_char(c.published_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
			FROM content_pages c LEFT JOIN hosts ah ON ah.id = c.author_host_id
			WHERE c.slug=$1 AND c.is_published AND (c.published_at IS NULL OR c.published_at <= now())`, artSlug).
			Scan(&typ, &artLang, &title, &summary, &body, &cover, &indexed, &author, &authorSlug, &published); err != nil {
			m.Index = false
			m.Title = "404"
			break
		}
		m.ContentLang = artLang
		// All automatic: the SEO title is the article's H1, the meta description the first ~150 characters of the
		// introduction (the first text block when there is none), the canonical its own published URL.
		m.Title = pickLang(title, artLang)
		m.Description = articleMetaDescription(pickLang(summary, artLang), body[artLang])
		cover = absoluteURL(base, cover)
		m.Image = cover
		m.OGType = "article"
		own := contentPath(artLang, typ, artSlug, authorSlug)
		m.Canonical = base + own
		m.Index = m.Index && indexed
		if published != nil {
			m.PublishedTime = *published
		}
		art := map[string]interface{}{"@context": "https://schema.org", "@type": "Article", "inLanguage": artLang, "headline": pickLang(title, artLang), "description": m.Description, "image": nonEmptyList(cover), "author": map[string]interface{}{"@type": "Person", "name": author}}
		if published != nil {
			art["datePublished"] = *published
		}
		m.JSONLD = append(m.JSONLD, art, breadcrumb(base, []crumb{{"Home", "/"}, {"Style", "/style"}, {pickLang(title, artLang), own}}))
	case parts[0] == "c" && len(parts) == 2:
		name, _ := url.PathUnescape(parts[1])
		var display string
		if err := h.DB.QueryRow(ctx, `SELECT `+categoryDisplaySQL(lang)+` FROM categories c WHERE c.name=$1`, name).Scan(&display); err != nil {
			m.Index = false
			m.Title = "404"
			break
		}
		m.Title = display
		m.Description = display + " · ralulu"
		ids := h.idList(ctx, `SELECT id FROM products WHERE category=$1 AND is_active AND deleted_at IS NULL ORDER BY id DESC LIMIT 10`, name)
		var items []map[string]interface{}
		for i, id := range ids {
			items = append(items, map[string]interface{}{"@type": "ListItem", "position": i + 1, "url": fmt.Sprintf("%s/p/%d", base, id)})
		}
		if len(items) > 0 {
			m.JSONLD = append(m.JSONLD, map[string]interface{}{"@context": "https://schema.org", "@type": "ItemList", "itemListElement": items})
		}
	case path == "/categories", path == "/hosts", path == "/style", path == "/live", path == "/service", path == "/products":
		m.Title = seoStatic[lang][strings.Trim(path, "/")]
	case parts[0] == "info":
		if len(parts) > 1 {
			m.Title = strings.ToUpper(parts[1][:1]) + parts[1][1:]
		}
	default:
		// search, cart, checkout, account pages, language chooser, unknown routes
		m.Index = false
		m.Title = ""
	}
	if path == "/products" && extraParams {
		m.Index = false
	}
	if m.Image == "" {
		m.Image = cfg.OGImageURL // default share image for pages without their own
	}
	m.Image = absoluteURL(base, m.Image) // link previews (WhatsApp, LINE ...) only load an absolute https image
	_, _ = w.Write([]byte(m.render(lang, cfg, base)))
}

// absoluteURL turns a stored "/uploads/x.jpg" into a full URL on the public site; full URLs stay as they are.
func absoluteURL(base, u string) string {
	u = strings.TrimSpace(u)
	if u == "" || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(u, "/")
}

// oneLine collapses a description's line breaks and repeated spaces for a meta tag.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

type crumb struct{ Name, Path string }

func breadcrumb(base string, cs []crumb) map[string]interface{} {
	var items []map[string]interface{}
	for i, c := range cs {
		items = append(items, map[string]interface{}{"@type": "ListItem", "position": i + 1, "name": c.Name, "item": base + c.Path})
	}
	return map[string]interface{}{"@context": "https://schema.org", "@type": "BreadcrumbList", "itemListElement": items}
}

type seoMeta struct {
	Title, Description, Canonical, Image string
	ContentLang                          string  // article language (og:locale); empty = the visitor's UI language
	OGType, PublishedTime                string  // "article" + its publish time for articles; og:type defaults to "website"
	PriceAmount                          float64 // product pages: product:price:amount / :currency (OGType "product")
	Currency                             string
	Index                                bool
	IsHome                               bool // the home page: Meta Title / Open Graph title+description from SEO Settings apply here
	JSONLD                               []map[string]interface{}
}

var seoDefaultDesc = map[string]string{
	"id": "ralulu - yang dipakai host, bisa dibeli di sini. Belanja outfit dari live, ambil di 7-ELEVEN / FamilyMart.",
	"en": "ralulu - worn by hosts on live, shop it here. Pick up at 7-ELEVEN / FamilyMart.",
	"zh": "ralulu - 主播直播穿搭，這裡就能買。可到 7-ELEVEN / 全家取貨。",
}

var seoStatic = map[string]map[string]string{
	"id": {"categories": "Semua kategori", "hosts": "Semua host", "style": "Inspirasi gaya", "live": "Ruang live", "service": "Pusat CS", "products": "Semua produk"},
	"en": {"categories": "All categories", "hosts": "All hosts", "style": "Style inspiration", "live": "Live room", "service": "CS center", "products": "All products"},
	"zh": {"categories": "所有分類", "hosts": "全部主播", "style": "穿搭靈感", "live": "直播間", "service": "客服中心", "products": "全部商品"},
}

func (m seoMeta) render(lang string, cfg seoSettings, base string) string {
	var b strings.Builder
	title := cfg.SiteName
	switch {
	case m.Title != "":
		title = m.Title + " | " + cfg.SiteName
	case m.IsHome && cfg.MetaTitle != "":
		title = cfg.MetaTitle
	}
	esc := html.EscapeString
	if cfg.FaviconURL != "" {
		fmt.Fprintf(&b, "<link rel=\"icon\" href=\"%s\">\n<link rel=\"apple-touch-icon\" href=\"%s\">\n", esc(absoluteURL(base, cfg.FaviconURL)), esc(absoluteURL(base, cfg.FaviconURL)))
	} else {
		b.WriteString("<link rel=\"icon\" type=\"image/svg+xml\" href=\"/favicon.svg\">\n<link rel=\"icon\" type=\"image/png\" sizes=\"32x32\" href=\"/favicon-32.png\">\n<link rel=\"apple-touch-icon\" href=\"/apple-touch-icon.png\">\n")
	}
	// read by the SPA (src/lib/seo.js) so client-side navigation keeps the same home title / description
	fmt.Fprintf(&b, "<meta name=\"seo-home-title\" content=\"%s\">\n<meta name=\"seo-home-description\" content=\"%s\">\n", esc(firstNonEmpty(cfg.MetaTitle, cfg.SiteName)), esc(cfg.MetaDescription))
	ogTitle, ogDesc := title, m.Description
	if m.IsHome {
		ogTitle, ogDesc = firstNonEmpty(cfg.OGTitle, title), firstNonEmpty(cfg.OGDescription, m.Description)
	}
	fmt.Fprintf(&b, "<title>%s</title>\n", esc(title))
	if m.Description != "" {
		fmt.Fprintf(&b, "<meta name=\"description\" content=\"%s\">\n", esc(m.Description))
	}
	if m.Index {
		fmt.Fprintf(&b, "<link rel=\"canonical\" href=\"%s\">\n", esc(m.Canonical))
	} else {
		b.WriteString("<meta name=\"robots\" content=\"noindex,nofollow\">\n")
	}
	fmt.Fprintf(&b, "<meta property=\"og:title\" content=\"%s\">\n<meta property=\"og:type\" content=\"%s\">\n<meta property=\"og:url\" content=\"%s\">\n<meta property=\"og:locale\" content=\"%s\">\n", esc(ogTitle), esc(firstNonEmpty(m.OGType, "website")), esc(m.Canonical), map[string]string{"id": "id_ID", "en": "en_US", "zh": "zh_TW", "vi": "vi_VN"}[firstNonEmpty(m.ContentLang, lang)])
	if ogDesc != "" {
		fmt.Fprintf(&b, "<meta property=\"og:description\" content=\"%s\">\n", esc(ogDesc))
	}
	fmt.Fprintf(&b, "<meta property=\"og:site_name\" content=\"%s\">\n", esc(cfg.OGSiteName))
	if m.Image != "" {
		fmt.Fprintf(&b, "<meta property=\"og:image\" content=\"%s\">\n<meta property=\"og:image:alt\" content=\"%s\">\n", esc(m.Image), esc(firstNonEmpty(m.Title, cfg.SiteName)))
	}
	if m.Currency != "" {
		fmt.Fprintf(&b, "<meta property=\"product:price:amount\" content=\"%.2f\">\n<meta property=\"product:price:currency\" content=\"%s\">\n", m.PriceAmount, esc(m.Currency))
	}
	if m.PublishedTime != "" {
		fmt.Fprintf(&b, "<meta property=\"article:published_time\" content=\"%s\">\n", esc(m.PublishedTime))
	}
	card := "summary"
	if m.Image != "" {
		card = "summary_large_image"
	}
	fmt.Fprintf(&b, "<meta name=\"twitter:card\" content=\"%s\">\n", card)
	// Google Search Console ownership (the token comes from the company's Search Console account)
	if v := strings.TrimSpace(os.Getenv("GOOGLE_SITE_VERIFICATION")); v != "" {
		fmt.Fprintf(&b, "<meta name=\"google-site-verification\" content=\"%s\">\n", esc(v))
	}
	if m.Index {
		for _, ld := range m.JSONLD {
			raw, err := json.Marshal(ld)
			if err == nil {
				// "</" would end the script tag early
				fmt.Fprintf(&b, "<script type=\"application/ld+json\" data-ld=\"1\">%s</script>\n", strings.ReplaceAll(string(raw), "</", "<\\/"))
				break // the client keeps one JSON-LD block current; the first (primary entity) is enough here
			}
		}
	}
	return b.String()
}

// siteNoIndex: SITE_NOINDEX=true keeps the whole storefront out of search engines (pre-launch testing): every page
// gets noindex, robots.txt disallows everything and the sitemap is empty. Switch it off at launch.
func siteNoIndex() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SITE_NOINDEX")))
	return v == "1" || v == "true" || v == "yes"
}

// Robots serves GET /public/store/robots.txt (the storefront nginx exposes it as /robots.txt).
func (h *SiteHandler) Robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if siteNoIndex() {
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
		return
	}
	// The storefront is a SPA: Googlebot renders it and needs the public data endpoints and the theme CSS the page loads,
	// otherwise the homepage renders as an error. Longest match wins, so these Allow lines beat Disallow: /api/.
	_, _ = fmt.Fprintf(w, "User-agent: *\nAllow: /\nAllow: /api/public/\nAllow: /api/theme/\nDisallow: /api/\nSitemap: %s/sitemap.xml\n", publicBaseURL(r))
}

func publicBaseURL(r *http.Request) string {
	scheme := "https"
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	} else if r.TLS == nil && strings.HasPrefix(r.Host, "localhost") {
		scheme = "http"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func nonEmptyList(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// productNameSQLLang / categoryDisplaySQL are productNameSQL / storeCategorySQL for an explicit language.
func productNameSQLLang(lang, alias string) string {
	if lang == "id" || lang == "" {
		return alias + ".name"
	}
	return "COALESCE(NULLIF(" + alias + ".names->>'" + lang + "',''), " + alias + ".name)"
}

func categoryDisplaySQL(lang string) string {
	switch lang {
	case "zh":
		return "COALESCE(NULLIF(c.name_zh,''), c.name)"
	case "id":
		return "COALESCE(NULLIF(c.name_id,''), c.name)"
	}
	return "c.name"
}

// metaDescription is the plain text cut to about max characters at a word boundary, with an ellipsis; text
// without spaces (Chinese) is cut at max characters.
func metaDescription(text string, max int) string {
	t := strings.Join(strings.Fields(text), " ")
	r := []rune(t)
	if len(r) <= max {
		return t
	}
	cut := r[:max]
	if i := strings.LastIndex(string(cut), " "); i > max/2 && r[max] != ' ' {
		cut = []rune(string(cut)[:i])
	}
	return strings.TrimRight(string(cut), " ,.;:!?-") + "…"
}

// articleMetaDescription: the introduction's plain text, else the first Text block's.
func articleMetaDescription(intro string, blocks []map[string]interface{}) string {
	if strings.TrimSpace(intro) != "" {
		return metaDescription(intro, 150)
	}
	for _, b := range blocks {
		if t, _ := b["type"].(string); t == "p" || t == "" {
			if text, _ := b["text"].(string); strings.TrimSpace(text) != "" {
				return metaDescription(text, 150)
			}
		}
	}
	return ""
}

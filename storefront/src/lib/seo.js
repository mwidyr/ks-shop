import { useEffect } from 'react'

// Site name, home title and home description come from SEO Settings: the server puts them in the head (og:site_name,
// seo-home-*), so client-side navigation keeps showing what crawlers and link previews were given.
const headMeta = (attr, name) => (typeof document === 'undefined' ? '' : document.head.querySelector(`meta[${attr}="${name}"]`)?.getAttribute('content') || '')
const SITE = headMeta('property', 'og:site_name') || 'ralulu'
const HOME_TITLE = headMeta('name', 'seo-home-title')
const HOME_DESC = headMeta('name', 'seo-home-description')
function setMeta(name, content, attr = 'name') {
  let el = document.head.querySelector(`meta[${attr}="${name}"]`)
  if (!content) { if (el) el.remove(); return }
  if (!el) { el = document.createElement('meta'); el.setAttribute(attr, name); document.head.appendChild(el) }
  el.setAttribute('content', content)
}

// Pre-launch switch (SITE_NOINDEX on the server): every page stays noindex, whatever the page itself asks for.
let siteNoindex = false
export function setSiteNoindex(on) {
  siteNoindex = Boolean(on)
  if (siteNoindex) setMeta('robots', 'noindex,nofollow')
}

// Per-page head: title, description, canonical, robots (noindex for search/cart/checkout/account),
// and optional JSON-LD. The server also injects the same tags into the HTML for crawlers.
export function useSeo({ title, description, canonical, noindex, jsonLd }) {
  useEffect(() => {
    const home = !title && canonical === '/'
    document.title = title ? `${title} | ${SITE}` : home ? (HOME_TITLE || SITE) : SITE
    setMeta('description', home ? (HOME_DESC || description) : description)
    setMeta('robots', noindex || siteNoindex ? 'noindex,nofollow' : '')
    let link = document.head.querySelector('link[rel="canonical"]')
    if (canonical) {
      if (!link) { link = document.createElement('link'); link.rel = 'canonical'; document.head.appendChild(link) }
      link.href = canonical.startsWith('http') ? canonical : `${window.location.origin}${canonical}`
    } else if (link) link.remove()
    let ld = document.head.querySelector('script[data-ld]')
    if (jsonLd) {
      if (!ld) { ld = document.createElement('script'); ld.type = 'application/ld+json'; ld.setAttribute('data-ld', '1'); document.head.appendChild(ld) }
      ld.textContent = JSON.stringify(jsonLd)
    } else if (ld) ld.remove()
    return () => {
      const l = document.head.querySelector('script[data-ld]')
      if (l) l.remove()
    }
  }, [title, description, canonical, noindex, JSON.stringify(jsonLd || null)]) // eslint-disable-line react-hooks/exhaustive-deps
}

import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { getSeoSettings, saveSeoSettings } from '../api/website'
import { uploadImageFile } from '../utils/image'
import PreviewableImage from '../components/PreviewableImage'
import { btnCls, btnGhost, cardCls } from '../components/website/Pickers'

const IMG_TYPES = ['image/png', 'image/jpeg', 'image/webp']
const IMG_MAX_BYTES = 2 * 1024 * 1024
const EMPTY = { site_name: '', alt_site_name: '', meta_title: '', meta_description: '', favicon_url: '', og_site_name: '', og_title: '', og_description: '', og_image_url: '', default_lang: '' }
const inputCls = 'w-full border border-gray-300 rounded-lg px-3 py-2 text-sm bg-white'

function ImageField({ label, hint, value, onChange, setError }) {
  const { t } = useTranslation()
  const input = useRef(null)
  const [busy, setBusy] = useState(false)
  async function pick(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    if (!IMG_TYPES.includes(file.type)) { setError(t('page_seo.bad_type')); return }
    if (file.size > IMG_MAX_BYTES) { setError(t('page_seo.too_big')); return }
    setBusy(true); setError('')
    try { onChange(await uploadImageFile(file)) } catch (err) { setError(err.response?.data?.error || t('page_seo.upload_failed')) } finally { setBusy(false) }
  }
  return (
    <div className="space-y-1">
      <label className="text-sm font-semibold text-gray-700">{label}</label>
      <p className="text-xs text-gray-500">{hint}</p>
      <div className="flex items-center gap-3 flex-wrap">
        <div className="h-16 min-w-[96px] rounded-xl border border-dashed border-gray-300 bg-gray-50 flex items-center justify-center px-3">
          {value ? <PreviewableImage url={value} alt={label} className="max-h-14 max-w-[200px] object-contain" /> : <span className="text-xs text-gray-400">{t('page_seo.no_image')}</span>}
        </div>
        <input ref={input} type="file" accept={IMG_TYPES.join(',')} onChange={pick} className="hidden" data-testid={`file-${label}`} />
        <button type="button" disabled={busy} onClick={() => input.current?.click()} className={btnCls}>{value ? t('page_seo.replace') : t('page_seo.upload')}</button>
        {value && <button type="button" disabled={busy} onClick={() => onChange('')} className={btnGhost}>{t('page_seo.remove')}</button>}
      </div>
    </div>
  )
}

// Website > SEO Settings: the site-wide tags the customer website puts in its head (title, description, Open Graph,
// favicon). Empty fields fall back to the built-in defaults. Changes reach the website within about a minute.
export default function SeoSettings() {
  const { t } = useTranslation()
  const [form, setForm] = useState(EMPTY)
  const [loaded, setLoaded] = useState(false)
  const [msg, setMsg] = useState(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  useEffect(() => { getSeoSettings().then((d) => { setForm({ ...EMPTY, ...d }); setLoaded(true) }).catch(() => setMsg({ ok: false, text: t('page_seo.load_failed') })) }, []) // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k) => (e) => setForm((f) => ({ ...f, [k]: e.target.value }))
  const setImg = (k) => (v) => setForm((f) => ({ ...f, [k]: v }))

  async function save(e) {
    e.preventDefault()
    setSaving(true); setMsg(null); setError('')
    try { setForm({ ...EMPTY, ...(await saveSeoSettings(form)) }); setMsg({ ok: true, text: t('page_seo.saved') }) }
    catch (err) { setMsg({ ok: false, text: err.response?.data?.error || t('page_seo.save_failed') }) }
    finally { setSaving(false) }
  }

  const text = (k, label, hint, props = {}) => (
    <div className="space-y-1">
      <label className="text-sm font-semibold text-gray-700" htmlFor={`seo-${k}`}>{label}</label>
      {hint && <p className="text-xs text-gray-500">{hint}</p>}
      {props.area
        ? <textarea id={`seo-${k}`} rows={3} value={form[k]} onChange={set(k)} maxLength={props.max} className={inputCls} />
        : <input id={`seo-${k}`} value={form[k]} onChange={set(k)} maxLength={props.max} className={inputCls} />}
      {props.max && <p className="text-xs text-gray-400 text-right">{[...form[k]].length}/{props.max}</p>}
    </div>
  )

  return (
    <form onSubmit={save} className="px-4 sm:px-6 py-6 max-w-3xl space-y-4">
      <div>
        <h1 className="text-lg font-bold text-gray-800">{t('page_seo.title')}</h1>
        <p className="text-sm text-gray-500">{t('page_seo.intro')}</p>
      </div>
      {msg && <div role="status" className={`text-sm px-4 py-2 rounded-lg ${msg.ok ? 'bg-green-50 text-green-700' : 'bg-red-50 text-red-700'}`}>{msg.text}</div>}
      {error && <p className="text-sm text-red-600" role="alert">{error}</p>}

      <div className={`${cardCls} space-y-4`}>
        <h2 className="font-bold text-gray-800">{t('page_seo.sec_general')}</h2>
        {text('site_name', t('page_seo.site_name'), t('page_seo.site_name_hint'), { max: 80 })}
        {text('alt_site_name', t('page_seo.alt_site_name'), t('page_seo.alt_site_name_hint'), { max: 80 })}
        {text('meta_title', t('page_seo.meta_title'), t('page_seo.meta_title_hint'), { max: 120 })}
        {text('meta_description', t('page_seo.meta_description'), t('page_seo.meta_description_hint'), { max: 320, area: true })}
        <div className="space-y-1">
          <label className="text-sm font-semibold text-gray-700" htmlFor="seo-default_lang">{t('page_seo.default_lang')}</label>
          <p className="text-xs text-gray-500">{t('page_seo.default_lang_hint')}</p>
          <select id="seo-default_lang" value={form.default_lang || 'id'} onChange={set('default_lang')} className={inputCls}>
            <option value="id">Bahasa Indonesia</option><option value="en">English</option><option value="zh">中文</option>
          </select>
        </div>
        <ImageField label={t('page_seo.favicon')} hint={t('page_seo.favicon_hint')} value={form.favicon_url} onChange={setImg('favicon_url')} setError={setError} />
      </div>

      <div className={`${cardCls} space-y-4`}>
        <h2 className="font-bold text-gray-800">{t('page_seo.sec_og')}</h2>
        <p className="text-xs text-gray-500">{t('page_seo.og_hint')}</p>
        {text('og_site_name', t('page_seo.og_site_name'), '', { max: 80 })}
        {text('og_title', t('page_seo.og_title'), '', { max: 120 })}
        {text('og_description', t('page_seo.og_description'), '', { max: 320, area: true })}
        <ImageField label={t('page_seo.og_image')} hint={t('page_seo.og_image_hint')} value={form.og_image_url} onChange={setImg('og_image_url')} setError={setError} />
      </div>

      <div className="flex justify-end"><button type="submit" disabled={saving || !loaded} className={btnCls}>{saving ? t('page_seo.saving') : t('page_seo.save')}</button></div>
    </form>
  )
}

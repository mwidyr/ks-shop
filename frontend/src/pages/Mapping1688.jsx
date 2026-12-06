import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { getShipping1688, saveShipping1688, listMappingProducts, getMappingSkus, saveMappingSkus } from '../api/mapping1688'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { useDebouncedValue, SEARCH_DEBOUNCE_MS } from '../utils/hooks'

const FIELDS = ['item_ref', 'spec1', 'spec2']
const STATUS_COLOR = { full: 'text-green-600', partial: 'text-orange-500', unmapped: 'text-red-600' }

function ShippingForm({ canEdit }) {
  const { t } = useTranslation()
  const [form, setForm] = useState({ recipient_name: '', phone: '', address: '' })
  const [state, setState] = useState('') // '' | saving | saved | error
  useEffect(() => { getShipping1688().then(setForm).catch(() => {}) }, [])
  async function save() {
    setState('saving')
    try { setForm(await saveShipping1688(form)); setState('saved') } catch { setState('error') }
  }
  const input = 'w-full border border-gray-300 rounded-lg px-3 py-2 text-sm disabled:bg-gray-50'
  return (
    <div className={`${cardClasses} p-5 space-y-3`}>
      <h2 className="font-bold text-[var(--text-primary)]">{t('page_1688.shipping_title', { defaultValue: 'Shipping Information' })}</h2>
      <div className="grid sm:grid-cols-2 gap-3">
        <div>
          <label className="block text-xs text-gray-500 mb-1">{t('page_1688.recipient_name', { defaultValue: 'Recipient Name' })}</label>
          <input disabled={!canEdit} value={form.recipient_name} onChange={(e) => { setForm({ ...form, recipient_name: e.target.value }); setState('') }} placeholder="收件人姓名" className={input} />
        </div>
        <div>
          <label className="block text-xs text-gray-500 mb-1">{t('page_1688.recipient_phone', { defaultValue: 'Recipient Phone' })}</label>
          <input disabled={!canEdit} value={form.phone} onChange={(e) => { setForm({ ...form, phone: e.target.value }); setState('') }} placeholder="收件人手机" className={input} />
        </div>
      </div>
      <div>
        <label className="block text-xs text-gray-500 mb-1">{t('page_1688.shipping_address', { defaultValue: 'Shipping Address' })}</label>
        <textarea disabled={!canEdit} value={form.address} onChange={(e) => { setForm({ ...form, address: e.target.value }); setState('') }} rows={2} placeholder="完整收貨地址" className={input} />
      </div>
      {canEdit && (
        <div className="flex items-center justify-end gap-3">
          {state === 'saved' && <span className="text-xs text-green-700">{t('page_1688.saved', { defaultValue: 'Saved' })}</span>}
          {state === 'error' && <span className="text-xs text-red-600">{t('page_1688.save_failed', { defaultValue: 'Could not save' })}</span>}
          <button onClick={save} disabled={state === 'saving'} className="text-sm font-semibold px-4 py-2 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">{t('page_1688.save_changes', { defaultValue: 'Save Changes' })}</button>
        </div>
      )}
    </div>
  )
}

// All SKUs of one product with their independent 1688 mapping fields. Paste from a spreadsheet (tab / line separated)
// fills the cells from the focused one downwards and to the right; everything is saved at once.
function MappingModal({ product, canEdit, onClose, onSaved }) {
  const { t } = useTranslation()
  const [data, setData] = useState(null)
  const [rows, setRows] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => { getMappingSkus(product.id).then((d) => { setData(d); setRows(d.skus) }) }, [product.id])

  const set = (i, f, v) => setRows((cur) => cur.map((r, k) => (k === i ? { ...r, [f]: v } : r)))
  function onPaste(e, i, f) {
    const text = e.clipboardData.getData('text')
    if (!/[\t\n]/.test(text)) return // a single value pastes normally
    e.preventDefault()
    const lines = text.replace(/\r/g, '').replace(/\n$/, '').split('\n').map((l) => l.split('\t'))
    const startCol = FIELDS.indexOf(f)
    setRows((cur) => cur.map((r, k) => {
      const line = lines[k - i]
      if (!line) return r
      const next = { ...r }
      line.forEach((v, c) => { const field = FIELDS[startCol + c]; if (field) next[field] = v.trim() })
      return next
    }))
  }
  async function save() {
    setBusy(true); setError('')
    try { await saveMappingSkus(product.id, rows); onSaved(); onClose() } catch (e) { setError(e.response?.data?.error || t('page_1688.save_failed', { defaultValue: 'Could not save' })) } finally { setBusy(false) }
  }
  const input = 'w-full border border-gray-300 rounded-full px-3 py-1.5 text-sm disabled:bg-gray-50'

  return (
    <div className="fixed inset-0 z-50 bg-black/40 flex items-center justify-center p-4" onClick={onClose}>
      <div className="bg-white rounded-2xl shadow-xl w-full max-w-3xl max-h-[90vh] overflow-y-auto p-6 space-y-3" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between">
          <h3 className="font-bold text-lg">{product.product_code} — {product.name}</h3>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-700 text-xl leading-none">×</button>
        </div>
        {!data ? <p className="text-sm text-gray-400">…</p> : (
          <>
            <table className="w-full text-sm">
              <thead>
                <tr className="text-left text-xs text-gray-500">
                  <th className="py-1.5 pr-2">{t('page_1688.system_sku', { defaultValue: 'System SKU' })}</th>
                  <th className="pr-2">{t('page_1688.item_ref', { defaultValue: '1688 ID / URL' })}</th>
                  <th className="pr-2">规格1</th>
                  <th>规格2</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r, i) => (
                  <tr key={r.variant_id} className="border-t border-gray-100">
                    <td className="py-1.5 pr-2 font-mono text-xs">{r.sku}</td>
                    {FIELDS.map((f) => (
                      <td key={f} className="pr-2 py-1">
                        <input disabled={!canEdit} value={r[f]} onChange={(e) => set(i, f, e.target.value)} onPaste={(e) => onPaste(e, i, f)} className={input} />
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="text-xs text-gray-400">{t('page_1688.paste_hint', { defaultValue: 'Specifications must match the original 1688 specifications exactly and may be left blank. You can paste several rows from a spreadsheet.' })}</p>
            {error && <p className="text-xs text-red-600">{error}</p>}
            {canEdit && (
              <div className="flex justify-end">
                <button onClick={save} disabled={busy} className="text-sm font-semibold px-4 py-2 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">{t('page_1688.save_mapping', { defaultValue: 'Save Mapping' })}</button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}

export default function Mapping1688() {
  const { t } = useTranslation()
  const canEdit = useCanEdit('mapping_1688')
  const [products, setProducts] = useState(null)
  const [search, setSearch] = useState('')
  const debounced = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const [status, setStatus] = useState('')
  const [open, setOpen] = useState(null)
  const [error, setError] = useState('')

  const load = useCallback(() => {
    listMappingProducts({ q: debounced.trim(), status }).then((d) => { setProducts(d); setError('') })
      .catch(() => setError(t('page_1688.load_failed', { defaultValue: 'Failed to load products.' })))
  }, [debounced, status, t])
  useEffect(() => { load() }, [load])

  return (
    <div className="px-4 sm:px-6 py-6 max-w-5xl space-y-5">
      <div>
        <h1 className="text-xl font-bold text-[var(--text-primary)]">{t('page_1688.title', { defaultValue: '1688 SKU Mapping' })}</h1>
        <p className="text-sm text-gray-500">{t('page_1688.subtitle', { defaultValue: 'Only used to build the 1688 bulk order Excel. It never changes products, SKUs, stock, prices or cost.' })}</p>
      </div>

      <ShippingForm canEdit={canEdit} />

      <div className={`${cardClasses} p-5 space-y-3`}>
        <h2 className="font-bold text-[var(--text-primary)]">{t('page_1688.product_mapping', { defaultValue: 'Product Mapping' })}</h2>
        <div className="flex flex-wrap gap-2">
          <input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('page_1688.search_ph', { defaultValue: 'Search Product / SKU / Supplier' })} className="border border-gray-300 rounded-lg px-3 py-2 text-sm flex-1 min-w-[14rem]" />
          <select value={status} onChange={(e) => setStatus(e.target.value)} className="border border-gray-300 rounded-lg px-3 py-2 text-sm">
            <option value="">{t('page_1688.all_status', { defaultValue: 'All Status' })}</option>
            <option value="full">{t('page_1688.status_full', { defaultValue: 'Fully Mapped' })}</option>
            <option value="partial">{t('page_1688.status_partial', { defaultValue: 'Partially Mapped' })}</option>
            <option value="unmapped">{t('page_1688.status_unmapped', { defaultValue: 'Unmapped' })}</option>
          </select>
        </div>
        {error && <p className="text-sm text-red-600">{error}</p>}
        <div className="overflow-x-auto">
          <table className={tableClasses}>
            <thead>
              <tr className={theadRowClasses}>
                <th className="p-3">{t('page_1688.col_product', { defaultValue: 'Product' })}</th>
                <th className="p-3">{t('page_1688.col_mapping', { defaultValue: 'Mapping' })}</th>
                <th className="p-3">{t('page_1688.col_action', { defaultValue: 'Action' })}</th>
              </tr>
            </thead>
            <tbody className={tbodyClasses}>
              {(products || []).map((p) => (
                <tr key={p.id} className={rowClasses}>
                  <td className="p-3"><p className="font-semibold">{p.product_code}</p><p className="text-xs text-gray-500">{p.name}</p></td>
                  <td className={`p-3 font-semibold tabular-nums ${STATUS_COLOR[p.status]}`}>{p.mapped} / {p.total}</td>
                  <td className="p-3"><button onClick={() => setOpen(p)} className="text-sm font-semibold px-3 py-1 rounded-full border border-gray-300 hover:bg-gray-50">{t('page_1688.mapping_btn', { defaultValue: 'Mapping' })}</button></td>
                </tr>
              ))}
            </tbody>
          </table>
          {products && products.length === 0 && <p className="p-6 text-center text-sm text-gray-400">{t('page_1688.empty', { defaultValue: 'No products from 1688 suppliers.' })}</p>}
        </div>
      </div>

      {open && <MappingModal product={open} canEdit={canEdit} onClose={() => setOpen(null)} onSaved={load} />}
    </div>
  )
}

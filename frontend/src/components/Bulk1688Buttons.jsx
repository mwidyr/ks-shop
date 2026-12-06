import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { getExport1688, importResults1688, getRequisitionShipping1688, saveRequisitionShipping1688 } from '../api/mapping1688'
import { bulk1688Workbook, read1688Results } from '../utils/bulk1688'

// "Export 1688 Excel" and "Import 1688 Order Results" of a requisition whose Source is 1688.
export default function Bulk1688Buttons({ requisition, canEdit, onChanged }) {
  const { t } = useTranslation()
  const fileRef = useRef(null)
  const [busy, setBusy] = useState(false)
  const [unmapped, setUnmapped] = useState(null) // list of SKUs without a 1688 mapping (blocks the export)
  const [shipping, setShipping] = useState(null) // the popup's form
  const [error, setError] = useState('')
  const [result, setResult] = useState(null)

  const fail = (e, fallback) => setError(e?.response?.data?.error || fallback)

  async function startExport() {
    setBusy(true); setError(''); setResult(null)
    try {
      const data = await getExport1688(requisition.id)
      if (data.rows.length === 0) { setError(t('page_1688.nothing_to_export', { defaultValue: 'This requisition has no products to export.' })); return }
      if (data.unmapped.length > 0) { setUnmapped(data.unmapped); return }
      setShipping({ ...data.shipping })
    } catch (e) { fail(e, t('page_1688.export_failed', { defaultValue: 'The export failed.' })) } finally { setBusy(false) }
  }

  async function confirmExport() {
    if (!shipping.recipient_name.trim() || !shipping.phone.trim() || !shipping.address.trim()) {
      setError(t('page_1688.shipping_required', { defaultValue: 'Recipient name, phone number and address are required.' })); return
    }
    setBusy(true); setError('')
    try {
      await saveRequisitionShipping1688(shipping) // kept for the next export, shared by everyone
      const data = await getExport1688(requisition.id) // the latest saved mapping
      if (data.unmapped.length > 0) { setShipping(null); setUnmapped(data.unmapped); return }
      const XLSX = await import('xlsx')
      XLSX.writeFile(bulk1688Workbook(data.rows, data.shipping), `1688_${requisition.requisition_no}.xlsx`)
      setShipping(null)
    } catch (e) { fail(e, t('page_1688.export_failed', { defaultValue: 'The export failed.' })) } finally { setBusy(false) }
  }

  async function onFile(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    setBusy(true); setError(''); setResult(null)
    try {
      const { rows, failed } = read1688Results(await file.arrayBuffer())
      if (rows.length === 0) throw new Error('empty')
      const res = await importResults1688(requisition.id, rows)
      setResult({ ...res, failed })
      onChanged()
    } catch (err) {
      setError(err.response?.data?.error || (err.message === 'columns'
        ? t('page_1688.import_columns', { defaultValue: 'This is not a 1688 order results file (sheet 【系统-已下单】 with columns C and R).' })
        : t('page_1688.import_failed', { defaultValue: 'The file could not be imported.' })))
    } finally { setBusy(false) }
  }

  const warnText = (w) => ({
    sku_not_found: t('page_1688.w_sku_not_found', { defaultValue: 'SKU not in this requisition' }),
    no_order_number: t('page_1688.w_no_order_number', { defaultValue: 'No usable 1688 order number' }),
    conflict: t('page_1688.w_conflict', { defaultValue: 'A different order number for the same supplier section' }),
    order_number_taken: t('page_1688.w_taken', { defaultValue: 'Order number not saved' }),
  }[w.kind] || w.kind)

  return (
    <>
      <button onClick={startExport} disabled={busy} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50 disabled:opacity-40">
        {t('page_1688.export_btn', { defaultValue: 'Export 1688 Excel' })}
      </button>
      {canEdit && (
        <>
          <input ref={fileRef} type="file" accept=".xls,.xlsx" onChange={onFile} className="hidden" />
          <button onClick={() => fileRef.current?.click()} disabled={busy} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50 disabled:opacity-40">
            {t('page_1688.import_btn', { defaultValue: 'Import 1688 Order Results' })}
          </button>
        </>
      )}

      {error && !shipping && <p className="basis-full text-xs text-red-600 text-right">{error}</p>}

      {unmapped && (
        <div className="fixed inset-0 z-50 bg-black/40 flex items-center justify-center p-4" onClick={() => setUnmapped(null)}>
          <div className="bg-white rounded-2xl shadow-xl w-full max-w-md p-6 space-y-3" onClick={(e) => e.stopPropagation()}>
            <h3 className="font-bold text-lg text-red-700">{t('page_1688.unmapped_title', { defaultValue: 'Export blocked: SKUs without a 1688 mapping' })}</h3>
            <p className="text-sm text-gray-600">{t('page_1688.unmapped_hint', { defaultValue: 'Map these SKUs in 1688 Settings, then export again.' })}</p>
            <ul className="max-h-64 overflow-y-auto text-sm divide-y divide-gray-100 border border-gray-100 rounded-lg">
              {unmapped.map((u) => <li key={u.sku} className="px-3 py-1.5"><span className="font-mono">{u.sku}</span> <span className="text-gray-400">{u.product_name}</span></li>)}
            </ul>
            <div className="flex justify-end"><button onClick={() => setUnmapped(null)} className="text-sm font-semibold px-4 py-2 rounded-lg border border-gray-300 text-gray-600">{t('common.close', { defaultValue: 'Close' })}</button></div>
          </div>
        </div>
      )}

      {shipping && (
        <div className="fixed inset-0 z-50 bg-black/40 flex items-center justify-center p-4" onClick={() => setShipping(null)}>
          <div className="bg-white rounded-2xl shadow-xl w-full max-w-lg p-6 space-y-3" onClick={(e) => e.stopPropagation()}>
            <h3 className="font-bold text-lg">{t('page_1688.shipping_title', { defaultValue: 'Shipping Information' })}</h3>
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="block text-xs text-gray-500 mb-1">{t('page_1688.recipient_name', { defaultValue: 'Recipient Name' })}</label>
                <input value={shipping.recipient_name} onChange={(e) => setShipping({ ...shipping, recipient_name: e.target.value })} placeholder="收件人姓名" className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm" />
              </div>
              <div>
                <label className="block text-xs text-gray-500 mb-1">{t('page_1688.recipient_phone', { defaultValue: 'Recipient Phone' })}</label>
                <input value={shipping.phone} onChange={(e) => setShipping({ ...shipping, phone: e.target.value })} placeholder="收件人手机" className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm" />
              </div>
            </div>
            <div>
              <label className="block text-xs text-gray-500 mb-1">{t('page_1688.shipping_address', { defaultValue: 'Shipping Address' })}</label>
              <textarea value={shipping.address} onChange={(e) => setShipping({ ...shipping, address: e.target.value })} rows={3} placeholder="完整收貨地址" className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm" />
            </div>
            <p className="text-xs text-gray-400">{t('page_1688.shipping_saved_hint', { defaultValue: 'Saved for the next export and shared by everyone.' })}</p>
            {error && <p className="text-xs text-red-600">{error}</p>}
            <div className="flex justify-end gap-2">
              <button onClick={() => setShipping(null)} className="text-sm font-semibold px-4 py-2 rounded-lg border border-gray-300 text-gray-600">{t('common.cancel')}</button>
              <button onClick={confirmExport} disabled={busy} className="text-sm font-semibold px-4 py-2 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">{t('page_1688.export_confirm', { defaultValue: 'Export' })}</button>
            </div>
          </div>
        </div>
      )}

      {result && (
        <div className="fixed inset-0 z-50 bg-black/40 flex items-center justify-center p-4" onClick={() => setResult(null)}>
          <div className="bg-white rounded-2xl shadow-xl w-full max-w-lg p-6 space-y-3" onClick={(e) => e.stopPropagation()}>
            <h3 className="font-bold text-lg">{t('page_1688.import_result_title', { defaultValue: '1688 order results' })}</h3>
            <p className="text-sm text-green-700 font-semibold">{t('page_1688.import_assigned', { defaultValue: '{{n}} supplier section(s) got their Order Number.', n: result.assigned })}</p>
            {(result.warnings.length > 0 || result.failed.length > 0) && (
              <ul className="max-h-64 overflow-y-auto text-xs text-amber-700 list-disc pl-4 space-y-0.5">
                {result.warnings.map((w, i) => <li key={`w${i}`}>{warnText(w)}: {[w.sku, w.order_number, w.detail].filter(Boolean).join(' · ')}</li>)}
                {result.failed.map((f, i) => <li key={`f${i}`}>{t('page_1688.w_not_ordered', { defaultValue: 'Not ordered on 1688' })}: {[f.sku, f.reason].filter(Boolean).join(' · ')}</li>)}
              </ul>
            )}
            <div className="flex justify-end"><button onClick={() => setResult(null)} className="text-sm font-semibold px-4 py-2 rounded-lg border border-gray-300 text-gray-600">{t('common.close', { defaultValue: 'Close' })}</button></div>
          </div>
        </div>
      )}
    </>
  )
}

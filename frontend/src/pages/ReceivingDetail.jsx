import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router-dom'
import {
  getReceiving, savePackage, confirmPackage, resolveDiscrepancy, closeRemaining,
  getReceivingExport, markReceivingExported, uploadReceivingPhoto, addPackagePhoto, deletePackagePhoto,
} from '../api/receiving'
import { cardClasses } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { resolveUrl } from '../utils/image'
import { RECEIVING_STATUS_STYLE } from './Receiving'

function Thumb({ url, onPreview }) {
  if (!url) return <div className="w-12 h-12 rounded bg-gray-100" />
  return <img src={resolveUrl(url)} alt="" onClick={() => onPreview(resolveUrl(url))} className="w-12 h-12 rounded object-cover cursor-zoom-in border border-gray-200" />
}

function PackageSection({ pkg, canEdit, canEditExpected, onChanged, onPreview, open, onToggle }) {
  const { t } = useTranslation()
  const confirmed = !!pkg.confirmed_at
  const [qty, setQty] = useState(() => Object.fromEntries(pkg.items.map((i) => [i.id, i.actual_qty ?? ''])))
  const [exp, setExp] = useState(() => Object.fromEntries(pkg.items.map((i) => [i.id, i.expected_qty])))
  const [note, setNote] = useState(pkg.note || '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const payload = () => ({
    note,
    items: pkg.items.map((i) => ({
      id: i.id,
      actual_qty: qty[i.id] === '' ? null : Number(qty[i.id]),
      ...(canEditExpected ? { expected_qty: Number(exp[i.id]) } : {}),
    })),
  })
  async function run(fn) {
    setBusy(true); setErr('')
    try { await fn(); await onChanged() } catch (e) { setErr(e.response?.data?.error || t('page_receiving.err_action', { defaultValue: 'Action failed.' })) } finally { setBusy(false) }
  }
  async function onPhoto(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    run(async () => { const { url } = await uploadReceivingPhoto(file); await addPackagePhoto(pkg.id, url) })
  }
  const expectedTotal = pkg.items.reduce((n, i) => n + (canEditExpected ? Number(exp[i.id]) || 0 : i.expected_qty), 0)
  const actualTotal = pkg.items.reduce((n, i) => n + (Number(qty[i.id]) || 0), 0)

  return (
    <div className={`${cardClasses} overflow-hidden receiving-section`}>
      <button onClick={onToggle} className="w-full flex items-center justify-between gap-2 p-4 text-left">
        <span className="font-mono font-semibold text-brand-700">{pkg.cn_number}</span>
        <span className="flex items-center gap-2 text-xs">
          <span className="text-gray-500 tabular-nums">{actualTotal}/{expectedTotal} {t('page_receiving.pcs', { defaultValue: 'pcs' })}</span>
          {confirmed && <span className="font-semibold px-2 py-0.5 rounded-full bg-green-100 text-green-700">{t('page_receiving.confirmed', { defaultValue: 'Confirmed' })}</span>}
          {pkg.discrepancy && !pkg.discrepancy_resolved && <span className="font-semibold px-2 py-0.5 rounded-full bg-red-100 text-red-700">{t('page_receiving.discrepancy', { defaultValue: 'Discrepancy' })}</span>}
          <span className="text-gray-400 print:hidden">{open ? '▾' : '▸'}</span>
        </span>
      </button>
      {open && (
        <div className="px-4 pb-4 space-y-3">
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="text-left text-xs text-gray-500">
                  <th className="py-1.5 pr-2">{t('page_receiving.col_image', { defaultValue: 'Image' })}</th>
                  <th className="pr-2">{t('page_receiving.col_product', { defaultValue: 'Product' })}</th>
                  <th className="pr-2">{t('page_receiving.col_order', { defaultValue: 'Order' })}</th>
                  <th className="pr-2 text-right">{t('page_receiving.col_expected', { defaultValue: 'Expected' })}</th>
                  <th className="pr-2 text-right">{t('page_receiving.col_actual', { defaultValue: 'Actual' })}</th>
                  <th className="text-right">{t('page_receiving.col_diff', { defaultValue: 'Difference' })}</th>
                </tr>
              </thead>
              <tbody>
                {pkg.items.map((i) => {
                  const a = qty[i.id] === '' ? null : Number(qty[i.id])
                  const e = canEditExpected ? Number(exp[i.id]) || 0 : i.expected_qty
                  const diff = a == null ? null : a - e
                  return (
                    <tr key={i.id} className="border-t border-gray-100 align-middle">
                      <td className="py-2 pr-2"><Thumb url={i.image_url} onPreview={onPreview} /></td>
                      <td className="pr-2">
                        <p className="font-semibold text-gray-800">{i.product_code || i.sku}</p>
                        <p className="text-xs text-gray-500">{i.sku} · {[i.color, i.size].filter(Boolean).join(' / ')}</p>
                        <p className="text-xs text-gray-400">{i.product_name}</p>
                      </td>
                      <td className="pr-2 font-mono text-xs">{i.order_number}</td>
                      <td className="pr-2 text-right tabular-nums">
                        {canEditExpected && !confirmed
                          ? <input type="number" min="0" value={exp[i.id]} onChange={(ev) => setExp({ ...exp, [i.id]: ev.target.value })} className="w-16 border border-gray-300 rounded px-1.5 py-1 text-right" />
                          : e}
                      </td>
                      <td className="pr-2 text-right">
                        {confirmed || !canEdit
                          ? <span className="tabular-nums">{a ?? '–'}</span>
                          : <input type="number" min="0" value={qty[i.id]} onChange={(ev) => setQty({ ...qty, [i.id]: ev.target.value })} className="w-16 border border-gray-300 rounded px-1.5 py-1 text-right" />}
                      </td>
                      <td className={`text-right tabular-nums font-semibold ${diff ? 'text-red-600' : 'text-gray-500'}`}>{diff == null ? '–' : diff > 0 ? `+${diff}` : diff}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>

          <div>
            <label className="text-xs font-semibold text-gray-500">{t('page_receiving.notes', { defaultValue: 'Notes' })}</label>
            <textarea value={note} onChange={(e) => setNote(e.target.value)} disabled={confirmed || !canEdit} rows={2}
              className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm disabled:bg-gray-50" />
          </div>

          <div className="flex flex-wrap gap-2 items-center">
            {pkg.photos.map((p) => (
              <div key={p.id} className="relative">
                <img src={resolveUrl(p.url)} alt="" onClick={() => onPreview(resolveUrl(p.url))} className="w-16 h-16 rounded object-cover cursor-zoom-in border border-gray-200" />
                {canEdit && !confirmed && (
                  <button onClick={() => run(() => deletePackagePhoto(p.id))} className="absolute -top-1.5 -right-1.5 w-5 h-5 rounded-full bg-red-600 text-white text-xs print:hidden">×</button>
                )}
              </div>
            ))}
            {canEdit && !confirmed && (
              <label className="text-xs font-semibold px-3 py-2 rounded-lg border border-dashed border-gray-300 text-gray-600 cursor-pointer hover:bg-gray-50 print:hidden">
                + {t('page_receiving.add_photo', { defaultValue: 'Add photo' })}
                <input type="file" accept="image/*" onChange={onPhoto} className="hidden" />
              </label>
            )}
          </div>

          {err && <p className="text-xs text-red-600">{err}</p>}

          {canEdit && !confirmed && (
            <div className="flex gap-2 print:hidden">
              <button disabled={busy} onClick={() => run(() => savePackage(pkg.id, payload()))}
                className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-700 hover:bg-gray-50 disabled:opacity-40">
                {t('page_receiving.save', { defaultValue: 'Save' })}
              </button>
              <button disabled={busy} onClick={() => run(() => confirmPackage(pkg.id, payload()))}
                className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
                {t('page_receiving.confirm', { defaultValue: 'Confirm receiving' })}
              </button>
            </div>
          )}

          {pkg.discrepancy && (
            <div className="rounded-lg bg-red-50 border border-red-100 p-3 text-sm">
              {pkg.discrepancy_resolved ? (
                <p className="text-green-700">{t('page_receiving.resolved', { defaultValue: 'Resolved' })}: {pkg.discrepancy_note}</p>
              ) : (
                canEditExpected && (
                  <button disabled={busy} className="text-sm font-semibold text-red-700 hover:underline print:hidden"
                    onClick={() => {
                      const n = window.prompt(t('page_receiving.resolve_prompt', { defaultValue: 'Resolution note' }))
                      if (n != null) run(() => resolveDiscrepancy(pkg.id, n))
                    }}>
                    {t('page_receiving.resolve', { defaultValue: 'Mark discrepancy resolved' })}
                  </button>
                )
              )}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

export default function ReceivingDetail() {
  const { t } = useTranslation()
  const { id } = useParams()
  const navigate = useNavigate()
  const canEdit = useCanEdit('receiving')
  const [data, setData] = useState(null)
  const [error, setError] = useState('')
  const [openIds, setOpenIds] = useState(null)
  const [preview, setPreview] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      const d = await getReceiving(id)
      setData(d)
      setOpenIds((cur) => cur ?? new Set(d.packages.filter((p) => !p.confirmed_at).map((p) => p.id)))
      setError('')
    } catch (e) {
      setError(e.response?.data?.error || t('page_receiving.err_load_detail', { defaultValue: 'Failed to load this shipment.' }))
    }
  }, [id, t])
  useEffect(() => { load() }, [load])

  if (error) return <p className="p-6 text-sm text-red-600">{error}</p>
  if (!data) return <p className="p-6 text-sm text-gray-400">…</p>

  const { shipment, packages, orders } = data
  const allConfirmed = packages.length > 0 && packages.every((p) => p.confirmed_at)
  const toggle = (pid) => setOpenIds((cur) => { const n = new Set(cur); n.has(pid) ? n.delete(pid) : n.add(pid); return n })

  async function exportWms() {
    setBusy(true)
    try {
      const [XLSX, { WMS_STOCK_IN_SHEET, WMS_DATE_FORMAT, receivingStockInSheetData }, ex] = await Promise.all([
        import('xlsx'), import('../utils/requisitionExcel'), getReceivingExport(id),
      ])
      const sheet = receivingStockInSheetData(ex.tw_number, ex.rows)
      const ws = XLSX.utils.aoa_to_sheet(sheet, { cellDates: true })
      sheet.forEach((_, i) => { const c = ws[XLSX.utils.encode_cell({ r: i, c: 0 })]; if (i > 0 && c && c.t === 'd') c.z = WMS_DATE_FORMAT })
      ws['!cols'] = sheet[0].map((_, i) => ({ wch: i === 0 ? 16 : 12 }))
      const wb = XLSX.utils.book_new()
      XLSX.utils.book_append_sheet(wb, ws, WMS_STOCK_IN_SHEET)
      XLSX.writeFile(wb, `進倉單匯入_${ex.tw_number}.xlsx`)
      if (!ex.exported_at) await markReceivingExported(id)
      await load()
    } catch (e) {
      window.alert(e.response?.data?.error || t('page_receiving.err_export', { defaultValue: 'The export failed.' }))
    } finally { setBusy(false) }
  }

  function printPdf() {
    setOpenIds(new Set(packages.map((p) => p.id)))
    setTimeout(() => window.print(), 100)
  }

  async function close(order) {
    if (!window.confirm(t('page_receiving.close_confirm', { defaultValue: 'Close the remaining quantity of {{n}}? It will no longer be expected.', n: order.order_number }))) return
    try { await closeRemaining(order.id); await load() } catch (e) { window.alert(e.response?.data?.error || t('page_receiving.err_action', { defaultValue: 'Action failed.' })) }
  }

  return (
    <div className="px-4 sm:px-6 py-6 max-w-6xl space-y-4">
      <button onClick={() => navigate('/receiving')} className="text-sm text-gray-500 hover:text-gray-800 print:hidden">← {t('page_receiving.back', { defaultValue: 'Receiving Workbench' })}</button>

      <div className={`${cardClasses} p-5 flex flex-wrap items-center justify-between gap-3`}>
        <div className="flex items-center gap-2">
          <h2 className="font-bold text-lg font-mono">{shipment.tw_number}</h2>
          <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[shipment.status]}`}>{t(`page_receiving.status_${shipment.status}`, { defaultValue: shipment.status.replace('_', ' ') })}</span>
          <span className="text-xs text-gray-500">{shipment.confirmed_packages}/{shipment.cn_package_count} {t('page_receiving.packages', { defaultValue: 'packages' })}</span>
        </div>
        <div className="flex gap-2 print:hidden">
          <button onClick={printPdf} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50">{t('page_receiving.print', { defaultValue: 'Print PDF' })}</button>
          {canEdit && (
            <button onClick={exportWms} disabled={!allConfirmed || busy} title={allConfirmed ? '' : t('page_receiving.export_hint', { defaultValue: 'Confirm every CN package first' })}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
              {shipment.exported_at ? t('page_receiving.export_again', { defaultValue: 'Download WMS file again' }) : t('page_receiving.export_wms', { defaultValue: 'Export WMS Excel' })}
            </button>
          )}
        </div>
      </div>

      {packages.map((p) => (
        <PackageSection key={p.id} pkg={p} canEdit={canEdit} canEditExpected={!!data.can_edit_expected} onChanged={load} onPreview={setPreview}
          open={openIds?.has(p.id)} onToggle={() => toggle(p.id)} />
      ))}

      <div className={`${cardClasses} p-5 space-y-3`}>
        <h3 className="font-semibold text-gray-800">{t('page_receiving.orders_title', { defaultValue: 'Procurement Orders' })}</h3>
        {orders.map((o) => (
          <div key={o.id} className="border border-gray-200 rounded-lg p-3 space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
              <div>
                <span className="font-mono font-semibold">{o.order_number}</span>
                <span className="text-gray-400"> · {o.order_date}{o.source_pr ? ` · ${o.source_pr}` : ''}{o.supplier ? ` · ${o.supplier}` : ''}</span>
                <p className="text-xs text-gray-500">CN: {o.cn_numbers.join(', ') || '–'} · TW: {o.tw_numbers.join(', ') || '–'}</p>
              </div>
              {data.can_edit_expected && o.status !== 'received' && o.lines.some((l) => l.remaining_qty > 0) && (
                <button onClick={() => close(o)} className="text-xs font-semibold px-2.5 py-1 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50 print:hidden">
                  {t('page_receiving.close_remaining', { defaultValue: 'Close remaining' })}
                </button>
              )}
            </div>
            <table className="w-full text-xs">
              <thead><tr className="text-left text-gray-500"><th className="py-1">SKU</th><th className="text-right">{t('page_receiving.col_ordered', { defaultValue: 'Ordered' })}</th><th className="text-right">{t('page_receiving.col_received', { defaultValue: 'Received' })}</th><th className="text-right">{t('page_receiving.col_closed', { defaultValue: 'Closed' })}</th><th className="text-right">{t('page_receiving.col_remaining', { defaultValue: 'Remaining' })}</th></tr></thead>
              <tbody>
                {o.lines.map((l, i) => (
                  <tr key={i} className="border-t border-gray-100">
                    <td className="py-1">{l.sku}</td>
                    <td className="text-right tabular-nums">{l.order_qty}</td>
                    <td className="text-right tabular-nums">{l.received_qty}</td>
                    <td className="text-right tabular-nums">{l.closed_qty}</td>
                    <td className="text-right tabular-nums font-semibold">{l.remaining_qty}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}
      </div>

      {preview && (
        <div className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4 print:hidden" onClick={() => setPreview('')}>
          <img src={preview} alt="" className="max-w-full max-h-full rounded-lg" />
        </div>
      )}
    </div>
  )
}

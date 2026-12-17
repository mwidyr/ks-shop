import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { getReceiving, saveReceiving, confirmReceiving, reopenReceiving, getReceivingExport, markReceivingExported } from '../api/receiving'
import { cardClasses } from '../components/Table'
import { useAuth } from '../context/AuthContext'
import { useCanEdit } from '../context/AccessContext'
import { useMasterData } from '../context/MasterDataContext'
import { resolveUrl } from '../utils/image'
import { RECEIVING_STATUS_STYLE } from './Receiving'

function Thumb({ url, onPreview }) {
  if (!url) return <div className="w-12 h-12 rounded bg-gray-100" />
  return <img src={resolveUrl(url)} alt="" onClick={() => onPreview(resolveUrl(url))} className="w-12 h-12 rounded object-cover cursor-zoom-in border border-gray-200" />
}

// Negative red, positive orange, zero in the normal text colour.
const diffClass = (d) => (d < 0 ? 'text-red-600' : d > 0 ? 'text-orange-500' : 'text-[var(--text-primary)]')
const signed = (d) => (d > 0 ? `+${d}` : String(d))

function PurchaseSection({ sec, twId, canEdit, onChanged, onPreview, onExport, canSeeProcurement }) {
  const { t } = useTranslation()
  const { translateColor } = useMasterData()
  const { user } = useAuth()
  const confirmed = !!sec.confirmed_at
  const [qty, setQty] = useState(() => Object.fromEntries(sec.lines.map((l) => [l.purchase_item_id, l.received_qty ?? ''])))
  const [note, setNote] = useState(sec.note || '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const payload = () => ({
    note,
    items: sec.lines.map((l) => ({ purchase_item_id: l.purchase_item_id, qty: qty[l.purchase_item_id] === '' ? null : Number(qty[l.purchase_item_id]) })),
  })
  async function run(fn) {
    setBusy(true); setErr('')
    try { await fn(); await onChanged() } catch (e) { setErr(e.response?.data?.error || t('page_receiving.err_action', { defaultValue: 'Action failed.' })) } finally { setBusy(false) }
  }
  const typed = sec.lines.some((l) => qty[l.purchase_item_id] !== '')
  const confirmNow = () => {
    const msg = typed
      ? t('page_receiving.confirm_msg', { defaultValue: 'Confirm receiving of {{n}}? After this, only a superuser can reopen it to correct the quantities, until the WMS Excel is exported.', n: sec.po_number })
      : t('page_receiving.confirm_empty_msg', { defaultValue: 'No quantity was entered for {{n}} - confirm that nothing arrived?', n: sec.po_number })
    if (window.confirm(msg)) run(() => confirmReceiving(twId, sec.purchase_id, payload()))
  }
  const reopenNow = () => {
    if (window.confirm(t('page_receiving.reopen_msg', { defaultValue: 'Reopen the receiving of {{n}}? The confirmation is undone (stock, incoming and cost records) and the quantities can be corrected and confirmed again.', n: sec.po_number }))) {
      run(() => reopenReceiving(twId, sec.purchase_id))
    }
  }
  const totals = sec.lines.reduce((a, l) => {
    const typedQty = qty[l.purchase_item_id] === '' ? null : Number(qty[l.purchase_item_id])
    const cur = confirmed ? l.received_qty : typedQty
    a.ordered += l.ordered_qty
    a.prev += l.previous_qty
    a.cur += cur || 0
    return a
  }, { ordered: 0, prev: 0, cur: 0 })

  return (
    <div className={`${cardClasses} p-4 space-y-3 receiving-section`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono font-bold text-brand-700">{sec.po_number}</span>
            <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[sec.status]}`}>{t(`page_receiving.status_${sec.status}`, { defaultValue: sec.status.replace('_', ' ') })}</span>
            {sec.split && <span className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-purple-100 text-purple-700">{t('page_receiving.split_shipment', { defaultValue: 'Split Shipment' })}</span>}
            {confirmed && <span className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-green-100 text-green-700">{t('page_receiving.confirmed', { defaultValue: 'Confirmed' })}</span>}
            {sec.exported_at && <span className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-gray-100 text-gray-600">{t('page_receiving.exported', { defaultValue: 'Exported' })}</span>}
          </div>
          <p className="text-xs text-gray-500 mt-1">
            {t('page_receiving.order_date', { defaultValue: 'Order Date' })}: {sec.order_date}
            {sec.req_no ? ` · ${t('page_receiving.req_no', { defaultValue: 'REQ' })}: ${sec.req_no}` : ''}
            {sec.supplier ? ` · ${t('page_receiving.supplier', { defaultValue: 'Supplier' })}: ${sec.supplier}` : ''}
          </p>
          <div className="text-xs text-gray-500 mt-1 space-y-0.5">
            {sec.cn_numbers.map((c) => (
              <p key={c.id} className={c.in_this_tw ? '' : 'text-gray-400'}>
                CN <span className="font-mono">{c.cn_number}</span> · TW <span className="font-mono">{c.tw_number || '–'}</span>{c.in_this_tw ? '' : ` (${t('page_receiving.other_shipment', { defaultValue: 'other shipment' })})`}
              </p>
            ))}
          </div>
        </div>
        {sec.status === 'exception' && canSeeProcurement && (
          <Link to={`/purchases/${sec.purchase_id}`} className="text-xs font-semibold text-red-700 hover:underline print:hidden">{t('page_receiving.handle_exception', { defaultValue: 'Handle exception →' })}</Link>
        )}
      </div>

      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-xs text-gray-500">
              <th className="py-1.5 pr-2">{t('page_receiving.col_image', { defaultValue: 'Image' })}</th>
              <th className="pr-2">{t('page_receiving.col_product_code', { defaultValue: 'Product Code' })}</th>
              <th className="pr-2">{t('page_receiving.col_product_name', { defaultValue: 'Product Name' })}</th>
              <th className="pr-2">{t('page_receiving.col_color_size', { defaultValue: 'Color / Size' })}</th>
              <th className="pr-2 text-right">{t('page_receiving.col_ordered_qty', { defaultValue: 'Ordered QTY' })}</th>
              <th className="pr-2 text-right">{t('page_receiving.col_previous', { defaultValue: 'Previously Received' })}</th>
              <th className="pr-2 text-right">{t('page_receiving.col_received_qty', { defaultValue: 'Received QTY' })}</th>
              <th className="text-right">{t('page_receiving.col_diff', { defaultValue: 'Difference' })}</th>
            </tr>
          </thead>
          <tbody>
            {sec.lines.map((l) => {
              const raw = qty[l.purchase_item_id]
              const cur = confirmed ? l.received_qty : (raw === '' ? null : Number(raw))
              const diff = cur == null ? null : l.previous_qty + cur - l.ordered_qty
              return (
                <tr key={l.purchase_item_id} className="border-t border-gray-100 align-middle">
                  <td className="py-2 pr-2"><Thumb url={l.image_url} onPreview={onPreview} /></td>
                  <td className="pr-2">
                    <p className="font-semibold text-brand-700">{l.sku || l.product_code}</p>
                    {l.supplier_code && <p className="text-xs text-gray-500">{t('page_receiving.supplier_code', { defaultValue: 'Vendor Item Code' })}: {l.supplier_code}</p>}
                  </td>
                  <td className="pr-2 text-gray-800">{l.product_name}</td>
                  <td className="pr-2 text-gray-600">{[translateColor(l.color), l.size].filter(Boolean).join(' / ')}</td>
                  <td className="pr-2 text-right tabular-nums">{l.ordered_qty}</td>
                  <td className="pr-2 text-right tabular-nums text-gray-500">{l.previous_qty}</td>
                  <td className="pr-2 text-right">
                    {confirmed || !canEdit
                      ? <span className="tabular-nums">{cur ?? '–'}</span>
                      : <input type="number" min="0" value={raw} onChange={(e) => setQty({ ...qty, [l.purchase_item_id]: e.target.value })}
                          className="w-20 border border-gray-300 rounded px-1.5 py-1 text-right" />}
                  </td>
                  <td className={`text-right tabular-nums font-semibold ${diff == null ? 'text-gray-400' : diffClass(diff)}`}>{diff == null ? '–' : signed(diff)}</td>
                </tr>
              )
            })}
            <tr className="border-t border-gray-200 font-semibold">
              <td colSpan={4} className="py-2">{t('page_receiving.total', { defaultValue: 'Total' })}</td>
              <td className="pr-2 text-right tabular-nums">{totals.ordered}</td>
              <td className="pr-2 text-right tabular-nums text-gray-500">{totals.prev}</td>
              <td className="pr-2 text-right tabular-nums">{totals.cur}</td>
              <td className={`text-right tabular-nums ${diffClass(totals.prev + totals.cur - totals.ordered)}`}>{signed(totals.prev + totals.cur - totals.ordered)}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div>
        <label className="text-xs font-semibold text-gray-500">{t('page_receiving.notes', { defaultValue: 'Notes' })}</label>
        <textarea value={note} onChange={(e) => setNote(e.target.value)} disabled={confirmed || !canEdit} rows={2}
          className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm disabled:bg-gray-50" />
      </div>

      {err && <p className="text-xs text-red-600">{err}</p>}

      <div className="flex flex-wrap gap-2 print:hidden">
        {canEdit && !confirmed && (
          <>
            <button disabled={busy} onClick={() => run(() => saveReceiving(twId, sec.purchase_id, payload()))}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-700 hover:bg-gray-50 disabled:opacity-40">
              {t('page_receiving.save', { defaultValue: 'Save' })}
            </button>
            <button disabled={busy} onClick={confirmNow}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
              {t('page_receiving.confirm', { defaultValue: 'Confirm Receiving' })}
            </button>
          </>
        )}
        {canEdit && confirmed && !sec.exported_at && user?.role === 'super_user' && (
          <button disabled={busy} onClick={reopenNow} data-testid="receiving-reopen"
            className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-amber-500 text-amber-700 hover:bg-amber-50 disabled:opacity-40">
            {t('page_receiving.reopen', { defaultValue: 'Reopen to correct' })}
          </button>
        )}
        {canEdit && confirmed && !sec.exported_at && (
          <button disabled={busy} onClick={() => onExport(sec.purchase_id)}
            className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-brand-600 text-brand-700 hover:bg-brand-50 disabled:opacity-40">
            {t('page_receiving.export_po', { defaultValue: 'Export this order (WMS Excel)' })}
          </button>
        )}
      </div>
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
  const [preview, setPreview] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    try { setData(await getReceiving(id)); setError('') } catch (e) {
      setError(e.response?.data?.error || t('page_receiving.err_load_detail', { defaultValue: 'Failed to load this shipment.' }))
    }
  }, [id, t])
  useEffect(() => { load() }, [load])

  if (error) return <p className="p-6 text-sm text-red-600">{error}</p>
  if (!data) return <p className="p-6 text-sm text-gray-400">…</p>

  const { shipment, sections } = data
  const pendingExport = sections.some((s) => s.confirmed_at && !s.exported_at)

  // TW level (no purchaseId) or one order: both read and then record the same confirmations.
  async function exportWms(purchaseId) {
    setBusy(true)
    try {
      const [XLSX, { WMS_STOCK_IN_SHEET, WMS_DATE_FORMAT, receivingStockInSheetData }, ex] = await Promise.all([
        import('xlsx'), import('../utils/requisitionExcel'), getReceivingExport(id, purchaseId),
      ])
      const sheet = receivingStockInSheetData(ex.tw_number, ex.rows)
      const ws = XLSX.utils.aoa_to_sheet(sheet, { cellDates: true })
      sheet.forEach((_, i) => { const c = ws[XLSX.utils.encode_cell({ r: i, c: 0 })]; if (i > 0 && c && c.t === 'd') c.z = WMS_DATE_FORMAT })
      ws['!cols'] = sheet[0].map((_, i) => ({ wch: i === 0 ? 16 : 12 }))
      const wb = XLSX.utils.book_new()
      XLSX.utils.book_append_sheet(wb, ws, WMS_STOCK_IN_SHEET)
      XLSX.writeFile(wb, `進倉單匯入_${ex.tw_number}${purchaseId ? `_${ex.rows[0]?.order_number || purchaseId}` : ''}.xlsx`)
      await markReceivingExported(id, ex.confirmation_ids)
      await load()
    } catch (e) {
      window.alert(e.response?.data?.error || t('page_receiving.err_export', { defaultValue: 'The export failed.' }))
    } finally { setBusy(false) }
  }

  return (
    <div className="px-4 sm:px-6 py-6 max-w-6xl space-y-4">
      <button onClick={() => navigate('/receiving')} className="text-sm text-gray-500 hover:text-gray-800 print:hidden">← {t('page_receiving.back', { defaultValue: 'Receiving Workbench' })}</button>

      <div className={`${cardClasses} p-5 flex flex-wrap items-center justify-between gap-3`}>
        <div className="flex items-center gap-2">
          <h2 className="font-bold text-lg font-mono">{shipment.tw_number}</h2>
          <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[shipment.status]}`}>{t(`page_receiving.status_${shipment.status}`, { defaultValue: shipment.status.replace('_', ' ') })}</span>
          <span className="text-xs text-gray-500">{shipment.confirmed_orders}/{shipment.procurement_order_count} {t('page_receiving.orders_short', { defaultValue: 'orders' })} · {shipment.cn_package_count} {t('page_receiving.packages', { defaultValue: 'packages' })}</span>
        </div>
        <div className="flex gap-2 print:hidden">
          <button onClick={() => window.print()} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50">{t('page_receiving.print', { defaultValue: 'Print PDF' })}</button>
          {canEdit && (
            <button onClick={() => exportWms()} disabled={!pendingExport || busy} title={pendingExport ? '' : t('page_receiving.export_hint', { defaultValue: 'Nothing confirmed is waiting to be exported' })}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
              {t('page_receiving.export_wms', { defaultValue: 'Export all confirmed (WMS Excel)' })}
            </button>
          )}
        </div>
      </div>

      {sections.map((s) => (
        <PurchaseSection key={`${s.purchase_id}-${s.confirmed_at || 'open'}`} sec={s} twId={id} canEdit={canEdit} onChanged={load} onPreview={setPreview}
          onExport={exportWms} canSeeProcurement={!!data.can_see_procurement} />
      ))}

      {preview && (
        <div className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4 print:hidden" onClick={() => setPreview('')}>
          <img src={preview} alt="" className="max-w-full max-h-full rounded-lg" />
        </div>
      )}
    </div>
  )
}

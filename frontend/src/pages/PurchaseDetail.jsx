import PRNotes from '../components/PRNotes'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  getPurchase, updatePurchase, deletePurchase, supplierReshipment, closePurchaseOrder,
} from '../api/purchases'
import TrackingNumbers from '../components/TrackingNumbers'
import { formatCNY } from '../utils/format'
import { tableClasses, theadRowClasses, tbodyClasses, cardClasses } from '../components/Table'
import { useMasterData } from '../context/MasterDataContext'
import { purchaseStatusColors } from './Purchases'

const isOpen = (status) => status === 'ordered' || status === 'pending_arrival' || status === 'partially_received'

// Full detail page for ONE Procurement Order. The status is derived by the system (In Progress -> Exception Handling ->
// Completed) and read-only; every receiving operation happens in the Receiving Workbench.
const diffClass = (d) => (d < 0 ? 'text-red-600' : d > 0 ? 'text-orange-500' : 'text-[var(--text-primary)]')
export default function PurchaseDetail() {
  const { t } = useTranslation()
  const { id } = useParams()
  const navigate = useNavigate()
  const { translateColor } = useMasterData()
  const [purchase, setPurchase] = useState(null)
  const [missing, setMissing] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState(false)
  const [form, setForm] = useState(null)

  function reload() {
    return getPurchase(id).then(setPurchase).catch(() => setMissing(true))
  }
  useEffect(() => { setPurchase(null); setMissing(false); reload() }, [id]) // eslint-disable-line react-hooks/exhaustive-deps

  if (missing) return <div className="px-6 py-16 text-center text-gray-500">{t('page_purchases.not_found')}</div>
  if (!purchase) return <div className="px-6 py-16 text-center text-gray-500">{t('common.loading')}</div>

  const open = isOpen(purchase.status)
  const waiting = purchase.status === 'ordered' || purchase.status === 'pending_arrival'
  const status = purchase.display_status || purchase.status
  const itemsTotal = purchase.items.reduce((s, it) => s + it.qty * it.unit_cost, 0)
  // #134: discount / shipping / extra make the PO total match the supplier invoice (RMB).
  const adjFields = ['discount_amount', 'shipping_amount', 'extra_amount']
  const adjOf = (src) => (Number(src.shipping_amount) || 0) + (Number(src.extra_amount) || 0) - (Number(src.discount_amount) || 0)
  const total = itemsTotal + adjOf(editing && form ? form : purchase)
  const totalQty = purchase.items.reduce((s, it) => s + it.qty, 0)
  const receivedQty = purchase.items.reduce((s, it) => s + (it.received_qty || 0), 0)

  function startEdit() {
    setForm({
      notes: purchase.notes || '',
      items: purchase.items.map((it) => ({ id: it.id, qty: it.qty, unit_cost: it.unit_cost })),
      exchange_rate: purchase.exchange_rate ?? '',
      discount_amount: purchase.discount_amount || 0,
      shipping_amount: purchase.shipping_amount || 0,
      extra_amount: purchase.extra_amount || 0,
    })
    setEditing(true)
  }

  async function run(fn) {
    setBusy(true)
    setError('')
    try { await fn() } catch (err) { setError(err.response?.data?.error || t('page_purchases.delete_failed')) } finally { setBusy(false) }
  }

  const saveEdit = () => run(async () => {
    const { exchange_rate: rate, ...rest } = form
    await updatePurchase(purchase.id, {
      ...rest,
      ...Object.fromEntries(adjFields.map((f) => [f, Number(form[f]) || 0])),
      ...(rate !== '' && rate != null ? { exchange_rate: Number(rate) } : {}),
    })
    setEditing(false)
    await reload()
  })
  const remove = () => run(async () => { await deletePurchase(purchase.id); navigate('/purchases') })
  const reshipment = () => window.confirm(t('page_purchases.reshipment_confirm', { defaultValue: 'Record a supplier reshipment? The order moves to the Pending Reshipment tab and keeps its Exception Handling status.' }))
    && run(async () => { await supplierReshipment(purchase.id); await reload() })
  const closeOrder = () => window.confirm(t('page_purchases.close_order_confirm', { defaultValue: 'Close this order? It becomes Completed and moves to History; the ordered, received and difference quantities are kept.' }))
    && run(async () => { await closePurchaseOrder(purchase.id); await reload() })

  return (
    <div className="px-4 sm:px-6 py-6 max-w-6xl space-y-4">
      <button onClick={() => navigate('/purchases')} className="text-sm text-gray-500 hover:text-gray-800">← {t('page_purchases.back_to_list')}</button>

      <div className={`${cardClasses} p-5`}>
        <div className="flex items-center justify-between flex-wrap gap-2 mb-3">
          <div className="flex items-center gap-2 flex-wrap">
            <h2 className="font-bold text-lg text-[var(--text-primary)]">{purchase.po_number}</h2>
            <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${purchaseStatusColors[status]}`}>{t(`page_purchases.status_${status}`, { defaultValue: status.replace('_', ' ') })}</span>
            {purchase.exception_closed && <span className="text-[11px] text-gray-500">{t('page_purchases.closed_with_difference', { defaultValue: 'Closed with a difference' })}</span>}
          </div>
          <div className="flex gap-2">
            {open && !editing && <button onClick={startEdit} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50">{t('common.edit')}</button>}
            {waiting && <button onClick={remove} disabled={busy} className="text-sm font-semibold px-3 py-1.5 text-red-600 hover:underline">{t('common.delete')}</button>}
          </div>
        </div>

        {status === 'exception' && (
          <div className="rounded-lg bg-red-50 border border-red-100 p-3 mb-3 text-sm space-y-2">
            <p className="font-semibold text-red-700">{t('page_purchases.exception_title', { defaultValue: 'Exception Handling' })}</p>
            <p className="text-xs text-red-700">{t('page_purchases.exception_hint', { defaultValue: 'Every package has arrived but the received quantity differs from the ordered quantity.' })}</p>
            {purchase.reshipment && <p className="text-xs text-gray-600">{t('page_purchases.reshipment_recorded', { defaultValue: 'Supplier reshipment recorded.' })}</p>}
            <div className="flex gap-2">
              {!purchase.reshipment && (
                <button onClick={reshipment} disabled={busy} className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 bg-white text-gray-700 hover:bg-gray-50 disabled:opacity-40">
                  {t('page_purchases.supplier_reshipment', { defaultValue: 'Supplier Reshipment' })}
                </button>
              )}
              <button onClick={closeOrder} disabled={busy} className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
                {t('page_purchases.close_order', { defaultValue: 'Close Order' })}
              </button>
            </div>
          </div>
        )}

        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 text-sm">
          <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.th_supplier')}</p><p className="text-gray-700">{purchase.supplier_name}</p></div>
          <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.label_order_date').replace(' *', '')}</p><p className="text-gray-700">{purchase.order_date}</p></div>
          <div>
            <p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.source_pr_label')}</p>
            {purchase.source_pr_no
              ? <Link to={`/purchase-requisitions/${purchase.source_pr_id}`} className="font-mono text-xs text-brand-600 hover:underline">{purchase.source_pr_no}</Link>
              : <p className="text-gray-700">-</p>}
          </div>
        </div>
        {error && <p className="text-xs text-red-600 mt-2">{error}</p>}
      </div>

      <TrackingNumbers purchaseId={purchase.id} canEdit={open && !editing} onError={setError} />

      <div className={`${cardClasses} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className={tableClasses}>
            <thead>
              <tr className={theadRowClasses}>
                <th className="p-2 pl-4">{t('page_purchases.col_product_code')}</th>
                <th className="p-2">{t('page_purchases.col_product_name')}</th>
                <th className="p-2">{t('page_purchases.col_color_size')}</th>
                <th className="p-2 text-right">{t('page_purchases.col_unit_cost')}</th>
                <th className="p-2 text-right" title={t('page_purchases.col_landed_cost_hint')}>{t('page_purchases.col_landed_cost')}</th>
                <th className="p-2 text-right">{t('page_purchases.col_amount')}</th>
                <th className="p-2 text-right">{t('page_purchases.col_ordered_qty', { defaultValue: 'Ordered QTY' })}</th>
                <th className="p-2 text-right">{t('page_purchases.col_received_qty', { defaultValue: 'Received QTY' })}</th>
                <th className="p-2 pr-4 text-right">{t('page_purchases.col_difference', { defaultValue: 'Difference' })}</th>
              </tr>
            </thead>
            <tbody className={tbodyClasses}>
              {purchase.items.map((it) => {
                const f = editing ? form.items.find((x) => x.id === it.id) : null
                const qty = f ? Number(f.qty) || 0 : it.qty
                const cost = f ? Number(f.unit_cost) || 0 : it.unit_cost
                const received = it.received_qty || 0
                const diff = received - it.qty
                return (
                  <tr key={it.id} className="border-t border-[var(--table-divider)]">
                    <td className="p-2 pl-4 font-mono text-xs text-brand-600">
                      {it.product_sku || it.sku}
                      {it.supplier_product_code && <p className="text-[11px] text-gray-500 font-sans">{t('page_receiving.supplier_code', { defaultValue: 'Supplier Code' })}: {it.supplier_product_code}</p>}
                    </td>
                    <td className="p-2 text-[var(--text-primary)]">{it.product_name}</td>
                    <td className="p-2 text-[var(--text-secondary)]">{translateColor(it.color)}/{it.size}</td>
                    <td className="p-2 text-right">
                      {f ? (
                        <input type="number" min="0" value={f.unit_cost}
                          onChange={(e) => setForm((s) => ({ ...s, items: s.items.map((x) => (x.id === it.id ? { ...x, unit_cost: e.target.value } : x)) }))}
                          className="w-24 border border-gray-300 rounded-lg px-2 py-1 text-sm text-right" />
                      ) : <span className="text-[var(--text-secondary)]">{formatCNY(it.unit_cost)}</span>}
                    </td>
                    <td className="p-2 text-right text-[var(--text-secondary)]">{formatCNY(it.landed_unit_cost ?? it.unit_cost)}</td>
                    <td className="p-2 text-right font-semibold text-[var(--text-primary)]">{formatCNY(qty * cost)}</td>
                    <td className="p-2 text-right">
                      {f ? (
                        <input type="number" min={Math.max(it.received_qty || 0, 1)} value={f.qty}
                          onChange={(e) => setForm((s) => ({ ...s, items: s.items.map((x) => (x.id === it.id ? { ...x, qty: e.target.value } : x)) }))}
                          className="w-20 border border-gray-300 rounded-lg px-2 py-1 text-sm text-right" />
                      ) : <span className="font-semibold tabular-nums text-[var(--text-primary)]">{it.qty}</span>}
                    </td>
                    <td className="p-2 text-right tabular-nums">{received}</td>
                    <td className={`p-2 pr-4 text-right tabular-nums font-semibold ${diffClass(diff)}`}>{diff > 0 ? `+${diff}` : diff}</td>
                  </tr>
                )
              })}
              <tr className="border-t border-gray-200 font-semibold">
                <td colSpan={5} className="p-2 pl-4">{t('page_receiving.total', { defaultValue: 'Total' })}</td>
                <td className="p-2 text-right">{formatCNY(itemsTotal)}</td>
                <td className="p-2 text-right tabular-nums">{totalQty}</td>
                <td className="p-2 text-right tabular-nums">{receivedQty}</td>
                <td className={`p-2 pr-4 text-right tabular-nums ${diffClass(receivedQty - totalQty)}`}>{receivedQty - totalQty > 0 ? `+${receivedQty - totalQty}` : receivedQty - totalQty}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div className="grid grid-cols-2 sm:grid-cols-5 gap-3 p-4 text-sm border-t border-gray-100">
          <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.label_items_total')}</p><p className="text-gray-700">{formatCNY(itemsTotal)}</p></div>
          {adjFields.map((f) => (
            <div key={f}>
              <p className="text-[11px] text-gray-400 uppercase">{t(`page_purchases.label_${f}`)}</p>
              {editing
                ? <input type="number" min="0" step="0.01" value={form[f]} onChange={(e) => setForm((s) => ({ ...s, [f]: e.target.value }))} className="w-28 border border-gray-300 rounded-lg px-2 py-1 text-sm" />
                : <p className="text-gray-700">{formatCNY(purchase[f] || 0)}</p>}
            </div>
          ))}
          <div title={t('page_purchases.exchange_rate_hint')}>
            <p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.label_exchange_rate')}</p>
            {editing
              ? <input type="number" min="0" step="0.0001" value={form.exchange_rate} onChange={(e) => setForm((s) => ({ ...s, exchange_rate: e.target.value }))} className="w-28 border border-gray-300 rounded-lg px-2 py-1 text-sm" />
              : <p className={purchase.exchange_rate ? 'text-gray-700' : 'text-amber-600'}>{purchase.exchange_rate || t('page_purchases.exchange_rate_missing')}</p>}
          </div>
        </div>
        {editing && (
          <div className="flex gap-2 p-4 pt-0">
            <button onClick={saveEdit} disabled={busy} className="bg-brand-600 hover:bg-brand-700 disabled:opacity-50 text-white text-sm font-semibold px-5 py-2 rounded-full">{t('common.save')}</button>
            <button onClick={() => setEditing(false)} className="text-gray-500 text-sm font-semibold px-5 py-2 hover:underline">{t('common.cancel')}</button>
          </div>
        )}
      </div>

      <div className={`${cardClasses} p-5 text-sm`}>
        <p className="text-[11px] text-gray-400 uppercase">{t('page_purchases.label_notes')}</p>
        {editing
          ? <textarea value={form.notes} onChange={(e) => setForm((f) => ({ ...f, notes: e.target.value }))} rows={2} className="w-full border border-gray-300 rounded-lg px-2 py-1.5 text-sm" />
          : <p className="text-gray-700 whitespace-pre-line">{purchase.notes || '–'}</p>}
        <PRNotes notes={purchase.pr_notes} />
      </div>

      {purchase.change_log?.length > 0 && (
        <details className={`${cardClasses} p-4`}>
          <summary className="text-xs font-semibold text-gray-500 cursor-pointer">{t('page_purchases.change_history_title')}</summary>
          <div className="mt-2 space-y-1">
            {purchase.change_log.map((c, i) => (
              <p key={i} className="text-xs text-gray-500">{c.field_name}: {c.old_value} → {c.new_value} ({c.changed_by}, {new Date(c.changed_at).toLocaleString()})</p>
            ))}
          </div>
        </details>
      )}
    </div>
  )
}

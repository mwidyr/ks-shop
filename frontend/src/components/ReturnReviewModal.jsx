import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { chooseReturnOrder, getReturnRecord, resolveReturnRecord } from '../api/returnRecords'
import StatusPill from './StatusPill'
import { useCanEdit } from '../context/AccessContext'

const RESULT_STYLE = {
  matched: 'text-green-700',
  missing: 'text-red-600 font-semibold',
  extra: 'text-red-600 font-semibold',
  qty_mismatch: 'text-red-600 font-semibold',
}

function Field({ label, children }) {
  return (
    <div>
      <p className="text-[11px] uppercase tracking-wide text-gray-500">{label}</p>
      <p className="text-sm font-semibold text-gray-800 break-all">{children || '-'}</p>
    </div>
  )
}

// Review Return Exception: order information, the item comparison (discrepancies in red), notes and Resolve. A resolved
// return opens read-only with its original discrepancies, note, operator and time.
const uniq = (list) => [...new Set(list.filter(Boolean))]

// Candidates in display units: the orders of one merged shipment travel as one parcel, so they are one block.
function candidateUnits(candidates = []) {
  const units = []
  const byGroup = {}
  for (const c of candidates) {
    if (c.group_id) {
      if (!byGroup[c.group_id]) { byGroup[c.group_id] = { key: `g${c.group_id}`, group: c.group_id, orders: [] }; units.push(byGroup[c.group_id]) }
      byGroup[c.group_id].orders.push(c)
    } else {
      units.push({ key: `o${c.id}`, group: 0, orders: [c] })
    }
  }
  return units
}

export default function ReturnReviewModal({ id, onClose, onChanged }) {
  const { t } = useTranslation()
  const canEdit = useCanEdit()
  const [rec, setRec] = useState(null)
  const [note, setNote] = useState('')
  const [selected, setSelected] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')  // a message, or true for "could not load"

  useEffect(() => {
    getReturnRecord(id).then((r) => { setRec(r); setNote(r.note || ''); setSelected(r.orders?.map((o) => o.id) || []) }).catch(() => setError(true))
  }, [id])

  async function act(fn) {
    setError('')
    setBusy(true)
    try {
      return await fn()
    } catch (err) {
      setError(err.response?.data?.error || t('page_return_mgmt.error_action'))
      return null
    } finally {
      setBusy(false)
    }
  }

  function toggleUnit(unit) {
    const ids = unit.orders.map((o) => o.id)
    setSelected((sel) => (ids.every((i) => sel.includes(i)) ? sel.filter((i) => !ids.includes(i)) : [...new Set([...sel, ...ids])]))
  }

  async function choose() {
    const r = await act(() => chooseReturnOrder(id, selected))
    if (r) { setRec(r); setSelected(r.orders?.map((o) => o.id) || []); onChanged?.() }
  }

  async function resolve() {
    const r = await act(() => resolveReturnRecord(id, note))
    if (r) { onChanged?.(); onClose() }
  }

  const pending = rec?.status === 'exception'
  const order = rec?.orders?.[0]
  const orders = rec?.orders || []
  const cmp = rec?.comparison || []
  const originalItems = cmp.reduce((n, c) => n + (c.order_qty || 0), 0)
  const returnedItems = cmp.reduce((n, c) => n + (c.received_qty || 0), 0)
  const missingItems = cmp.reduce((n, c) => n + (c.order_qty > 0 ? Math.max(c.order_qty - (c.received_qty || 0), 0) : 0), 0)
  const needsChoice = pending && rec.reasons.includes('multiple_orders')
  const notShipped = pending && rec.reasons.includes('not_shipped')

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={onClose}>
      <div className="bg-white rounded-2xl p-6 w-full max-w-xl max-h-[92vh] overflow-y-auto" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-start justify-between mb-4">
          <h2 className="text-lg font-bold text-gray-800">{t('page_return_mgmt.review_title')}</h2>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-xl leading-none">×</button>
        </div>
        {!rec && !error && <p className="text-sm text-gray-400">{t('page_return_mgmt.loading')}</p>}
        {rec && (
          <>
            <div className="grid grid-cols-2 gap-4 pb-4 border-b border-gray-100">
              <Field label={t('page_return_mgmt.f_order_no')}>{orders.map((o) => o.order_no).join(', ')}</Field>
              <Field label={t('page_return_mgmt.f_return_date')}>{rec.return_date}</Field>
              <Field label={t('page_return_mgmt.f_platform_no')}>{uniq(orders.map((o) => o.platform_order_no)).join(', ')}</Field>
              <Field label={t('page_return_mgmt.f_shipping_no')}>{uniq(orders.map((o) => o.tracking_number)).join(', ')}</Field>
              <Field label={t('page_return_mgmt.f_return_no')}>{rec.return_no}</Field>
              <Field label={t('page_return_mgmt.f_phone')}>{rec.customer_phone || order?.customer_phone}</Field>
              <div>
                <p className="text-[11px] uppercase tracking-wide text-gray-500">{t('page_return_mgmt.f_status')}</p>
                {pending
                  ? <p className="text-sm font-semibold text-orange-700">{t('page_return_mgmt.status_pending')}</p>
                  : <p className="text-sm font-semibold text-green-700">{t('page_return_mgmt.status_returned')}</p>}
              </div>
              {order && <Field label={t('page_return_mgmt.f_order_status')}><span className="flex flex-wrap gap-1">{orders.map((o) => <StatusPill key={o.id} status={o.status} />)}</span></Field>}
            </div>

            {pending && rec.reasons.length > 0 && (
              <div className="flex flex-wrap gap-1.5 mt-3">
                {rec.reasons.map((r) => (
                  <span key={r} className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-orange-100 text-orange-700">{t(`page_return_mgmt.reason_${r}`)}</span>
                ))}
              </div>
            )}

            {pending && rec.candidates?.length > 0 && (
              <div className="mt-4">
                <p className="text-sm font-semibold text-gray-800">{needsChoice ? t('page_return_mgmt.choose_title') : t('page_return_mgmt.choose_change_title')}</p>
                <p className="text-xs text-gray-500 mb-1.5">{t('page_return_mgmt.choose_hint')}</p>
                <div className="border border-gray-200 rounded-lg divide-y divide-gray-100">
                  {candidateUnits(rec.candidates).map((unit) => {
                    const checked = unit.orders.every((o) => selected.includes(o.id))
                    return (
                      <label key={unit.key} className={`px-3 py-2 flex items-start gap-3 text-sm ${canEdit ? 'cursor-pointer hover:bg-gray-50' : ''} ${unit.group ? 'border-l-4 border-l-amber-300' : ''}`}>
                        <input type="checkbox" className="mt-1 shrink-0" disabled={!canEdit || busy} checked={checked} onChange={() => toggleUnit(unit)} />
                        <div className="min-w-0 flex-1 space-y-1">
                          {unit.group > 0 && <p className="text-[11px] font-semibold text-amber-700">{t('page_return_mgmt.merged_shipment', { id: unit.group, count: unit.orders.length })}</p>}
                          {unit.orders.map((c) => (
                            <div key={c.id}>
                              <p className="font-semibold text-gray-800">{c.order_no} <StatusPill status={c.status} /></p>
                              <p className="text-xs text-gray-500 truncate">{c.customer_name} · {c.pickup_chain_name} {c.pickup_store_name} · {t('page_return_mgmt.items_count', { count: c.item_qty })}</p>
                            </div>
                          ))}
                        </div>
                      </label>
                    )
                  })}
                </div>
                {canEdit && (
                  <button disabled={busy || selected.length === 0} onClick={choose} className="mt-2 text-xs font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-50">
                    {t('page_return_mgmt.choose_apply', { count: selected.length })}
                  </button>
                )}
              </div>
            )}

            {cmp.length > 0 && (
              <>
                <div className="grid grid-cols-3 gap-2 mt-4">
                  <div className="border border-gray-200 rounded-xl p-3"><p className="text-[11px] text-gray-500">{t('page_return_mgmt.original_items')}</p><p className="text-2xl font-extrabold text-gray-800">{originalItems}</p></div>
                  <div className="border border-gray-200 rounded-xl p-3"><p className="text-[11px] text-gray-500">{t('page_return_mgmt.returned_items')}</p><p className="text-2xl font-extrabold text-gray-800">{returnedItems}</p></div>
                  <div className="border border-gray-200 rounded-xl p-3"><p className="text-[11px] text-gray-500">{t('page_return_mgmt.missing_items')}</p><p className={`text-2xl font-extrabold ${missingItems > 0 ? 'text-red-600' : 'text-gray-800'}`}>{missingItems}</p></div>
                </div>
                <h3 className="font-bold text-gray-800 mt-5 mb-2">{t('page_return_mgmt.item_comparison')}</h3>
                <div className="border border-gray-200 rounded-xl overflow-x-auto">
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="text-left text-[11px] text-gray-500 border-b border-gray-100">
                        <th className="px-3 py-2 font-medium">SKU</th>
                        <th className="px-3 py-2 font-medium text-right">{t('page_return_mgmt.col_ordered')}</th>
                        <th className="px-3 py-2 font-medium text-right">{t('page_return_mgmt.col_expected')}</th>
                        <th className="px-3 py-2 font-medium text-right">{t('page_return_mgmt.col_received')}</th>
                        <th className="px-3 py-2 font-medium">{t('page_return_mgmt.col_result')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-gray-100">
                      {cmp.map((c) => (
                        <tr key={c.sku} className={c.result === 'matched' ? '' : 'bg-red-50/50'}>
                          <td className={`px-3 py-2 ${c.result === 'matched' ? 'text-gray-800' : 'text-red-600'}`}>
                            {c.sku}{c.name && <span className="block text-[11px] text-gray-400 font-normal">{c.name}</span>}
                          </td>
                          <td className="px-3 py-2 text-right">{c.order_qty}</td>
                          <td className="px-3 py-2 text-right">{c.expected_qty}</td>
                          <td className={`px-3 py-2 text-right ${c.received_qty !== c.order_qty ? 'text-red-600 font-semibold' : ''}`}>{c.received_qty}</td>
                          <td className={`px-3 py-2 ${RESULT_STYLE[c.result] || ''}`}>
                            {c.result === 'matched' ? `✓ ${t('page_return_mgmt.result_matched')}` : t(`page_return_mgmt.result_${c.result}`)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )}

            {notShipped && <p className="text-xs text-orange-700 bg-orange-50 rounded-lg px-3 py-2 mt-3">{t('page_return_mgmt.not_shipped_hint')}</p>}

            <div className="mt-4">
              <p className="text-sm font-semibold text-gray-800 mb-1">{t('page_return_mgmt.notes')} <span className="text-xs font-normal text-gray-400">({t('page_return_mgmt.optional')})</span></p>
              <textarea
                value={note}
                onChange={(e) => setNote(e.target.value)}
                disabled={!pending || !canEdit}
                placeholder={t('page_return_mgmt.notes_placeholder')}
                rows={3}
                className="w-full border border-gray-200 rounded-xl px-3 py-2 text-sm disabled:bg-gray-50"
              />
            </div>

            {!pending && rec.resolved_at && (
              <p className="text-xs text-gray-500 mt-2">
                {rec.resolution === 'manual'
                  ? t('page_return_mgmt.resolved_manual', { name: rec.resolved_by || '-', at: new Date(rec.resolved_at).toLocaleString() })
                  : t('page_return_mgmt.resolved_auto', { at: new Date(rec.resolved_at).toLocaleString() })}
              </p>
            )}
            {error && <p className="text-xs text-red-600 mt-2">{error === true ? t('page_return_mgmt.error_load') : error}</p>}

            <div className="flex items-center justify-between mt-5 pt-4 border-t border-gray-100">
              {orders.length === 1 ? (
                <Link to={`/orders/${order.id}`} className="text-sm font-semibold text-brand-600 hover:underline">↗ {t('page_return_mgmt.view_order')}</Link>
              ) : orders.length > 1 ? (
                <div className="flex flex-wrap gap-x-3 gap-y-1">
                  {orders.map((o) => <Link key={o.id} to={`/orders/${o.id}`} className="text-sm font-semibold text-brand-600 hover:underline">↗ {o.order_no}</Link>)}
                </div>
              ) : <span />}
              <div className="flex gap-2">
                <button onClick={onClose} className="px-4 py-2 rounded-lg border border-gray-300 text-sm font-semibold text-gray-700 hover:bg-gray-50">{t('page_return_mgmt.close')}</button>
                {pending && canEdit && (
                  <button
                    onClick={resolve}
                    disabled={busy || needsChoice || notShipped || !rec.orders?.length}
                    className="px-5 py-2 rounded-lg bg-brand-600 text-white text-sm font-semibold hover:bg-brand-700 disabled:opacity-50"
                  >
                    {t('page_return_mgmt.resolve')}
                  </button>
                )}
              </div>
            </div>
          </>
        )}
        {!rec && error && <p className="text-xs text-red-600">{error === true ? t('page_return_mgmt.error_load') : error}</p>}
      </div>
    </div>
  )
}

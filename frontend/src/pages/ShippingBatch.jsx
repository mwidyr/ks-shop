import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { getOrder } from '../api/orders'
import EditOrderModal from '../components/EditOrderModal'
import { useAuth } from '../context/AuthContext'
import { useTranslation } from 'react-i18next'
import { confirmAllNotCreated, confirmNotCreated, removeFromBatch, removeOrdersFromBatch, removeExpiredFromBatch, getBatch, getExportRows, recordExport } from '../api/shippingWorkbench'
import { buildThreePLExcel, buildPosExcel, buildPlatformExcel, downloadBlob, exportFilename, platformFileExt } from '../utils/shipping/excel'
import ImportBox from '../components/shipping/ImportBox'
import BulkCompleteSection from '../components/shipping/BulkCompleteSection'
import StatusPill from '../components/StatusPill'
import {
  BatchStatusPill, Notice, PROVIDERS, ProgressChips, SectionCard, StagePill, Stat,
  batchPath, formatDateTime, ghostBtn, primaryBtn,
} from '../components/shipping/shared'

const RESULT_KINDS = ['711_validation', '711_export', 'fm_result', 'hct_result']
const INSTRUCTION_STEPS = { cvs_711: 6, cvs_familymart: 5, courier: 5 }
const INSTRUCTION_PREFIX = { cvs_711: 'instr_711', cvs_familymart: 'instr_fm', courier: 'instr_hct' }
// which import kinds belong to the "Unmatched or conflicting records" list of each section
const ISSUE_KINDS = { results: RESULT_KINDS }

// Unmatched / conflicting import rows. Repeated and overlapping imports pile these up, and they are
// rarely needed, so the list is collapsed until someone opens it.
function IssueList({ issues, kinds }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const list = issues.filter((i) => kinds.includes(i.kind))
  if (list.length === 0) return null
  return (
    <div className="mt-3">
      <button type="button" onClick={() => setOpen((v) => !v)} aria-expanded={open}
        className="flex items-center gap-1 text-xs font-semibold text-amber-700 hover:underline">
        <span aria-hidden>{open ? '▾' : '▸'}</span> {t('page_shipping_wb.unmatched_records')} ({list.length})
      </button>
      {open && (
        <ul className="mt-1 text-xs text-gray-600 space-y-0.5 max-h-60 overflow-y-auto">
          {list.map((i) => (
            <li key={i.id}><span className="font-semibold">{t(`page_shipping_wb.issue_import_${i.issue}`, { defaultValue: i.issue })}</span> · {i.ref}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

function History({ items, render }) {
  const { t } = useTranslation()
  if (items.length === 0) return <p className="text-xs text-gray-400 mt-3">{t('page_shipping_wb.no_history')}</p>
  return (
    <div className="mt-3">
      <p className="text-xs font-semibold text-gray-500 mb-1">{t('page_shipping_wb.history')}</p>
      <ul className="text-xs text-gray-600 space-y-1 max-h-44 overflow-y-auto">{items.map(render)}</ul>
    </div>
  )
}

export default function ShippingBatch() {
  const { id } = useParams()
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [data, setData] = useState(null)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [showOrders, setShowOrders] = useState(false)
  const [orderSearch, setOrderSearch] = useState('')
  const [editing, setEditing] = useState(null)
  const [selected, setSelected] = useState(() => new Set())
  const { user } = useAuth()
  // only these roles may fix a failed order and take it out of the batch (the server enforces it too)
  const canRelease = ['management', 'spv', 'warehouse', 'super_user'].includes(user?.role)

  const load = useCallback(() => getBatch(id).then(setData).catch(() => setData(false)), [id])
  useEffect(() => { load() }, [load])

  if (data === false) return <div className="p-8 text-center text-gray-500">{t('page_shipping_wb.batch_not_found')}</div>
  if (!data) return <div className="p-8 text-center text-gray-500">{t('common.loading')}</div>

  const { batch, orders, exports, imports, issues, shipments, removed = [] } = data
  const provider = batch.provider
  const c = batch.counts
  const byKind = (kind) => exports.filter((e) => e.kind === kind)
  const initialExports = byKind('initial')
  const firstInitial = initialExports.length ? initialExports[initialExports.length - 1] : null // oldest = the original file
  const resultImports = imports.filter((i) => RESULT_KINDS.includes(i.kind))

  const created = orders.filter((o) => o.verification === 'created').length
  const failedOrders = orders.filter((o) => o.verification === 'failed')
  const pendingVerification = orders.filter((o) => o.verification === 'pending_verification')
  const awaiting = orders.filter((o) => o.verification === 'awaiting_results').length
  const unresolvedFailed = [...failedOrders, ...pendingVerification]
  const sq = orderSearch.trim().toLowerCase()
  const visibleOrders = sq
    ? orders.filter((o) => [o.order_no, o.platform_order_no, o.shipping_no, o.customer_name].some((v) => (v || '').toLowerCase().includes(sq)))
    : orders
  // POS / 郵寄 orders go straight to the 3PL: no platform export/import steps, so they are available from the start
  const direct3PL = provider === 'courier'
  const sendable = direct3PL ? ['pending', 'processing', 'ready_to_ship'] : ['ready_to_ship']
  const verifiedNotSent = orders.filter((o) => sendable.includes(o.status) && !o.packing_exported_at).length
  const sentTo3PL = orders.filter((o) => o.packing_exported_at).length

  async function run(label, fn) {
    setBusy(label)
    setError('')
    try {
      await fn()
      await load()
    } catch (err) {
      setError(err.response?.data?.error || err.message || t('page_shipping_wb.err_import_failed'))
    } finally {
      setBusy('')
    }
  }

  // Orders held back at export because Actual Stock no longer covers every item (checked again server-side).
  const blockedMessage = (blocked) => blocked?.length
    ? t('page_shipping_wb.export_blocked_stock', {
        defaultValue: 'Not exported - insufficient Actual Stock: {{orders}}',
        orders: blocked.map((b) => `${b.order_no} (${b.shortages.map((x) => `${x.sku} need ${x.need}, Actual ${x.have}`).join('; ')})`).join(', '),
      })
    : ''

  // Remove from Batch (manual): chosen orders, or all of them, go back to Pending. Stock and cost are not touched.
  const removeOrders = (orderIds, all) => {
    const count = all ? orders.length : orderIds.length
    const hasShipped = orders.some((o) => (all || orderIds.includes(o.order_id)) && o.status === 'shipped')
    const msg = t('page_shipping_wb.confirm_remove_orders', {
      defaultValue: 'Remove {{count}} order(s) from this batch and set them back to Pending? Stock and cost records are not changed.',
      count,
    }) + (hasShipped ? '\n\n' + t('page_shipping_wb.confirm_remove_orders_shipped', {
      defaultValue: 'Some of these orders are already Shipped. Their shipment is voided, so they must be exported again.',
    }) : '')
    if (!window.confirm(msg)) return
    run('rm-orders', async () => {
      const r = await removeOrdersFromBatch(id, { orderIds, all })
      setSelected(new Set())
      if (r.skipped?.length) setError(t('page_shipping_wb.remove_orders_skipped', {
        defaultValue: 'Not removed: {{orders}}', orders: r.skipped.map((s) => `${s.order_no} (${s.reason})`).join(', '),
      }))
    })
  }
  const toggleSelected = (orderId) => setSelected((prev) => { const n = new Set(prev); if (n.has(orderId)) n.delete(orderId); else n.add(orderId); return n })

  // Build + download a platform file. A first-time export is recorded (orders move to Processing);
  // re-downloading an earlier file only reproduces it and records nothing.
  const downloadPlatformFile = (kind, exportedAt) => run(`dl-${kind}`, async () => {
    const res = await getExportRows(id, kind, exportedAt)
    if (res.rows.length === 0) { setError(blockedMessage(res.blocked) || t('page_shipping_wb.nothing_to_export')); return }
    const blob = await buildPlatformExcel(provider, res.rows)
    downloadBlob(blob, exportFilename(exportedAt ? `${kind}-again` : kind, batch.batch_no, platformFileExt(provider)))
    if (!exportedAt) await recordExport(id, kind, res.rows.flatMap((r) => r.order_ids))
    if (res.blocked?.length) setError(blockedMessage(res.blocked))
  })

  const downloadInitial = () => {
    if (firstInitial && !window.confirm(t('page_shipping_wb.confirm_redownload'))) return
    downloadPlatformFile('initial', firstInitial?.exported_at)
  }

  const downloadPacking = (exportedAt) => run('dl-pack', async () => {
    const res = await getExportRows(id, '3pl_packing', exportedAt)
    if (res.rows.length === 0) { setError(blockedMessage(res.blocked) || t('page_shipping_wb.nothing_to_export')); return }
    downloadBlob(await buildThreePLExcel(res.rows), exportFilename(exportedAt ? '3pl-packing-again' : '3pl-packing', batch.batch_no))
    if (!exportedAt) await recordExport(id, '3pl_packing', res.rows.flatMap((r) => r.order_ids))
    if (res.blocked?.length) setError(blockedMessage(res.blocked))
  })

  // Expired Label Reprocessing: the priority 3PL file for orders whose new numbers were imported
  const downloadReship = (exportedAt) => run('dl-reship', async () => {
    const res = await getExportRows(id, '3pl_reship', exportedAt)
    if (res.rows.length === 0) { setError(t('page_shipping_wb.nothing_to_export')); return }
    downloadBlob(await buildThreePLExcel(res.rows), exportFilename(exportedAt ? '3pl-PRIORITY-again' : '3pl-PRIORITY', batch.batch_no))
    if (!exportedAt) await recordExport(id, '3pl_reship', res.rows.flatMap((r) => r.order_ids))
  })

  // POS / 郵寄 order list: every order of the batch in one file, any time; only downloads, changes nothing
  const downloadPosExcel = () => run('dl-pos', async () => {
    const res = await getExportRows(id, 'batch')
    if (res.rows.length === 0) { setError(t('page_shipping_wb.nothing_to_export')); return }
    downloadBlob(await buildPosExcel(res.rows), exportFilename('pos-orders', batch.batch_no))
  })

  const expiredWaiting = orders.filter((o) => o.label_expired_at)
  const reissuedWaiting = orders.filter((o) => o.label_reissued_at && !o.label_expired_at)
  const resultKinds = provider === 'cvs_711' ? [['711_validation', 'upload_a'], ['711_export', 'upload_b']]
    : provider === 'cvs_familymart' ? [['fm_result', 'upload_fm']] : [['hct_result', 'upload_hct']]
  const steps = Array.from({ length: INSTRUCTION_STEPS[provider] }, (_, i) => `page_shipping_wb.${INSTRUCTION_PREFIX[provider]}_${i + 1}`)

  return (
    <div className="px-4 sm:px-6 py-6 max-w-4xl mx-auto space-y-5">
      <button onClick={() => navigate(`/shipping-workbench/${PROVIDERS[provider].slug}`)} className="text-sm font-semibold text-brand-600 hover:underline">
        ← {t('page_shipping_wb.back_to_list')}
      </button>

      {/* Batch header & progress */}
      <section className="bg-white rounded-2xl shadow-sm p-5">
        <div className="flex items-start justify-between gap-3 flex-wrap">
          <div>
            <h1 className="text-xl font-bold text-gray-800">{batch.batch_no}</h1>
            <p className="text-sm text-gray-500">
              {t(`page_shipping_wb.${PROVIDERS[provider].nameKey}`)} · {formatDateTime(batch.created_at)} · {batch.created_by}
            </p>
          </div>
          <div className="flex gap-2 items-center"><StagePill stage={batch.stage} /><BatchStatusPill status={batch.status} /></div>
        </div>
        <div className="flex flex-wrap gap-2 mt-4">
          <Stat label={t('page_shipping_wb.total_shipments')} value={shipments} hint={shipments !== c.total ? t('page_shipping_wb.shipments_hint', { orders: c.total }) : undefined} />
          {c.new > 0 && <Stat label={t('page_shipping_wb.chip_new')} value={c.new} />}
          <Stat label={t('page_shipping_wb.chip_processing')} value={c.processing} />
          <Stat label={t('page_shipping_wb.chip_ready_to_ship')} value={c.ready_to_ship} />
          <Stat label={t('page_shipping_wb.chip_shipped')} value={c.shipped} />
          <Stat label={t('page_shipping_wb.chip_completed')} value={c.completed} tone="good" />
          <Stat label={t('page_shipping_wb.chip_cancelled')} value={c.cancelled} />
          {c.returned > 0 && <Stat label={t('page_shipping_wb.chip_returned')} value={c.returned} />}
          <Stat label={t('page_shipping_wb.unresolved')} value={batch.unresolved} tone={batch.unresolved ? 'bad' : 'good'} />
        </div>
        {batch.missing_shipping_no > 0 && (
          <div className="mt-3"><Notice tone="warn">⚠ {t('page_shipping_wb.missing_shipping_warning', { count: batch.missing_shipping_no })}</Notice></div>
        )}
        <button onClick={() => setShowOrders(!showOrders)} className="mt-3 text-sm font-semibold text-gray-600 hover:underline">
          {showOrders || orderSearch.trim() ? '▾' : '▸'} {t('page_shipping_wb.order_list')}
        </button>
        <input
          value={orderSearch} onChange={(e) => setOrderSearch(e.target.value)} placeholder={t('page_shipping_wb.batch_search_ph')}
          className="mt-2 block w-full sm:max-w-md border border-gray-300 rounded-lg px-3 py-2 text-sm"
        />
        {(showOrders || orderSearch.trim()) && (
          <div className="overflow-x-auto mt-2">
            {canRelease && orders.length > 0 && (
              <div className="flex flex-wrap items-center gap-2 mb-2">
                <button disabled={!!busy || selected.size === 0} onClick={() => removeOrders([...selected], false)} className={ghostBtn}>
                  {t('page_shipping_wb.remove_selected_btn', { defaultValue: 'Remove selected ({{count}})', count: selected.size })}
                </button>
                <button disabled={!!busy} onClick={() => removeOrders([], true)} className="text-xs font-semibold text-red-600 hover:underline">
                  {t('page_shipping_wb.remove_all_btn', { defaultValue: 'Remove all ({{count}})', count: orders.length })}
                </button>
              </div>
            )}
            <table className="w-full text-xs">
              <thead><tr className="text-left text-gray-400 uppercase border-b">
                {canRelease && (
                  <th className="py-1.5 pr-2 w-6">
                    <input type="checkbox" aria-label="Select all shown orders"
                      checked={visibleOrders.length > 0 && visibleOrders.every((o) => selected.has(o.order_id))}
                      onChange={(e) => setSelected(e.target.checked ? new Set(visibleOrders.map((o) => o.order_id)) : new Set())} />
                  </th>
                )}
                <th className="py-1.5 pr-2">#</th><th className="pr-2">{t('page_shipping_wb.col_order')}</th><th className="pr-2">{t('page_shipping_wb.col_status')}</th>
                <th className="pr-2">{t('page_shipping_wb.platform_no')}</th><th className="pr-2">{t('page_shipping_wb.shipping_no')}</th><th>{t('page_shipping_wb.col_result')}</th>
              </tr></thead>
              <tbody>
                {visibleOrders.map((o) => (
                  <tr key={o.order_id} className="border-b last:border-0">
                    {canRelease && <td className="py-1.5 pr-2"><input type="checkbox" aria-label={`Select ${o.order_no}`} checked={selected.has(o.order_id)} onChange={() => toggleSelected(o.order_id)} /></td>}
                    <td className="py-1.5 pr-2 text-gray-400">{o.shipment_no}</td>
                    <td className="pr-2"><Link to={`/orders/${o.order_id}`} className="font-semibold text-brand-700 hover:underline">{o.order_no}</Link><span className="text-gray-400"> {o.customer_name}</span></td>
                    <td className="pr-2"><StatusPill status={o.status} /></td>
                    <td className="pr-2 font-mono">{o.platform_order_no || '-'}</td>
                    <td className="pr-2 font-mono">{o.shipping_no || '-'}</td>
                    <td>{o.verification ? t(`page_shipping_wb.verif_${o.verification}`) : '-'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {visibleOrders.length === 0 && <p className="text-sm text-gray-400 py-3">{t('page_shipping_wb.batch_search_none')}</p>}
          </div>
        )}
        {removed.length > 0 && (
          <div className="mt-3 text-xs text-gray-500">
            <p className="font-semibold">{t('page_shipping_wb.removed_title')}</p>
            <ul className="mt-1 space-y-0.5">
              {removed.map((r) => (
                <li key={`${r.order_id}-${r.removed_at}`}>
                  <Link to={`/orders/${r.order_id}`} className="font-semibold text-brand-700 hover:underline">{r.order_no}</Link> · {formatDateTime(r.removed_at)} · {r.removed_by}
                </li>
              ))}
            </ul>
          </div>
        )}
      </section>

      {error && <Notice tone="bad">{error}</Notice>}

      {/* 01-03 platform export / instructions / result import: not for POS / 郵寄 */}
      {!direct3PL && (<>
      <SectionCard id="s1" step="01" title={t('page_shipping_wb.s1_title')} hint={t('page_shipping_wb.s1_hint')}>
        <div className="flex flex-wrap gap-2 mb-3">
          <Stat label={t('page_shipping_wb.orders_in_batch')} value={c.total} />
          <Stat label={t('page_shipping_wb.export_status')} value={firstInitial ? t('page_shipping_wb.exported') : t('page_shipping_wb.not_exported')} tone={firstInitial ? 'good' : undefined} />
        </div>
        <button onClick={downloadInitial} disabled={!!busy} className={primaryBtn}>
          {busy === 'dl-initial' ? t('common.loading') : t('page_shipping_wb.download_initial')}
        </button>
        <div className="mt-3"><Notice tone="warn">{t('page_shipping_wb.duplicate_warning')}</Notice></div>
        <History items={initialExports} render={(e) => (
          <li key={e.exported_at} className="flex items-center justify-between gap-2">
            <span>{formatDateTime(e.exported_at)} · {e.user} · {t('page_shipping_wb.n_orders', { count: e.orders })}</span>
            <button onClick={() => window.confirm(t('page_shipping_wb.confirm_redownload')) && downloadPlatformFile('initial', e.exported_at)} className="font-semibold text-brand-600 hover:underline">{t('page_shipping_wb.download_again')}</button>
          </li>
        )} />
      </SectionCard>

      {/* 02 Platform instructions */}
      <SectionCard id="s2" step="02" title={t(`page_shipping_wb.s2_title_${provider}`)} hint={t('page_shipping_wb.s2_hint')}>
        <ol className="list-decimal list-inside text-sm text-gray-700 space-y-1">
          {steps.map((k) => <li key={k}>{t(k)}</li>)}
        </ol>
      </SectionCard>

      {/* 03 Initial order results import */}
      <SectionCard id="s3" step="03" title={t('page_shipping_wb.s3_title')} hint={t(`page_shipping_wb.s3_hint_${provider}`)}>
        <div className="flex flex-wrap gap-2 mb-3">
          <Stat label={t('page_shipping_wb.matched')} value={created} tone="good" />
          <Stat label={t('page_shipping_wb.failed')} value={failedOrders.length} tone={failedOrders.length ? 'bad' : undefined} />
          <Stat label={t('page_shipping_wb.pending_verification')} value={pendingVerification.length} tone={pendingVerification.length ? 'bad' : undefined} />
          <Stat label={t('page_shipping_wb.awaiting_results')} value={awaiting} />
        </div>
        <div className="grid sm:grid-cols-2 gap-3">
          {resultKinds.map(([kind, key]) => (
            <ImportBox key={kind} title={t(`page_shipping_wb.${key}_title`)} hint={t(`page_shipping_wb.${key}_hint`)} kinds={[kind]} provider={provider} batchId={batch.id} onDone={load} />
          ))}
        </div>
        {unresolvedFailed.length > 0 && (
          <a href="#s7" className="inline-block mt-3 text-sm font-semibold text-red-600 hover:underline">{t('page_shipping_wb.go_to_failed')} ({unresolvedFailed.length}) ↓</a>
        )}
        <History items={resultImports} render={(i) => (
          <li key={i.id}>{formatDateTime(i.created_at)} · {t(`page_shipping_wb.kind_${i.kind}`)} · {i.file_name} · {i.user} ·{' '}
            {t('page_shipping_wb.hist_summary', { updated: i.summary?.updated ?? 0, failed: i.summary?.failed ?? 0, unmatched: i.summary?.unmatched ?? 0 })}</li>
        )} />
        <IssueList issues={issues} kinds={ISSUE_KINDS.results} />
      </SectionCard>

      </>)}

      {/* 04 3PL packing documents */}
      <SectionCard id="s4" step={direct3PL ? '01' : '04'} title={t('page_shipping_wb.s4_title')} hint={t(direct3PL ? 'page_shipping_wb.s4_hint_direct' : 'page_shipping_wb.s4_hint')}>
        <div className="flex flex-wrap gap-2 mb-3">
          <Stat label={t('page_shipping_wb.verified_available')} value={verifiedNotSent} />
          <Stat label={t('page_shipping_wb.sent_to_3pl')} value={sentTo3PL} />
        </div>
        <div className="flex flex-wrap gap-2">
          <button onClick={() => downloadPacking()} disabled={!!busy || verifiedNotSent === 0} className={primaryBtn}>{t('page_shipping_wb.download_3pl_packing')}</button>
          <button disabled className={ghostBtn} title={t('page_shipping_wb.format_pending')}>{t('page_shipping_wb.download_sticker')}</button>
          {direct3PL && <button onClick={downloadPosExcel} disabled={!!busy} className={ghostBtn}>{t('page_shipping_wb.download_pos_excel')}</button>}
        </div>
        <History items={byKind('3pl_packing')} render={(e) => (
          <li key={e.exported_at} className="flex items-center justify-between gap-2">
            <span>{formatDateTime(e.exported_at)} · {e.user} · {t('page_shipping_wb.n_orders', { count: e.orders })}</span>
            <button onClick={() => downloadPacking(e.exported_at)} className="font-semibold text-brand-600 hover:underline">{t('page_shipping_wb.download_again')}</button>
          </li>
        )} />
      </SectionCard>

      {/* 05 Completing orders: POS / 郵寄 batches are completed by hand (7-ELEVEN / FamilyMart are completed
          from the status reports imported on the Shipping Workbench homepage) */}
      {direct3PL && (
        <SectionCard id="s6" step="02" title={t('page_shipping_wb.bulk_title')} hint={t('page_shipping_wb.bulk_hint')}>
          <BulkCompleteSection orders={orders} batchId={batch.id} onDone={load} />
        </SectionCard>
      )}

      {/* 06 Failed orders & retry - visually separated at the very bottom */}
      <div hidden={direct3PL} className="pt-6 border-t-2 border-dashed border-gray-300">
        <SectionCard id="s7" step="05" title={t('page_shipping_wb.s7_title')} hint={t('page_shipping_wb.s7_hint')} tone="danger">
          <div className="flex flex-wrap gap-2 mb-3">
            <Stat label={t('page_shipping_wb.unresolved_orders')} value={unresolvedFailed.length} tone={unresolvedFailed.length ? 'bad' : 'good'} />
            <Stat label={t('page_shipping_wb.failed')} value={failedOrders.length} />
            <Stat label={t('page_shipping_wb.pending_verification')} value={pendingVerification.length} />
          </div>
          {pendingVerification.length > 1 && (
            <button
              onClick={() => window.confirm(t('page_shipping_wb.confirm_all_not_created', { count: pendingVerification.length })) && run('cf-all', () => confirmAllNotCreated(id))}
              className={`${ghostBtn} mb-3`}
            >
              {t('page_shipping_wb.confirm_all_not_created_btn', { count: pendingVerification.length })}
            </button>
          )}
          {unresolvedFailed.length === 0 ? (
            <p className="text-sm text-gray-400 py-3">{t('page_shipping_wb.no_failed')}</p>
          ) : (
            <ul className="divide-y bg-white rounded-xl border border-red-100">
              {unresolvedFailed.map((o) => (
                // the whole row opens the order in Order Management: staff review the details there
                // before deciding anything (cancelling is done from the order itself)
                <li key={o.order_id} onClick={() => navigate(`/orders/${o.order_id}`)} onKeyDown={(ev) => { if (ev.key === 'Enter') navigate(`/orders/${o.order_id}`) }}
                  role="link" tabIndex={0} title={t('page_shipping_wb.open_order')}
                  className="p-3 flex items-start justify-between gap-3 flex-wrap cursor-pointer hover:bg-gray-50">
                  <div className="min-w-0">
                    <p className="text-sm font-semibold text-gray-800">
                      <span className="text-brand-700 hover:underline">{o.order_no}</span>
                      <span className="ml-2 text-xs font-normal text-gray-500">{o.customer_name} · {o.store_name} {o.store_code}</span>
                    </p>
                    {o.verification === 'failed'
                      ? <p className="text-xs text-red-600 break-words">{o.last_error}</p>
                      : <p className="text-xs text-amber-700">{t('page_shipping_wb.verif_pending_verification_hint')}</p>}
                    {o.likely_failing && <p className="text-xs font-semibold text-red-600">⚠ {t('page_shipping_wb.likely_failing')}</p>}
                  </div>
                  <div className="flex gap-3 items-center shrink-0">
                    {canRelease && (
                      <button onClick={(ev) => { ev.stopPropagation(); run(`ed-${o.order_id}`, async () => setEditing(await getOrder(o.order_id))) }} className="text-xs font-semibold text-brand-600 hover:underline">
                        {t('page_shipping_wb.edit_order_btn')}
                      </button>
                    )}
                    {o.verification === 'failed' && canRelease && (
                      <button onClick={(ev) => { ev.stopPropagation(); if (window.confirm(t('page_shipping_wb.confirm_remove_from_batch', { orderNo: o.order_no }))) run(`rm-${o.order_id}`, () => removeFromBatch(id, o.order_id)) }} className="text-xs font-semibold text-red-600 hover:underline">
                        {t('page_shipping_wb.remove_from_batch_btn')}
                      </button>
                    )}
                    {o.verification === 'pending_verification' && (
                      <button onClick={(ev) => { ev.stopPropagation(); if (window.confirm(t('page_shipping_wb.confirm_not_created'))) run(`cf-${o.order_id}`, () => confirmNotCreated(id, o.order_id)) }} className="text-xs font-semibold text-brand-600 hover:underline">
                        {t('page_shipping_wb.confirm_not_created_btn')}
                      </button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
          <div className="grid sm:grid-cols-2 gap-3 mt-4">
            <div className="border border-gray-200 bg-white rounded-xl p-4 space-y-3">
              <div>
                <p className="font-semibold text-gray-800 text-sm">{t('page_shipping_wb.retry_download_title')}</p>
                <p className="text-xs text-gray-500 mt-0.5">{t('page_shipping_wb.retry_download_hint')}</p>
              </div>
              <button onClick={() => downloadPlatformFile('retry')} disabled={!!busy || failedOrders.length === 0} className={primaryBtn}>{t('page_shipping_wb.download_retry')}</button>
            </div>
            <ImportBox
              title={t('page_shipping_wb.retry_upload_title')} hint={t('page_shipping_wb.retry_upload_hint')}
              kinds={resultKinds.map(([k]) => k)} provider={provider} batchId={batch.id} onDone={load} buttonLabel={t('page_shipping_wb.upload_retry')}
            />
          </div>
          <History items={byKind('retry')} render={(e) => (
            <li key={e.exported_at}>{formatDateTime(e.exported_at)} · {e.user} · {t('page_shipping_wb.n_orders', { count: e.orders })}</li>
          )} />
        </SectionCard>
      </div>
      {/* 07 Expired label reprocessing (7-ELEVEN): below Failed Orders & Retry */}
      {provider === 'cvs_711' && (
        <SectionCard id="s8" step="06" title={t('page_shipping_wb.s8_title')} hint={t('page_shipping_wb.s8_hint')}>
          <div className="flex flex-wrap gap-2 mb-3">
            <Stat label={t('page_shipping_wb.expired_waiting')} value={expiredWaiting.length} tone={expiredWaiting.length ? 'bad' : 'good'} />
            <Stat label={t('page_shipping_wb.reissued_waiting')} value={reissuedWaiting.length} tone={reissuedWaiting.length ? 'bad' : 'good'} />
            {canRelease && expiredWaiting.length + reissuedWaiting.length > 0 && (
              <button type="button" disabled={!!busy} className="ml-auto text-xs font-semibold text-red-600 border border-red-300 rounded-lg px-3 py-1.5 hover:bg-red-50 disabled:opacity-50"
                onClick={() => { if (window.confirm(t('page_shipping_wb.confirm_remove_expired', { count: expiredWaiting.length + reissuedWaiting.length }))) run('rm-expired', async () => { const r = await removeExpiredFromBatch(id); if (r.skipped?.length) setError(t('page_shipping_wb.remove_expired_skipped', { orders: r.skipped.join(', ') })) }) }}>
                {t('page_shipping_wb.remove_expired_btn')}
              </button>
            )}
          </div>
          {expiredWaiting.length + reissuedWaiting.length === 0 ? (
            <p className="text-sm text-gray-400 py-3">{t('page_shipping_wb.no_expired')}</p>
          ) : (
            <ul className="divide-y bg-white rounded-xl border border-amber-200">
              {[...reissuedWaiting, ...expiredWaiting].map((o) => (
                <li key={o.order_id} className="p-3 flex items-center justify-between gap-3 flex-wrap">
                  <p className="text-sm font-semibold text-gray-800">
                    <Link to={`/orders/${o.order_id}`} className="text-brand-700 hover:underline">{o.order_no}</Link>
                    <span className="ml-2 text-xs font-normal text-gray-500">{o.customer_name} · {o.store_name} {o.store_code}</span>
                  </p>
                  <span className={`text-xs font-semibold ${o.label_expired_at ? 'text-red-600' : 'text-amber-700'}`}>
                    {o.label_expired_at ? t('page_shipping_wb.expired_state_wait_number') : t('page_shipping_wb.expired_state_wait_3pl')}
                  </span>
                </li>
              ))}
            </ul>
          )}
          <div className="grid sm:grid-cols-2 gap-3 mt-4">
            <div className="border border-gray-200 bg-white rounded-xl p-4 space-y-3">
              <div>
                <p className="font-semibold text-gray-800 text-sm">{t('page_shipping_wb.expired_download_title')}</p>
                <p className="text-xs text-gray-500 mt-0.5">{t('page_shipping_wb.expired_download_hint')}</p>
              </div>
              <button onClick={() => downloadPlatformFile('expired')} disabled={!!busy || expiredWaiting.length === 0} className={primaryBtn}>{t('page_shipping_wb.download_expired')}</button>
            </div>
            <ImportBox
              title={t('page_shipping_wb.expired_upload_title')} hint={t('page_shipping_wb.expired_upload_hint')}
              kinds={resultKinds.map(([k]) => k)} provider={provider} batchId={batch.id} onDone={load} buttonLabel={t('page_shipping_wb.upload_retry')}
            />
          </div>
          <div className="border border-gray-200 bg-white rounded-xl p-4 space-y-3 mt-3">
            <div>
              <p className="font-semibold text-gray-800 text-sm">{t('page_shipping_wb.reship_title')}</p>
              <p className="text-xs text-gray-500 mt-0.5">{t('page_shipping_wb.reship_hint')}</p>
            </div>
            <button onClick={() => downloadReship()} disabled={!!busy || reissuedWaiting.length === 0} className={primaryBtn}>{t('page_shipping_wb.download_reship')}</button>
          </div>
          <History items={byKind('expired')} render={(e) => (
            <li key={e.exported_at}>{formatDateTime(e.exported_at)} · {e.user} · {t('page_shipping_wb.n_orders', { count: e.orders })} · {t('page_shipping_wb.expired_file')}</li>
          )} />
          <History items={byKind('3pl_reship')} render={(e) => (
            <li key={e.exported_at} className="flex items-center justify-between gap-2">
              <span>{formatDateTime(e.exported_at)} · {e.user} · {t('page_shipping_wb.n_orders', { count: e.orders })} · {t('page_shipping_wb.reship_file')}</span>
              <button onClick={() => downloadReship(e.exported_at)} className="font-semibold text-brand-600 hover:underline">{t('page_shipping_wb.download_again')}</button>
            </li>
          )} />
        </SectionCard>
      )}
      {editing && <EditOrderModal order={editing} batchEdit afterShip={editing.status !== 'pending' || Boolean(editing.locked)} onClose={() => setEditing(null)} onDone={() => { setEditing(null); load() }} />}
    </div>
  )
}

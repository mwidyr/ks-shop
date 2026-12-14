import { Fragment, useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { getInsufficientStock, listAllOrders, listOrders, updateOrderStatus, getMergeSuggestions, getRelatedOrders, createMergeGroup, getOrderStatusCounts } from '../api/orders'
import { listHosts } from '../api/hosts'
import { listPickupChains } from '../api/pickupChains'
import { listLiveSessions } from '../api/liveSessions'
import { formatCurrency } from '../utils/format'
import CopyPhone from '../components/CopyPhone'
import EditGroupModal from '../components/EditGroupModal'
import StatusPill, { statusLabels } from '../components/StatusPill'
import DateRangePicker from '../components/DateRangePicker'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses, Metric } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { useMasterData } from '../context/MasterDataContext'
import { useDebouncedValue, SEARCH_DEBOUNCE_MS } from '../utils/hooks'
const statusTabs = [
  { key: 'all', value: '', labelKey: 'page_orders.tab_all', countKeys: null },
  { key: 'new', value: 'pending', labelKey: 'page_orders.tab_new_orders', countKeys: ['pending'] },
  { key: 'processing', value: 'processing', labelKey: 'page_orders.tab_processing', countKeys: ['processing'] },
  { key: 'ready_to_ship', value: 'ready_to_ship', labelKey: 'status.ready_to_ship', countKeys: ['ready_to_ship'] },
  { key: 'shipped', value: 'shipped', labelKey: 'status.shipped', countKeys: ['shipped'] },
  { key: 'arrived', value: 'arrived', labelKey: 'status.arrived', countKeys: ['arrived'] },
  { key: 'delivered', value: 'delivered', labelKey: 'status.delivered', countKeys: ['delivered'] },
  { key: 'cancelled', value: 'cancelled,return', labelKey: 'page_orders.tab_cancelled_merged', countKeys: ['cancelled', 'return'] },
]

const sortOptions = [
  { value: '', labelKey: 'page_orders.sort_newest' },
  { value: 'oldest', labelKey: 'page_orders.sort_oldest' },
  { value: 'total_desc', labelKey: 'page_orders.sort_total_desc' },
  { value: 'total_asc', labelKey: 'page_orders.sort_total_asc' },
]

// 2026/10/08 20:53 (same order as the reference card: date, then time, no seconds)
function fmtOrderDate(iso) {
  const d = new Date(iso)
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

// Small colored chip per pickup chain, like the reference (7-Eleven orange, FamilyMart green).
function chainChipClass(name = '') {
  if (/7[- ]?(11|eleven)/i.test(name)) return 'bg-orange-100 text-orange-700'
  if (/family|全家/i.test(name)) return 'bg-green-100 text-green-700'
  return 'bg-gray-100 text-gray-600'
}

export default function Orders() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const canEdit = useCanEdit()
  const { categories: masterCategories, translateCategory } = useMasterData()
  const [searchParams] = useSearchParams()
  const [data, setData] = useState({ items: [], total: 0, page: 1, page_size: 20 })
  const [summary, setSummary] = useState(null)
  const [loading, setLoading] = useState(true)
  const [search, setSearch] = useState('')
  const [status, setStatus] = useState('')
  const [hostId, setHostId] = useState(() => searchParams.get('host_id') || '')
  const [category, setCategory] = useState('')
  const [pickupChainId, setPickupChainId] = useState('')
  const [blacklistOnly, setBlacklistOnly] = useState(false)
  const [range, setRange] = useState(() => {
    const from = searchParams.get('date_from')
    const to = searchParams.get('date_to')
    return from && to ? { from, to } : null
  })
  const [page, setPage] = useState(1)
  const [sort, setSort] = useState('')
  const [sessionId, setSessionId] = useState('')

  const [hosts, setHosts] = useState([])
  const [pickupChains, setPickupChains] = useState([])
  const [liveSessions, setLiveSessions] = useState([])

  const [groupEditId, setGroupEditId] = useState(null)
  const [selected, setSelected] = useState(new Set())
  const [bulkStatus, setBulkStatus] = useState('')
  const [bulkBusy, setBulkBusy] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [exportNote, setExportNote] = useState('')
  const [exportingShort, setExportingShort] = useState(false)
  const [bulkResult, setBulkResult] = useState('')

  const [mergeSuggestions, setMergeSuggestions] = useState([])
  const [mergeAllBusy, setMergeAllBusy] = useState(false)
  const [mergeAllResult, setMergeAllResult] = useState('')
  const [related, setRelated] = useState([])
  const [relatedOpen, setRelatedOpen] = useState(false)
  const [mergeSelBusy, setMergeSelBusy] = useState(false)

  function fetchMergeSuggestions() {
    getMergeSuggestions().then(setMergeSuggestions)
    getRelatedOrders().then(setRelated).catch(() => setRelated([]))
  }

  useEffect(() => {
    listHosts(true).then(setHosts)
    listPickupChains(true).then(setPickupChains)
    listLiveSessions().then(setLiveSessions)
    fetchMergeSuggestions()
  }, [])

  // Manual merge of the ticked orders: the server checks status, customer and delivery and says what to correct.
  async function handleMergeSelected() {
    setMergeSelBusy(true)
    setMergeAllResult('')
    try {
      await createMergeGroup([...selected])
      setMergeAllResult(t('page_orders.merge_all_result_success', { count: 1 }))
      setSelected(new Set())
      fetchMergeSuggestions()
      fetchOrders()
      fetchStatusCounts()
    } catch (err) {
      setMergeAllResult(err.response?.data?.error || t('page_orders.merge_selected_failed'))
    } finally {
      setMergeSelBusy(false)
    }
  }

  async function handleMergeAll() {
    setMergeAllBusy(true)
    setMergeAllResult('')
    // Nothing ticked: unchanged one-click shortcut, merge every eligible group in full.
    // Something ticked (the same per-row checkboxes that drive bulk status/print below):
    // narrow each group to only its ticked order_ids; a group left with fewer than 2 ticked
    // orders is skipped (not enough to merge).
    const groups = selected.size === 0
      ? mergeSuggestions.map((s) => s.order_ids)
      : mergeSuggestions
          .map((s) => s.order_ids.filter((id) => selected.has(id)))
          .filter((ids) => ids.length >= 2)
    if (groups.length === 0) {
      setMergeAllResult(t('page_orders.merge_all_result_none'))
      setMergeAllBusy(false)
      return
    }
    const results = await Promise.allSettled(groups.map((ids) => createMergeGroup(ids)))
    const fail = results.filter((r) => r.status === 'rejected').length
    setMergeAllResult(fail > 0
      ? t('page_orders.merge_all_result_partial', { success: results.length - fail, fail })
      : t('page_orders.merge_all_result_success', { count: results.length }))
    setMergeAllBusy(false)
    fetchMergeSuggestions()
    fetchOrders()
    fetchStatusCounts()
  }

  // Only the newest request may write the result: a slow earlier page must not overwrite a later one.
  const requestId = useRef(0)
  const debouncedSearch = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)

  function fetchOrders() {
    if (!range) return
    const id = ++requestId.current
    setLoading(true)
    listOrders({
      q: debouncedSearch, status, host_id: hostId, category, pickup_chain_id: pickupChainId,
      blacklist_only: blacklistOnly ? 'true' : '', session_id: sessionId, sort,
      date_from: range.from, date_to: range.to, page, page_size: 20,
    }).then((res) => {
      if (id !== requestId.current) return
      setData(res)
      setLoading(false)
      setSelected(new Set())
    }).catch(() => { if (id === requestId.current) setLoading(false) })
  }

  // The tab badges depend on the date range only - not on page, sort, search or the other filters.
  function fetchStatusCounts() {
    if (!range) return
    getOrderStatusCounts(range).then(setSummary).catch(() => {})
  }

  useEffect(fetchOrders, [debouncedSearch, status, hostId, category, pickupChainId, blacklistOnly, sessionId, sort, range, page])
  useEffect(fetchStatusCounts, [range])

  // Excel of every order the current filters select (all pages), same filters and sort as the list.
  async function exportExcel() {
    if (!range || exporting) return
    setExporting(true); setExportNote('')
    try {
      const { ORDER_EXPORT_MAX, buildOrdersWorkbookBlob } = await import('../utils/ordersExcel')
      const { downloadBlob } = await import('../utils/shipping/excel')
      const { jakartaIsoDate } = await import('../utils/jakartaDate')
      const res = await listAllOrders({
        q: debouncedSearch, status, host_id: hostId, category, pickup_chain_id: pickupChainId,
        blacklist_only: blacklistOnly ? 'true' : '', session_id: sessionId, sort,
        date_from: range.from, date_to: range.to, include_items: 'true',
      }, ORDER_EXPORT_MAX)
      if (res.items.length === 0) { setExportNote(t('page_orders.export_empty')); return }
      downloadBlob(await buildOrdersWorkbookBlob(res.items, t), `orders-${jakartaIsoDate()}.xlsx`)
      setExportNote(res.truncated
        ? t('page_orders.export_truncated', { shown: res.items.length, total: res.total })
        : t('page_orders.export_done', { count: res.items.length }))
    } catch {
      setExportNote(t('page_orders.export_failed'))
    } finally {
      setExporting(false)
    }
  }

  // Orders short of stock (as counted in the Shipping Workbench) for the date range above: date, order no, missing SKU, quantity short.
  async function exportShortage() {
    if (!range || exportingShort) return
    setExportingShort(true); setExportNote('')
    try {
      const { buildShortageWorkbookBlob } = await import('../utils/ordersExcel')
      const { downloadBlob } = await import('../utils/shipping/excel')
      const { jakartaIsoDate } = await import('../utils/jakartaDate')
      const res = await getInsufficientStock(range)
      if (!res.lines?.length) { setExportNote(t('page_orders.export_short_empty')); return }
      downloadBlob(await buildShortageWorkbookBlob(res.lines, t), `insufficient-stock-${jakartaIsoDate()}.xlsx`)
      setExportNote(t('page_orders.export_short_done', { orders: res.orders, lines: res.lines.length }))
    } catch {
      setExportNote(t('page_orders.export_failed'))
    } finally {
      setExportingShort(false)
    }
  }

  function resetFilters() {
    setSearch(''); setStatus(''); setHostId(''); setCategory(''); setPickupChainId(''); setBlacklistOnly(false)
    setSessionId(''); setSort(''); setPage(1)
  }

  function toggleSelect(id) {
    setSelected((s) => {
      const next = new Set(s)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  function toggleSelectAll() {
    setSelected((s) => (s.size === data.items.length ? new Set() : new Set(data.items.map((o) => o.id))))
  }

  async function applyBulkStatus() {
    if (!bulkStatus || selected.size === 0) return
    setBulkBusy(true)
    setBulkResult('')
    const results = await Promise.allSettled(
      [...selected].map((id) => updateOrderStatus(id, bulkStatus, ''))
    )
    const okCount = results.filter((r) => r.status === 'fulfilled').length
    const failCount = results.length - okCount
    setBulkResult(failCount > 0
      ? t('page_orders.bulk_result_partial', { ok: okCount, fail: failCount })
      : t('page_orders.bulk_result_success', { ok: okCount, status: t(`status.${bulkStatus}`, statusLabels[bulkStatus]) }))
    setBulkStatus('')
    setBulkBusy(false)
    fetchOrders()
    fetchStatusCounts()
  }

  // Orders of one merged shipment sit together under a group row (at the place of the group's first order on the page).
  const groupCounts = {}
  for (const o of data.items) if (o.shipment_group_id) groupCounts[o.shipment_group_id] = (groupCounts[o.shipment_group_id] || 0) + 1
  const orderedItems = []
  const placedGroups = new Set()
  for (const o of data.items) {
    if (!o.shipment_group_id) { orderedItems.push(o); continue }
    if (placedGroups.has(o.shipment_group_id)) continue
    placedGroups.add(o.shipment_group_id)
    orderedItems.push(...data.items.filter((x) => x.shipment_group_id === o.shipment_group_id))
  }
  const isFirstOfGroup = (o, i) => o.shipment_group_id && (i === 0 || orderedItems[i - 1].shipment_group_id !== o.shipment_group_id)
  const groupLabel = (o) => t('page_merge_edit.group_row', { id: o.shipment_group_id, count: groupCounts[o.shipment_group_id] })
  const groupEditButton = (o) => canEdit && (
    <button type="button" onClick={(e) => { e.stopPropagation(); setGroupEditId(o.shipment_group_id) }}
      className="text-xs font-semibold px-3 py-1 rounded-lg border border-amber-300 text-amber-800 hover:bg-amber-100">{t('page_merge_edit.edit_group')}</button>
  )

  const totalPages = Math.max(1, Math.ceil(data.total / data.page_size))
  const counts = summary?.order_status_counts || {}

  const mergeTotalOrders = mergeSuggestions.reduce((sum, s) => sum + s.order_nos.length, 0)

  return (
    <div className="px-4 sm:px-6 py-6">
      <div className="flex items-center justify-between flex-wrap gap-2 mb-4">
        <h1 className="text-xl font-bold text-gray-800">{t('page_orders.page_heading')}</h1>
        <p className="text-sm text-gray-500">{t('page_orders.total_orders', { count: data.total })}</p>
      </div>

      <div className="flex flex-wrap gap-2 mb-4">
        <Link to="/shipping-workbench" className="text-sm font-medium px-4 py-2 rounded-full border border-gray-300 text-gray-700 hover:bg-gray-50">
          {t('page_orders.open_shipping_workbench')}
        </Link>
      </div>

      {canEdit && mergeSuggestions.length > 0 && (
        <div className="bg-amber-50 border border-amber-200 rounded-xl p-3 mb-4 flex items-center justify-between gap-3 flex-wrap">
          <p className="text-sm text-amber-800">
            💡 <span className="font-semibold">{t('page_orders.merge_all_title')}</span>{' '}
            {t('page_orders.merge_all_desc', { groups: mergeSuggestions.length, orders: mergeTotalOrders })}
            {' '}<span className="text-amber-700">{t('page_orders.merge_all_hint')}</span>
          </p>
          <div className="flex items-center gap-2 shrink-0">
            <Link to="/orders/merge" className="text-sm font-semibold px-4 py-1.5 rounded-lg border border-amber-300 text-amber-800 hover:bg-amber-100">
              {t('page_orders.merge_view_all')}
            </Link>
            <button onClick={handleMergeAll} disabled={mergeAllBusy} className="text-sm font-semibold px-4 py-1.5 rounded-lg bg-amber-600 text-white hover:bg-amber-700 disabled:opacity-50">
              {mergeAllBusy ? t('page_orders.merging') : t('page_orders.merge_all_action')}
            </button>
          </div>
        </div>
      )}
      {canEdit && related.length > 0 && (
        <div className="bg-sky-50 border border-sky-200 rounded-xl p-3 mb-4">
          <div className="flex items-center justify-between gap-3 flex-wrap">
            <p className="text-sm text-sky-800">
              📞 <span className="font-semibold">{t('page_orders.related_title')}</span>{' '}
              {t('page_orders.related_desc', { count: related.length })}
            </p>
            <button type="button" onClick={() => setRelatedOpen((o) => !o)} className="text-sm font-semibold px-4 py-1.5 rounded-lg border border-sky-300 text-sky-800 hover:bg-sky-100">
              {relatedOpen ? t('common.close') : t('page_orders.related_view')}
            </button>
          </div>
          {relatedOpen && (
            <div className="mt-3 space-y-3">
              <p className="text-xs text-sky-700">{t('page_orders.related_hint')}</p>
              {related.map((r) => (
                <div key={`${r.customer_name}-${r.customer_phone}`} className="bg-white rounded-lg p-3 text-sm">
                  <p className="font-semibold text-gray-800">{r.customer_name} · {r.customer_phone}</p>
                  <ul className="mt-1 space-y-0.5 text-xs text-gray-600">
                    {r.orders.map((o) => (
                      <li key={o.order_id}><Link to={`/orders/${o.order_id}`} className="font-mono text-brand-700 hover:underline">{o.order_no}</Link> · {o.delivery}</li>
                    ))}
                  </ul>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
      {mergeAllResult && <p className="text-sm text-gray-600 mb-4">{mergeAllResult}</p>}

      <div className="bg-white rounded-2xl shadow-sm p-4 mb-4 space-y-3">
        <div className="flex items-center justify-between flex-wrap gap-2">
          <DateRangePicker value={range} onChange={(r) => { setRange(r); setPage(1) }} />
        </div>
        <div className="flex flex-wrap gap-2">
          <input
            value={search}
            onChange={(e) => { setSearch(e.target.value); setPage(1) }}
            placeholder={t('page_orders.search_placeholder')}
            className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm flex-1 min-w-[200px]"
          />
          <select value={hostId} onChange={(e) => { setHostId(e.target.value); setPage(1) }} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            <option value="">{t('page_orders.all_hosts')}</option>
            {hosts.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
          </select>
          <select value={category} onChange={(e) => { setCategory(e.target.value); setPage(1) }} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            <option value="">{t('page_orders.all_categories')}</option>
            {masterCategories.map((c) => <option key={c.id} value={c.name_zh}>{translateCategory(c.name_zh)}</option>)}
          </select>
          <select value={pickupChainId} onChange={(e) => { setPickupChainId(e.target.value); setPage(1) }} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            <option value="">{t('page_orders.all_pickup_methods')}</option>
            {pickupChains.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
          <select value={sessionId} onChange={(e) => { setSessionId(e.target.value); setPage(1) }} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            <option value="">{t('page_orders.all_sessions')}</option>
            {liveSessions.map((s) => <option key={s.id} value={s.id}>{s.label}</option>)}
          </select>
          <select value={sort} onChange={(e) => { setSort(e.target.value); setPage(1) }} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            {sortOptions.map((o) => <option key={o.value} value={o.value}>{t(o.labelKey)}</option>)}
          </select>
          <button
            onClick={() => { setBlacklistOnly((v) => !v); setPage(1) }}
            className={`text-sm font-medium px-3 py-1.5 rounded-lg border ${
              blacklistOnly ? 'bg-red-600 text-white border-red-600' : 'border-gray-300 text-gray-600 hover:bg-gray-50'
            }`}
          >
            {t('page_orders.blacklist_filter')}
          </button>
          <button onClick={exportExcel} disabled={exporting} className="text-sm font-medium px-3 py-1.5 rounded-lg border border-gray-300 text-gray-700 hover:bg-gray-50 disabled:opacity-50">
            {exporting ? t('page_orders.export_busy') : t('page_orders.export_excel')}
          </button>
          <button onClick={exportShortage} disabled={exportingShort} title={t('page_orders.export_short_hint')} className="text-sm font-medium px-3 py-1.5 rounded-lg border border-gray-300 text-gray-700 hover:bg-gray-50 disabled:opacity-50">
            {exportingShort ? t('page_orders.export_busy') : t('page_orders.export_short')}
          </button>
          <button onClick={resetFilters} className="text-sm text-gray-500 px-3 py-1.5 rounded-lg border border-gray-300 hover:bg-gray-50">
            {t('page_orders.reset')}
          </button>
        </div>
        {exportNote && <p className="text-xs text-gray-500" role="status">{exportNote}</p>}
        <div className="flex gap-2 overflow-x-auto">
          {statusTabs.map((tab) => {
            const count = tab.countKeys ? tab.countKeys.reduce((sum, k) => sum + (counts[k] || 0), 0) : null
            return (
              <button
                key={tab.key}
                onClick={() => { setStatus(tab.value); setPage(1) }}
                className={`shrink-0 text-sm font-medium px-4 py-1.5 rounded-full border ${
                  status === tab.value ? 'bg-brand-600 text-white border-brand-600' : 'border-gray-300 text-gray-600 hover:bg-gray-100'
                }`}
              >
                {t(tab.labelKey)}{count > 0 && ` ${count}`}
              </button>
            )
          })}
        </div>
      </div>

      {selected.size > 0 && (
        <div className="bg-brand-50 border border-brand-200 rounded-2xl p-3 mb-4 flex items-center gap-3 flex-wrap">
          <span className="text-sm font-medium text-brand-800">{t('page_orders.selected_count', { count: selected.size })}</span>
          {canEdit && (
            <>
          <select value={bulkStatus} onChange={(e) => setBulkStatus(e.target.value)} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm">
            <option value="">{t('page_orders.change_status_placeholder')}</option>
            {Object.keys(statusLabels).map((s) => <option key={s} value={s}>{t(`status.${s}`, statusLabels[s])}</option>)}
          </select>
          <button
            onClick={applyBulkStatus}
            disabled={!bulkStatus || bulkBusy}
            className="bg-brand-600 hover:bg-brand-700 text-white text-sm font-semibold px-4 py-1.5 rounded-lg disabled:opacity-50"
          >
            {bulkBusy ? t('page_orders.applying') : t('shared.apply')}
          </button>
            </>
          )}
          {canEdit && selected.size >= 2 && (
            <button onClick={handleMergeSelected} disabled={mergeSelBusy}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-amber-600 text-white hover:bg-amber-700 disabled:opacity-50">
              {mergeSelBusy ? t('page_orders.merging') : t('page_orders.merge_selected', { count: selected.size })}
            </button>
          )}
          <a
            href={`/orders/print/invoice?ids=${[...selected].join(',')}`}
            target="_blank" rel="noreferrer"
            className="text-sm font-medium px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-white"
          >
            {t('page_orders.print_selected_invoice')}
          </a>
          <button onClick={() => setSelected(new Set())} className="text-sm text-gray-500 hover:underline">
            {t('common.cancel')}
          </button>
        </div>
      )}
      {bulkResult && <p className="text-sm text-gray-600 mb-4">{bulkResult}</p>}

      {loading && data.items.length === 0 ? (
        <p className="text-gray-500 py-10 text-center">{t('page_orders.loading_orders')}</p>
      ) : data.items.length === 0 ? (
        <div className="bg-white rounded-2xl p-12 text-center shadow-sm text-gray-500">{t('page_orders.empty_state')}</div>
      ) : (
        <div className={loading ? 'opacity-60 transition-opacity' : 'transition-opacity'} aria-busy={loading}>
          <div className={`${cardClasses} overflow-x-auto hidden md:block`}>
            <table className={tableClasses}>
              <thead>
                <tr className={theadRowClasses}>
                  <th className="p-3.5 w-8">
                    <input type="checkbox" checked={selected.size === data.items.length} onChange={toggleSelectAll} />
                  </th>
                  <th className="p-3.5">{t('page_orders.col_order_no')}</th>
                  <th className="p-3.5">{t('page_orders.col_customer')}</th>
                  <th className="p-3.5">{t('page_orders.col_phone')}</th>
                  <th className="p-3.5">{t('page_orders.col_pickup')}</th>
                  <th className="p-3.5">{t('page_orders.col_qty')}</th>
                  <th className="p-3.5">{t('page_orders.col_total')}</th>
                  <th className="p-3.5">{t('page_orders.col_status')}</th>
                </tr>
              </thead>
              <tbody className={tbodyClasses}>
                {orderedItems.map((o, i) => (
                  <Fragment key={o.id}>
                  {isFirstOfGroup(o, i) && (
                    <tr className="bg-amber-50 text-amber-800">
                      <td colSpan={8} className="px-3.5 py-2 text-xs font-semibold">
                        <span className="flex items-center justify-between gap-3">
                          <span>🔗 {groupLabel(o)}</span>
                          {groupEditButton(o)}
                        </span>
                      </td>
                    </tr>
                  )}
                  <tr
                    onClick={() => navigate(`/orders/${o.id}`)}
                    className={`${rowClasses} cursor-pointer ${selected.has(o.id) ? 'bg-brand-50/40' : ''} ${o.shipment_group_id ? 'border-l-4 border-l-amber-400' : ''}`}
                  >
                    <td className="p-3.5" onClick={(e) => e.stopPropagation()}>
                      <input type="checkbox" checked={selected.has(o.id)} onChange={() => toggleSelect(o.id)} />
                    </td>
                    <td className="p-3.5 font-semibold text-[var(--text-primary)]">
                      {o.is_urgent && (
                        <p className="text-[9px] font-bold uppercase tracking-wide text-red-600 mb-0.5">⚠ {t('page_orders.urgent_badge')}</p>
                      )}
                      {o.source && o.source !== 'staff' && (
                        <p className="text-[9px] font-bold uppercase tracking-wide text-sky-700 mb-0.5">🌐 {t(`page_orders.source_${o.source}`)}</p>
                      )}
                      {o.is_merged && (
                        <p className="text-[9px] font-bold uppercase tracking-wide text-amber-600 mb-0.5">🔗 {t('page_orders.merged_badge')}</p>
                      )}
                      {o.order_no}
                      <p className="text-[10px] font-normal text-[var(--text-secondary)] mt-0.5">{t('page_orders.created_at_label')}: {new Date(o.created_at).toLocaleString('id-ID')}</p>
                    </td>
                    <td className="p-3.5">
                      <p className="text-[var(--text-primary)] flex items-center gap-1.5">
                        {o.customer_name}
                        {o.customer_blacklisted && (
                          <span className="text-[9px] font-bold uppercase tracking-wide px-1.5 py-0.5 rounded bg-red-100 text-red-600">{t('page_orders.blacklist_badge')}</span>
                        )}
                      </p>
                    </td>
                    <td className="p-3.5">
                      <CopyPhone phone={o.customer_phone} textClassName="text-[var(--text-secondary)]" />
                    </td>
                    <td className="p-3.5 text-[var(--text-secondary)]">
                      {o.pickup_chain_name}
                      {o.pickup_store_code && <span className="font-mono text-xs text-[var(--text-secondary)]"> #{o.pickup_store_code}</span>}
                      {o.store_unverified && (
                        <p className="mt-0.5 text-[10px] font-semibold text-orange-600">● {t('page_orders.store_unverified')}</p>
                      )}
                    </td>
                    <td className="p-3.5"><Metric type="qty">{o.total_qty}</Metric></td>
                    <td className="p-3.5"><Metric type="gmv">{formatCurrency(o.total)}</Metric></td>
                    <td className="p-3.5"><StatusPill status={o.status} /></td>
                  </tr>
                  </Fragment>
                ))}
              </tbody>
            </table>
          </div>

          <div className="md:hidden space-y-2">
            {orderedItems.map((o, i) => (
              <Fragment key={o.id}>
              {isFirstOfGroup(o, i) && (
                <div className="flex items-center justify-between gap-2 rounded-xl bg-amber-50 text-amber-800 px-3 py-2 text-xs font-semibold">
                  <span>🔗 {groupLabel(o)}</span>
                  {groupEditButton(o)}
                </div>
              )}
              <div
                onClick={() => navigate(`/orders/${o.id}`)}
                className={`${cardClasses} p-3.5 cursor-pointer ${selected.has(o.id) ? 'bg-brand-50/40' : ''} ${o.shipment_group_id ? 'border-l-4 border-l-amber-400' : ''}`}
              >
                {/* Top: order number + status */}
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    <input type="checkbox" checked={selected.has(o.id)} onClick={(e) => e.stopPropagation()} onChange={() => toggleSelect(o.id)} />
                    <div className="min-w-0">
                      {o.is_urgent && (
                        <p className="text-[9px] font-bold uppercase tracking-wide text-red-600">⚠ {t('page_orders.urgent_badge')}</p>
                      )}
                      {o.is_merged && (
                        <p className="text-[9px] font-bold uppercase tracking-wide text-amber-600">🔗 {t('page_orders.merged_badge')}</p>
                      )}
                      <p className="font-semibold text-[var(--text-primary)] truncate">{o.order_no}</p>
                    </div>
                  </div>
                  <StatusPill status={o.status} />
                </div>
                {/* Customer name left, phone right */}
                <div className="mt-2 flex items-center justify-between gap-3 text-sm">
                  <p className="text-[var(--text-primary)] font-medium truncate flex items-center gap-1.5 min-w-0">
                    <span className="truncate">{o.customer_name}</span>
                    {o.customer_blacklisted && (
                      <span className="text-[9px] font-bold uppercase tracking-wide px-1.5 py-0.5 rounded bg-red-100 text-red-600 shrink-0">{t('page_orders.blacklist_badge')}</span>
                    )}
                  </p>
                  <CopyPhone phone={o.customer_phone} className="shrink-0" textClassName="text-xs text-[var(--text-secondary)]" />
                </div>
                {/* Created date/time + item count on the left, amount on the right (one row) */}
                <div className="mt-1.5 flex items-center justify-between gap-3 text-xs">
                  <span className="text-[var(--text-secondary)]">
                    {fmtOrderDate(o.created_at)}
                    <span> · </span>
                    <Metric type="qty" className="text-xs">{t('page_orders.item_count', { count: o.total_qty })}</Metric>
                  </span>
                  <span className="shrink-0 text-right font-bold text-[var(--text-primary)] text-sm">NT$ {formatCurrency(o.total)}</span>
                </div>
                {/* Bottom: shipping method chip + pickup store (name + #code), or the delivery address
                    for home delivery; plus a warning when a CVS store code isn't in ECPay's directory. */}
                <div className="mt-2 flex items-center gap-2 text-xs min-w-0">
                  <span className={`shrink-0 font-bold px-1.5 py-0.5 rounded-md ${chainChipClass(o.pickup_chain_name)}`}>{o.pickup_chain_name}</span>
                  {(o.pickup_store_name || o.pickup_store_code) ? (
                    <span className="text-[var(--text-secondary)] truncate">
                      {o.pickup_store_name}{o.pickup_store_code && <span className="font-mono text-[var(--text-secondary)]"> #{o.pickup_store_code}</span>}
                    </span>
                  ) : o.pickup_chain_type === 'courier' && o.shipping_address ? (
                    <span className="text-[var(--text-secondary)] truncate">{o.shipping_address}</span>
                  ) : null}
                </div>
                {o.store_unverified && (
                  <p className="mt-1.5 inline-flex items-center gap-1 text-[11px] font-semibold px-2 py-0.5 rounded-md border border-orange-300 bg-orange-50 text-orange-700">
                    <span aria-hidden>●</span> {t('page_orders.store_unverified')}
                  </p>
                )}
              </div>
              </Fragment>
            ))}
          </div>

          <div className="flex items-center justify-between mt-4 text-sm text-[var(--text-secondary)]">
            <span>{t('page_orders.pagination_info', { page: data.page, totalPages, total: data.total })}</span>
            <div className="flex gap-2">
              <button
                disabled={page <= 1}
                onClick={() => setPage((p) => p - 1)}
                className="px-3 py-1.5 rounded-lg border border-[var(--table-divider)] disabled:opacity-40"
              >
                {t('page_orders.prev')}
              </button>
              <button
                disabled={page >= totalPages}
                onClick={() => setPage((p) => p + 1)}
                className="px-3 py-1.5 rounded-lg border border-[var(--table-divider)] disabled:opacity-40"
              >
                {t('page_orders.next')}
              </button>
            </div>
          </div>
        </div>
      )}

      {groupEditId && <EditGroupModal groupId={groupEditId} onClose={() => setGroupEditId(null)} onDone={() => { setGroupEditId(null); fetchOrders(); fetchStatusCounts() }} />}

      {canEdit && <Link
        to="/orders/new"
        title={t('page_orders.create_order_button')}
        aria-label={t('page_orders.create_order_button')}
        className="fixed bottom-6 right-6 z-40 w-14 h-14 rounded-full bg-brand-600 hover:bg-brand-700 text-white text-3xl font-light flex items-center justify-center shadow-lg"
      >
        +
      </Link>}
    </div>
  )
}

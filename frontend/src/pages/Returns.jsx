import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { getReturnSummary, listReturnRecords } from '../api/returnRecords'
import PeriodPicker, { thisMonthRange } from '../components/PeriodPicker'
import SalesChannelFilter from '../components/SalesChannelFilter'
import StatusPill from '../components/StatusPill'
import Pager from '../components/Pager'
import CopyPhone from '../components/CopyPhone'
import ReturnImportModal from '../components/ReturnImportModal'
import ReturnReviewModal from '../components/ReturnReviewModal'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { useDebouncedValue, SEARCH_DEBOUNCE_MS } from '../utils/hooks'

const PAGE_SIZE = 20

// Return Management: the 3PL return Excel is imported, every return is matched to its order and its items compared.
// Clean returns mark the order Returned (Return History); the rest wait in Pending Exceptions for a person.
export default function Returns() {
  const { t } = useTranslation()
  const canEdit = useCanEdit()
  const [tab, setTab] = useState('pending')
  const [channel, setChannel] = useState('all')
  const [range, setRange] = useState(thisMonthRange)
  const [search, setSearch] = useState('')
  const q = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const [page, setPage] = useState(1)
  const [data, setData] = useState({ items: [], total: 0 })
  const [summary, setSummary] = useState({ total_returns: 0, pending_exceptions: 0 })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [showImport, setShowImport] = useState(false)
  const [reviewId, setReviewId] = useState(null)

  const history = tab === 'history'
  const filterParams = { channel, date_from: range.from, date_to: range.to }

  const loadSummary = useCallback(() => {
    getReturnSummary(filterParams).then(setSummary).catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channel, range.from, range.to])

  const loadList = useCallback(() => {
    setLoading(true)
    setError(false)
    listReturnRecords({ tab: history ? 'history' : 'exceptions', q: q.trim() || undefined, page, page_size: PAGE_SIZE, ...(history ? filterParams : {}) })
      .then(setData)
      .catch(() => setError(true))
      .finally(() => setLoading(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [history, q, page, channel, range.from, range.to])

  useEffect(loadSummary, [loadSummary])
  useEffect(loadList, [loadList])

  function refresh() {
    loadSummary()
    loadList()
  }

  const card = (title, value, tone) => (
    <div className={`${cardClasses} p-5 flex-1 min-w-[180px]`}>
      <p className="text-sm text-[var(--text-secondary)]">{title}</p>
      <p className={`text-3xl font-extrabold mt-1 ${tone}`}>{value}</p>
    </div>
  )

  return (
    <div className="px-4 sm:px-6 py-6 space-y-4">
      <div className="flex items-start justify-between gap-3 flex-wrap">
        <div className="flex gap-3 flex-wrap flex-1">
          {card(t('page_return_mgmt.card_total'), summary.total_returns, 'text-[var(--text-primary)]')}
          {card(t('page_return_mgmt.card_pending'), summary.pending_exceptions, summary.pending_exceptions > 0 ? 'text-orange-600' : 'text-[var(--text-primary)]')}
        </div>
        {canEdit && (
          <button onClick={() => setShowImport(true)} className="bg-brand-600 hover:bg-brand-700 text-white text-sm font-semibold px-4 py-2 rounded-lg">
            {t('page_return_mgmt.import_button')}
          </button>
        )}
      </div>

      <div className="flex gap-1 border-b border-[var(--table-divider)]">
        {[['pending', 'tab_pending', summary.pending_exceptions], ['history', 'tab_history']].map(([key, label, badge]) => (
          <button
            key={key}
            onClick={() => { setTab(key); setPage(1) }}
            className={`px-4 py-2 text-sm font-semibold border-b-2 -mb-px ${tab === key ? 'border-brand-600 text-brand-700' : 'border-transparent text-gray-500 hover:text-gray-700'}`}
          >
            {t(`page_return_mgmt.${label}`)}
            {badge > 0 && <span className="ml-2 text-[11px] font-bold px-1.5 py-0.5 rounded-full bg-orange-100 text-orange-700">{badge}</span>}
          </button>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-3">
        {history && (
          <>
            <SalesChannelFilter channel={channel} onChannelChange={(c) => { setChannel(c); setPage(1) }} />
            <PeriodPicker defaultPreset="this_month" allowAllTime value={range} onChange={(r) => { setRange(r); setPage(1) }} />
          </>
        )}
        <input
          value={search}
          onChange={(e) => { setSearch(e.target.value); setPage(1) }}
          placeholder={t('page_return_mgmt.search_placeholder')}
          className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm w-full sm:w-80 ml-auto"
        />
      </div>

      {error && <p className="text-xs text-red-600">{t('page_return_mgmt.error_load')}</p>}

      <div className={`${cardClasses} overflow-x-auto`}>
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-3.5">{t('page_return_mgmt.col_return_no')}</th>
              <th className="p-3.5">{t('page_return_mgmt.col_order_no')}</th>
              <th className="p-3.5">{t('page_return_mgmt.col_customer')}</th>
              <th className="p-3.5">{t('page_return_mgmt.col_store')}</th>
              <th className="p-3.5">{t('page_return_mgmt.col_status')}</th>
              <th className="p-3.5">{t('page_return_mgmt.col_return_date')}</th>
              <th className="p-3.5">{history ? t('page_return_mgmt.col_resolution') : t('page_return_mgmt.col_reason')}</th>
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {loading && <tr><td colSpan={7} className="p-8 text-center text-gray-400">{t('page_return_mgmt.loading')}</td></tr>}
            {!loading && data.items.length === 0 && (
              <tr><td colSpan={7} className="p-8 text-center text-gray-400">{history ? t('page_return_mgmt.empty_history') : t('page_return_mgmt.empty_pending')}</td></tr>
            )}
            {!loading && data.items.map((r) => {
              const o = r.orders[0]
              return (
                <tr key={r.id} onClick={() => setReviewId(r.id)} className={`${rowClasses} cursor-pointer`}>
                  <td className="p-3.5 font-mono text-xs">{r.return_no}</td>
                  <td className="p-3.5">
                    {o ? <>{o.order_no}{r.orders.length > 1 && <span className="text-xs text-gray-400"> +{r.orders.length - 1}</span>}
                      {o.tracking_number && <span className="block text-[11px] text-gray-400">{o.tracking_number}</span>}</> : '-'}
                  </td>
                  <td className="p-3.5">
                    {o?.customer_name || r.customer_name}
                    <span className="block text-xs text-gray-500" onClick={(e) => e.stopPropagation()}><CopyPhone phone={o?.customer_phone || r.customer_phone} /></span>
                  </td>
                  <td className="p-3.5 text-xs text-gray-600">{o ? `${o.pickup_chain_name} ${o.pickup_store_name}`.trim() : '-'}</td>
                  <td className="p-3.5">{o ? <StatusPill status={o.status} /> : '-'}</td>
                  <td className="p-3.5 whitespace-nowrap">{r.return_date}</td>
                  <td className="p-3.5">
                    {history ? (
                      <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${r.resolution === 'manual' ? 'bg-blue-100 text-blue-700' : 'bg-green-100 text-green-700'}`}>
                        {t(`page_return_mgmt.resolution_${r.resolution || 'auto'}`)}
                      </span>
                    ) : (
                      <div className="flex flex-wrap gap-1">
                        {r.reasons.map((x) => <span key={x} className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-orange-100 text-orange-700">{t(`page_return_mgmt.reason_${x}`)}</span>)}
                      </div>
                    )}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <Pager page={page} size={PAGE_SIZE} total={data.total} onPage={setPage} />

      {showImport && <ReturnImportModal onClose={() => setShowImport(false)} onDone={refresh} />}
      {reviewId && <ReturnReviewModal id={reviewId} onClose={() => setReviewId(null)} onChanged={refresh} />}
    </div>
  )
}

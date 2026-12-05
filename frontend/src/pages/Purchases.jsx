import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { listPurchases } from '../api/purchases'
import { formatCNY } from '../utils/format'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import Pager from '../components/Pager'

// Colours per status. The order status is derived by the system (never edited): in_progress, exception, completed.
export const purchaseStatusColors = {
  in_progress: 'bg-blue-100 text-blue-700',
  exception: 'bg-red-100 text-red-700',
  completed: 'bg-green-100 text-green-700',
  cancelled: 'bg-gray-100 text-gray-500',
  ordered: 'bg-yellow-100 text-yellow-700',
  pending_arrival: 'bg-blue-100 text-blue-700',
  partially_received: 'bg-orange-100 text-orange-700',
  received: 'bg-green-100 text-green-700',
}

const TABS = [
  { key: 'in_progress', label: 'In Progress' },
  { key: 'exceptions', label: 'Pending Exceptions' },
  { key: 'reshipment', label: 'Pending Reshipment' },
  { key: 'history', label: 'History' },
]

// "Procurement Orders": one row per supplier PO, in four tabs. In Progress is the default; Pending Exceptions and
// Pending Reshipment have no date limits; History (completed orders) defaults to the last 30 days and is the only tab with
// the date range. The search box looks across every order whatever the tab or date range.
export default function Purchases() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [purchases, setPurchases] = useState([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [tab, setTab] = useState('in_progress')
  const [search, setSearch] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')

  useEffect(() => {
    const timer = setTimeout(() => {
      listPurchases({ tab, search: search.trim(), ...(tab === 'history' ? { from, to } : {}), page }).then((res) => { setPurchases(res.items); setTotal(res.total) })
    }, 250)
    return () => clearTimeout(timer)
  }, [tab, search, from, to, page])
  useEffect(() => { setPage(1) }, [tab, search, from, to])

  const statusOf = (p) => p.display_status || p.status

  return (
    <div className="px-4 sm:px-6 py-6">
      <div className="flex items-center justify-between mb-3 flex-wrap gap-2">
        <input
          value={search} onChange={(e) => setSearch(e.target.value)}
          placeholder={t('page_purchases.search_placeholder_global', { defaultValue: 'Search order number, CN / TW tracking number, supplier, product code / SKU' })}
          className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm w-full sm:w-96"
        />
        <div className="flex gap-2">
          <Link to="/purchases/history" className="border border-gray-300 text-gray-600 text-sm font-semibold px-4 py-2 rounded-lg hover:bg-gray-50">
            {t('page_purchases.history_link')}
          </Link>
          <Link to="/purchase-requisitions" className="bg-brand-600 hover:bg-brand-700 text-white text-sm font-semibold px-4 py-2 rounded-lg">
            {t('page_purchases.create_button')}
          </Link>
        </div>
      </div>

      <div className="flex gap-2 flex-wrap items-center mb-4">
        {TABS.map((tb) => (
          <button
            key={tb.key}
            onClick={() => setTab(tb.key)}
            className={`text-sm font-medium px-3 py-1.5 rounded-full border ${tab === tb.key ? 'bg-brand-600 text-white border-brand-600' : 'border-gray-300 text-gray-600 hover:bg-gray-100'}`}
          >
            {t(`page_purchases.tab_${tb.key}`, { defaultValue: tb.label })}
          </button>
        ))}
        {tab === 'history' && (
          <div className="flex items-center gap-1.5 text-sm ml-2">
            <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} className="border border-gray-300 rounded-lg px-2 py-1" />
            <span className="text-gray-400">–</span>
            <input type="date" value={to} onChange={(e) => setTo(e.target.value)} className="border border-gray-300 rounded-lg px-2 py-1" />
            {(from || to) && <button onClick={() => { setFrom(''); setTo('') }} className="text-xs text-gray-500 underline">{t('page_purchases.last_30', { defaultValue: 'Last 30 days' })}</button>}
          </div>
        )}
      </div>

      <div className={`${cardClasses} overflow-x-auto`}>
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-3.5">{t('page_purchases.th_po_number')}</th>
              <th className="p-3.5">{t('page_purchases.th_source_pr')}</th>
              <th className="p-3.5">{t('page_purchases.th_supplier')}</th>
              <th className="p-3.5">{t('page_purchases.th_date')}</th>
              <th className="p-3.5">{t('page_purchases.th_items')}</th>
              <th className="p-3.5">{t('page_purchases.th_total_cost')}</th>
              <th className="p-3.5">{t('page_purchases.th_status')}</th>
              <th className="p-3.5"></th>
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {purchases.map((p) => (
              <tr key={p.id} className={rowClasses}>
                <td className="p-3.5 font-mono text-xs text-brand-600">{p.po_number}</td>
                <td className="p-3.5 font-mono text-xs text-[var(--text-secondary)]">{p.source_pr_no || '-'}</td>
                <td className="p-3.5 font-medium text-[var(--text-primary)]">{p.supplier_name}</td>
                <td className="p-3.5 text-[var(--text-secondary)]">{p.order_date}</td>
                <td className="p-3.5 text-[var(--text-secondary)]">{t('page_purchases.item_count_summary', { count: p.item_count, qty: p.total_qty })}</td>
                <td className="p-3.5 text-[var(--text-primary)] font-semibold">{formatCNY(p.total_cost)}</td>
                <td className="p-3.5">
                  <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${purchaseStatusColors[statusOf(p)]}`}>{t(`page_purchases.status_${statusOf(p)}`, { defaultValue: statusOf(p).replace('_', ' ') })}</span>
                </td>
                <td className="p-3.5 text-right">
                  <button onClick={() => navigate(`/purchases/${p.id}`)} className="text-brand-600 text-xs font-semibold hover:underline">{t('page_purchases.detail_link')}</button>
                </td>
              </tr>
            ))}
            {purchases.length === 0 && (
              <tr><td colSpan={8} className="p-6 text-center text-[var(--text-secondary)]">{t('page_purchases.empty_state')}</td></tr>
            )}
          </tbody>
        </table>
      </div>
      <Pager page={page} size={20} total={total} onPage={setPage} />
    </div>
  )
}

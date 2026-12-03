import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { listReceiving, importCn, importTw } from '../api/receiving'
import { readCnWorkbook, readTwWorkbook } from '../utils/trackingImport'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { useDebouncedValue, SEARCH_DEBOUNCE_MS } from '../utils/hooks'

// Receiving Workbench (Procurement & Receiving Workflow Redesign, section 3): one row per TW tracking number.
export const RECEIVING_STATUS_STYLE = {
  pending: 'bg-gray-100 text-gray-700',
  in_progress: 'bg-blue-100 text-blue-700',
  pending_export: 'bg-amber-100 text-amber-700',
  completed: 'bg-green-100 text-green-700',
}

const CARDS = [
  { key: 'pending', label: 'Pending', hint: 'Receiving has not started' },
  { key: 'in_progress', label: 'In Progress', hint: 'Started, not completed' },
  { key: 'pending_export', label: 'Pending Export', hint: 'Received, inbound file not exported' },
  { key: 'discrepancies', label: 'Receiving Discrepancies', hint: 'Unresolved differences' },
]

function ImportBox({ title, hint, read, send, onDone }) {
  const { t } = useTranslation()
  const ref = useRef(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState(null)

  async function onFile(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    setBusy(true)
    setError('')
    setResult(null)
    try {
      const rows = read(await file.arrayBuffer())
      if (rows.length === 0) throw new Error('empty')
      setResult(await send(rows))
      onDone()
    } catch (err) {
      setError(err.response?.data?.error
        || (err.message === 'columns' ? t('page_receiving.err_columns', { defaultValue: 'This file does not have the expected columns.' })
          : t('page_receiving.err_import', { defaultValue: 'The file could not be imported.' })))
    } finally {
      setBusy(false)
    }
  }

  const warnText = (w) => {
    const base = {
      order_not_found: t('page_receiving.w_order_not_found', { defaultValue: 'Order not found' }),
      not_shipped: t('page_receiving.w_not_shipped', { defaultValue: 'Not shipped yet (no CN tracking number)' }),
      cn_not_found: t('page_receiving.w_cn_not_found', { defaultValue: 'CN tracking number not found' }),
      cn_missing: t('page_receiving.w_cn_missing', { defaultValue: 'CN tracking number missing' }),
      tw_missing: t('page_receiving.w_tw_missing', { defaultValue: 'TW tracking number missing' }),
      already_assigned: t('page_receiving.w_already_assigned', { defaultValue: 'Already under another TW number' }),
    }[w.kind] || w.kind
    return `${base}: ${[w.order_number, w.cn_number, w.tw_number].filter(Boolean).join(' / ')}${w.detail ? ` (${w.detail})` : ''}`
  }

  return (
    <div className="border border-gray-200 bg-white rounded-xl p-4 space-y-2">
      <p className="font-semibold text-gray-800 text-sm">{title}</p>
      <p className="text-xs text-gray-500">{hint}</p>
      <input ref={ref} type="file" accept=".xlsx,.xls" onChange={onFile} className="hidden" />
      <button onClick={() => ref.current?.click()} disabled={busy}
        className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
        {busy ? t('page_receiving.importing', { defaultValue: 'Importing...' }) : t('page_receiving.choose_file', { defaultValue: 'Choose Excel file' })}
      </button>
      {error && <p className="text-xs text-red-600">{error}</p>}
      {result && (
        <div className="text-xs space-y-1">
          <p className="text-green-700 font-semibold">
            {t('page_receiving.import_summary', { defaultValue: '{{matched}} matched · {{dup}} already there (skipped)', matched: result.matched, dup: result.duplicates })}
          </p>
          {result.warnings?.length > 0 && (
            <ul className="text-amber-700 max-h-32 overflow-y-auto list-disc pl-4">
              {result.warnings.map((w, i) => <li key={i}>{warnText(w)}</li>)}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}

export default function Receiving() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const canEdit = useCanEdit('receiving')
  const [data, setData] = useState(null)
  const [status, setStatus] = useState('')
  const [search, setSearch] = useState('')
  const debounced = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const [error, setError] = useState('')

  const load = useCallback(() => {
    listReceiving({ status, q: debounced.trim() }).then((d) => { setData(d); setError('') })
      .catch(() => setError(t('page_receiving.err_load', { defaultValue: 'Failed to load the receiving list.' })))
  }, [status, debounced, t])
  useEffect(() => { load() }, [load])

  return (
    <div className="px-4 sm:px-6 py-6 space-y-5">
      <div>
        <h1 className="text-xl font-bold text-[var(--text-primary)]">{t('page_receiving.title', { defaultValue: 'Receiving Workbench' })}</h1>
        <p className="text-sm text-gray-500">{t('page_receiving.subtitle', { defaultValue: 'Receive goods per TW tracking number.' })}</p>
      </div>

      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        {CARDS.map((c) => (
          <button key={c.key} onClick={() => setStatus(status === c.key ? '' : c.key)}
            className={`${cardClasses} p-4 text-left border-2 transition-colors ${status === c.key ? 'border-brand-600' : 'border-transparent hover:border-brand-200'}`}>
            <p className="text-xs text-[var(--text-secondary)]">{t(`page_receiving.card_${c.key}`, { defaultValue: c.label })}</p>
            <p className={`text-3xl font-bold tabular-nums ${c.key === 'discrepancies' && data?.cards?.[c.key] ? 'text-red-600' : 'text-[var(--text-primary)]'}`}>{data?.cards?.[c.key] ?? '–'}</p>
            <p className="text-[11px] text-gray-400">{t(`page_receiving.card_${c.key}_hint`, { defaultValue: c.hint })}</p>
          </button>
        ))}
      </div>

      {canEdit && (
        <div className="grid sm:grid-cols-2 gap-3">
          <ImportBox
            title={t('page_receiving.import_cn_title', { defaultValue: 'Import 1688 orders (CN tracking numbers)' })}
            hint={t('page_receiving.import_cn_hint', { defaultValue: 'Column A 订单编号 matches the Order Number, column AF 运单号 is the CN tracking number.' })}
            read={readCnWorkbook} send={importCn} onDone={load} />
          <ImportBox
            title={t('page_receiving.import_tw_title', { defaultValue: 'Import TW tracking numbers' })}
            hint={t('page_receiving.import_tw_hint', { defaultValue: 'Column D 快遞單號 matches the CN tracking number, column C 新竹單號 is the TW tracking number.' })}
            read={readTwWorkbook} send={importTw} onDone={load} />
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <input value={search} onChange={(e) => setSearch(e.target.value)}
          placeholder={t('page_receiving.search_ph', { defaultValue: 'Search Order Number, CN / TW tracking number, Product Code / SKU' })}
          className="border border-gray-300 rounded-lg px-3 py-2 text-sm w-full sm:max-w-lg" />
        <button onClick={() => setStatus(status === 'completed' ? '' : 'completed')}
          className={`text-sm font-semibold px-3 py-2 rounded-lg border ${status === 'completed' ? 'bg-brand-600 text-white border-brand-600' : 'border-gray-300 text-gray-600 hover:bg-gray-50'}`}>
          {t('page_receiving.history', { defaultValue: 'History (exported)' })}
        </button>
        {status && <button onClick={() => setStatus('')} className="text-xs text-gray-500 hover:underline">{t('page_receiving.clear_filter', { defaultValue: 'Clear filter' })}</button>}
      </div>

      {error && <p className="text-sm text-red-600">{error}</p>}
      <div className={`${cardClasses} overflow-x-auto`}>
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-3.5">{t('page_receiving.col_tw', { defaultValue: 'TW Tracking Number' })}</th>
              <th className="p-3.5">{t('page_receiving.col_cn_count', { defaultValue: 'CN Packages' })}</th>
              <th className="p-3.5">{t('page_receiving.col_orders', { defaultValue: 'Procurement Orders' })}</th>
              <th className="p-3.5">{t('page_receiving.col_progress', { defaultValue: 'Receiving Progress' })}</th>
              <th className="p-3.5">{t('page_receiving.col_status', { defaultValue: 'Status' })}</th>
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {(data?.rows || []).map((r) => (
              <tr key={r.id} onClick={() => navigate(`/receiving/${r.id}`)} className={`${rowClasses} cursor-pointer`}>
                <td className="p-3.5 font-mono font-semibold text-brand-700">{r.tw_number}</td>
                <td className="p-3.5">{r.cn_package_count}</td>
                <td className="p-3.5">{r.procurement_order_count}</td>
                <td className="p-3.5">
                  <span className="tabular-nums">{r.confirmed_packages}/{r.cn_package_count}</span>
                  <span className="text-gray-400"> {t('page_receiving.packages', { defaultValue: 'packages' })} · </span>
                  <span className="tabular-nums">{r.received_qty}/{r.expected_qty}</span>
                  <span className="text-gray-400"> {t('page_receiving.pcs', { defaultValue: 'pcs' })}</span>
                </td>
                <td className="p-3.5">
                  <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[r.status]}`}>
                    {t(`page_receiving.status_${r.status}`, { defaultValue: r.status.replace('_', ' ') })}
                  </span>
                  {r.has_discrepancy && <span className="ml-1.5 text-[11px] font-semibold px-2 py-0.5 rounded-full bg-red-100 text-red-700">{t('page_receiving.discrepancy', { defaultValue: 'Discrepancy' })}</span>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {data && data.rows.length === 0 && <p className="p-8 text-center text-sm text-gray-400">{t('page_receiving.empty', { defaultValue: 'Nothing to show.' })}</p>}
      </div>
    </div>
  )
}

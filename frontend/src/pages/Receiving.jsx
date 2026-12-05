import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { listReceiving, importCn, importTw } from '../api/receiving'
import { readCnWorkbook, readTwWorkbook } from '../utils/trackingImport'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import { useCanEdit } from '../context/AccessContext'
import { useDebouncedValue, SEARCH_DEBOUNCE_MS } from '../utils/hooks'

// Receiving Workbench: the default list is per TW tracking number (package receiving); every dashboard card counts
// Procurement Orders and, when selected, swaps the list for that card's orders.
export const RECEIVING_STATUS_STYLE = {
  pending: 'bg-gray-100 text-gray-700',
  in_progress: 'bg-blue-100 text-blue-700',
  pending_export: 'bg-amber-100 text-amber-700',
  completed: 'bg-green-100 text-green-700',
  exception: 'bg-red-100 text-red-700',
  cancelled: 'bg-gray-100 text-gray-500',
}

const CARDS = [
  { key: 'missing_cn', label: 'Missing CN Tracking Numbers' },
  { key: 'missing_tw', label: 'Missing TW Tracking Numbers' },
  { key: 'split_shipments', label: 'Split Shipments' },
  { key: 'pending_receiving', label: 'Pending Receiving' },
  { key: 'discrepancies', label: 'Quantity Discrepancies' },
  { key: 'pending_export', label: 'Pending Export' },
  { key: 'history', label: 'History' },
]

function ImportButton({ label, read, send, onResult, onError, onDone }) {
  const { t } = useTranslation()
  const ref = useRef(null)
  const [busy, setBusy] = useState(false)

  async function onFile(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    setBusy(true)
    onError('')
    try {
      const rows = read(await file.arrayBuffer())
      if (rows.length === 0) throw new Error('empty')
      onResult(await send(rows))
      onDone()
    } catch (err) {
      onResult(null)
      onError(err.response?.data?.error
        || (err.message === 'columns' ? t('page_receiving.err_columns', { defaultValue: 'This file does not have the expected columns.' })
          : t('page_receiving.err_import', { defaultValue: 'The file could not be imported.' })))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <input ref={ref} type="file" accept=".xlsx,.xls" onChange={onFile} className="hidden" />
      <button onClick={() => ref.current?.click()} disabled={busy}
        className="text-sm font-semibold px-3 py-2 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
        {busy ? t('page_receiving.importing', { defaultValue: 'Importing...' }) : label}
      </button>
    </>
  )
}

export default function Receiving() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const canEdit = useCanEdit('receiving')
  const [data, setData] = useState(null)
  const [card, setCard] = useState('')
  const [search, setSearch] = useState('')
  const debounced = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [error, setError] = useState('')
  const [importResult, setImportResult] = useState(null)

  const load = useCallback(() => {
    listReceiving({ card, q: debounced.trim(), ...(card === 'history' ? { from, to } : {}) }).then((d) => { setData(d); setError('') })
      .catch(() => setError(t('page_receiving.err_load', { defaultValue: 'Failed to load the receiving list.' })))
  }, [card, debounced, from, to, t])
  useEffect(() => { load() }, [load])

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

  const statusLabel = (s) => t(`page_receiving.status_${s}`, { defaultValue: s.replace('_', ' ') })
  const openPO = (p) => {
    if (p.tws?.length) navigate(`/receiving/${p.tws[0].id}`)
    else if (p.supplier != null) navigate(`/purchases/${p.id}`)
  }
  const isPO = data?.view === 'po'

  return (
    <div className="px-4 sm:px-6 py-6 space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold text-[var(--text-primary)]">{t('page_receiving.title', { defaultValue: 'Receiving Workbench' })}</h1>
          <p className="text-sm text-gray-500">{t('page_receiving.subtitle', { defaultValue: 'Receive goods per TW tracking number.' })}</p>
        </div>
        {canEdit && (
          <div className="flex flex-wrap gap-2">
            <ImportButton label={t('page_receiving.import_cn_btn', { defaultValue: 'Import CN Tracking Numbers' })} read={readCnWorkbook} send={importCn}
              onResult={setImportResult} onError={setError} onDone={load} />
            <ImportButton label={t('page_receiving.import_tw_btn', { defaultValue: 'Import TW Tracking Numbers' })} read={readTwWorkbook} send={importTw}
              onResult={setImportResult} onError={setError} onDone={load} />
          </div>
        )}
      </div>

      {importResult && (
        <div className="border border-gray-200 bg-white rounded-xl p-4 text-xs space-y-1">
          <div className="flex justify-between gap-2">
            <p className="text-green-700 font-semibold">
              {t('page_receiving.import_summary', { defaultValue: '{{matched}} matched · {{dup}} already there (skipped)', matched: importResult.matched, dup: importResult.duplicates })}
            </p>
            <button onClick={() => setImportResult(null)} className="text-gray-400 hover:text-gray-700">×</button>
          </div>
          {importResult.warnings?.length > 0 && (
            <ul className="text-amber-700 max-h-32 overflow-y-auto list-disc pl-4">
              {importResult.warnings.map((w, i) => <li key={i}>{warnText(w)}</li>)}
            </ul>
          )}
        </div>
      )}

      <div className="grid grid-cols-2 md:grid-cols-4 xl:grid-cols-7 gap-3">
        {CARDS.map((c) => (
          <button key={c.key} onClick={() => setCard(card === c.key ? '' : c.key)}
            className={`${cardClasses} p-4 text-left border-2 transition-colors ${card === c.key ? 'border-brand-600' : 'border-transparent hover:border-brand-200'}`}>
            <p className="text-xs text-[var(--text-secondary)] min-h-[2rem]">{t(`page_receiving.card_${c.key}`, { defaultValue: c.label })}</p>
            <p className={`text-3xl font-bold tabular-nums ${c.key === 'discrepancies' && data?.cards?.[c.key] ? 'text-red-600' : 'text-[var(--text-primary)]'}`}>{data?.cards?.[c.key] ?? '–'}</p>
          </button>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <input value={search} onChange={(e) => setSearch(e.target.value)}
          placeholder={t('page_receiving.search_ph', { defaultValue: 'Search Order Number, CN / TW tracking number, Supplier, Product Code / SKU' })}
          className="border border-gray-300 rounded-lg px-3 py-2 text-sm w-full sm:max-w-lg" />
        {card === 'history' && (
          <div className="flex items-center gap-1.5 text-sm">
            <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} className="border border-gray-300 rounded-lg px-2 py-1.5" />
            <span className="text-gray-400">–</span>
            <input type="date" value={to} onChange={(e) => setTo(e.target.value)} className="border border-gray-300 rounded-lg px-2 py-1.5" />
            {(from || to) && <button onClick={() => { setFrom(''); setTo('') }} className="text-xs text-gray-500 hover:underline">{t('page_receiving.last_30', { defaultValue: 'Last 30 days' })}</button>}
          </div>
        )}
        {card && <button onClick={() => setCard('')} className="text-xs text-gray-500 hover:underline">{t('page_receiving.back_to_tw', { defaultValue: 'Back to TW list' })}</button>}
      </div>

      {error && <p className="text-sm text-red-600">{error}</p>}
      <div className={`${cardClasses} overflow-x-auto`}>
        {isPO ? (
          <table className={tableClasses}>
            <thead>
              <tr className={theadRowClasses}>
                <th className="p-3.5">{t('page_receiving.col_order_number', { defaultValue: 'Order Number' })}</th>
                <th className="p-3.5">{t('page_receiving.col_order_date', { defaultValue: 'Order Date' })}</th>
                {data.rows.some((p) => p.supplier != null) && <th className="p-3.5">{t('page_receiving.col_supplier', { defaultValue: 'Supplier' })}</th>}
                <th className="p-3.5">{t('page_receiving.col_cn_count', { defaultValue: 'CN Packages' })}</th>
                <th className="p-3.5">{t('page_receiving.col_tw_numbers', { defaultValue: 'TW Tracking Numbers' })}</th>
                <th className="p-3.5">{t('page_receiving.col_progress', { defaultValue: 'Received / Ordered' })}</th>
                <th className="p-3.5">{t('page_receiving.col_status', { defaultValue: 'Status' })}</th>
              </tr>
            </thead>
            <tbody className={tbodyClasses}>
              {data.rows.map((p) => (
                <tr key={p.id} onClick={() => openPO(p)} className={`${rowClasses} cursor-pointer`}>
                  <td className="p-3.5 font-mono font-semibold text-brand-700">{p.po_number}</td>
                  <td className="p-3.5">{p.order_date}</td>
                  {data.rows.some((x) => x.supplier != null) && <td className="p-3.5">{p.supplier}</td>}
                  <td className="p-3.5">{p.cn_count}</td>
                  <td className="p-3.5 font-mono text-xs">{p.tws.map((x) => x.number).join(', ') || '–'}</td>
                  <td className="p-3.5 tabular-nums">{p.received_qty} / {p.ordered_qty}</td>
                  <td className="p-3.5">
                    <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[p.status]}`}>{statusLabel(p.status)}</span>
                    {p.reshipment && <span className="ml-1.5 text-[11px] text-gray-500">{t('page_receiving.reshipment', { defaultValue: 'Reshipment' })}</span>}
                    {p.cn_count >= 2 && p.status === 'in_progress' && <span className="ml-1.5 text-[11px] font-semibold px-2 py-0.5 rounded-full bg-purple-100 text-purple-700">{t('page_receiving.split', { defaultValue: 'Split' })}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <table className={tableClasses}>
            <thead>
              <tr className={theadRowClasses}>
                <th className="p-3.5">{t('page_receiving.col_tw', { defaultValue: 'TW Tracking Number' })}</th>
                <th className="p-3.5">{t('page_receiving.col_cn_count', { defaultValue: 'CN Packages' })}</th>
                <th className="p-3.5">{t('page_receiving.col_orders', { defaultValue: 'Procurement Orders' })}</th>
                <th className="p-3.5">{t('page_receiving.col_tw_progress', { defaultValue: 'Receiving Progress' })}</th>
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
                    <span className="tabular-nums">{r.confirmed_orders}/{r.procurement_order_count}</span>
                    <span className="text-gray-400"> {t('page_receiving.orders_short', { defaultValue: 'orders' })} · </span>
                    <span className="tabular-nums">{r.received_qty}</span>
                    <span className="text-gray-400"> {t('page_receiving.pcs', { defaultValue: 'pcs' })}</span>
                  </td>
                  <td className="p-3.5">
                    <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${RECEIVING_STATUS_STYLE[r.status]}`}>{statusLabel(r.status)}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {data && data.rows.length === 0 && <p className="p-8 text-center text-sm text-gray-400">{t('page_receiving.empty', { defaultValue: 'Nothing to show.' })}</p>}
      </div>
    </div>
  )
}

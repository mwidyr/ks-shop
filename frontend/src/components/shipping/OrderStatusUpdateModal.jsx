import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { readImportFile } from '../../utils/shipping/parsers'
import { importRecords } from '../../api/shippingWorkbench'
import { primaryBtn, Notice } from './shared'

const PLATFORM_NAME = { cvs_711: '7-ELEVEN', cvs_familymart: 'FamilyMart' }

// One upload for both platforms: the file's columns say whether it is a 7-ELEVEN or a FamilyMart export, every order in it is
// matched and moved to the status the platform reports (rules in the backend, shipping_status_update.go). Repeating a file
// changes nothing.
export default function OrderStatusUpdateModal({ onClose, onDone }) {
  const { t } = useTranslation()
  const inputRef = useRef(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState(null)

  async function handleFile(e) {
    const file = e.target.files[0]
    e.target.value = ''
    if (!file) return
    setError('')
    setResult(null)
    setBusy(true)
    try {
      const parsed = await readImportFile(file, 'order_status')
      const res = await importRecords({
        kind: 'order_status',
        provider: parsed.provider,
        file_name: parsed.fileName,
        file_hash: parsed.fileHash,
        records: parsed.records,
      })
      setResult({ ...res.summary, provider: parsed.provider, fileName: parsed.fileName })
      onDone?.(res)
    } catch (err) {
      if (err.message === 'unrecognised_file') setError(t('page_shipping_wb.osu_err_unrecognised'))
      else if (err.message === 'empty_file') setError(t('page_shipping_wb.err_empty'))
      else setError(err.response?.data?.error || t('page_shipping_wb.err_import_failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={onClose}>
      <div className="bg-white rounded-2xl w-full max-w-xl max-h-[88vh] overflow-y-auto p-5 space-y-4" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between">
          <h2 className="font-bold text-lg text-gray-800">{t('page_shipping_wb.osu_title')}</h2>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-xl leading-none">✕</button>
        </div>
        <p className="text-sm text-gray-500">{t('page_shipping_wb.osu_desc')}</p>
        <input ref={inputRef} type="file" accept=".xlsx,.xlsm,.xls" className="hidden" onChange={handleFile} />
        <button type="button" disabled={busy} onClick={() => inputRef.current?.click()} className={primaryBtn}>
          {busy ? t('common.loading') : t('page_shipping_wb.upload_excel')}
        </button>
        {error && <Notice tone="bad">{error}</Notice>}
        {result && <StatusUpdateSummary result={result} />}
      </div>
    </div>
  )
}

export function StatusUpdateSummary({ result }) {
  const { t } = useTranslation()
  const rows = [
    ['osu_total', result.total, ''],
    ['osu_matched', result.matched || 0, ''],
    ['osu_updated', result.updated || 0, 'text-green-700'],
    ['osu_cancelled', result.cancelled || 0, 'text-amber-700'],
    ['osu_ready', result.ready_to_ship || 0, ''],
    ['osu_shipped', result.shipped || 0, ''],
    ['osu_arrived', result.arrived || 0, ''],
    ['osu_completed', result.completed || 0, 'text-green-700'],
    ['osu_returned', result.returned || 0, 'text-red-600'],
    ['osu_unchanged', result.skipped || 0, 'text-gray-600'],
    ['osu_unmatched', result.unmatched || 0, 'text-amber-700'],
  ]
  return (
    <div className="bg-gray-50 rounded-xl px-4 py-3 text-sm">
      <p className="font-semibold text-gray-700 mb-2">
        {t('page_shipping_wb.osu_summary_title')} · {PLATFORM_NAME[result.provider] || result.provider}
      </p>
      <dl className="grid grid-cols-[1fr_auto] gap-x-6 gap-y-1">
        {rows.map(([key, n, cls]) => (
          <div key={key} className="contents">
            <dt className="text-gray-600">{t(`page_shipping_wb.${key}`)}</dt>
            <dd className={`text-right font-semibold tabular-nums ${cls || 'text-gray-800'}`}>{n}</dd>
          </div>
        ))}
      </dl>
      <div className="mt-2 space-y-0.5">
        {result.repeat && <p className="text-xs text-amber-700">{t('page_shipping_wb.import_repeat')}</p>}
        {result.stale > 0 && <p className="text-xs text-gray-500">{t('page_shipping_wb.osu_note_stale', { count: result.stale })}</p>}
        {result.ignored > 0 && <p className="text-xs text-gray-500">{t('page_shipping_wb.osu_note_ignored', { count: result.ignored })}</p>}
        {result.conflicts > 0 && <p className="text-xs text-red-600">{t('page_shipping_wb.osu_note_conflicts', { count: result.conflicts })}</p>}
        {result.blacklisted > 0 && <p className="text-xs text-red-600">{t('page_shipping_wb.sum_blacklisted')}: {result.blacklisted}</p>}
      </div>
    </div>
  )
}

import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { importReturnRows } from '../api/returnRecords'
import { readReturnWorkbook } from '../utils/returnExcel'

// Import Return Excel: reads the 3PL file in the browser, sends its rows to the server and shows the result summary.
export default function ReturnImportModal({ onClose, onDone }) {
  const { t } = useTranslation()
  const fileRef = useRef(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState(null)

  async function handleFile(e) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    setError('')
    setBusy(true)
    try {
      const rows = readReturnWorkbook(await file.arrayBuffer())
      if (rows.length === 0) {
        setError(t('page_return_mgmt.import_empty'))
        return
      }
      const res = await importReturnRows(rows)
      setResult(res)
      onDone?.()
    } catch (err) {
      if (err.message === 'format') setError(t('page_return_mgmt.import_error_format'))
      else setError(err.response?.data?.error || t('page_return_mgmt.import_error'))
    } finally {
      setBusy(false)
    }
  }

  const stat = (label, value, tone = 'text-gray-800') => (
    <div className="bg-gray-50 rounded-xl p-3 text-center">
      <p className="text-[11px] text-gray-500">{label}</p>
      <p className={`text-xl font-extrabold ${tone}`}>{value}</p>
    </div>
  )

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={onClose}>
      <div className="bg-white rounded-2xl p-6 w-full max-w-lg max-h-[90vh] overflow-y-auto" onClick={(e) => e.stopPropagation()}>
        <h2 className="font-bold text-gray-800 mb-1">{t('page_return_mgmt.import_title')}</h2>
        <p className="text-xs text-gray-500 mb-4">{t('page_return_mgmt.import_hint')}</p>

        {!result && (
          <>
            <input ref={fileRef} type="file" accept=".xlsx,.xls" className="hidden" onChange={handleFile} />
            <button
              onClick={() => fileRef.current?.click()}
              disabled={busy}
              className="w-full border-2 border-dashed border-gray-300 rounded-xl py-8 text-sm text-gray-600 hover:bg-gray-50 disabled:opacity-60"
            >
              {busy ? t('page_return_mgmt.import_working') : t('page_return_mgmt.import_pick')}
            </button>
          </>
        )}
        {error && <p className="text-xs text-red-600 mt-3">{error}</p>}

        {result && (
          <div className="space-y-4">
            <div className="grid grid-cols-3 gap-2">
              {stat(t('page_return_mgmt.import_total'), result.total_returns)}
              {stat(t('page_return_mgmt.import_returned'), result.returned, 'text-green-700')}
              {stat(t('page_return_mgmt.import_exceptions'), result.exceptions, 'text-orange-700')}
              {stat(t('page_return_mgmt.import_rechecked'), result.rechecked)}
              {stat(t('page_return_mgmt.import_skipped'), result.skipped)}
              {stat(t('page_return_mgmt.import_unmatched'), result.unmatched?.length || 0, 'text-red-600')}
            </div>
            {result.unmatched?.length > 0 && (
              <div>
                <p className="text-xs font-semibold text-gray-700 mb-1">{t('page_return_mgmt.import_unmatched_title')}</p>
                <div className="border border-gray-200 rounded-lg max-h-48 overflow-y-auto divide-y divide-gray-100 text-xs">
                  {result.unmatched.map((u) => (
                    <div key={u.return_no} className="px-3 py-2 flex items-center justify-between gap-2">
                      <span className="font-mono text-gray-800">{u.return_no}</span>
                      <span className="text-gray-500 truncate">{u.phone}</span>
                      <span className="text-red-600 shrink-0">{t(`page_return_mgmt.unmatched_${u.reason}`, u.reason)}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}

        <div className="flex justify-end mt-5">
          <button onClick={onClose} className="px-4 py-2 rounded-lg border border-gray-300 text-sm font-semibold text-gray-700 hover:bg-gray-50">
            {t('page_return_mgmt.close')}
          </button>
        </div>
      </div>
    </div>
  )
}

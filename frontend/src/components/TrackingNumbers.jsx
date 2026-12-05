import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { getPurchaseTracking, addPurchaseCn, removePurchaseCn, renamePackageCn, setPackageTw } from '../api/receiving'
import { tableClasses, theadRowClasses, tbodyClasses, cardClasses } from './Table'

// CN / TW tracking numbers of one Procurement Order as a table with manual add / edit / delete. The same numbers show in
// the Receiving Workbench and on the requisition, so a change here lands everywhere. A package whose goods were already
// received is read-only. scope: 'purchases' (PO page) | 'requisitions' (Purchase Requisition page).
export default function TrackingNumbers({ purchaseId, canEdit, scope = 'purchases', onError = () => {}, bare = false }) {
  const { t } = useTranslation()
  const [list, setList] = useState([])
  const [cn, setCn] = useState('')
  const [tw, setTw] = useState('')
  const [editing, setEditing] = useState(null) // { id, cn, tw }
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => getPurchaseTracking(purchaseId, scope).then((d) => setList(d || [])).catch(() => {}), [purchaseId, scope])
  useEffect(() => { load() }, [load])

  async function run(fn) {
    setBusy(true); onError('')
    try { await fn(); await load() } catch (err) { onError(err.response?.data?.error || t('page_receiving.err_action', { defaultValue: 'Action failed.' })) } finally { setBusy(false) }
  }
  const add = () => run(async () => {
    const { id } = await addPurchaseCn(purchaseId, cn.trim(), scope)
    if (tw.trim()) await setPackageTw(id, tw.trim(), scope)
    setCn(''); setTw('')
  })
  const saveEdit = () => run(async () => {
    const orig = list.find((p) => p.id === editing.id)
    if (editing.cn.trim() && editing.cn.trim() !== orig.cn_number) await renamePackageCn(editing.id, editing.cn.trim(), scope)
    if (editing.tw.trim() !== (orig.tw_number || '')) await setPackageTw(editing.id, editing.tw.trim(), scope)
    setEditing(null)
  })
  const input = 'border border-gray-300 rounded-lg px-2 py-1 text-sm w-full'

  return (
    <div className={bare ? 'space-y-2' : `${cardClasses} p-5 space-y-3`}>
      <h3 className="font-semibold text-gray-800 text-sm">{t('page_receiving.tracking_title', { defaultValue: 'CN / TW Tracking Numbers' })}</h3>
      <div className="overflow-x-auto">
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-2.5">{t('page_receiving.cn_number', { defaultValue: 'CN Tracking Number' })}</th>
              <th className="p-2.5">{t('page_receiving.tw_number', { defaultValue: 'TW Tracking Number' })}</th>
              <th className="p-2.5">{t('page_receiving.col_status', { defaultValue: 'Status' })}</th>
              {canEdit && <th className="p-2.5 text-right" />}
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {list.map((p) => (editing?.id === p.id ? (
              <tr key={p.id}>
                <td className="p-2"><input className={input} value={editing.cn} onChange={(e) => setEditing({ ...editing, cn: e.target.value })} /></td>
                <td className="p-2"><input className={input} value={editing.tw} onChange={(e) => setEditing({ ...editing, tw: e.target.value })} /></td>
                <td />
                <td className="p-2 text-right whitespace-nowrap text-xs">
                  <button disabled={busy} onClick={saveEdit} className="text-brand-600 font-semibold hover:underline mr-3">{t('page_receiving.save', { defaultValue: 'Save' })}</button>
                  <button onClick={() => setEditing(null)} className="text-gray-500 hover:underline">{t('common.cancel', { defaultValue: 'Cancel' })}</button>
                </td>
              </tr>
            ) : (
              <tr key={p.id}>
                <td className="p-2.5 font-mono">{p.cn_number}</td>
                <td className="p-2.5 font-mono">{p.tw_number || <span className="text-amber-600 font-sans text-xs">{t('page_receiving.tw_missing_label', { defaultValue: 'Missing' })}</span>}</td>
                <td className="p-2.5 text-xs">{p.confirmed
                  ? <span className="font-semibold px-2 py-0.5 rounded-full bg-green-100 text-green-700">{t('page_receiving.received', { defaultValue: 'Received' })}</span>
                  : <span className="text-gray-400">{t('page_receiving.waiting', { defaultValue: 'Waiting' })}</span>}</td>
                {canEdit && (
                  <td className="p-2.5 text-right whitespace-nowrap text-xs">
                    {!p.confirmed && (
                      <>
                        <button disabled={busy} className="text-brand-600 hover:underline mr-3" onClick={() => setEditing({ id: p.id, cn: p.cn_number, tw: p.tw_number || '' })}>{t('common.edit', { defaultValue: 'Edit' })}</button>
                        <button disabled={busy} className="text-red-600 hover:underline"
                          onClick={() => window.confirm(t('page_receiving.delete_confirm', { defaultValue: 'Delete this tracking number?' })) && run(() => removePurchaseCn(purchaseId, p.id, scope))}>
                          {t('common.delete', { defaultValue: 'Delete' })}
                        </button>
                      </>
                    )}
                  </td>
                )}
              </tr>
            )))}
            {list.length === 0 && (
              <tr><td colSpan={canEdit ? 4 : 3} className="p-3 text-center text-xs text-gray-400">{t('page_receiving.tracking_empty', { defaultValue: 'No tracking numbers yet.' })}</td></tr>
            )}
          </tbody>
        </table>
      </div>
      {canEdit && (
        <div className="flex flex-wrap gap-2">
          <input value={cn} onChange={(e) => setCn(e.target.value)} placeholder={t('page_receiving.add_cn_ph', { defaultValue: 'Add CN tracking number' })} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm w-56" />
          <input value={tw} onChange={(e) => setTw(e.target.value)} placeholder={t('page_receiving.add_tw_ph', { defaultValue: 'TW tracking number (optional)' })} className="border border-gray-300 rounded-lg px-3 py-1.5 text-sm w-56" />
          <button disabled={busy || !cn.trim()} onClick={add}
            className="text-sm font-semibold px-3 py-1.5 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">{t('page_receiving.add', { defaultValue: 'Add' })}</button>
        </div>
      )}
    </div>
  )
}

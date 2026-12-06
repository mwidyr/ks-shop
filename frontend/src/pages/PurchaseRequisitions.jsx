import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { listPurchaseRequisitionsPage, createPurchaseRequisition, deletePurchaseRequisition } from '../api/purchaseRequisitions'
import { listRequisitionSources } from '../api/supplierSources'
import { formatCNY } from '../utils/format'
import { tableClasses, theadRowClasses, tbodyClasses, rowClasses, cardClasses } from '../components/Table'
import { IconTrash } from '../components/icons'
import { useCanEdit } from '../context/AccessContext'
import Pager from '../components/Pager'

const statusColors = {
  draft: 'bg-yellow-100 text-yellow-700',
  order: 'bg-blue-100 text-blue-700',
  completed: 'bg-green-100 text-green-700',
}

const deletableStatuses = new Set(['draft'])

export default function PurchaseRequisitions() {
  const canEdit = useCanEdit()
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [requisitions, setRequisitions] = useState([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [deletingId, setDeletingId] = useState(null)

  function reload() {
    listPurchaseRequisitionsPage(page).then((data) => { setRequisitions(data.items); setTotal(data.total); setLoading(false) })
  }

  useEffect(reload, [page])

  // "+ New Requisition" asks for the Supplier Source first (one source per requisition).
  const [popup, setPopup] = useState(false)
  const [sources, setSources] = useState([])
  const [source, setSource] = useState('')
  const [createError, setCreateError] = useState('')
  function openPopup() {
    setCreateError(''); setSource('')
    setPopup(true)
    listRequisitionSources().then((list) => { setSources(list); if (list.length === 1) setSource(list[0].name) }).catch(() => {})
  }
  async function handleCreate() {
    setCreating(true)
    setCreateError('')
    try {
      const res = await createPurchaseRequisition(source)
      navigate(`/purchase-requisitions/${res.id}`)
    } catch (err) {
      setCreateError(err.response?.data?.error || t('page_purchase_requisitions.create_failed', { defaultValue: 'Could not create the requisition.' }))
    } finally {
      setCreating(false)
    }
  }

  async function handleDelete(e, req) {
    e.stopPropagation()
    if (!deletableStatuses.has(req.status)) return
    if (!window.confirm(t('page_purchase_requisitions.delete_confirm', { no: req.requisition_no }))) return
    setDeletingId(req.id)
    try {
      await deletePurchaseRequisition(req.id)
      reload()
    } catch {
      window.alert(t('page_purchase_requisitions.delete_failed'))
    } finally {
      setDeletingId(null)
    }
  }

  return (
    <div className="px-4 sm:px-6 py-6">
      <div className="flex items-center justify-between mb-4">
        <p className="text-sm text-gray-500">{t('page_purchase_requisitions.subtitle')}</p>
        {canEdit && (
          <button onClick={openPopup} className="bg-brand-600 hover:bg-brand-700 text-white text-sm font-semibold px-4 py-2 rounded-lg">
            {t('page_purchase_requisitions.create_button')}
          </button>
        )}
      </div>

      <div className={`${cardClasses} overflow-x-auto`}>
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-3.5">{t('page_purchase_requisitions.th_requisition_no')}</th>
              <th className="p-3.5">{t('page_purchase_requisitions.th_source', { defaultValue: 'Source' })}</th>
              <th className="p-3.5">{t('page_purchase_requisitions.th_suppliers')}</th>
              <th className="p-3.5">{t('page_purchase_requisitions.th_total_amount')}</th>
              <th className="p-3.5">{t('page_purchase_requisitions.th_status')}</th>
              <th className="p-3.5">{t('page_purchase_requisitions.th_created')}</th>
              <th className="p-3.5"></th>
              <th className="p-3.5"></th>
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {requisitions.map((req) => {
              const canDelete = deletableStatuses.has(req.status)
              return (
                <tr key={req.id} className={`${rowClasses} cursor-pointer`} onClick={() => navigate(`/purchase-requisitions/${req.id}`)}>
                  <td className="p-3.5 font-mono text-xs text-brand-600">{req.requisition_no}</td>
                  <td className="p-3.5 text-[var(--text-secondary)]">{req.supplier_source || '–'}</td>
                  <td className="p-3.5 text-[var(--text-secondary)]">{req.supplier_count}</td>
                  <td className="p-3.5 text-[var(--text-primary)] font-semibold">{formatCNY(req.total_amount)}</td>
                  <td className="p-3.5">
                    <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${statusColors[req.status]}`}>{t(`page_purchase_requisitions.status_${req.status}`)}</span>
                  </td>
                  <td className="p-3.5 text-[var(--text-secondary)]">{new Date(req.created_at).toLocaleDateString()}</td>
                  <td className="p-3.5 text-brand-600 text-xs font-semibold">{t('page_purchase_requisitions.detail_link')}</td>
                  <td className="p-3.5">
                    {canEdit && <button
                      onClick={(e) => handleDelete(e, req)}
                      disabled={!canDelete || deletingId === req.id}
                      title={canDelete ? t('page_purchase_requisitions.delete_button') : t('page_purchase_requisitions.delete_disabled_hint')}
                      className="text-red-600 hover:text-red-700 disabled:text-gray-300 disabled:cursor-not-allowed"
                    >
                      <IconTrash width={16} height={16} />
                    </button>}
                  </td>
                </tr>
              )
            })}
            {!loading && requisitions.length === 0 && (
              <tr><td colSpan={8} className="p-6 text-center text-[var(--text-secondary)]">{t('page_purchase_requisitions.empty_state')}</td></tr>
            )}
          </tbody>
        </table>
      </div>
      <Pager page={page} size={20} total={total} onPage={setPage} />

      {popup && (
        <div className="fixed inset-0 z-50 bg-black/40 flex items-center justify-center p-4" onClick={() => setPopup(false)}>
          <div className="bg-white rounded-2xl shadow-xl w-full max-w-md p-6 space-y-4" onClick={(e) => e.stopPropagation()}>
            <div className="flex items-center justify-between">
              <h3 className="font-bold text-lg">{t('page_purchase_requisitions.new_title', { defaultValue: 'New Requisition' })}</h3>
              <button onClick={() => setPopup(false)} className="text-gray-400 hover:text-gray-700 text-xl leading-none">×</button>
            </div>
            <div>
              <label className="block text-sm text-gray-600 mb-1">{t('page_purchase_requisitions.supplier_source', { defaultValue: 'Supplier Source' })}</label>
              <select value={source} onChange={(e) => setSource(e.target.value)} className="w-full border border-gray-300 rounded-lg px-3 py-2 text-sm">
                <option value="">{t('page_purchase_requisitions.choose_source', { defaultValue: 'Choose a source…' })}</option>
                {sources.map((o) => <option key={o.id} value={o.name}>{o.name}</option>)}
              </select>
              <p className="text-xs text-gray-400 mt-2">{t('page_purchase_requisitions.source_hint', { defaultValue: 'Only active suppliers from the selected source will be available.' })}</p>
            </div>
            {createError && <p className="text-xs text-red-600">{createError}</p>}
            <div className="flex justify-end gap-2">
              <button onClick={() => setPopup(false)} className="text-sm font-semibold px-4 py-2 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50">{t('common.cancel')}</button>
              <button onClick={handleCreate} disabled={!source || creating} className="text-sm font-semibold px-4 py-2 rounded-lg bg-brand-600 text-white hover:bg-brand-700 disabled:opacity-40">
                {creating ? t('page_purchase_requisitions.creating') : t('page_purchase_requisitions.create_requisition', { defaultValue: 'Create Requisition' })}
              </button>
            </div>
          </div>
        </div>
      )}

      <p className="text-xs text-gray-400 mt-3">
        {t('page_purchase_requisitions.legacy_hint')} <Link to="/purchases" className="text-brand-600 hover:underline">{t('nav.items.purchases')}</Link>
      </p>
    </div>
  )
}

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { listSupplierSources, addSupplierSource, deleteSupplierSource } from '../api/supplierSources'

// Supplier Source dropdown. With `manage`, a small "Manage" panel adds and deletes the options right here (no separate
// page); a Source still used by suppliers cannot be deleted (the server says so).
export default function SourceSelect({ value, onChange, manage = false, className = '', includeEmpty = true }) {
  const { t } = useTranslation()
  const [options, setOptions] = useState([])
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [error, setError] = useState('')
  const load = useCallback(() => listSupplierSources().then(setOptions).catch(() => {}), [])
  useEffect(() => { load() }, [load])

  async function add() {
    setError('')
    try { const s = await addSupplierSource(name.trim()); setName(''); await load(); onChange(s.name) } catch (e) { setError(e.response?.data?.error || t('page_suppliers.source_failed', { defaultValue: 'Action failed.' })) }
  }
  async function remove(o) {
    setError('')
    if (!window.confirm(t('page_suppliers.source_delete_confirm', { defaultValue: 'Delete the Source "{{name}}"?', name: o.name }))) return
    try { await deleteSupplierSource(o.id); if (value === o.name) onChange(''); await load() } catch (e) { setError(e.response?.data?.error || t('page_suppliers.source_failed', { defaultValue: 'Action failed.' })) }
  }
  const known = options.some((o) => o.name === value)

  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <select value={value || ''} onChange={(e) => onChange(e.target.value)} className={`border border-gray-300 rounded-lg px-2 py-1.5 text-sm ${className || 'w-full'}`}>
          {includeEmpty && <option value="">{t('page_suppliers.source_none', { defaultValue: '— No source —' })}</option>}
          {value && !known && <option value={value}>{value}</option>}
          {options.map((o) => <option key={o.id} value={o.name}>{o.name}</option>)}
        </select>
        {manage && (
          <button type="button" onClick={() => setOpen((v) => !v)} className="text-xs font-semibold text-brand-600 hover:underline whitespace-nowrap">
            {t('page_suppliers.source_manage', { defaultValue: 'Manage' })}
          </button>
        )}
      </div>
      {manage && open && (
        <div className="border border-gray-200 rounded-lg p-2 space-y-1.5 bg-white">
          {options.map((o) => (
            <div key={o.id} className="flex items-center justify-between text-sm">
              <span>{o.name} <span className="text-xs text-gray-400">({o.supplier_count})</span></span>
              <button type="button" onClick={() => remove(o)} className="text-xs text-red-600 hover:underline">{t('common.delete', { defaultValue: 'Delete' })}</button>
            </div>
          ))}
          <div className="flex gap-2 pt-1">
            <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder={t('page_suppliers.source_new_ph', { defaultValue: 'New source name' })} className="border border-gray-300 rounded-lg px-2 py-1 text-sm flex-1" />
            <button type="button" disabled={!name.trim()} onClick={add} className="text-sm font-semibold px-3 py-1 rounded-lg bg-brand-600 text-white disabled:opacity-40">{t('page_receiving.add', { defaultValue: 'Add' })}</button>
          </div>
        </div>
      )}
      {error && <p className="text-xs text-red-600">{error}</p>}
    </div>
  )
}

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router-dom'
import {
  getPurchaseRequisition, addRequisitionItem, removeRequisitionItem, updateRequisitionItemQty,
  updateRequisitionSupplierGroup, confirmOrder,
  updatePurchaseRequisition, deletePurchaseRequisition,
  addRequisitionNote, updateRequisitionNote, deleteRequisitionNote, changeRequisitionItemSupplier,
} from '../api/purchaseRequisitions'
import ProductPickerModal from '../components/ProductPickerModal'
import { formatCNY } from '../utils/format'
import { tableClasses, theadRowClasses, tbodyClasses, cardClasses } from '../components/Table'
import { IconTrash, IconPlus, IconChevronDown, IconClipboard } from '../components/icons'
import { useMasterData } from '../context/MasterDataContext'
import TrackingNumbers from '../components/TrackingNumbers'
import Bulk1688Buttons from '../components/Bulk1688Buttons'
import { listRequisitionSources } from '../api/supplierSources'

const requisitionStatusColors = {
  draft: 'bg-yellow-100 text-yellow-700',
  order: 'bg-blue-100 text-blue-700',
  completed: 'bg-green-100 text-green-700',
}

// Supplier notes: a log (added one by one, like Supplier Profile > Notes). Always editable, in
// every requisition status - including after the supplier group is confirmed and the PO exists.
function NotesLog({ groupId, notes, onChanged }) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState('')
  const [editingId, setEditingId] = useState(null)
  const [editText, setEditText] = useState('')
  const [error, setError] = useState('')

  async function run(fn) {
    setError('')
    try { await fn(); onChanged() } catch (err) { setError(err.response?.data?.error || t('page_purchase_requisitions.notes_save_failed')) }
  }
  const add = (e) => { e.preventDefault(); if (!draft.trim()) return; run(async () => { await addRequisitionNote(groupId, draft.trim()); setDraft('') }) }
  const save = (id) => { if (!editText.trim()) return; run(async () => { await updateRequisitionNote(id, editText.trim()); setEditingId(null) }) }

  return (
    <div className="p-4 border-t border-[var(--table-divider)] space-y-2">
      <label className="block text-[11px] text-gray-500">{t('page_purchase_requisitions.group_notes')}</label>
      <form onSubmit={add} className="flex gap-2">
        <input value={draft} onChange={(e) => setDraft(e.target.value)} placeholder={t('page_purchase_requisitions.notes_add_placeholder')}
          className="flex-1 border border-gray-300 rounded-lg px-3 py-1.5 text-sm" />
        <button type="submit" disabled={!draft.trim()} className="bg-gray-800 text-white text-sm font-semibold px-4 rounded-lg disabled:opacity-40">{t('page_purchase_requisitions.notes_add_button')}</button>
      </form>
      {notes.length === 0 ? (
        <p className="text-xs text-gray-400">{t('page_purchase_requisitions.notes_empty')}</p>
      ) : (
        <ul className="space-y-1.5">
          {notes.map((n) => (
            <li key={n.id} className="text-sm border border-[var(--table-divider)] rounded-lg px-3 py-2">
              {editingId === n.id ? (
                <div className="flex gap-2">
                  <input value={editText} onChange={(e) => setEditText(e.target.value)} className="flex-1 border border-gray-300 rounded-lg px-2 py-1 text-sm" autoFocus />
                  <button onClick={() => save(n.id)} className="text-xs font-semibold text-brand-600 hover:underline">{t('common.save')}</button>
                  <button onClick={() => setEditingId(null)} className="text-xs text-gray-500 hover:underline">{t('common.cancel')}</button>
                </div>
              ) : (
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-gray-700 whitespace-pre-line break-words">{n.note}</p>
                    <p className="text-[11px] text-gray-400 mt-0.5">{n.created_by_name} · {new Date(n.created_at).toLocaleString()}</p>
                  </div>
                  <div className="flex gap-3 shrink-0 text-xs">
                    <button onClick={() => { setEditingId(n.id); setEditText(n.note) }} className="text-gray-500 hover:text-brand-600">{t('page_purchase_requisitions.notes_edit')}</button>
                    <button onClick={() => run(() => deleteRequisitionNote(n.id))} className="text-gray-400 hover:text-red-600">{t('page_purchase_requisitions.notes_delete')}</button>
                  </div>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {error && <p className="text-xs text-red-600">{error}</p>}
    </div>
  )
}

// Whole-order RMB adjustments of a supplier group (#134): discount lowers, shipping / extra charges
// raise the total so it matches the supplier invoice. Carried into the PO on Confirm Order, where
// they are spread over the lines pro rata for the received cost.
const ADJ_FIELDS = ['discount_amount', 'shipping_amount', 'extra_amount']
function adjustmentTotal(adj) {
  return (Number(adj?.shipping_amount) || 0) + (Number(adj?.extra_amount) || 0) - (Number(adj?.discount_amount) || 0)
}

function GroupAdjustments({ group, editable, subtotal, onLiveAdj, onChanged }) {
  const { t } = useTranslation()
  const initial = () => ({
    ...Object.fromEntries(ADJ_FIELDS.map((f) => [f, group[f] ? String(group[f]) : ''])),
    exchange_rate: group.exchange_rate ? String(group.exchange_rate) : '',
  })
  const [adj, setAdj] = useState(initial)
  const [error, setError] = useState('')
  useEffect(() => { onLiveAdj?.(group.id, adj) }, [adj]) // eslint-disable-line react-hooks/exhaustive-deps

  async function save() {
    setError('')
    try {
      await updateRequisitionSupplierGroup(group.id, {
        ...Object.fromEntries(ADJ_FIELDS.map((f) => [f, Number(adj[f]) || 0])),
        ...(adj.exchange_rate !== '' ? { exchange_rate: Number(adj.exchange_rate) } : {}),
      })
      onChanged()
    } catch (err) {
      setError(err.response?.data?.error || t('page_purchase_requisitions.adj_save_failed'))
    }
  }

  const final = subtotal + adjustmentTotal(adj)
  const field = (name, label) => (
    <div>
      <label className="block text-[11px] text-gray-500 mb-0.5">{label}</label>
      {editable ? (
        <input type="number" min="0" step="0.01" value={adj[name]} onChange={(e) => setAdj((a) => ({ ...a, [name]: e.target.value }))} onBlur={save}
          className="w-full border border-gray-300 rounded-lg px-2 py-1 text-sm" />
      ) : (
        <p className="text-sm text-[var(--text-secondary)]">{name === 'exchange_rate' ? (adj[name] || '–') : formatCNY(Number(adj[name]) || 0)}</p>
      )}
    </div>
  )
  return (
    <div className="p-4 border-t border-[var(--table-divider)] grid grid-cols-2 sm:grid-cols-6 gap-3 items-end">
      <div>
        <p className="text-[11px] text-gray-500">{t('page_purchase_requisitions.adj_subtotal')}</p>
        <p className="text-sm text-[var(--text-primary)]">{formatCNY(subtotal)}</p>
      </div>
      {field('discount_amount', t('page_purchase_requisitions.adj_discount'))}
      {field('shipping_amount', t('page_purchase_requisitions.adj_shipping'))}
      {field('extra_amount', t('page_purchase_requisitions.adj_extra'))}
      <div title={t('page_purchase_requisitions.adj_rate_hint')}>{field('exchange_rate', t('page_purchase_requisitions.adj_rate'))}</div>
      <div>
        <p className="text-[11px] text-gray-500">{t('page_purchase_requisitions.adj_final_total')}</p>
        <p className="text-sm font-bold text-brand-600">{formatCNY(final)}</p>
      </div>
      {error && <p className="col-span-2 sm:col-span-6 text-xs text-red-600">{error}</p>}
    </div>
  )
}

function SupplierGroupCard({ group, requisitionStatus, onChanged, onLive, onLiveAdj }) {
  const { t } = useTranslation()
  // translateColor is deliberately NOT used in handleCopy's grouping below - that text is sent
  // to the (Chinese-speaking) supplier and must always show the Chinese color name, regardless
  // of the staff member's current UI locale. It's only applied to the on-screen items table.
  const { translateColor, toChineseColor } = useMasterData()
  const [items, setItems] = useState(() => Object.fromEntries(group.items.map((it) => [it.id, {
    planned_qty: it.planned_qty, unit_cost: it.unit_cost ?? '',
  }])))
  // group.items only seeds local state once (useState initializer) - without this, an item
  // added to this SAME group later (item 076) never gets an entry here, so its Planned/Confirmed
  // Qty inputs render blank until the user types in them, even though the row itself displays
  // fine (driven directly by the group.items prop). Only ADDS missing entries, never overwrites
  // one already being edited.
  useEffect(() => {
    setItems((prev) => {
      let changed = false
      const next = { ...prev }
      for (const it of group.items) {
        if (!(it.id in next)) {
          next[it.id] = { planned_qty: it.planned_qty, unit_cost: it.unit_cost ?? '' }
          changed = true
        }
      }
      return changed ? next : prev
    })
  }, [group.items])
  // Notes are a log (added one by one, editable in every status) - see NotesLog below.
  const [saving, setSaving] = useState(false)
  const [expanded, setExpanded] = useState(true)
  const [copied, setCopied] = useState(false)
  const [qtyError, setQtyError] = useState('')

  // The requisition is draft-only: everything (products, Planned QTY, Unit Cost, Order Number, adjustments, supplier)
  // stays editable until it is Completed. After Confirm Order the backend carries each change into the
  // Procurement Order and Incoming stock.
  const canEditPlanned = requisitionStatus !== 'completed'
  const canConfirm = canEditPlanned
  const canChangeSupplier = canEditPlanned
  const [supplierError, setSupplierError] = useState('')
  const [orderNumber, setOrderNumber] = useState(group.order_number || '')
  const [orderNumberError, setOrderNumberError] = useState('')
  useEffect(() => { setOrderNumber(group.order_number || '') }, [group.order_number])

  async function saveOrderNumber() {
    if (orderNumber.trim() === (group.order_number || '')) return
    setOrderNumberError('')
    try {
      await updateRequisitionSupplierGroup(group.id, { order_number: orderNumber })
      onChanged()
    } catch (err) {
      setOrderNumberError(err.response?.data?.error || t('page_purchase_requisitions.adj_save_failed'))
    }
  }

  async function changeSupplier(item, supplierId) {
    setSupplierError('')
    try {
      await changeRequisitionItemSupplier(item.id, Number(supplierId))
      onChanged()
    } catch (err) {
      setSupplierError(err.response?.data?.error || t('page_purchase_requisitions.change_supplier_failed'))
    }
  }

  // Tell the page what is being typed so its header totals (Total Quantity / Total Amount) move
  // instantly too, not only after the save-on-blur round trip.
  useEffect(() => { onLive?.(group.id, items) }, [items]) // eslint-disable-line react-hooks/exhaustive-deps

  async function savePlannedQty(item) {
    const planned = Number(items[item.id]?.planned_qty)
    if (!planned || planned <= 0) return
    setSaving(true)
    try {
      await updateRequisitionItemQty(item.id, planned)
      setQtyError('')
      onChanged()
    } catch (err) {
      // e.g. below what the supplier PO has already received - show why and restore the saved qty.
      setQtyError(err.response?.data?.error || t('page_purchase_requisitions.qty_save_failed'))
      setItems((s) => ({ ...s, [item.id]: { ...s[item.id], planned_qty: item.planned_qty } }))
    } finally {
      setSaving(false)
    }
  }

  async function saveConfirmation(status) {
    setSaving(true)
    try {
      const itemsPayload = Object.entries(items).map(([id, v]) => ({
        id: Number(id),
        unit_cost: v.unit_cost === '' ? null : Number(v.unit_cost),
      }))
      await updateRequisitionSupplierGroup(group.id, { items: itemsPayload })
      onChanged()
    } finally {
      setSaving(false)
    }
  }

  async function removeItem(itemId) {
    await removeRequisitionItem(itemId)
    onChanged()
  }

  const total = group.items.reduce((sum, it) => {
    const v = items[it.id] || {}
    const q = Number(v.planned_qty ?? it.planned_qty) || 0
    const c = Number(v.unit_cost) || 0
    return sum + q * c
  }, 0)
  const totalQty = group.items.reduce((sum, it) => sum + (Number(items[it.id]?.planned_qty ?? it.planned_qty) || 0), 0)

  // WeChat-ready copy text (item 056, format updated per item 077): grouped by the supplier's
  // product (vendor_sku + Product Code only decide the grouping now), headed by the product NAME -
  // it.product_name is the Chinese name from the backend (falling back to the main name when no
  // Chinese name was entered), regardless of the staff member's UI language. Color uses
  // toChineseColor (NOT translateColor, which follows the staff member's current UI locale) so
  // the copied text always shows the Chinese name from Color Master, even for legacy items whose
  // raw stored color is actually Indonesian text entered before Color Master existed - confirmed
  // broken in practice (e.g. "Mocca", "Abu Muda", "Navy" showing up in copy text for older SKUs).
  // One line per color with its purchase qty. Name/Address are left blank - this is a message
  // template to send the supplier, not a real contact record.
  function buildCopyText() {
    const groups = []
    const byKey = new Map()
    for (const it of group.items) {
      const key = (it.vendor_sku || '') + '\u0000' + it.product_sku
      let g = byKey.get(key)
      if (!g) {
        // Supplier Item No. (Product Management > 供應商貨號 = vendor_sku) goes in front of the name, one space; blank = name only
        const vendorNo = (it.vendor_sku || '').trim()
        g = { name: vendorNo ? `${vendorNo} ${it.product_name}` : it.product_name, lines: [] }
        byKey.set(key, g)
        groups.push(g)
      }
      const qty = Number(items[it.id]?.planned_qty ?? it.planned_qty) || 0
      g.lines.push(`${toChineseColor(it.color)} : ${qty}`)
    }
    const parts = ['姓名 : ', '地址 : ', '']
    groups.forEach((g, idx) => {
      parts.push(g.name)
      parts.push(...g.lines)
      if (idx < groups.length - 1) parts.push('')
    })
    return parts.join('\n')
  }

  async function handleCopy(e) {
    e.stopPropagation()
    const text = buildCopyText()
    try {
      if (!navigator.clipboard) throw new Error('clipboard API unavailable')
      await navigator.clipboard.writeText(text)
    } catch {
      // navigator.clipboard needs a secure context (HTTPS or localhost) - on a plain HTTP
      // deployment (e.g. an IP-only test VPS) it's undefined entirely. Fall back to the old
      // execCommand('copy') trick: a temporary off-screen textarea, select it, copy, remove it -
      // this still works on plain HTTP.
      const textarea = document.createElement('textarea')
      textarea.value = text
      textarea.style.position = 'fixed'
      textarea.style.left = '-9999px'
      document.body.appendChild(textarea)
      textarea.select()
      try {
        document.execCommand('copy')
      } catch {
        // both methods unavailable - give up silently, button just won't show "Copied!"
      }
      document.body.removeChild(textarea)
    }
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }

  return (
    <div className={`${cardClasses} overflow-hidden`}>
      <div
        className="flex items-center justify-between gap-3 p-4 border-b border-[var(--table-divider)] flex-wrap cursor-pointer"
        onClick={() => setExpanded((e) => !e)}
      >
        <div className="flex items-center gap-2">
          <IconChevronDown width={16} height={16} className={`text-[var(--text-secondary)] shrink-0 transition-transform ${expanded ? 'rotate-180' : ''}`} />
          <h3 className="font-bold text-[var(--text-primary)]">{group.supplier_name}</h3>
        </div>
        <div className="flex items-center gap-4 text-xs text-[var(--text-secondary)]" onClick={(e) => e.stopPropagation()}>
          <span>{group.items.length} {t('page_purchase_requisitions.stat_products')}</span>
          <span>{totalQty} {t('page_purchase_requisitions.pcs_suffix')}</span>
          <span className="font-semibold text-[var(--text-primary)]">{formatCNY(total + adjustmentTotal(group))}</span>
          <button
            type="button"
            onClick={handleCopy}
            disabled={group.items.length === 0}
            title={t('page_purchase_requisitions.copy_for_wechat')}
            className="flex items-center gap-1 text-[11px] font-semibold px-2 py-1 rounded-full border border-[var(--table-divider)] text-[var(--text-secondary)] hover:bg-gray-50 disabled:opacity-40"
          >
            <IconClipboard width={13} height={13} />
            {copied ? t('page_purchase_requisitions.copied') : t('page_purchase_requisitions.copy_button')}
          </button>
        </div>
      </div>

      {expanded && (
      <>
      <div className="px-4 py-3 border-b border-[var(--table-divider)] flex items-center gap-2 flex-wrap">
        <label className="text-[11px] text-gray-500" htmlFor={`order-no-${group.id}`}>{t('page_purchase_requisitions.order_number')}</label>
        {canEditPlanned ? (
          <input id={`order-no-${group.id}`} value={orderNumber} maxLength={30} inputMode="numeric"
            onChange={(e) => setOrderNumber(e.target.value)} onBlur={saveOrderNumber}
            placeholder={t('page_purchase_requisitions.order_number_ph')}
            className="border border-gray-300 rounded-lg px-2 py-1 text-sm font-mono w-64 max-w-full" />
        ) : (
          <span className="text-sm font-mono text-[var(--text-secondary)]">{group.order_number || '–'}</span>
        )}
        {orderNumberError && <span className="text-xs text-red-600">{orderNumberError}</span>}
      </div>
      <div className="px-4 py-3 border-b border-[var(--table-divider)]">
        {group.purchase_id
          ? <TrackingNumbers purchaseId={group.purchase_id} canEdit={canEditPlanned} scope="requisitions" bare />
          : <p className="text-xs text-gray-400">{t('page_purchase_requisitions.tracking_after_confirm', { defaultValue: 'CN / TW tracking numbers can be added once the order is confirmed.' })}</p>}
      </div>
      <div className="overflow-x-auto">
        <table className={tableClasses}>
          <thead>
            <tr className={theadRowClasses}>
              <th className="p-2 pl-4">{t('page_purchase_requisitions.col_product_code')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_product_name')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_color_size')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_supplier')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_planned_qty')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_unit_cost')}</th>
              <th className="p-2">{t('page_purchase_requisitions.col_amount')}</th>
              <th className="p-2 pr-4"></th>
            </tr>
          </thead>
          <tbody className={tbodyClasses}>
            {group.items.map((it) => {
              const v = items[it.id] || {}
              const amount = (Number(v.planned_qty ?? it.planned_qty) || 0) * (Number(v.unit_cost) || 0)
              return (
                <tr key={it.id}>
                  <td className="p-2 pl-4 font-mono text-xs text-brand-600">{it.product_sku}</td>
                  <td className="p-2 text-[var(--text-primary)]">{it.product_name}</td>
                  <td className="p-2 text-[var(--text-secondary)]">{translateColor(it.color)}/{it.size}</td>
                  <td className="p-2">
                    {canChangeSupplier && (it.supplier_options || []).length > 1 ? (
                      <select value={group.supplier_id} onChange={(e) => changeSupplier(it, e.target.value)}
                        className="border border-gray-300 rounded-lg px-2 py-1 text-xs max-w-[10rem]">
                        {(it.supplier_options || []).some((o) => o.supplier_id === group.supplier_id) ? null : <option value={group.supplier_id}>{group.supplier_name}</option>}
                        {it.supplier_options.map((o) => (
                          <option key={o.supplier_id} value={o.supplier_id}>
                            {o.supplier_name}{o.is_preferred ? ' ★' : ''}{o.ref_price != null ? ` · ${formatCNY(o.ref_price)}` : ''}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <span className="text-xs text-[var(--text-secondary)]">{group.supplier_name}</span>
                    )}
                    {(() => {
                      const code = (it.supplier_options || []).find((o) => o.supplier_id === group.supplier_id)?.supplier_product_code
                      return code ? <p className="text-[11px] font-mono text-gray-400">{code}</p> : null
                    })()}
                  </td>
                  <td className="p-2">
                    {canEditPlanned ? (
                      <input
                        type="number" min="0" value={v.planned_qty ?? ''}
                        onChange={(e) => setItems((s) => ({ ...s, [it.id]: { ...s[it.id], planned_qty: e.target.value } }))}
                        onBlur={() => savePlannedQty(it)}
                        className="w-20 border border-gray-300 rounded-lg px-2 py-1 text-sm"
                      />
                    ) : (
                      <span className="text-[var(--text-secondary)]">{it.planned_qty}</span>
                    )}
                  </td>
                  <td className="p-2">
                    {canConfirm ? (
                      <input
                        type="number" min="0" value={v.unit_cost ?? ''}
                        onChange={(e) => setItems((s) => ({ ...s, [it.id]: { ...s[it.id], unit_cost: e.target.value } }))}
                        onBlur={() => saveConfirmation(null)}
                        className="w-24 border border-gray-300 rounded-lg px-2 py-1 text-sm"
                      />
                    ) : (
                      <span className="text-[var(--text-secondary)]">{formatCNY(it.unit_cost || 0)}</span>
                    )}
                  </td>
                  <td className="p-2 font-semibold text-[var(--text-primary)]">{formatCNY(amount)}</td>
                  <td className="p-2 pr-4 text-right">
                    {canEditPlanned && (
                      <button onClick={() => removeItem(it.id)} className="text-gray-400 hover:text-red-600"><IconTrash width={14} height={14} /></button>
                    )}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>

      {qtyError && <p className="px-4 pb-2 text-xs text-red-600">{qtyError}</p>}
      {supplierError && <p className="px-4 pb-2 text-xs text-red-600">{supplierError}</p>}
      <GroupAdjustments group={group} editable={canChangeSupplier} subtotal={total} onLiveAdj={onLiveAdj} onChanged={onChanged} />
      <NotesLog groupId={group.id} notes={group.notes_log || []} onChanged={onChanged} />
      </>
      )}
    </div>
  )
}

// The requisition's Source while it has no products yet (then it locks).
function SourcePicker({ value, onChange }) {
  const [options, setOptions] = useState([])
  useEffect(() => { listRequisitionSources().then(setOptions).catch(() => {}) }, [])
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} className="border border-gray-300 rounded-lg px-2 py-1 text-sm">
      {options.map((o) => <option key={o.id} value={o.name}>{o.name}</option>)}
    </select>
  )
}

export default function PurchaseRequisitionDetail() {
  const { t } = useTranslation()
  const { id } = useParams()
  const canEditPlanned = (d) => !!d && d.status !== 'completed' // an Ordered requisition stays editable until Completed
  const navigate = useNavigate()
  const [detail, setDetail] = useState(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [pickerOpen, setPickerOpen] = useState(false)
  const [editingNote, setEditingNote] = useState(false)
  const [noteDraft, setNoteDraft] = useState('')
  const [menuOpen, setMenuOpen] = useState(false)
  // What is currently typed in each supplier section, keyed by group id - lets the header totals
  // follow Planned QTY / Unit Cost instantly instead of waiting for the save-on-blur reload.
  const [live, setLive] = useState({})
  const onLive = useCallback((groupId, items) => setLive((cur) => (cur[groupId] === items ? cur : { ...cur, [groupId]: items })), [])
  const [liveAdj, setLiveAdj] = useState({})
  const onLiveAdj = useCallback((groupId, adj) => setLiveAdj((cur) => (cur[groupId] === adj ? cur : { ...cur, [groupId]: adj })), [])
  // #136: products that can't be added because they have no supplier, listed once each (name +
  // SKU) above the product list instead of one error per variant at the bottom of the page.
  const [missingSupplier, setMissingSupplier] = useState([])

  function reload() {
    getPurchaseRequisition(id).then(setDetail)
  }

  useEffect(reload, [id])

  async function handleConfirmOrder() {
    if (!window.confirm(t('page_purchase_requisitions.confirm_order_confirm'))) return
    setError('')
    setBusy(true)
    try {
      await confirmOrder(id)
      reload()
    } catch (err) {
      setError(err.response?.data?.error || t('page_purchase_requisitions.confirm_order_failed'))
    } finally {
      setBusy(false)
    }
  }

  async function handleAddProducts(pickerItems) {
    setError('')
    setMissingSupplier([])
    // Each item is independent (item 076) - previously a single `for...await` loop meant one
    // failing item (e.g. a product with no Supplier set, which AddItem rejects) silently aborted
    // every item after it with zero feedback, looking exactly like "can't add a second product".
    const results = await Promise.allSettled(
      pickerItems.map((it) => addRequisitionItem(detail.id, { variant_id: it.variantId, planned_qty: it.qty }))
    )
    const failed = results
      .map((res, i) => ({ res, it: pickerItems[i] }))
      .filter(({ res }) => res.status === 'rejected')
    const noSupplier = failed.filter(({ res }) => res.reason?.response?.status === 422)
    const other = failed.filter(({ res }) => res.reason?.response?.status !== 422)
    if (noSupplier.length > 0) {
      const seen = new Set()
      setMissingSupplier(noSupplier.filter(({ it }) => {
        const key = it.sku || it.productName
        if (seen.has(key)) return false
        seen.add(key)
        return true
      }).map(({ res, it }) => ({ name: it.productName, sku: it.sku, reason: res.reason?.response?.data?.error })))
    }
    if (other.length > 0) {
      setError(other.map(({ res, it }) => `${it.productName}: ${res.reason?.response?.data?.error || t('page_purchase_requisitions.add_product_failed')}`).join(' / '))
    }
    reload()
  }

  async function changeSource(value) {
    try { await updatePurchaseRequisition(id, { supplier_source: value }); reload() } catch (e) { setError(e.response?.data?.error || t('page_purchase_requisitions.source_change_failed', { defaultValue: 'The Source could not be changed.' })) }
  }

  async function saveNote() {
    await updatePurchaseRequisition(id, { note: noteDraft })
    setEditingNote(false)
    reload()
  }

  async function handleDelete() {
    if (!window.confirm(t('page_purchase_requisitions.delete_confirm', { no: detail.requisition_no }))) return
    await deletePurchaseRequisition(id)
    navigate('/purchase-requisitions')
  }

  if (!detail) return <div className="px-4 sm:px-6 py-16 text-center text-gray-500">{t('common.loading')}</div>

  const isDraft = detail.status === 'draft'
  const isOrdered = detail.status === 'order'
  const canDelete = isDraft
  const isEditable = detail.status !== 'completed'

  const totalProducts = new Set(detail.suppliers.flatMap((g) => g.items.map((it) => it.product_sku))).size
  const liveQty = (g, it) => {
    const v = live[g.id]?.[it.id]
    return v ? (Number(v.planned_qty) || 0) : it.planned_qty
  }
  const liveCost = (g, it) => {
    const v = live[g.id]?.[it.id]
    return v && v.unit_cost !== '' && v.unit_cost != null ? (Number(v.unit_cost) || 0) : (it.unit_cost || 0)
  }
  const totalQty = detail.suppliers.reduce((sum, g) => sum + g.items.reduce((s, it) => s + liveQty(g, it), 0), 0)
  const totalAmount = detail.suppliers.reduce((sum, g) => sum + g.items.reduce((s, it) => s + liveQty(g, it) * liveCost(g, it), 0)
    + adjustmentTotal(liveAdj[g.id] || g), 0)

  // Warehouse (WMS) stock-in template: one row per SKU of this requisition, with its creation date-time and number, unit 件.
  const totalSkus = detail.suppliers.reduce((n, g) => n + g.items.length, 0)
  async function exportStockInExcel() {
    try {
      const [XLSX, { WMS_STOCK_IN_SHEET, WMS_DATE_FORMAT, stockInSheetData }] = await Promise.all([import('xlsx'), import('../utils/requisitionExcel')])
      const data = stockInSheetData(detail)
      const ws = XLSX.utils.aoa_to_sheet(data, { cellDates: true })
      data.forEach((row, i) => { const c = ws[XLSX.utils.encode_cell({ r: i, c: 0 })]; if (i > 0 && c && c.t === 'd') c.z = WMS_DATE_FORMAT })
      ws['!cols'] = data[0].map((_, i) => ({ wch: i === 0 ? 16 : 12 }))
      const wb = XLSX.utils.book_new()
      XLSX.utils.book_append_sheet(wb, ws, WMS_STOCK_IN_SHEET)
      XLSX.writeFile(wb, `進倉單匯入_${detail.requisition_no}.xlsx`)
    } catch {
      window.alert(t('page_purchase_requisitions.export_wms_failed'))
    }
  }

  return (
    <div className="px-4 sm:px-6 py-6 max-w-6xl space-y-4">
      <button onClick={() => navigate('/purchase-requisitions')} className="text-sm text-gray-500 hover:text-gray-800">
        ← {t('page_purchase_requisitions.back_button')}
      </button>

      <div className={`${cardClasses} p-5`}>
        <div className="flex items-center justify-between flex-wrap gap-2 mb-3">
          <div className="flex items-center gap-2">
            <h2 className="font-bold text-lg text-[var(--text-primary)]">{detail.requisition_no}</h2>
            <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${requisitionStatusColors[detail.status]}`}>
              {t(`page_purchase_requisitions.status_${detail.status}`)}
            </span>
          </div>
          <div className="flex items-center gap-2 relative">
            {detail.supplier_source === '1688' && <Bulk1688Buttons requisition={detail} canEdit={canEditPlanned(detail)} onChanged={reload} />}
            <button
              onClick={exportStockInExcel}
              disabled={totalSkus === 0}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50 disabled:opacity-40"
            >
              {t('page_purchase_requisitions.export_wms')}
            </button>
            <button
              onClick={() => { setNoteDraft(detail.note || ''); setEditingNote(true) }}
              className="text-sm font-semibold px-3 py-1.5 rounded-lg border border-gray-300 text-gray-600 hover:bg-gray-50"
            >
              {t('page_purchase_requisitions.header_edit_button')}
            </button>
            <button onClick={() => setMenuOpen((o) => !o)} className="w-8 h-8 rounded-lg border border-gray-300 text-gray-500 hover:bg-gray-50">⋯</button>
            {menuOpen && (
              <>
                <div className="fixed inset-0 z-10" onClick={() => setMenuOpen(false)} />
                <div className="absolute right-0 top-10 w-40 bg-white border border-gray-200 rounded-xl shadow-lg z-20 py-1">
                  <button
                    onClick={handleDelete}
                    disabled={!canDelete}
                    className="flex items-center gap-2 px-3 py-2 text-sm text-red-600 hover:bg-gray-50 w-full text-left disabled:text-gray-300 disabled:cursor-not-allowed"
                  >
                    <IconTrash width={14} height={14} /> {t('page_purchase_requisitions.header_delete_option')}
                  </button>
                </div>
              </>
            )}
          </div>
        </div>

        {editingNote ? (
          <div className="mb-3 flex gap-2 items-start">
            <textarea value={noteDraft} onChange={(e) => setNoteDraft(e.target.value)} rows={2} className="flex-1 border border-gray-300 rounded-lg px-2 py-1.5 text-sm" />
            <div className="flex flex-col gap-1">
              <button onClick={saveNote} className="text-xs font-semibold text-brand-600 hover:underline">{t('common.save')}</button>
              <button onClick={() => setEditingNote(false)} className="text-xs text-gray-500 hover:underline">{t('common.cancel')}</button>
            </div>
          </div>
        ) : (
          <div className="grid grid-cols-2 sm:grid-cols-5 gap-3 mb-4 text-sm">
            <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchase_requisitions.header_created_date')}</p><p className="text-gray-700">{new Date(detail.created_at).toLocaleDateString()}</p></div>
            <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchase_requisitions.header_created_by')}</p><p className="text-gray-700">{detail.created_by_name || '-'}</p></div>
            <div>
              <p className="text-[11px] text-gray-400 uppercase">{t('page_purchase_requisitions.supplier_source', { defaultValue: 'Supplier Source' })}</p>
              {detail.supplier_source != null && !detail.source_locked && canEditPlanned(detail)
                ? <SourcePicker value={detail.supplier_source} onChange={changeSource} />
                : <p className="text-gray-700 font-semibold" title={detail.source_locked ? t('page_purchase_requisitions.source_locked', { defaultValue: 'Locked once products are added' }) : ''}>{detail.supplier_source || '–'}</p>}
            </div>
            <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchase_requisitions.header_last_updated')}</p><p className="text-gray-700">{new Date(detail.updated_at).toLocaleString()}</p></div>
            <div><p className="text-[11px] text-gray-400 uppercase">{t('page_purchase_requisitions.header_note')}</p><p className="text-gray-700 truncate">{detail.note || '–'}</p></div>
          </div>
        )}

        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 pt-3 border-t border-gray-100">
          <div><p className="text-lg font-bold text-gray-800">{detail.suppliers.length}</p><p className="text-xs text-gray-400">{t('page_purchase_requisitions.stat_suppliers')}</p></div>
          <div><p className="text-lg font-bold text-gray-800">{totalProducts}</p><p className="text-xs text-gray-400">{t('page_purchase_requisitions.stat_products')}</p></div>
          <div><p className="text-lg font-bold text-gray-800">{totalQty} {t('page_purchase_requisitions.pcs_suffix')}</p><p className="text-xs text-gray-400">{t('page_purchase_requisitions.stat_total_quantity')}</p></div>
          <div><p className="text-lg font-bold text-brand-600">{formatCNY(totalAmount)}</p><p className="text-xs text-gray-400">{t('page_purchase_requisitions.stat_total_amount')}</p></div>
        </div>
      </div>

      {missingSupplier.length > 0 && (
        <div className="rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm">
          <div className="flex items-start justify-between gap-3">
            <p className="font-semibold text-amber-800">{t('page_purchase_requisitions.missing_supplier_title', { count: missingSupplier.length })}</p>
            <button onClick={() => setMissingSupplier([])} className="text-xs text-amber-700 hover:underline shrink-0">{t('page_purchase_requisitions.missing_supplier_dismiss')}</button>
          </div>
          <p className="text-xs text-amber-700 mt-0.5">{t('page_purchase_requisitions.missing_supplier_hint')}</p>
          <ul className="mt-2 space-y-0.5">
            {missingSupplier.map((p) => (
              <li key={p.sku || p.name} className="text-amber-900">{p.name} <span className="font-mono text-xs text-amber-700">{p.sku}</span>{p.reason && <span className="block text-xs text-amber-700">{p.reason}</span>}</li>
            ))}
          </ul>
        </div>
      )}

      {isEditable && (
        <button
          onClick={() => setPickerOpen(true)}
          className="w-full border-2 border-dashed border-brand-300 text-brand-600 font-semibold text-sm py-3 rounded-xl hover:bg-brand-50 flex items-center justify-center gap-1.5"
        >
          <IconPlus width={14} height={14} /> {t('page_purchase_requisitions.add_product_button')}
        </button>
      )}
      {pickerOpen && <ProductPickerModal onClose={() => setPickerOpen(false)} onAdd={handleAddProducts} nameLang="zh" includeInactive />}

      {(isOrdered || detail.status === 'completed') && (
        <p className="text-xs text-gray-400">{t('page_purchase_requisitions.completes_hint')}</p>
      )}

      {detail.suppliers.map((g) => (
        <SupplierGroupCard key={g.id} group={{ ...g, requisition_id: detail.id }} requisitionStatus={detail.status} onChanged={reload} onLive={onLive} onLiveAdj={onLiveAdj} />
      ))}

      {detail.suppliers.length === 0 && (
        <p className="text-sm text-gray-400 text-center py-6">{t('page_purchase_requisitions.no_items_yet')}</p>
      )}

      {isDraft && (
        <div className={`${cardClasses} p-5`}>
          {error && <p className="text-xs text-red-600 mb-2">{error}</p>}
          <button onClick={handleConfirmOrder} disabled={detail.suppliers.length === 0 || busy} className="bg-brand-600 hover:bg-brand-700 disabled:opacity-40 text-white text-sm font-semibold px-6 py-2.5 rounded-lg">
            {busy ? t('page_purchase_requisitions.confirming_order') : t('page_purchase_requisitions.confirm_order_button')}
          </button>
        </div>
      )}
    </div>
  )
}

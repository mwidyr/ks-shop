import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { listInventory, updateVariantStock, getStockHistory, getInventoryValue } from '../api/products'
import { useAuth } from '../context/AuthContext'
import { formatCurrency } from '../utils/format'
import BigStatCard from '../components/BigStatCard'
import { resolveUrl } from '../utils/image'
import { IconChevronDown } from '../components/icons'
import { useMasterData } from '../context/MasterDataContext'
import { useCanEdit, useAccess } from '../context/AccessContext'
import TplImportModal from '../components/TplImportModal'
import { useDebouncedValue, useMediaQuery, SEARCH_DEBOUNCE_MS } from '../utils/hooks'

// Shared grid template so the summary row's Total/Available/Incoming/Ordered numbers line up
// exactly with the same columns in each variant row below it - label, 4 equal numeric columns,
// then fixed-width status and actions columns matching the variant rows' extra content.
// One look for every stock number (desktop + mobile, summary + variant rows): same size, tabular
// digits, centered under its column header.
const NUM_CLASS = 'text-sm tabular-nums text-center'
// Mobile stat grids: labels like "AVAILABLE STOCK" wrap to two lines while "INCOMING" fits one, which
// pushed the numbers to different heights. Every label gets the same fixed two-line box with its text
// bottom-aligned, and every value the same padded box, so the numbers always share one baseline.
const MOBILE_LABEL = 'text-[10px] text-gray-400 uppercase leading-tight h-[26px] flex items-end justify-center'
const MOBILE_VALUE = 'inline-block px-2 py-1 border border-transparent'
const INVENTORY_GRID_COLS = 'grid grid-cols-[1fr,repeat(4,minmax(0,1fr)),100px,88px] gap-2'

// The Incoming number. When the variant has incoming stock with an expected arrival date, the
// earliest ETA among its not-fully-received Purchase Orders shows instantly on hover (desktop) and
// on tap (touch screens have no hover).
// `compact` = no vertical padding / border, for the product summary row whose sibling numbers are bare text.
function IncomingNumber({ stock, eta, openPo, className = '', compact = false }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const box = compact ? 'px-2' : 'px-2 py-1 border border-transparent'
  // Mouse: the tooltip shows on hover (no click). Touch screens have no hover, so a tap toggles it.
  const canHover = typeof window !== 'undefined' && window.matchMedia('(hover: hover) and (pointer: fine)').matches
  // Shown whenever an open (not fully received) PO exists: its earliest ETA, or "ETA not set"
  // when none of those POs has an expected arrival date yet (set it on the Supplier Order page).
  const hasEta = stock > 0 && (eta || openPo)
  const etaText = !hasEta ? '' : eta
    ? t('page_inventory.eta_label', { date: new Date(`${eta}T00:00:00`).toLocaleDateString('id-ID', { day: '2-digit', month: 'short', year: 'numeric' }) })
    : t('page_inventory.eta_not_set')
  // Both shapes sit in a full-width flex row that centres the number, so it lands on the column
  // header's centre line (a bare inline-flex stretched to the cell would pin it to the left edge).
  if (!hasEta) {
    return <span className="flex justify-center"><span className={`inline-flex ${box} ${NUM_CLASS} ${className}`}>{stock}</span></span>
  }
  // inline-flex (no line box) so the surrounding line-height can't push this number below its siblings.
  return (
    <span className="flex justify-center">
      <span className="inline-flex relative align-top">
        <button
          type="button" aria-label={etaText}
          onMouseEnter={() => canHover && setOpen(true)} onMouseLeave={() => canHover && setOpen(false)}
          onFocus={() => canHover && setOpen(true)}
          onClick={(e) => { e.stopPropagation(); if (!canHover) setOpen((o) => !o) }} onBlur={() => setOpen(false)}
          className={`inline-flex justify-center ${box} underline decoration-dotted underline-offset-4 cursor-help leading-5 ${NUM_CLASS} ${className}`}
        >
          {stock}
        </button>
        {open && (
          <span role="status" className="absolute z-20 left-1/2 -translate-x-1/2 bottom-full mb-1 whitespace-nowrap rounded-lg bg-gray-800 text-white text-[11px] font-medium px-2 py-1 shadow-lg">{etaText}</span>
        )}
      </span>
    </span>
  )
}

// Renders its children only when `show` is true: the desktop grid and the mobile cards are not both
// put in the DOM (one of them hidden with CSS) any more.
const Only = ({ show, children }) => (show ? children : null)
const INVENTORY_PAGE_SIZE = 30

function VariantRow({ product, variant, onSaved }) {
  const isDesktop = useMediaQuery('(min-width: 768px)')
  const { t } = useTranslation()
  const { translateColor } = useMasterData()
  const [editing, setEditing] = useState(false)
  const canEdit = useCanEdit()
  const { isSuperUser } = useAccess()
  const [availableStock, setAvailableStock] = useState(variant.available_stock)
  const [incomingStock, setIncomingStock] = useState(variant.incoming_stock)
  const [saving, setSaving] = useState(false)
  const lowStock = variant.minimum_stock > 0 && variant.available_stock <= variant.minimum_stock
  const isOversell = variant.available_stock < 0

  // Available (Actual) and incoming stock are editable from this page; the server changes only those
  // two numbers - price, cost, reserve / broken / minimum stock are set from the Product form.
  async function save() {
    setSaving(true)
    try {
      await updateVariantStock(variant.id, { available_stock: Number(availableStock), incoming_stock: Number(incomingStock) })
      setEditing(false)
      onSaved()
    } finally {
      setSaving(false)
    }
  }

  const availableField = editing ? (
    <input
      type="number" value={availableStock}
      onChange={(e) => setAvailableStock(e.target.value)}
      disabled={!isSuperUser}
      title={isSuperUser ? undefined : 'Actual Stock is synced from the 3PL'}
      className="w-full border border-gray-300 rounded-lg px-2 py-1 text-sm tabular-nums disabled:bg-gray-50 disabled:text-gray-500"
    />
  ) : (
    <span className={`inline-block px-2 py-1 border border-transparent ${NUM_CLASS} ${isOversell ? 'text-red-600 font-bold' : lowStock ? 'text-yellow-700 font-bold' : ''}`}>{variant.available_stock}</span>
  )
  const incomingField = editing ? (
    <input
      type="number" min="0" value={incomingStock}
      onChange={(e) => setIncomingStock(e.target.value)}
      className="w-full border border-gray-300 rounded-lg px-2 py-1 text-sm tabular-nums"
    />
  ) : (
    <IncomingNumber stock={variant.incoming_stock} eta={variant.incoming_eta} openPo={variant.incoming_open_po} />
  )
  const badge = (
    <>
      {isOversell && <span className="text-[10px] font-semibold px-2 py-0.5 rounded-full bg-red-100 text-red-700">{t('page_inventory.oversell_badge')}</span>}
      {!isOversell && lowStock && <span className="text-[10px] font-semibold px-2 py-0.5 rounded-full bg-yellow-100 text-yellow-700">{t('page_inventory.low_stock_badge')}</span>}
    </>
  )
  const actions = editing ? (
    <div className="flex gap-2 justify-end">
      <button onClick={save} disabled={saving} className="text-xs font-semibold text-brand-600 hover:underline">{t('common.save')}</button>
      <button onClick={() => { setEditing(false); setAvailableStock(variant.available_stock); setIncomingStock(variant.incoming_stock) }} className="text-xs text-gray-500 hover:underline">{t('common.cancel')}</button>
    </div>
  ) : canEdit ? (
    <button onClick={() => setEditing(true)} className="text-xs font-semibold text-brand-600 hover:underline">{t('common.edit')}</button>
  ) : null

  return (
    <>
      {/* Desktop: dense grid row (unchanged layout) */}
      <Only show={isDesktop}><div>
        <div className={`${INVENTORY_GRID_COLS} items-center px-4 py-2.5 text-sm hover:bg-gray-50 ${isOversell ? 'bg-red-50/50' : lowStock ? 'bg-yellow-50/50' : ''}`}>
          <p className="text-sm text-gray-700 min-w-0 truncate">{translateColor(variant.color)}/{variant.size}</p>
          <span className={`font-semibold ${NUM_CLASS}`}>{variant.total_stock}</span>
          <span className="text-center [&>*]:text-center [&>*]:w-full">{availableField}</span>
          <span className="text-center [&>*]:text-center [&>*]:w-full">{incomingField}</span>
          <span className={NUM_CLASS}>{variant.reserved_for_orders}</span>
          <span className="text-center">{badge}</span>
          <span className="text-right">{actions}</span>
        </div>
      </div></Only>

      {/* Mobile: stacked label/value pairs instead of the cramped fixed-width grid (item 007) -
          nothing shares a column with anything else, so labels and numbers never overlap. */}
      <Only show={!isDesktop}><div className={`px-4 py-3 ${isOversell ? 'bg-red-50/50' : lowStock ? 'bg-yellow-50/50' : ''}`}>
        <div className="flex items-center justify-between gap-2 mb-2">
          <p className="text-sm text-gray-700 min-w-0 truncate flex-1">{translateColor(variant.color)}/{variant.size}</p>
          {badge}
        </div>
        <div className="grid grid-cols-4 gap-x-2 gap-y-1 text-center mb-2">
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_total')}</p>
            <p className={`font-semibold ${NUM_CLASS}`}><span className={MOBILE_VALUE}>{variant.total_stock}</span></p>
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_available')}</p>
            {availableField}
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_incoming')}</p>
            {incomingField}
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_ordered')}</p>
            <p className={NUM_CLASS}><span className={MOBILE_VALUE}>{variant.reserved_for_orders}</span></p>
          </div>
        </div>
        {actions}
      </div></Only>
    </>
  )
}

function ProductCard({ product, forceOpen, onSaved }) {
  const isDesktop = useMediaQuery('(min-width: 768px)')
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const isOpen = forceOpen || open

  const totals = product.variants.reduce((acc, v) => ({
    available: acc.available + v.available_stock,
    incoming: acc.incoming + v.incoming_stock,
    order: acc.order + v.reserved_for_orders,
    total: acc.total + v.total_stock,
  }), { available: 0, incoming: 0, order: 0, total: 0 })
  // Product-level ETA: the earliest one among its variants (ISO dates sort as strings).
  const etas = product.variants.map((v) => v.incoming_eta).filter(Boolean).sort()
  const incomingEta = etas[0] || null
  const incomingOpenPo = product.variants.some((v) => v.incoming_open_po)

  return (
    <div className="bg-white rounded-2xl shadow-sm mb-4 overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        className="w-full flex items-center gap-3 p-4 text-left hover:bg-gray-50"
      >
        <img src={resolveUrl(product.images[0]?.url)} loading="lazy" decoding="async" width={56} height={56} className="w-14 h-14 rounded-lg object-cover bg-gray-100 shrink-0" />
        <div className="flex-1 min-w-0">
          {product.sku && <p className="text-xs font-bold text-brand-600">{product.sku}</p>}
          <p className="font-semibold text-gray-800 truncate">{product.name}</p>
        </div>
        <IconChevronDown width={16} height={16} className={`text-gray-400 shrink-0 transition-transform ${isOpen ? 'rotate-180' : ''}`} />
      </button>

      <Only show={isDesktop}><div>
        <div className={`${INVENTORY_GRID_COLS} px-4 pb-3 text-xs`}>
          <span className="text-gray-400 uppercase font-semibold self-end">{t('page_inventory.variant_count', { count: product.variants.length })}</span>
          <span className="text-center text-gray-400 uppercase font-semibold">{t('page_inventory.col_total')}</span>
          <span className="text-center text-gray-400 uppercase font-semibold">{t('page_inventory.col_available')}</span>
          <span className="text-center text-gray-400 uppercase font-semibold">{t('page_inventory.col_incoming')}</span>
          <span className="text-center text-gray-400 uppercase font-semibold">{t('page_inventory.col_ordered')}</span>
          <span></span>
          <span></span>
          <span></span>
          <span className={`font-bold text-gray-800 ${NUM_CLASS}`}>{totals.total}</span>
          <span className={`font-bold text-gray-800 ${NUM_CLASS}`}>{totals.available}</span>
          <span className="flex justify-center"><IncomingNumber compact stock={totals.incoming} eta={incomingEta} openPo={incomingOpenPo} className="font-bold text-gray-800" /></span>
          <span className={`font-bold text-gray-800 ${NUM_CLASS}`}>{totals.order}</span>
          <span></span>
          <span></span>
        </div>
      </div></Only>

      {/* Mobile: label/value pairs, same fix as VariantRow below (item 007). */}
      <Only show={!isDesktop}><div className="px-4 pb-3">
        <p className="text-[11px] text-gray-400 uppercase font-semibold mb-1.5">{t('page_inventory.variant_count', { count: product.variants.length })}</p>
        <div className="grid grid-cols-4 gap-x-2 gap-y-1 text-xs text-center">
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_total')}</p>
            <p className={`font-bold text-gray-800 ${NUM_CLASS}`}><span className={MOBILE_VALUE}>{totals.total}</span></p>
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_available')}</p>
            <p className={`font-bold text-gray-800 ${NUM_CLASS}`}><span className={MOBILE_VALUE}>{totals.available}</span></p>
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_incoming')}</p>
            <p className={`flex justify-center ${NUM_CLASS}`}><IncomingNumber stock={totals.incoming} eta={incomingEta} openPo={incomingOpenPo} className="font-bold text-gray-800" /></p>
          </div>
          <div>
            <p className={MOBILE_LABEL}>{t('page_inventory.col_ordered')}</p>
            <p className={`font-bold text-gray-800 ${NUM_CLASS}`}><span className={MOBILE_VALUE}>{totals.order}</span></p>
          </div>
        </div>
      </div></Only>

      {isOpen && (
        <div className="border-t divide-y">
          {product.variants.map((variant) => (
            <VariantRow key={variant.id} product={product} variant={variant} onSaved={onSaved} />
          ))}
        </div>
      )}
    </div>
  )
}

function StockHistoryTab() {
  const { t } = useTranslation()
  const { translateColor } = useMasterData()
  const [rows, setRows] = useState([])
  const [search, setSearch] = useState('')
  const [loading, setLoading] = useState(true)

  const debouncedSearch = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const historyRequest = useRef(0)
  useEffect(() => {
    const id = ++historyRequest.current
    setLoading(true)
    getStockHistory({ q: debouncedSearch }).then((data) => { if (id === historyRequest.current) { setRows(data); setLoading(false) } })
  }, [debouncedSearch])

  return (
    <div>
      <input
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        placeholder={t('page_inventory.search_placeholder')}
        className="w-full max-w-sm border border-gray-300 rounded-lg px-3 py-2 text-sm mb-4"
      />
      {loading ? (
        <p className="text-gray-500 py-10 text-center">{t('page_inventory.loading_history')}</p>
      ) : rows.length === 0 ? (
        <div className="bg-white rounded-2xl p-12 text-center shadow-sm text-gray-500">{t('page_inventory.no_history')}</div>
      ) : (
        <div className="bg-white rounded-2xl shadow-sm divide-y">
          {rows.map((r, i) => {
            const isIn = r.bucket_to === 'available_stock' || r.bucket_to === 'order_stock'
            return (
              <div key={i} className="flex items-center justify-between p-3">
                <div className="flex items-center gap-3">
                  <span className={`text-[11px] font-semibold px-2 py-0.5 rounded-full ${isIn ? 'bg-green-100 text-green-700' : 'bg-red-100 text-red-700'}`}>
                    {isIn ? t('page_inventory.stock_in') : t('page_inventory.stock_out')}
                  </span>
                  <div>
                    <p className="text-sm font-medium text-gray-800">{r.product_name} <span className="font-mono text-xs text-gray-400">{r.sku}</span></p>
                    <p className="text-xs text-gray-500">{translateColor(r.color)}/{r.size} · {r.event_type} · {t('page_inventory.by', { name: r.changed_by })}</p>
                  </div>
                </div>
                <div className="text-right">
                  <p className={`text-sm font-bold ${isIn ? 'text-green-600' : 'text-red-600'}`}>{isIn ? '+' : '-'}{r.qty}</p>
                  <p className="text-[11px] text-gray-400">{new Date(r.created_at).toLocaleString('id-ID')}</p>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

export default function Inventory() {
  const { t } = useTranslation()
  const [tab, setTab] = useState('current')
  const [data, setData] = useState({ items: [], total: 0, page: 1, summary: null })
  const [loading, setLoading] = useState(true)
  const [fetching, setFetching] = useState(false)
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(1)
  const debouncedSearch = useDebouncedValue(search, SEARCH_DEBOUNCE_MS)
  const requestId = useRef(0)
  const canEditStock = useCanEdit()
  const [tplOpen, setTplOpen] = useState(false)

  // One page (30 products) at a time, searched on the server. The old page stays on screen, dimmed,
  // while the next one loads, and only the newest request may write its result.
  function reload() {
    const id = ++requestId.current
    setFetching(true)
    listInventory({ q: debouncedSearch.trim(), page, page_size: INVENTORY_PAGE_SIZE }).then((res) => {
      if (id !== requestId.current) return
      setData(res)
      setLoading(false)
      setFetching(false)
    }).catch(() => { if (id === requestId.current) { setLoading(false); setFetching(false) } })
  }
  useEffect(reload, [debouncedSearch, page])
  const products = data.items

  // Admin-only: the backend 403s everyone else, so the card is simply never shown to them.
  const { user } = useAuth()
  const [inventoryValue, setInventoryValue] = useState(null)
  useEffect(() => {
    if (user?.role === 'super_user') getInventoryValue().then(setInventoryValue)
  }, [user?.role])

  const { total_available: totalAvailable = 0, total_ordered: totalOrdered = 0, low_stock: lowStockCount = 0, oversell: oversellCount = 0 } = data.summary || {}
  const totalPages = Math.max(1, Math.ceil(data.total / INVENTORY_PAGE_SIZE))
  const q = debouncedSearch.trim()

  return (
    <div className="px-4 sm:px-6 py-6">
      <div className="flex flex-wrap gap-3 mb-6">
        <BigStatCard compact title={t('page_inventory.actual_stock')} value={totalAvailable} iconBg="bg-green-50" iconColor="text-green-600" icon="📦" />
        {inventoryValue !== null && (
          <BigStatCard compact title={t('page_inventory.inventory_value')} value={formatCurrency(inventoryValue)} iconBg="bg-purple-50" iconColor="text-purple-600" icon="💰" />
        )}
        <BigStatCard compact title={t('page_inventory.ordered_stock')} value={totalOrdered} iconBg="bg-blue-50" iconColor="text-blue-600" icon="🚚" />
        <BigStatCard compact title={t('page_inventory.low_stock_badge')} value={lowStockCount} iconBg="bg-yellow-50" iconColor="text-yellow-600" icon="⚠️" />
        <BigStatCard compact title={t('page_inventory.oversell_variants')} value={oversellCount} iconBg="bg-red-50" iconColor="text-red-600" icon="🔴" />
      </div>

      {canEditStock && (
        <div className="flex justify-end mb-3">
          <button type="button" onClick={() => setTplOpen(true)} className="text-sm font-medium px-4 py-1.5 rounded-lg border border-gray-300 text-gray-700 hover:bg-gray-100">{t('page_inventory.tpl_button')}</button>
        </div>
      )}
      {tplOpen && <TplImportModal onClose={() => setTplOpen(false)} onApplied={reload} />}

      <div className="flex gap-2 mb-4">
        {[['current', t('page_inventory.tab_current')], ['history', t('page_inventory.tab_history')]].map(([key, label]) => (
          <button
            key={key}
            onClick={() => setTab(key)}
            className={`text-sm font-medium px-4 py-1.5 rounded-full border ${tab === key ? 'bg-brand-600 text-white border-brand-600' : 'border-gray-300 text-gray-600 hover:bg-gray-100'}`}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === 'history' ? (
        <StockHistoryTab />
      ) : (
        <>
          <div className="bg-white rounded-2xl shadow-sm p-4 mb-4">
            <input
              value={search}
              onChange={(e) => { setSearch(e.target.value); setPage(1) }}
              placeholder={t('page_inventory.search_placeholder')}
              className="w-full max-w-sm border border-gray-300 rounded-lg px-3 py-2 text-sm"
            />
          </div>

          {loading ? (
            <p className="text-gray-500 py-10 text-center">{t('page_inventory.loading_inventory')}</p>
          ) : products.length === 0 && !fetching ? (
            <div className="bg-white rounded-2xl p-12 text-center shadow-sm text-gray-500">{t('page_inventory.no_products')}</div>
          ) : (
            <div className={fetching ? 'opacity-60 transition-opacity' : 'transition-opacity'} aria-busy={fetching}>
              {products.map((product) => (
                <ProductCard key={product.id} product={product} forceOpen={Boolean(q)} onSaved={reload} />
              ))}
              {data.total > INVENTORY_PAGE_SIZE && (
                <div className="flex items-center justify-between mt-2 text-sm text-gray-500">
                  <span>{t('page_orders.pagination_info', { page: data.page, totalPages, total: data.total })}</span>
                  <div className="flex gap-2">
                    <button disabled={page <= 1} onClick={() => setPage((p) => p - 1)} className="px-3 py-1.5 rounded-lg border border-gray-300 bg-white disabled:opacity-40">{t('page_orders.prev')}</button>
                    <button disabled={page >= totalPages} onClick={() => setPage((p) => p + 1)} className="px-3 py-1.5 rounded-lg border border-gray-300 bg-white disabled:opacity-40">{t('page_orders.next')}</button>
                  </div>
                </div>
              )}
            </div>
          )}
        </>
      )}
    </div>
  )
}

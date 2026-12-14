// @vitest-environment jsdom
import { describe, it, expect, vi } from 'vitest'
import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router-dom'

globalThis.IS_REACT_ACT_ENVIRONMENT = true

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (k, o) => (o ? `${k}${JSON.stringify(o)}` : k), i18n: { isInitialized: false } }) }))
vi.mock('../context/AccessContext', () => ({ useCanEdit: () => true }))

const order = (id, no, group) => ({ id, order_no: no, status: 'delivered', platform_order_no: '', tracking_number: '', customer_name: 'Siti', customer_phone: '0978258454', pickup_chain_name: '7-Eleven', pickup_store_name: 'S', sales_channel: 'live', item_qty: 1, group_id: group })
// the client's case: three orders share the phone number, two of them are one merged shipment
const pending = {
  id: 9, return_no: 'H91866668061', return_tracking: '', return_date: '2026-12-06', customer_name: 'Siti', customer_phone: '0978258454',
  status: 'exception', resolution: '', reasons: ['multiple_orders'], match_method: 'phone', note: '', resolved_at: '', resolved_by: '',
  orders: [], comparison: [],
  candidates: [order(1, 'ORD-7026', 89), order(2, 'ORD-6867', 89), order(3, 'ORD-9372', 0)],
}
const linked = { ...pending, reasons: [], orders: [order(1, 'ORD-7026', 89), order(2, 'ORD-6867', 89)] }
const choose = vi.fn(() => Promise.resolve(linked))
vi.mock('../api/returnRecords', () => ({
  getReturnRecord: () => Promise.resolve(pending),
  chooseReturnOrder: (...a) => choose(...a),
  resolveReturnRecord: () => Promise.resolve({}),
}))

import ReturnReviewModal from './ReturnReviewModal'

const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 100)) })

describe('Review Return Exception: several orders', () => {
  it('selects the orders of a merged shipment together and sends them all', async () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    await act(async () => { root.render(<MemoryRouter><ReturnReviewModal id={9} onClose={() => {}} onChanged={() => {}} /></MemoryRouter>) })
    await flush()
    const boxes = [...document.querySelectorAll('input[type=checkbox]')]
    expect(boxes).toHaveLength(2) // the merged shipment is one block, the other order another
    expect(document.body.textContent).toContain('page_return_mgmt.merged_shipment{"id":89,"count":2}')

    await act(async () => { boxes[0].click() })
    const apply = [...document.querySelectorAll('button')].find((b) => b.textContent.startsWith('page_return_mgmt.choose_apply'))
    expect(apply.textContent).toContain('"count":2')
    await act(async () => { apply.click() })
    await flush()
    expect(choose).toHaveBeenCalledWith(9, [1, 2])
    // both linked orders are shown in the header, and Resolve is available
    expect(document.body.textContent).toContain('ORD-7026, ORD-6867')
    const resolve = [...document.querySelectorAll('button')].find((b) => b.textContent === 'page_return_mgmt.resolve')
    expect(resolve.disabled).toBe(false)
  })
})

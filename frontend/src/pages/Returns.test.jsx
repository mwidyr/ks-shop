// @vitest-environment jsdom
import { describe, it, expect, vi } from 'vitest'
import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router-dom'

globalThis.IS_REACT_ACT_ENVIRONMENT = true

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (k, o) => (o ? `${k}${JSON.stringify(o)}` : k), i18n: { isInitialized: false } }) }))
vi.mock('../context/AccessContext', () => ({ useCanEdit: () => true, useAccess: () => ({ role: 'super_user' }) }))

const record = {
  id: 7, return_no: 'H123', return_tracking: '', return_date: '2026-11-17', customer_name: 'Bella', customer_phone: '0937231049',
  status: 'exception', resolution: '', reasons: ['item_mismatch'], match_method: 'shipping_no', note: '', resolved_at: '', resolved_by: '',
  orders: [{ id: 3, order_no: 'POS-1', status: 'shipped', platform_order_no: 'L26', tracking_number: '163', customer_name: 'Bella', customer_phone: '0937231049', pickup_chain_name: '7-11', pickup_store_name: 'A', sales_channel: 'live', item_qty: 4 }],
  candidates: [],
  comparison: [
    { sku: 'C003-RED-FREESIZE', order_qty: 1, expected_qty: 1, received_qty: 1, result: 'matched' },
    { sku: 'C008-GRY-M', order_qty: 1, expected_qty: 0, received_qty: 0, result: 'missing' },
  ],
}
const list = vi.fn(() => Promise.resolve({ items: [{ ...record, comparison: undefined }], total: 1, page: 1, page_size: 20 }))
vi.mock('../api/returnRecords', () => ({
  getReturnSummary: () => Promise.resolve({ total_returns: 12, pending_exceptions: 1 }),
  listReturnRecords: (...a) => list(...a),
  getReturnRecord: () => Promise.resolve(record),
  importReturnRows: () => Promise.resolve({}),
  chooseReturnOrder: () => Promise.resolve(record),
  resolveReturnRecord: () => Promise.resolve({}),
}))

import Returns from './Returns'

const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 200)) })

describe('Return Management page', () => {
  it('shows the cards, Pending Exceptions by default, and the review popup with the discrepancy', async () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    await act(async () => { root.render(<MemoryRouter><Returns /></MemoryRouter>) })
    await flush()
    expect(el.textContent).toContain('12')
    expect(el.textContent).toContain('page_return_mgmt.import_button')
    expect(list.mock.calls[0][0].tab).toBe('exceptions')
    expect(el.textContent).toContain('H123')
    expect(el.textContent).toContain('page_return_mgmt.reason_item_mismatch')

    await act(async () => { el.querySelector('tbody tr').click() })
    await flush()
    expect(document.body.textContent).toContain('C008-GRY-M')
    expect(document.body.textContent).toContain('page_return_mgmt.result_missing')
    const resolve = [...document.querySelectorAll('button')].find((b) => b.textContent === 'page_return_mgmt.resolve')
    expect(resolve.disabled).toBe(false)
  })

  it('History tab asks for the default channel and This Month filters', async () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    await act(async () => { root.render(<MemoryRouter><Returns /></MemoryRouter>) })
    await flush()
    const tab = [...el.querySelectorAll('button')].find((b) => b.textContent.startsWith('page_return_mgmt.tab_history'))
    await act(async () => { tab.click() })
    await flush()
    const call = list.mock.calls.at(-1)[0]
    expect(call.tab).toBe('history')
    expect(call.channel).toBe('all')
    expect(call.date_from).toMatch(/^\d{4}-\d{2}-01$/)
  })
})

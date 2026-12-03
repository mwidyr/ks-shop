import { describe, expect, it } from 'vitest'
import * as XLSX from 'xlsx'
import { readCnWorkbook, readTwWorkbook, cellText } from './trackingImport'

function book(aoa, merges = []) {
  const ws = XLSX.utils.aoa_to_sheet(aoa)
  ws['!merges'] = merges.map((m) => XLSX.utils.decode_range(m))
  const wb = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(wb, ws, 'Sheet1')
  return XLSX.write(wb, { type: 'array', bookType: 'xlsx' })
}

describe('cellText', () => {
  it('writes integers in full and never as exponent', () => {
    expect(cellText({ t: 'n', v: 7931018550 })).toBe('7931018550')
    expect(cellText({ t: 's', v: ' YT7659633226051 ' })).toBe('YT7659633226051')
    expect(cellText(undefined)).toBe('')
  })
})

describe('readTwWorkbook', () => {
  it('fills merged TW numbers down and reads numeric TW cells as text', () => {
    const aoa = [['出貨日期', '訂單ID', '新竹單號', '快遞單號'], ['', '', 7931018550, '888079854476'], ['', '', '', 'YT7657642285528'], ['', '', 7931018546, '435452352917795']]
    const rows = readTwWorkbook(book(aoa, ['C2:C3']))
    expect(rows).toEqual([
      { cn_number: '888079854476', tw_number: '7931018550' },
      { cn_number: 'YT7657642285528', tw_number: '7931018550' },
      { cn_number: '435452352917795', tw_number: '7931018546' },
    ])
  })
  it('rejects a file with other columns', () => {
    expect(() => readTwWorkbook(book([['a', 'b', 'c', 'd']]))).toThrow('columns')
  })
})

describe('readCnWorkbook', () => {
  const header = Array(32).fill('')
  header[0] = '订单编号'
  header[31] = '运单号'
  const row = (order, trk) => { const r = Array(32).fill(''); r[0] = order; r[31] = trk; return r }
  it('fills merged order numbers and keeps several tracking numbers per order and unshipped orders', () => {
    const aoa = [header, row('5127896124355000542', 'YT1'), row('', 'YT1'), row('', 'YT2'), row('5127896124355000999', '')]
    const rows = readCnWorkbook(book(aoa, ['A2:A4']))
    expect(rows).toEqual([
      { order_number: '5127896124355000542', cn_number: 'YT1' },
      { order_number: '5127896124355000542', cn_number: 'YT2' },
      { order_number: '5127896124355000999', cn_number: '' },
    ])
  })
})

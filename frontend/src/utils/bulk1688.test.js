import { describe, it, expect } from 'vitest'
import * as XLSX from 'xlsx'
import { bulk1688SheetData, bulk1688Workbook, BULK_1688_HEADERS, read1688Results } from './bulk1688'

const ship = { recipient_name: 'Jeff', phone: '134', address: 'Addr' }

describe('1688 bulk export', () => {
  it('keeps the template headers and fills only A, C, D, E, F, G, H, O', () => {
    const data = bulk1688SheetData([{ sku: 'J020-WHITE-S', item_ref: '88867445192', spec1: '白色', spec2: 's', qty: 3 }], ship)
    expect(data[0]).toEqual(BULK_1688_HEADERS)
    expect(data[0]).toHaveLength(15)
    const row = data[1]
    expect(row.map((v, i) => (v === '' ? null : i)).filter((i) => i !== null)).toEqual([0, 2, 3, 4, 5, 6, 7, 14])
    expect(row[4]).toBe(3)
    expect(row[14]).toBe('J020-WHITE-S')
  })
  it('writes the 1688 id as text', () => {
    const wb = bulk1688Workbook([{ sku: 'A', item_ref: '88867445192', spec1: '', spec2: '', qty: 1 }], ship)
    expect(wb.Sheets['数据导入页'].A2.t).toBe('s')
  })
})

describe('1688 order results import', () => {
  function build(ordered, failed) {
    const wb = XLSX.utils.book_new()
    const head = Array(22).fill('')
    head[2] = '1688主单号'; head[17] = '自定义订单号（仅展示）'
    const mk = (n, c, s) => { const r = Array(22).fill(''); r[2] = c; r[17] = s; return r }
    XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet([head, ...ordered.map(([c, s]) => mk(0, c, s))]), '【系统-已下单】')
    const fh = Array(20).fill(''); fh[2] = '原因明细'; fh[17] = '自定义订单号（仅展示）'
    XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet([fh, ...failed.map(([c, s]) => mk(0, c, s))]), '【系统-未下单】')
    return XLSX.write(wb, { type: 'array', bookType: 'xlsx' })
  }
  it('reads the 19-digit main order number as text with the SKU of column R', () => {
    const { rows, failed } = read1688Results(build([['5127463299398000542', 'J020-WHITE-S'], ['5127463299398000542', 'J020-GRAY-S']], [['库存不足', 'J020-GRAY-M']]))
    expect(rows).toEqual([
      { sku: 'J020-WHITE-S', order_number: '5127463299398000542' },
      { sku: 'J020-GRAY-S', order_number: '5127463299398000542' },
    ])
    expect(failed).toEqual([{ sku: 'J020-GRAY-M', reason: '库存不足' }])
  })
  it('rejects a file without the ordered sheet', () => {
    const wb = XLSX.utils.book_new()
    XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet([['x']]), 'Sheet1')
    expect(() => read1688Results(XLSX.write(wb, { type: 'array', bookType: 'xlsx' }))).toThrow('columns')
  })
})

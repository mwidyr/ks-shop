import { describe, it, expect } from 'vitest'
import * as XLSX from 'xlsx'
import { readReturnWorkbook } from './returnExcel'

function book(rows) {
  const ws = XLSX.utils.aoa_to_sheet(rows)
  const wb = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(wb, ws, 'S')
  return XLSX.write(wb, { type: 'array', bookType: 'xlsx' })
}

const head = ['退貨單號', '退貨人', '退貨人電話', '退貨人地址', '原始出貨單', '進倉單號', '備註', '品名', '品號', '倉別', '效期', '批號', '應收', '實收', '狀態', '託運單號', '驗收日期', '完成日期', '建單時間']

describe('readReturnWorkbook', () => {
  it('reads the 3PL columns as text', () => {
    const rows = readReturnWorkbook(book([
      head,
      ['H25167755769', 'chabelita', '0975426735', '', 'H25167755769', '', '', '上衣-紅', 'C003REDFREESIZE', 'GoodProd', '', '', 1, 1, 5, '', '2026/11/18', '2026/11/18', '2026-11-17 17:27:48'],
      ['', '', '', '', '', '', '', '', '', '', '', '', '', '', '', '', '', '', ''],
    ]))
    expect(rows).toEqual([{
      return_no: 'H25167755769', name: 'chabelita', phone: '0975426735', product_name: '上衣-紅', sku: 'C003REDFREESIZE',
      expected: 1, received: 1, tracking: '', created_at: '2026-11-17 17:27:48',
    }])
  })

  it('turns an Excel date serial into the date as written', () => {
    const wb = XLSX.utils.book_new()
    const ws = XLSX.utils.aoa_to_sheet([head, ['A1', '', '', '', '', '', '', '', 'X1', '', '', '', 1, 1, 2, '', '', '', 0]])
    ws[XLSX.utils.encode_cell({ r: 1, c: 18 })] = { t: 'n', v: 46343.5 }
    XLSX.utils.book_append_sheet(wb, ws, 'S')
    const rows = readReturnWorkbook(XLSX.write(wb, { type: 'array', bookType: 'xlsx' }))
    expect(rows[0].created_at).toBe('2026-11-17')
  })

  it('rejects a file that is not the return Excel', () => {
    expect(() => readReturnWorkbook(book([['a', 'b'], [1, 2]]))).toThrow('format')
  })
})

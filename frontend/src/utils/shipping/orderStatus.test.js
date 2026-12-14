import { describe, expect, it } from 'vitest'
import * as XLSX from 'xlsx'
import { detectOrderStatus, parseOrderStatus, readWorkbook } from './parsers'

function book(sheets) {
  const wb = XLSX.utils.book_new()
  for (const [name, rows] of Object.entries(sheets)) XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(rows), name)
  return { XLSX, wb }
}

describe('order status files', () => {
  it('reads a 7-ELEVEN export: status word only, the other sheet ignored', () => {
    const parsed = book({
      非訂單匯入: [['賣場類型', '賣場名稱']],
      訂單匯入: [
        ['訂購日期：2026/10/11~2026/12/11', '', '', '賣場類型：訂單匯入', '', '', '', '類別：未取退宅'],
        [],
        ['賣場類型', '溫層', '訂購日期', '訂單編號', '狀態', '收件人姓名', '配送單編號', '商品備註'],
        ['訂單匯入', '常溫', '2026/12/08', 'CM2612086849692', '已送達\n(12/11 15:56)\n', 'N*i', 'J40522473458', 'ORD-1794384710-4709'],
        ['訂單匯入', '常溫', '2026/12/04', 'CM2612046295426', '取消訂單\n(12/09 02:06)\n', 'H*A', 'J29704550040', 'ORD-1795662530-4499'],
        ['', '', '', '', '', '', '', ''],
      ],
    })
    expect(detectOrderStatus(parsed)).toBe('cvs_711')
    const rows = parseOrderStatus(parsed, 'cvs_711')
    expect(rows).toEqual([
      { row: 4, order_no: 'ORD-1794384710-4709', platform_order_no: 'CM2612086849692', shipping_no: 'J40522473458', status_text: '已送達' },
      { row: 5, order_no: 'ORD-1795662530-4499', platform_order_no: 'CM2612046295426', shipping_no: 'J29704550040', status_text: '取消訂單' },
    ])
  })

  it('reads a FamilyMart export', () => {
    const parsed = book({
      Sheet1: [
        ['訂單編號', '商品名稱', '寄件編號', '訂單狀態'],
        ['L26C1108N4', 'ORD-1796889848-4523', '16357101018', '出貨中'],
        ['L26C1108N3', 'ORD-1796860278-1020', '16357100039', '處理中'],
      ],
    })
    expect(detectOrderStatus(parsed)).toBe('cvs_familymart')
    const rows = parseOrderStatus(parsed, 'cvs_familymart')
    expect(rows.map((r) => [r.order_no, r.platform_order_no, r.shipping_no, r.status_text])).toEqual([
      ['ORD-1796889848-4523', 'L26C1108N4', '16357101018', '出貨中'],
      ['ORD-1796860278-1020', 'L26C1108N3', '16357100039', '處理中'],
    ])
  })

  it('does not take an unrelated sheet for an order status file', () => {
    expect(detectOrderStatus(book({ Sheet1: [['a', 'b'], [1, 2]] }))).toBeNull()
  })
})

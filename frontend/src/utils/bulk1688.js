import * as XLSX from 'xlsx'
import { cellText } from './trackingImport'

// 1688 bulk ordering Excel. The export keeps the 1688 template's Chinese headers and column positions exactly (A..O,
// sheet 数据导入页); only A, C, D, E, F, G, H and O are filled, every other column stays blank.
export const BULK_1688_SHEET = '数据导入页'
export const BULK_1688_HEADERS = [
  '1688商品id/1688商品链接', '商品名称', '规格1', '规格2', '数量', '收件人姓名', '收件人手机', '收货地址\n（全地址合并写在这里）',
  '省', '市', '区', '详细地址', '买家留言', '分销or现货\n（填1走分销，不填走现货）', '自定义订单号\n（仅展示）',
]

// rows = [{ sku, item_ref, spec1, spec2, qty }] from GET /purchase-requisitions/{id}/export-1688, shipping = { recipient_name, phone, address }
export function bulk1688SheetData(rows, shipping) {
  const body = rows.map((r) => {
    const line = Array(BULK_1688_HEADERS.length).fill('')
    line[0] = String(r.item_ref || '')
    line[2] = String(r.spec1 || '')
    line[3] = String(r.spec2 || '')
    line[4] = Number(r.qty) || 0
    line[5] = String(shipping.recipient_name || '')
    line[6] = String(shipping.phone || '')
    line[7] = String(shipping.address || '')
    line[14] = String(r.sku || '') // the full system SKU (colour and size included), echoed back in the order results
    return line
  })
  return [BULK_1688_HEADERS, ...body]
}

export function bulk1688Workbook(rows, shipping) {
  const ws = XLSX.utils.aoa_to_sheet(bulk1688SheetData(rows, shipping))
  ws['!cols'] = BULK_1688_HEADERS.map((_, i) => ({ wch: i === 0 ? 28 : i === 7 ? 40 : 14 }))
  const wb = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(wb, ws, BULK_1688_SHEET)
  return wb
}

// ---- 1688 order results (the file downloaded from 1688 after the bulk order) ----
export const RESULT_COLUMNS = { reason: 2, mainOrder: 2, sku: 17 } // C 1688主单号 / 原因明细, R 自定义订单号

function sheetCell(ws, r, c) { return cellText(ws[XLSX.utils.encode_cell({ r, c })]) }
const lastRowOf = (ws) => (ws['!ref'] ? XLSX.utils.decode_range(ws['!ref']).e.r : -1)

// Reads the ordered sheet (名 contains 已下单): rows = [{ sku, order_number }] with the System SKU of column R and the
// 1688 main order number of column C; failed = rows of the 未下单 sheet with their reason, shown as warnings.
export function read1688Results(buffer) {
  const wb = XLSX.read(buffer, { type: 'array', cellDates: false })
  const orderedName = wb.SheetNames.find((n) => n.includes('已下单'))
  const ws = orderedName ? wb.Sheets[orderedName] : null
  if (!ws || !sheetCell(ws, 0, RESULT_COLUMNS.mainOrder).includes('1688主单号') || !sheetCell(ws, 0, RESULT_COLUMNS.sku).includes('自定义订单号')) throw new Error('columns')
  const rows = []
  for (let r = 1; r <= lastRowOf(ws); r++) {
    const sku = sheetCell(ws, r, RESULT_COLUMNS.sku)
    const order = sheetCell(ws, r, RESULT_COLUMNS.mainOrder)
    if (sku || order) rows.push({ sku, order_number: order })
  }
  const failed = []
  const failName = wb.SheetNames.find((n) => n.includes('未下单'))
  const fs = failName ? wb.Sheets[failName] : null
  if (fs) {
    for (let r = 1; r <= lastRowOf(fs); r++) {
      const sku = sheetCell(fs, r, 17)
      const reason = sheetCell(fs, r, 2)
      if (sku || reason) failed.push({ sku, reason })
    }
  }
  return { rows, failed }
}

import * as XLSX from 'xlsx'
import { cellText } from './trackingImport'

// Reader of the 3PL return Excel (退貨單). Everything is read as text so a phone number keeps its leading zero and a
// return number is never turned into a rounded number. Column S (建單時間) is Taiwan time: only its date is used and the
// server keeps it exactly as written.
export const RETURN_COLUMNS = { returnNo: 0, name: 1, phone: 2, productName: 7, sku: 8, expected: 12, received: 13, tracking: 15, createdAt: 18 }

function dateText(cell) {
  if (!cell || cell.v === undefined || cell.v === null) return ''
  if (cell.t === 'n') {
    const d = XLSX.SSF.parse_date_code(cell.v)
    if (!d) return ''
    const p = (n) => String(n).padStart(2, '0')
    return `${d.y}-${p(d.m)}-${p(d.d)}`
  }
  return cellText(cell)
}

export function readReturnWorkbook(buffer) {
  const wb = XLSX.read(buffer, { type: 'array', cellDates: false })
  const ws = wb.Sheets[wb.SheetNames[0]]
  if (!ws || !ws['!ref']) throw new Error('empty')
  const at = (r, c) => ws[XLSX.utils.encode_cell({ r, c })]
  const text = (r, c) => cellText(at(r, c))
  if (!text(0, RETURN_COLUMNS.returnNo).includes('退貨單號') || !text(0, RETURN_COLUMNS.createdAt).includes('建單時間')) {
    throw new Error('format')
  }
  const last = XLSX.utils.decode_range(ws['!ref']).e.r
  const rows = []
  for (let r = 1; r <= last; r++) {
    const returnNo = text(r, RETURN_COLUMNS.returnNo)
    if (!returnNo) continue
    rows.push({
      return_no: returnNo,
      name: text(r, RETURN_COLUMNS.name),
      phone: text(r, RETURN_COLUMNS.phone),
      product_name: text(r, RETURN_COLUMNS.productName),
      sku: text(r, RETURN_COLUMNS.sku),
      expected: Number(text(r, RETURN_COLUMNS.expected)) || 0,
      received: Number(text(r, RETURN_COLUMNS.received)) || 0,
      tracking: text(r, RETURN_COLUMNS.tracking),
      created_at: dateText(at(r, RETURN_COLUMNS.createdAt)),
    })
  }
  return rows
}

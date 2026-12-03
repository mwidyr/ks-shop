import * as XLSX from 'xlsx'

// Readers for the two Excel files of the Receiving Workbench. Everything is read as TEXT: a 19-digit 1688 order number or
// a 10-digit TW number must reach the server exactly as written (never a rounded or exponent number), and merged cells
// are filled down so every row carries its order / TW number.

export const CN_COLUMNS = { order: 0, tracking: 31 } // A 订单编号, AF 运单号
export const TW_COLUMNS = { tw: 2, cn: 3 } // C 新竹單號, D 快遞單號

// A cell as plain text. Integers are written out in full (no "7.93E+9"); other numbers keep Excel's displayed text.
export function cellText(cell) {
  if (!cell || cell.v === undefined || cell.v === null) return ''
  if (cell.t === 'n') {
    if (Number.isInteger(cell.v) && Math.abs(cell.v) <= Number.MAX_SAFE_INTEGER) return String(cell.v)
    return String(cell.w ?? cell.v).trim()
  }
  return String(cell.v).trim()
}

function readSheet(buffer) {
  const wb = XLSX.read(buffer, { type: 'array', cellDates: false })
  const ws = wb.Sheets[wb.SheetNames[0]]
  if (!ws || !ws['!ref']) throw new Error('empty')
  return ws
}

// text of (row, col) with merged ranges filled down/right from their top-left cell
function makeReader(ws) {
  const merged = new Map()
  for (const m of ws['!merges'] || []) {
    const src = XLSX.utils.encode_cell({ r: m.s.r, c: m.s.c })
    for (let r = m.s.r; r <= m.e.r; r++) for (let c = m.s.c; c <= m.e.c; c++) merged.set(`${r},${c}`, src)
  }
  return (r, c) => {
    const src = merged.get(`${r},${c}`) || XLSX.utils.encode_cell({ r, c })
    return cellText(ws[src])
  }
}

// the same pair on several rows (the 1688 file repeats an order's tracking number on every product line) counts once
function uniquePairs(rows, keys) {
  const seen = new Set()
  return rows.filter((r) => {
    const k = keys.map((x) => r[x]).join('\u0000')
    if (seen.has(k)) return false
    seen.add(k)
    return true
  })
}

function lastRow(ws) {
  return XLSX.utils.decode_range(ws['!ref']).e.r
}

// 1688 export: column A order number, column AF tracking number. Rows with an order number but no tracking number are
// kept (the server warns "not shipped yet").
export function readCnWorkbook(buffer) {
  const ws = readSheet(buffer)
  const get = makeReader(ws)
  if (!get(0, CN_COLUMNS.order).includes('订单编号') || !get(0, CN_COLUMNS.tracking).includes('运单号')) {
    throw new Error('columns')
  }
  const rows = []
  for (let r = 1; r <= lastRow(ws); r++) {
    const order_number = get(r, CN_COLUMNS.order)
    if (!order_number) continue
    rows.push({ order_number, cn_number: get(r, CN_COLUMNS.tracking) })
  }
  return uniquePairs(rows, ['order_number', 'cn_number'])
}

// TW file: column D (快遞單號) is the CN tracking number, column C (新竹單號) the TW number (merged cells allowed).
export function readTwWorkbook(buffer) {
  const ws = readSheet(buffer)
  const get = makeReader(ws)
  if (!get(0, TW_COLUMNS.tw).includes('新竹單號') || !get(0, TW_COLUMNS.cn).includes('快遞單號')) {
    throw new Error('columns')
  }
  const rows = []
  for (let r = 1; r <= lastRow(ws); r++) {
    const cn_number = get(r, TW_COLUMNS.cn)
    const tw_number = get(r, TW_COLUMNS.tw)
    if (!cn_number && !tw_number) continue
    rows.push({ cn_number, tw_number })
  }
  return uniquePairs(rows, ['cn_number', 'tw_number'])
}

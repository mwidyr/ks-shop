import client from './client'

// filters: { status, search, date } - search matches supplier name / internal product code
// (partial), date is the day the PO was created (yyyy-mm-dd); search and date combine.
export function listPurchases(filters = {}) {
  const params = new URLSearchParams()
  if (filters.status) params.set('status', filters.status)
  if (filters.search) params.set('search', filters.search)
  if (filters.date) params.set('date', filters.date)
  if (filters.tab) params.set('tab', filters.tab) // in_progress | exceptions | reshipment | history
  if (filters.from) params.set('from', filters.from)
  if (filters.to) params.set('to', filters.to)
  if (filters.page) { params.set('page', filters.page); params.set('page_size', filters.page_size || 20) } // paged: { items, total, ... }
  const q = params.toString()
  return client.get(`/purchases${q ? `?${q}` : ''}`).then((res) => res.data)
}

export function getPurchase(id) {
  return client.get(`/purchases/${id}`).then((res) => res.data)
}

export function createPurchase(payload) {
  return client.post('/purchases', payload).then((res) => res.data)
}

export function updatePurchase(id, payload) {
  return client.patch(`/purchases/${id}`, payload).then((res) => res.data)
}

export function updatePurchaseStatus(id, status, reason) {
  return client.patch(`/purchases/${id}/status`, { status, reason }).then((res) => res.data)
}

export function deletePurchase(id) {
  return client.delete(`/purchases/${id}`).then((res) => res.data)
}

export function getPurchaseHistory(filters) {
  const params = new URLSearchParams()
  if (filters?.supplierId) params.set('supplier_id', filters.supplierId)
  if (filters?.productSku) params.set('product_sku', filters.productSku)
  if (filters?.from) params.set('from', filters.from)
  if (filters?.to) params.set('to', filters.to)
  const q = params.toString()
  return client.get(`/purchases/history${q ? `?${q}` : ''}`).then((res) => res.data)
}

// Exception Handling of an order whose packages are all in but whose quantities differ.
export const supplierReshipment = (id) => client.post(`/purchases/${id}/supplier-reshipment`).then((res) => res.data)
export const closePurchaseOrder = (id) => client.post(`/purchases/${id}/close-order`).then((res) => res.data)

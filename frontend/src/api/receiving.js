import client from './client'

// card: missing_cn | missing_tw | split_shipments | pending_receiving | discrepancies | pending_export | history
export const listReceiving = ({ card, q, from, to } = {}) =>
  client.get('/receiving', { params: { ...(card ? { card } : {}), ...(q ? { q } : {}), ...(from ? { from } : {}), ...(to ? { to } : {}) } }).then((r) => r.data)
export const getReceiving = (id) => client.get(`/receiving/${id}`).then((r) => r.data)
export const saveReceiving = (twId, purchaseId, payload) => client.post(`/receiving/${twId}/purchases/${purchaseId}/save`, payload).then((r) => r.data)
export const confirmReceiving = (twId, purchaseId, payload) => client.post(`/receiving/${twId}/purchases/${purchaseId}/confirm`, payload).then((r) => r.data)
// Superuser: undo a confirmed receiving that has not been exported yet (back to a draft with the typed quantities).
export const reopenReceiving = (twId, purchaseId) => client.post(`/receiving/${twId}/purchases/${purchaseId}/reopen`).then((r) => r.data)
// One TW number, or one order of it (purchaseId); both read the same confirmation records.
export const getReceivingExport = (twId, purchaseId) =>
  client.get(`/receiving/${twId}/export`, { params: purchaseId ? { purchase_id: purchaseId } : {} }).then((r) => r.data)
export const markReceivingExported = (twId, confirmationIds) => client.post(`/receiving/${twId}/exported`, { confirmation_ids: confirmationIds }).then((r) => r.data)
export const importCn = (rows) => client.post('/receiving/import/cn', { rows }).then((r) => r.data)
export const importTw = (rows) => client.post('/receiving/import/tw', { rows }).then((r) => r.data)

// Manual tracking numbers of one Procurement Order. scope 'purchases' = its detail page, 'requisitions' = the Purchase
// Requisition page (guarded by that page's own tab permission).
const base = (scope, kind) => (scope === 'requisitions' ? `/purchase-requisitions/${kind}` : `/receiving/${kind}`)
export const getPurchaseTracking = (purchaseId, scope) => client.get(`${base(scope, 'purchases')}/${purchaseId}/tracking`).then((r) => r.data)
export const addPurchaseCn = (purchaseId, number, scope) => client.post(`${base(scope, 'purchases')}/${purchaseId}/cn`, { number }).then((r) => r.data)
export const removePurchaseCn = (purchaseId, pkgId, scope) => client.delete(`${base(scope, 'purchases')}/${purchaseId}/cn/${pkgId}`).then((r) => r.data)
export const renamePackageCn = (pkgId, number, scope) => client.patch(`${base(scope, 'packages')}/${pkgId}/cn`, { number }).then((r) => r.data)
export const setPackageTw = (pkgId, number, scope) => client.patch(`${base(scope, 'packages')}/${pkgId}/tw`, { number }).then((r) => r.data)

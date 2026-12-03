import client from './client'

export const listReceiving = ({ status, q } = {}) =>
  client.get('/receiving', { params: { ...(status ? { status } : {}), ...(q ? { q } : {}) } }).then((r) => r.data)
export const getReceiving = (id) => client.get(`/receiving/${id}`).then((r) => r.data)
export const savePackage = (id, payload) => client.patch(`/receiving/packages/${id}`, payload).then((r) => r.data)
export const confirmPackage = (id, payload) => client.post(`/receiving/packages/${id}/confirm`, payload || {}).then((r) => r.data)
export const resolveDiscrepancy = (id, note) => client.post(`/receiving/packages/${id}/resolve-discrepancy`, { note }).then((r) => r.data)
export const closeRemaining = (purchaseId, itemIds = []) => client.post(`/receiving/purchases/${purchaseId}/close-remaining`, { item_ids: itemIds }).then((r) => r.data)
export const getReceivingExport = (id) => client.get(`/receiving/${id}/export`).then((r) => r.data)
export const markReceivingExported = (id) => client.post(`/receiving/${id}/exported`).then((r) => r.data)
export const importCn = (rows) => client.post('/receiving/import/cn', { rows }).then((r) => r.data)
export const importTw = (rows) => client.post('/receiving/import/tw', { rows }).then((r) => r.data)
export const addPackagePhoto = (id, url) => client.post(`/receiving/packages/${id}/photos`, { url }).then((r) => r.data)
export const deletePackagePhoto = (photoId) => client.delete(`/receiving/photos/${photoId}`).then((r) => r.data)
export const uploadReceivingPhoto = (file) => {
  const form = new FormData()
  form.append('image', file)
  return client.post('/receiving/upload', form).then((r) => r.data)
}

// Manual tracking numbers of one Procurement Order (its detail page)
export const getPurchaseTracking = (purchaseId) => client.get(`/receiving/purchases/${purchaseId}/tracking`).then((r) => r.data)
export const addPurchaseCn = (purchaseId, number) => client.post(`/receiving/purchases/${purchaseId}/cn`, { number }).then((r) => r.data)
export const removePurchaseCn = (purchaseId, pkgId) => client.delete(`/receiving/purchases/${purchaseId}/cn/${pkgId}`).then((r) => r.data)
export const renamePackageCn = (pkgId, number) => client.patch(`/receiving/packages/${pkgId}/cn`, { number }).then((r) => r.data)
export const setPackageTw = (pkgId, number) => client.patch(`/receiving/packages/${pkgId}/tw`, { number }).then((r) => r.data)

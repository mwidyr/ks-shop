import client from './client'

// SKU mapping page (tab mapping_1688)
export const getShipping1688 = () => client.get('/mapping-1688/shipping').then((r) => r.data)
export const saveShipping1688 = (payload) => client.put('/mapping-1688/shipping', payload).then((r) => r.data)
export const listMappingProducts = ({ q, status } = {}) => client.get('/mapping-1688/products', { params: { ...(q ? { q } : {}), ...(status ? { status } : {}) } }).then((r) => r.data)
export const getMappingSkus = (productId) => client.get(`/mapping-1688/products/${productId}/skus`).then((r) => r.data)
export const saveMappingSkus = (productId, skus) => client.put(`/mapping-1688/products/${productId}/skus`, { skus }).then((r) => r.data)

// requisition page (its own tab permission)
export const getRequisitionShipping1688 = () => client.get('/purchase-requisitions/shipping-1688').then((r) => r.data)
export const saveRequisitionShipping1688 = (payload) => client.put('/purchase-requisitions/shipping-1688', payload).then((r) => r.data)
export const getExport1688 = (requisitionId) => client.get(`/purchase-requisitions/${requisitionId}/export-1688`).then((r) => r.data)
export const importResults1688 = (requisitionId, rows) => client.post(`/purchase-requisitions/${requisitionId}/import-1688`, { rows }).then((r) => r.data)

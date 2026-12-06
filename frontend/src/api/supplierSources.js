import client from './client'

export const listSupplierSources = () => client.get('/supplier-sources').then((r) => r.data)
// the requisition pages read the same options through their own tab permission
export const listRequisitionSources = () => client.get('/purchase-requisitions/sources').then((r) => r.data)
export const addSupplierSource = (name) => client.post('/supplier-sources', { name }).then((r) => r.data)
export const deleteSupplierSource = (id) => client.delete(`/supplier-sources/${id}`).then((r) => r.data)

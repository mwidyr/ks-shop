import client from './client'

// Return Management: the 3PL return Excel import, Pending Exceptions and Return History.
export function getReturnSummary(params) {
  return client.get('/return-records/summary', { params }).then((res) => res.data)
}

export function listReturnRecords(params) {
  return client.get('/return-records', { params }).then((res) => res.data)
}

export function getReturnRecord(id) {
  return client.get(`/return-records/${id}`).then((res) => res.data)
}

export function importReturnRows(rows) {
  return client.post('/return-records/import', { rows }).then((res) => res.data)
}

export function chooseReturnOrder(id, orderId) {
  return client.patch(`/return-records/${id}/order`, { order_id: orderId }).then((res) => res.data)
}

export function resolveReturnRecord(id, note) {
  return client.post(`/return-records/${id}/resolve`, { note }).then((res) => res.data)
}

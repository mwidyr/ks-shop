// Card rows, top to bottom. `courierHidden`: HCT has no store arrival, so the row is left out of its card.
export const FIGURES = [
  { field: 'ready_to_export', label: 'fig_ready_to_export' },
  { field: 'insufficient_stock', label: 'fig_insufficient' },
  { field: 'created_today', label: 'fig_created_today' },
  { field: 'held', label: 'fig_held' },
  { field: 'processing', label: 'fig_processing' },
  { field: 'ready_to_ship', label: 'fig_ready_to_ship' },
  { field: 'shipped', label: 'fig_shipped' },
  { field: 'arrived', label: 'fig_arrived', storeOnly: true },
  { field: 'completed', label: 'fig_completed' },
  { field: 'cancelled_returned', label: 'fig_cancelled_returned', rate: 'cancelled_returned_rate' },
]

// "100 (10.00%)": the count with its share of finished (completed + cancelled/returned) orders.
export function figureValue(ov, fig) {
  const n = ov[fig.field]
  if (n === undefined || n === null) return '-'
  return fig.rate ? `${n} (${Number(ov[fig.rate] ?? 0).toFixed(2)}%)` : n
}

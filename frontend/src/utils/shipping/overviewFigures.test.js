import { describe, expect, it } from 'vitest'
import { FIGURES, figureValue } from './overviewFigures'

describe('Shipping Workbench card rows', () => {
  it('keeps the order the client asked for and drops Problem Orders', () => {
    expect(FIGURES.map((f) => f.field)).toEqual([
      'ready_to_export', 'insufficient_stock', 'created_today', 'held', 'processing',
      'ready_to_ship', 'shipped', 'arrived', 'completed', 'cancelled_returned',
    ])
    expect(FIGURES.find((f) => f.field === 'arrived').storeOnly).toBe(true)
  })

  it('shows count and percentage for Cancelled / Returned with two decimals', () => {
    const fig = FIGURES.find((f) => f.field === 'cancelled_returned')
    expect(figureValue({ cancelled_returned: 100, cancelled_returned_rate: 10 }, fig)).toBe('100 (10.00%)')
    expect(figureValue({ cancelled_returned: 0, cancelled_returned_rate: 0 }, fig)).toBe('0 (0.00%)')
    expect(figureValue({ cancelled_returned: 1, cancelled_returned_rate: 33.33 }, fig)).toBe('1 (33.33%)')
  })

  it('shows plain counts for other rows and a dash while loading', () => {
    const fig = FIGURES[0]
    expect(figureValue({ ready_to_export: 7 }, fig)).toBe(7)
    expect(figureValue({}, fig)).toBe('-')
  })
})

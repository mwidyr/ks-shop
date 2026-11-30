import { describe, it, expect } from 'vitest'
import { DEFAULT_TEMPLATES, DEFAULT_GMV_MILESTONES, formatThousands, gmvTemplateVars, renderTemplate } from './telegramTemplate'

describe('Host GMV Milestone preview', () => {
  it('matches the spec message (dots, count emojis)', () => {
    const cfg = { emoji: '🔥' }
    const text = renderTemplate(DEFAULT_TEMPLATES.host_gmv_milestone, gmvTemplateVars(cfg, { hostName: 'rere', milestone: 25000, gmv: 25480, qty: 102, bonus: 1000000, count: 3, date: 'd' }))
    expect(text).toBe('🔥🔥🔥\nRERE TEMBUS 102 PCS!\nGMV TEMBUS NT$25.000!\nTOTAL BONUS HARI INI: Rp1.000.000\n🔥🔥🔥')
  })
  it('groups thousands and ships the 19 default rows', () => {
    expect(formatThousands(1000000)).toBe('1.000.000')
    expect(formatThousands(999)).toBe('999')
    expect(DEFAULT_GMV_MILESTONES).toHaveLength(19)
    expect(DEFAULT_GMV_MILESTONES[9]).toEqual({ threshold: 25000, count: 10 })
  })
})

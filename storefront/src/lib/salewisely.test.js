import { afterEach, describe, expect, it, vi } from 'vitest'
import { chatEnabled, chatUser, copyText, openChat } from './salewisely'

afterEach(() => vi.unstubAllGlobals())

describe('Salewisely chat helpers', () => {
  it('is on only when a Plugin ID is saved', () => {
    expect(chatEnabled({ salewisely_app_id: ' abc ' })).toBe(true)
    expect(chatEnabled({ salewisely_app_id: '  ' })).toBe(false)
    expect(chatEnabled(undefined)).toBe(false)
  })
  it('copies through the clipboard API', async () => {
    const writeText = vi.fn().mockResolvedValue()
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    expect(await copyText('Hi Ralulu')).toBe(true)
    expect(writeText).toHaveBeenCalledWith('Hi Ralulu')
    expect(await copyText('')).toBe(false)
  })
  it('opens the chat through the SDK, and reports when the SDK is missing', async () => {
    vi.stubGlobal('window', {})
    expect(await openChat()).toBe(false)
    const showChat = vi.fn().mockResolvedValue()
    vi.stubGlobal('window', { SaleWiselySDK: { showChat } })
    expect(await openChat()).toBe(true)
    expect(showChat).toHaveBeenCalled()
  })
  it('maps the signed-in member, with the local phone format', () => {
    vi.stubGlobal('document', { documentElement: { lang: 'id' } })
    expect(chatUser(null)).toBeNull()
    expect(chatUser({ id: 7, name: 'Sari', email: 's@x.id', phone: '886912345678' })).toEqual({ userId: '7', userName: 'Sari', email: 's@x.id', phone: '0912345678', language: 'id' })
  })
})

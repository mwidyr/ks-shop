// Salewisely live chat helpers. The SDK (loaded by components/ChatWidget) exposes window.SaleWiselySDK.
// It cannot take a pre-filled message, so every "Ask CS" entry copies the message first and then opens the chat.

export const chatEnabled = (settings) => Boolean((settings?.salewisely_app_id || '').trim())

// Clipboard write with a fallback for in-app browsers (TikTok, Instagram ...) that block navigator.clipboard.
export async function copyText(text) {
  if (!text) return false
  try {
    if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(text); return true }
  } catch { /* fall through to the legacy path */ }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.cssText = 'position:fixed;top:0;left:0;opacity:0'
    document.body.appendChild(ta)
    ta.select()
    ta.setSelectionRange(0, text.length)
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  } catch { return false }
}

// Opens the chat panel. False when the SDK has not loaded (blocked, offline or still starting).
export async function openChat() {
  const sdk = typeof window !== 'undefined' ? window.SaleWiselySDK : null
  if (!sdk?.showChat) return false
  try { await sdk.showChat(); return true } catch { return false }
}

// The signed-in member as the SDK expects it (no order data: the message is pasted by the customer).
export function chatUser(me) {
  if (!me?.id) return null
  const phone = me.phone ? `0${String(me.phone).replace(/^(886|0)/, '')}` : ''
  return { userId: String(me.id), userName: me.name || '', email: me.email || '', phone, language: document.documentElement.lang || undefined }
}

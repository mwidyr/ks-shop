import { useEffect } from 'react'
import { useStore } from '../lib/store'
import { useMember } from '../lib/member'
import { chatUser } from '../lib/salewisely'

const SCRIPT_ID = 'salewisely-sdk'
const SDK = 'https://file.salewisely.com/sdk/release/salewisely-bundled.js'

// Salewisely live chat. The SDK reads window._salewiselyUser when it loads, so the signed-in member
// (name, e-mail, phone) is set first and the script is added after the account has been checked.
// A guest chats anonymously. Returns null: the widget draws its own button.
export default function ChatWidget() {
  const { settings } = useStore()
  const member = useMember()
  const appId = (settings?.salewisely_app_id || '').trim()
  const ready = member?.ready !== false
  const me = member?.me

  useEffect(() => {
    if (!appId || !ready) return
    const user = chatUser(me)
    // already loaded (the visitor signed in after the page opened): hand the identity to the running SDK
    if (document.getElementById(SCRIPT_ID)) { if (user) window.SaleWiselySDK?.setLoginInfo?.(user); return }
    if (user) window._salewiselyUser = user
    const s = document.createElement('script')
    s.id = SCRIPT_ID
    s.async = true
    s.src = `${SDK}?appId=${encodeURIComponent(appId)}`
    document.body.appendChild(s)
  }, [appId, ready, me])
  return null
}

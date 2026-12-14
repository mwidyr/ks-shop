import { useTranslation } from 'react-i18next'
import { useCart } from '../lib/cart'
import { copyText, openChat } from '../lib/salewisely'
import { IconHeadset } from './Icons'

// "Copy message & open CS": the Salewisely chat cannot be pre-filled, so the message goes to the clipboard and the
// customer pastes it. Used by the CS sheet, the CS page and the checkout success page.
export function useChatAction() {
  const { t } = useTranslation()
  const { showToast } = useCart()
  const copy = async (text) => {
    const ok = await copyText(text)
    showToast(ok ? t('cs.copied') : t('cs.copy_failed'))
    return ok
  }
  const run = async (text) => {
    if (text) await copy(text)
    const opened = await openChat()
    if (!opened) showToast(t('cs.chat_unavailable'))
    return opened
  }
  return { copy, run }
}

export default function ChatButton({ text, onDone, testId = 'cs-salewisely', style }) {
  const { t } = useTranslation()
  const { run } = useChatAction()
  return (
    <button type="button" data-testid={testId} onClick={async () => { await run(text); onDone?.() }}
      style={{ minHeight: 52, borderRadius: 26, border: 'none', background: 'var(--color-primary)', color: 'var(--color-on-primary)', display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 10, fontSize: 16, fontWeight: 700, fontFamily: 'inherit', cursor: 'pointer', width: '100%', ...style }}>
      <IconHeadset size={22} />{text ? t('cs.copy_open') : t('cs.open_online')}
    </button>
  )
}

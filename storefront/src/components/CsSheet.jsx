import { useTranslation } from 'react-i18next'
import { IconCopy, IconHeadset } from './Icons'
import ChatButton, { useChatAction } from './ChatButton'
import { Sheet } from './ui'

// Bottom sheet of every CS button: the message that will be sent, then one button per chat app.
export default function CsSheet({ open, text, channels, chat = false, onClose }) {
  const { t } = useTranslation()
  const { copy } = useChatAction()
  return (
    <Sheet open={open} onClose={onClose} title={t('cs.sheet_title')} subtitle={t('cs.sheet_hint')}
      icon={<span style={{ width: 40, height: 40, borderRadius: 20, background: 'var(--color-primary)', color: 'var(--color-on-primary)', display: 'flex', alignItems: 'center', justifyContent: 'center', flex: 'none' }}><IconHeadset size={22} /></span>}
      footer={<button type="button" onClick={onClose} style={{ minHeight: 44, borderRadius: 22, border: '1.5px solid var(--color-text)', background: 'transparent', color: 'var(--color-text)', fontSize: 15, fontWeight: 700, fontFamily: 'inherit', cursor: 'pointer' }}>{t('common.close')}</button>}>
      {text && (
        <div style={{ padding: 12, borderRadius: 16, background: 'var(--color-bg-soft)', display: 'flex', flexDirection: 'column', gap: 6 }}>
          <span style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11, fontWeight: 700, color: 'var(--color-text-2)' }}>
            {t('cs.preview')}
            <button type="button" data-testid="cs-copy" aria-label={t('cs.copy_aria')} onClick={() => copy(text)} style={{ border: 'none', background: 'transparent', color: 'var(--color-text-2)', display: 'flex', padding: 4, cursor: 'pointer' }}><IconCopy size={18} /></button>
          </span>
          <span data-testid="cs-message" style={{ fontSize: 14, lineHeight: 1.6, whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{text}</span>
        </div>
      )}
      {chat && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <b style={{ fontSize: 15 }}>{t('cs.online_title')}</b>
          {text && <span style={{ fontSize: 13, lineHeight: 1.6, color: 'var(--color-text-2)' }}>{t('cs.online_hint')}</span>}
          <ChatButton text={text} onDone={onClose} />
          {channels.length > 0 && (
            <span style={{ display: 'flex', alignItems: 'center', gap: 10, color: 'var(--color-text-2)', fontSize: 13 }}>
              <span style={{ flex: 1, height: 1, background: 'var(--color-border)' }} />{t('cs.or')}<span style={{ flex: 1, height: 1, background: 'var(--color-border)' }} />
            </span>
          )}
        </div>
      )}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        {channels.map(({ key, label, color, Icon, url }) => (
          <a key={key} data-testid={`cs-${key}`} href={url} target="_blank" rel="noreferrer" onClick={onClose}
            style={{ minHeight: 52, borderRadius: 26, background: color, color: '#FFFFFF', display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 10, fontSize: 16, fontWeight: 700, textDecoration: 'none' }}>
            <Icon size={24} stroke="#FFFFFF" />{t('cs.open_in', { app: label })}
          </a>
        ))}
        {channels.length === 0 && !chat && <span role="status" style={{ fontSize: 13, color: 'var(--color-warning)' }}>{t('final.no_channel')}</span>}
      </div>
    </Sheet>
  )
}

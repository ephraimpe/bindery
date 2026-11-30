import { useTranslation } from 'react-i18next'
import type { KindleDelivery } from '../api/client'

// Recent Send to Kindle attempts (kindle fork): sent or failed, with the
// reason for a failure. showUser adds the account, for the admin's list.
export function KindleDeliveryList({ items, showUser }: { items: KindleDelivery[]; showUser: boolean }) {
  const { t, i18n } = useTranslation()
  if (items.length === 0) {
    return <p className="text-sm text-fg-muted">{t('kindle.noDeliveries')}</p>
  }
  const when = (iso: string) => {
    const d = new Date(iso)
    return Number.isNaN(d.getTime()) ? iso : d.toLocaleString(i18n.language)
  }
  return (
    <ul className="divide-y divide-slate-200 dark:divide-zinc-800 text-sm" aria-label={t('kindle.recent')}>
      {items.map(d => (
        <li key={d.id} className="py-2 flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <span className={d.status === 'sent' ? 'font-medium text-success' : 'font-medium text-danger'}>
            {d.status === 'sent' ? t('kindle.statusSent') : t('kindle.statusFailed')}
          </span>
          <span className="font-medium [overflow-wrap:anywhere]">{d.bookTitle}</span>
          {showUser && d.username && <span className="text-fg-muted">{d.username}</span>}
          <span className="text-fg-muted [overflow-wrap:anywhere]">{d.recipient}</span>
          <span className="text-xs text-fg-muted">{when(d.createdAt)}</span>
          {d.error && <span className="basis-full text-xs text-danger [overflow-wrap:anywhere]">{d.error}</span>}
        </li>
      ))}
    </ul>
  )
}

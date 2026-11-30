import { FormEvent, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../../api/client'
import type { MyKindle } from '../../api/client'
import { primaryFill } from '../../components/buttons'
import { literalInputAttrs } from '../../util/inputAttrs'
import { KindleDeliveryList } from '../../components/KindleDeliveryList'

// A reader's own Send to Kindle settings (kindle fork): their Kindle address,
// the sender they must approve at Amazon, and what was sent lately.
export default function MyKindlePage() {
  const { t } = useTranslation()
  const [data, setData] = useState<MyKindle | null>(null)
  const [address, setAddress] = useState('')
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const [saving, setSaving] = useState(false)

  const loadFailed = t('kindle.loadFailed')
  const load = useCallback(async () => {
    try {
      const d = await api.myKindle()
      setData(d)
      setAddress(d.kindleEmail ?? '')
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : loadFailed)
    }
  }, [loadFailed])

  useEffect(() => { void load() }, [load])

  const save = async (e: FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    setSaved(false)
    try {
      await api.setMyKindle(address.trim())
      setSaved(true)
      await load()
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="space-y-8 max-w-2xl">
      <h2 className="text-2xl font-bold">{t('nav.myKindle')}</h2>

      <form onSubmit={save} className="space-y-3">
        <label className="block">
          <span className="block text-sm font-medium mb-1">{t('kindle.address')}</span>
          <input
            {...literalInputAttrs}
            type="email"
            inputMode="email"
            value={address}
            onChange={e => { setAddress(e.target.value); setSaved(false) }}
            placeholder={t('join.kindlePlaceholder')}
            className="w-full bg-slate-200 dark:bg-zinc-800 border border-slate-300 dark:border-zinc-700 rounded-md px-3 py-2 text-sm"
          />
          <span className="block text-xs text-fg-muted mt-1">{t('kindle.addressHint')}</span>
        </label>
        <div className="flex items-center gap-3">
          <button type="submit" disabled={saving} className={`px-4 py-2 ${primaryFill} rounded-md text-sm font-medium disabled:opacity-50`}>
            {saving ? t('common.saving') : t('common.save')}
          </button>
          {saved && <span role="status" className="text-sm text-fg-muted">{t('kindle.saved')}</span>}
        </div>
        {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      </form>

      {data && (
        <section className="space-y-2 text-sm leading-relaxed">
          <h3 className="text-lg font-semibold">{t('kindle.approveTitle')}</h3>
          <p>
            {t('join.step3Before')}{' '}
            <span className="font-semibold break-all">{data.senderEmail || t('join.senderFallback')}</span>. {t('join.step3After')}
          </p>
          {!data.mailReady && <p className="text-fg-muted">{t('kindle.notReady')}</p>}
        </section>
      )}

      {data && (
        <section className="space-y-2">
          <h3 className="text-lg font-semibold">{t('kindle.recent')}</h3>
          <KindleDeliveryList items={data.deliveries} showUser={false} />
        </section>
      )}
    </div>
  )
}

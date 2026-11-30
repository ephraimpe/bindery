import { FormEvent, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Invite, KindleDelivery, MailConfig, ManagedUser } from '../api/client'
import { BINDERY_BASE } from '../api/core'
import { useConfirmDialog } from '../components/useConfirmDialog'
import { KindleDeliveryList } from '../components/KindleDeliveryList'
import { literalInputAttrs } from '../util/inputAttrs'
import MyKindlePage from './requests/MyKindlePage'

const cardCls = 'bg-white dark:bg-zinc-900 border border-slate-200 dark:border-zinc-800 rounded-lg p-5 space-y-4'
const inputCls = 'w-full bg-slate-200 dark:bg-zinc-800 border border-slate-300 dark:border-zinc-700 rounded px-3 py-2 text-sm'
const btnCls = 'px-3 py-1.5 rounded text-sm font-medium transition-colors'
const darkBtn = `${btnCls} bg-slate-800 dark:bg-zinc-100 text-white dark:text-zinc-900 hover:bg-slate-700 dark:hover:bg-zinc-200 disabled:opacity-50`
const lightBtn = `${btnCls} text-xs bg-slate-100 dark:bg-zinc-800 hover:bg-slate-200 dark:hover:bg-zinc-700 text-slate-700 dark:text-zinc-300`

function inviteLink(code: string): string {
  return `${window.location.origin}${BINDERY_BASE}/join?code=${encodeURIComponent(code)}`
}

// The admin's Send to Kindle page (kindle fork): their own address, the mail
// account books are sent from, invite links, every reader's address and the
// recent sends.
export default function KindleAdminPage() {
  return (
    <div className="space-y-10">
      <MyKindlePage />
      <MailSettings />
      <Invites />
      <ReaderAddresses />
      <RecentDeliveries />
    </div>
  )
}

function MailSettings() {
  const { t } = useTranslation()
  const [cfg, setCfg] = useState<MailConfig | null>(null)
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [testTo, setTestTo] = useState('')

  useEffect(() => {
    api.mailConfig().then(setCfg).catch((e: unknown) => setError(e instanceof Error ? e.message : t('kindle.loadFailed')))
  }, [t])

  if (!cfg) return error ? <p role="alert" className="text-sm text-danger">{error}</p> : null

  const save = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    setMessage('')
    try {
      const next = await api.setMailConfig({ host: cfg.host, port: Number(cfg.port), username: cfg.username, from: cfg.from, password })
      setCfg(next)
      setPassword('')
      setMessage(t('kindle.mailSaved'))
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const test = async () => {
    setBusy(true)
    setError('')
    setMessage('')
    try {
      const res = await api.testMail(testTo.trim())
      if (res.ok) setMessage(res.message)
      else setError(res.message)
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.sendFailed'))
    } finally {
      setBusy(false)
    }
  }

  const field = (key: 'host' | 'username' | 'from', label: string, type = 'text') => (
    <label className="block">
      <span className="block text-xs font-medium text-fg-muted mb-1">{label}</span>
      <input {...literalInputAttrs} type={type} value={cfg[key]} onChange={e => setCfg({ ...cfg, [key]: e.target.value })} className={inputCls} />
    </label>
  )

  return (
    <section className={cardCls}>
      <h2 className="text-lg font-semibold">{t('kindle.mailTitle')}</h2>
      <p className="text-sm text-fg-muted">{t('kindle.mailHint')}</p>
      <p role="status" className={`text-sm ${cfg.ready ? 'text-success' : 'text-warning-strong'}`}>
        {cfg.ready ? t('kindle.mailReady') : t('kindle.mailNotReady', { reason: cfg.notReadyReason ?? '' })}
      </p>
      <form onSubmit={save} className="space-y-3">
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <div className="sm:col-span-2">{field('host', t('kindle.mailHost'))}</div>
          <label className="block">
            <span className="block text-xs font-medium text-fg-muted mb-1">{t('kindle.mailPort')}</span>
            <input type="number" min={1} max={65535} value={cfg.port} onChange={e => setCfg({ ...cfg, port: Number(e.target.value) })} className={inputCls} />
          </label>
        </div>
        {field('username', t('kindle.mailUser'), 'email')}
        {field('from', t('kindle.mailFrom'), 'email')}
        <label className="block">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('kindle.mailPassword')}</span>
          <input
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={e => setPassword(e.target.value)}
            placeholder={cfg.passwordConfigured ? t('kindle.mailPasswordKeep') : ''}
            className={inputCls}
          />
          <span className="block text-xs text-fg-muted mt-1">{t('kindle.mailPasswordHint')}</span>
        </label>
        <button type="submit" disabled={busy} className={darkBtn}>{busy ? t('common.saving') : t('common.save')}</button>
      </form>
      <div className="flex flex-wrap items-end gap-2 pt-2 border-t border-slate-200 dark:border-zinc-800">
        <label className="block flex-1 min-w-48">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('kindle.testTo')}</span>
          <input {...literalInputAttrs} type="email" value={testTo} onChange={e => setTestTo(e.target.value)} placeholder={t('kindle.testToPlaceholder')} className={inputCls} />
        </label>
        <button type="button" onClick={() => void test()} disabled={busy} className={lightBtn}>{t('kindle.sendTest')}</button>
      </div>
      {message && <p role="status" className="text-sm text-success">{message}</p>}
      {error && <p role="alert" className="text-sm text-danger [overflow-wrap:anywhere]">{error}</p>}
    </section>
  )
}

function Invites() {
  const { t, i18n } = useTranslation()
  const { confirm, confirmDialog } = useConfirmDialog()
  const [items, setItems] = useState<Invite[]>([])
  const [note, setNote] = useState('')
  const [days, setDays] = useState(7)
  const [error, setError] = useState('')
  const [copied, setCopied] = useState('')

  const load = useCallback(() => {
    api.listInvites().then(setItems).catch((e: unknown) => setError(e instanceof Error ? e.message : t('kindle.loadFailed')))
  }, [t])
  useEffect(load, [load])

  const create = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    try {
      const inv = await api.createInvite(note.trim(), days)
      setNote('')
      setItems(prev => [inv, ...prev])
      await copy(inv.code)
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.inviteFailed'))
    }
  }

  const copy = async (code: string) => {
    try {
      await navigator.clipboard.writeText(inviteLink(code))
      setCopied(code)
    } catch {
      // Clipboard access can be refused (plain http, an old browser); the
      // link is shown in full so it can be copied by hand.
      setCopied('')
    }
  }

  const revoke = async (inv: Invite) => {
    if (!await confirm({ title: t('common.confirmTitle'), body: t('kindle.revokeConfirm'), confirmLabel: t('kindle.revoke') })) return
    try {
      await api.revokeInvite(inv.code)
      setItems(prev => prev.filter(x => x.code !== inv.code))
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.inviteFailed'))
    }
  }

  const statusLabel = (s: Invite['status']) =>
    s === 'active' ? t('kindle.inviteActive') : s === 'used' ? t('kindle.inviteUsed') : t('kindle.inviteExpired')

  return (
    <section className={cardCls}>
      {confirmDialog}
      <h2 className="text-lg font-semibold">{t('kindle.invitesTitle')}</h2>
      <p className="text-sm text-fg-muted">{t('kindle.invitesHint')}</p>
      <form onSubmit={create} className="flex flex-wrap items-end gap-2">
        <label className="block flex-1 min-w-48">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('kindle.inviteNote')}</span>
          <input value={note} onChange={e => setNote(e.target.value)} maxLength={200} className={inputCls} />
        </label>
        <label className="block w-24">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('kindle.inviteDays')}</span>
          <input type="number" min={1} max={30} value={days} onChange={e => setDays(Number(e.target.value))} className={inputCls} />
        </label>
        <button type="submit" className={darkBtn}>{t('kindle.newInvite')}</button>
      </form>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      {items.length === 0 ? (
        <p className="text-sm text-fg-muted">{t('kindle.noInvites')}</p>
      ) : (
        <ul className="divide-y divide-slate-200 dark:divide-zinc-800 text-sm">
          {items.map(inv => (
            <li key={inv.code} className="py-3 space-y-1">
              <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className={inv.status === 'active' ? 'font-medium text-success' : 'font-medium text-fg-muted'}>{statusLabel(inv.status)}</span>
                {inv.note && <span className="font-medium [overflow-wrap:anywhere]">{inv.note}</span>}
                {inv.usedBy && <span className="text-fg-muted">{t('kindle.inviteUsedBy', { username: inv.usedBy })}</span>}
                {inv.status === 'active' && (
                  <span className="text-xs text-fg-muted">{t('kindle.inviteExpires', { date: new Date(inv.expiresAt).toLocaleDateString(i18n.language) })}</span>
                )}
              </div>
              {inv.status === 'active' && (
                <div className="flex flex-wrap items-center gap-2">
                  <code className="text-xs bg-slate-100 dark:bg-zinc-800 rounded px-2 py-1 [overflow-wrap:anywhere]">{inviteLink(inv.code)}</code>
                  <button type="button" onClick={() => void copy(inv.code)} className={lightBtn}>
                    {copied === inv.code ? t('kindle.copied') : t('kindle.copyLink')}
                  </button>
                  <button type="button" onClick={() => void revoke(inv)} className={`${btnCls} text-xs bg-danger-subtle text-danger-strong`}>
                    {t('kindle.revoke')}
                  </button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function ReaderAddresses() {
  const { t } = useTranslation()
  const [users, setUsers] = useState<ManagedUser[]>([])
  const [error, setError] = useState('')
  const [warning, setWarning] = useState('')

  useEffect(() => {
    api.listUsers().then(setUsers).catch((e: unknown) => setError(e instanceof Error ? e.message : t('kindle.loadFailed')))
  }, [t])

  const edit = async (u: ManagedUser) => {
    const next = prompt(t('kindle.editPrompt', { username: u.username }), u.kindleEmail ?? '')
    if (next === null) return
    setError('')
    setWarning('')
    try {
      const res = await api.setUserKindle(u.id, next.trim())
      setUsers(prev => prev.map(x => x.id === u.id ? { ...x, kindleEmail: res.kindleEmail ?? undefined } : x))
      if (res.warning) setWarning(res.warning)
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('kindle.saveFailed'))
    }
  }

  return (
    <section className={cardCls}>
      <h2 className="text-lg font-semibold">{t('kindle.readersTitle')}</h2>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      {warning && <p role="status" className="text-sm text-warning-strong">{warning}</p>}
      <ul className="divide-y divide-slate-200 dark:divide-zinc-800 text-sm">
        {users.map(u => (
          <li key={u.id} className="py-2 flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="font-medium">{u.username}</span>
            <span className="text-fg-muted [overflow-wrap:anywhere] flex-1">{u.kindleEmail || t('kindle.noAddress')}</span>
            <button type="button" onClick={() => void edit(u)} className={lightBtn}>{t('common.edit')}</button>
          </li>
        ))}
      </ul>
    </section>
  )
}

function RecentDeliveries() {
  const { t } = useTranslation()
  const [items, setItems] = useState<KindleDelivery[] | null>(null)
  const [error, setError] = useState('')
  const load = useCallback(() => {
    api.kindleDeliveries().then(setItems).catch((e: unknown) => setError(e instanceof Error ? e.message : t('kindle.loadFailed')))
  }, [t])
  useEffect(load, [load])
  return (
    <section className={cardCls}>
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">{t('kindle.allRecent')}</h2>
        <button type="button" onClick={load} className={lightBtn}>{t('common.refresh')}</button>
      </div>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      {items && <KindleDeliveryList items={items} showUser />}
    </section>
  )
}

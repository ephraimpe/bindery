import { FormEvent, useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { ApiError } from '../api/core'
import { useAuth } from '../auth/AuthContext'
import { CardShell } from './LoginPage'
import { literalInputAttrs } from '../util/inputAttrs'

const inputCls = 'w-full bg-white dark:bg-zinc-900 border border-slate-300 dark:border-zinc-700 rounded-md px-3 py-2 text-sm'
const USERNAME_RE = /^[a-z0-9][a-z0-9_-]{2,31}$/

// The invite sign up page (kindle fork). One link, one form, one Amazon
// setting: the person picks a username and password, gives their Send to
// Kindle address, and is signed straight in as a requester whose requests
// approve themselves.
export default function JoinPage() {
  const { t } = useTranslation()
  const [params] = useSearchParams()
  const code = params.get('code') ?? ''
  const { refresh } = useAuth()
  const navigate = useNavigate()
  const [checking, setChecking] = useState(true)
  const [valid, setValid] = useState(false)
  const [sender, setSender] = useState('')
  const [error, setError] = useState('')
  const [tooMany, setTooMany] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const pageTitle = t('join.title')

  useEffect(() => {
    document.title = `${pageTitle} · Bindery`
    return () => { document.title = 'Bindery' }
  }, [pageTitle])

  // Checked once per code. t is left out on purpose: the check does not
  // depend on the language.
  useEffect(() => {
    if (!code) {
      setChecking(false)
      return
    }
    let live = true
    api.checkInvite(code)
      .then(r => { if (live) { setValid(r.valid); setSender(r.senderEmail) } })
      .catch((e: unknown) => {
        if (!live) return
        setValid(false)
        setTooMany(e instanceof ApiError && e.status === 429)
      })
      .finally(() => { if (live) setChecking(false) })
    return () => { live = false }
  }, [code])

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const data = new FormData(e.currentTarget)
    const username = String(data.get('username') || '').trim()
    const password = String(data.get('password') || '')
    const confirm = String(data.get('confirm') || '')
    const kindleEmail = String(data.get('kindleEmail') || '').trim()
    setError('')
    if (!USERNAME_RE.test(username)) {
      setError(t('join.errorUsername'))
      return
    }
    if (password.length < 8) {
      setError(t('join.errorPasswordLength'))
      return
    }
    if (password !== confirm) {
      setError(t('join.errorPasswordMatch'))
      return
    }
    if (!/@(free\.)?kindle\.com$/i.test(kindleEmail)) {
      setError(t('join.errorKindle'))
      return
    }
    setSubmitting(true)
    try {
      await api.join({ code, username, password, kindleEmail })
      await refresh()
      navigate('/', { replace: true })
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('join.errorFailed'))
    } finally {
      setSubmitting(false)
    }
  }

  if (checking) {
    return (
      <div className="min-h-screen flex items-center justify-center text-fg-muted text-sm">
        {t('common.loading', 'Loading…')}
      </div>
    )
  }

  if (!valid) {
    return (
      <CardShell title={t('join.invalidTitle')} subtitle="">
        <p role="alert" className="text-sm text-fg-muted leading-relaxed">{tooMany ? t('join.tooMany') : t('join.invalid')}</p>
      </CardShell>
    )
  }

  const senderText = sender || t('join.senderFallback')

  return (
    <CardShell title={t('join.title')} subtitle={t('join.subtitle')}>
      <ol className="list-decimal pl-5 space-y-3 text-sm leading-relaxed mb-5">
        <li>
          <span className="font-medium">{t('join.step1Title')}</span>{' '}
          {t('join.step1')}
        </li>
        <li>
          <span className="font-medium">{t('join.step2Title')}</span>{' '}
          {t('join.step2')}
        </li>
        <li>
          <span className="font-medium">{t('join.step3Title')}</span>{' '}
          {t('join.step3Before')} <span className="font-semibold break-all">{senderText}</span>. {t('join.step3After')}
        </li>
        <li>
          <span className="font-medium">{t('join.step4Title')}</span>{' '}
          {t('join.step4')}
        </li>
        <li>
          <span className="font-medium">{t('join.step5Title')}</span>{' '}
          {t('join.step5')}
        </li>
      </ol>
      <form onSubmit={submit} className="space-y-4">
        <label className="block">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('join.username')}</span>
          <input {...literalInputAttrs} type="text" name="username" autoComplete="username" required className={inputCls} />
          <span className="block text-xs text-fg-muted mt-1">{t('join.usernameHint')}</span>
        </label>
        <label className="block">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('join.password')}</span>
          <input type="password" name="password" autoComplete="new-password" required minLength={8} className={inputCls} />
        </label>
        <label className="block">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('join.confirmPassword')}</span>
          <input type="password" name="confirm" autoComplete="new-password" required className={inputCls} />
        </label>
        <label className="block">
          <span className="block text-xs font-medium text-fg-muted mb-1">{t('join.kindleEmail')}</span>
          <input {...literalInputAttrs} type="email" name="kindleEmail" inputMode="email" required placeholder={t('join.kindlePlaceholder')} className={inputCls} />
        </label>
        {error && <div role="alert" className="text-sm text-danger py-1">{error}</div>}
        <button
          type="submit"
          disabled={submitting}
          className="w-full bg-link-fill hover:bg-link-fill-hover disabled:opacity-50 disabled:cursor-not-allowed text-on-fill font-medium rounded-md py-2 text-sm transition-colors"
        >
          {submitting ? t('join.submitting') : t('join.submit')}
        </button>
      </form>
    </CardShell>
  )
}

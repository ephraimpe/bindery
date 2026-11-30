import { useState } from 'react'
import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { ApiError } from '../api/core'

// Emails one library book to the signed in reader's own Kindle (kindle
// fork). The send runs in the background on the server; the button reports
// that it was queued, or why it could not be.
export function SendToKindleButton({ bookId, className = '' }: { bookId: number; className?: string }) {
  const { t } = useTranslation()
  const [state, setState] = useState<'idle' | 'sending' | 'sent' | 'error'>('idle')
  const [message, setMessage] = useState('')
  const [needsAddress, setNeedsAddress] = useState(false)

  const send = async () => {
    setState('sending')
    setMessage('')
    setNeedsAddress(false)
    try {
      const res = await api.sendLibraryBook(bookId)
      setState('sent')
      setMessage(res.message)
    } catch (err: unknown) {
      setState('error')
      setMessage(err instanceof Error ? err.message : t('kindle.sendFailed'))
      setNeedsAddress(err instanceof ApiError && err.status === 400)
    }
  }

  return (
    <div className={className}>
      <button
        type="button"
        onClick={() => void send()}
        disabled={state === 'sending' || state === 'sent'}
        className="px-2 py-1 text-xs rounded-md border border-slate-300 dark:border-zinc-700 hover:bg-slate-200 dark:hover:bg-zinc-800 disabled:opacity-60"
      >
        {state === 'sending' ? t('kindle.sending') : state === 'sent' ? t('kindle.sentButton') : t('kindle.send')}
      </button>
      {message && (
        <p role={state === 'error' ? 'alert' : 'status'} className={`mt-1 text-xs ${state === 'error' ? 'text-danger' : 'text-fg-muted'} [overflow-wrap:anywhere]`}>
          {message}
          {needsAddress && <> <Link to="/kindle" className="underline">{t('nav.myKindle')}</Link></>}
        </p>
      )}
    </div>
  )
}

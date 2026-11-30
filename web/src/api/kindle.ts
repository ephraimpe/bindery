import { initCSRF, request } from './core'

// Send to Kindle and invite sign up (kindle fork).

export interface KindleDelivery {
  id: number
  username?: string
  bookId?: number
  bookTitle: string
  recipient: string
  source: 'import' | 'manual' | 'test' | ''
  status: 'sent' | 'failed'
  error?: string
  createdAt: string
}

export interface MyKindle {
  kindleEmail: string | null
  // The address books are sent from, which the reader must approve at Amazon.
  senderEmail: string
  mailReady: boolean
  deliveries: KindleDelivery[]
}

export interface MailConfig {
  host: string
  port: number
  username: string
  from: string
  passwordConfigured: boolean
  ready: boolean
  notReadyReason?: string
}

export interface MailConfigUpdate {
  host?: string
  port?: number
  username?: string
  // Blank keeps the stored password.
  password?: string
  from?: string
}

export interface Invite {
  code: string
  note: string
  createdAt: string
  expiresAt: string
  status: 'active' | 'used' | 'expired'
  usedBy?: string
  usedAt?: string
}

export interface InviteCheck {
  valid: boolean
  senderEmail: string
  expiresAt: string
}

export interface JoinDetails {
  code: string
  username: string
  password: string
  kindleEmail: string
}

export const kindleApi = {
  myKindle: () => request<MyKindle>('/auth/me/kindle'),
  setMyKindle: (kindleEmail: string) =>
    request<{ kindleEmail: string | null }>('/auth/me/kindle', { method: 'PUT', body: JSON.stringify({ kindleEmail }) }),
  sendLibraryBook: (bookId: number) =>
    request<{ ok: boolean; to: string; message: string }>(`/requests/library/${bookId}/send`, { method: 'POST' }),
  mailConfig: () => request<MailConfig>('/kindle/mail'),
  setMailConfig: (cfg: MailConfigUpdate) =>
    request<MailConfig>('/kindle/mail', { method: 'PUT', body: JSON.stringify(cfg) }),
  testMail: (to = '') =>
    request<{ ok: boolean; message: string }>('/kindle/mail/test', { method: 'POST', body: JSON.stringify({ to }) }),
  kindleDeliveries: () => request<KindleDelivery[]>('/kindle/deliveries'),
  setUserKindle: (id: number, kindleEmail: string) =>
    request<{ kindleEmail: string | null; warning?: string }>(`/auth/users/${id}/kindle`, { method: 'PUT', body: JSON.stringify({ kindleEmail }) }),
  listInvites: () => request<Invite[]>('/invites'),
  createInvite: (note = '', days = 7) =>
    request<Invite>('/invites', { method: 'POST', body: JSON.stringify({ note, days }) }),
  revokeInvite: (code: string) => request<void>(`/invites/${encodeURIComponent(code)}`, { method: 'DELETE' }),
  checkInvite: (code: string) => request<InviteCheck>(`/auth/invite/${encodeURIComponent(code)}`),
  // Join signs the new account in, so the CSRF token is fetched afresh, as
  // after a login.
  join: async (details: JoinDetails) => {
    const res = await request<{ ok: boolean; username: string }>('/auth/join', { method: 'POST', body: JSON.stringify(details) })
    await initCSRF()
    return res
  },
}

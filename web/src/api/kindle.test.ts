import { beforeEach, describe, expect, it } from 'vitest'
import { http, HttpResponse } from 'msw'
import { apiUrl, server } from '../test/msw'
import { kindleApi } from './kindle'

// The wire contract of the kindle fork's endpoints: method, path and body.

interface Recorded {
  method: string
  path: string
  body: unknown
}

let calls: Recorded[] = []

beforeEach(() => {
  calls = []
  server.use(
    http.all(apiUrl('*'), async ({ request }) => {
      const url = new URL(request.url)
      const text = request.method === 'GET' || request.method === 'HEAD' ? '' : await request.text()
      calls.push({
        method: request.method,
        path: url.pathname.replace(/^\/api\/v1/, '') + url.search,
        body: text ? JSON.parse(text) : undefined,
      })
      return HttpResponse.json({ ok: true })
    }),
  )
})

type Case = [name: string, call: () => Promise<unknown>, method: string, path: string, body?: unknown]

const cases: Case[] = [
  ['myKindle', () => kindleApi.myKindle(), 'GET', '/auth/me/kindle'],
  ['setMyKindle', () => kindleApi.setMyKindle('a@kindle.com'), 'PUT', '/auth/me/kindle', { kindleEmail: 'a@kindle.com' }],
  ['sendLibraryBook', () => kindleApi.sendLibraryBook(7), 'POST', '/requests/library/7/send'],
  ['mailConfig', () => kindleApi.mailConfig(), 'GET', '/kindle/mail'],
  ['setMailConfig', () => kindleApi.setMailConfig({ host: 'smtp.gmail.com', port: 587 }), 'PUT', '/kindle/mail', { host: 'smtp.gmail.com', port: 587 }],
  ['testMail', () => kindleApi.testMail('a@kindle.com'), 'POST', '/kindle/mail/test', { to: 'a@kindle.com' }],
  ['kindleDeliveries', () => kindleApi.kindleDeliveries(), 'GET', '/kindle/deliveries'],
  ['setUserKindle', () => kindleApi.setUserKindle(3, ''), 'PUT', '/auth/users/3/kindle', { kindleEmail: '' }],
  ['listInvites', () => kindleApi.listInvites(), 'GET', '/invites'],
  ['createInvite', () => kindleApi.createInvite('bob', 3), 'POST', '/invites', { note: 'bob', days: 3 }],
  ['revokeInvite', () => kindleApi.revokeInvite('abc_DEF-123'), 'DELETE', '/invites/abc_DEF-123'],
  ['checkInvite', () => kindleApi.checkInvite('abc_DEF-123'), 'GET', '/auth/invite/abc_DEF-123'],
]

describe('kindleApi', () => {
  it.each(cases)('%s', async (_name, call, method, path, body) => {
    await call()
    const last = calls[calls.length - 1]
    expect(last.method).toBe(method)
    expect(last.path).toBe(path)
    expect(last.body).toEqual(body)
  })

  it('join posts the details and refreshes the CSRF token', async () => {
    const details = { code: 'abc', username: 'alice', password: 'correct horse', kindleEmail: 'a@kindle.com' }
    await kindleApi.join(details)
    const join = calls.find(c => c.path === '/auth/join')
    expect(join?.method).toBe('POST')
    expect(join?.body).toEqual(details)
    expect(calls.some(c => c.path === '/auth/csrf')).toBe(true)
  })
})

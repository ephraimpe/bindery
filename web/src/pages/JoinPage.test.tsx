import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import JoinPage from './JoinPage'
import { apiUrl, server } from '../test/msw'
import { renderWithRouter } from '../test-utils'

const { refresh } = vi.hoisted(() => ({ refresh: vi.fn() }))
vi.mock('../auth/AuthContext', () => ({
  useAuth: () => ({ status: null, refresh }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

function fill(values: string[]) {
  const inputs = document.querySelectorAll('input')
  values.forEach((v, i) => fireEvent.change(inputs[i], { target: { value: v } }))
  const form = inputs[0].closest('form')
  if (!form) throw new Error('form missing')
  fireEvent.submit(form)
}

describe('JoinPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('says so when the invite is not valid', async () => {
    server.use(http.get(apiUrl('/auth/invite/bad'), () => HttpResponse.json({ error: 'no' }, { status: 404 })))
    renderWithRouter(<JoinPage />, { initialEntries: ['/join?code=bad'] })
    expect(await screen.findByText('join.invalid')).toBeInTheDocument()
  })

  it('shows the sender to approve and creates the account', async () => {
    let joined: unknown
    server.use(
      http.get(apiUrl('/auth/invite/good'), () =>
        HttpResponse.json({ valid: true, senderEmail: 'books@gmail.com', expiresAt: '2026-12-07T00:00:00Z' })),
      http.post(apiUrl('/auth/join'), async ({ request }) => {
        joined = await request.json()
        return HttpResponse.json({ ok: true, username: 'alice' })
      }),
      http.get(apiUrl('/auth/csrf'), () => HttpResponse.json({})),
    )
    renderWithRouter(<JoinPage />, { initialEntries: ['/join?code=good'] })
    expect(await screen.findByText('books@gmail.com')).toBeInTheDocument()

    fill(['alice', 'correct horse', 'correct horse', 'alice@kindle.com'])
    await waitFor(() => expect(refresh).toHaveBeenCalled())
    expect(joined).toEqual({ code: 'good', username: 'alice', password: 'correct horse', kindleEmail: 'alice@kindle.com' })
  })

  it('refuses an address that is not a Kindle one before sending', async () => {
    server.use(
      http.get(apiUrl('/auth/invite/good'), () =>
        HttpResponse.json({ valid: true, senderEmail: 'books@gmail.com', expiresAt: '2026-12-07T00:00:00Z' })),
    )
    renderWithRouter(<JoinPage />, { initialEntries: ['/join?code=good'] })
    await screen.findByText('books@gmail.com')
    fill(['alice', 'correct horse', 'correct horse', 'alice@gmail.com'])
    expect(await screen.findByText('join.errorKindle')).toBeInTheDocument()
  })
})

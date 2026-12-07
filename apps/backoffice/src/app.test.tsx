import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { App } from './App'
import { visibleSections } from './roles'
import { problem, renderSignedIn } from './test/render'
import type { Draw } from './types'

const submission = { user_id: 'u1', msisdn: '254712345678', national_id: '12345678', full_name: 'Amina Otieno', date_of_birth: '1992-03-04', submitted_at: '2026-10-26T09:00:00Z' }

describe('roles', () => {
  it('a member sees only the sections their roles open', () => {
    expect(visibleSections(['staff']).map((s) => s.path)).toEqual(['/finance', '/players', '/tickets', '/jackpots', '/topups', '/kyc', '/draws', '/raffle', '/payouts', '/payments', '/tax', '/alerts', '/compliance', '/system', '/register', '/closures', '/complaints'])
    // a jackpot manager alone sees the jackpots and nothing else; an admin is not a jackpot manager
    expect(visibleSections(['jackpot_manager']).map((s) => s.path)).toEqual(['/jackpots'])
    expect(visibleSections(['admin']).map((s) => s.path)).toEqual(['/finance', '/metrics', '/players', '/tickets', '/jackpots', '/topups', '/kyc', '/draws', '/raffle', '/payouts', '/payments', '/tax', '/alerts', '/compliance', '/system', '/register', '/regulator', '/activity', '/closures', '/complaints', '/staff'])
  })

  it('the navigation and the routes follow the roles', async () => {
    renderSignedIn(<App />, { roles: ['staff'], route: () => ({ status: 200, body: { submissions: [] } }), path: '/staff' })
    const nav = screen.getByRole('navigation', { name: 'Back office' })
    expect(within(nav).getByRole('link', { name: 'Identity review' })).toBeInTheDocument()
    expect(within(nav).getByRole('link', { name: 'Payouts' })).toBeInTheDocument()
    expect(within(nav).queryByRole('link', { name: 'Staff' })).not.toBeInTheDocument()
    expect(within(nav).queryByRole('link', { name: 'App metrics' })).not.toBeInTheDocument()
    // a forbidden address (the admin-only Staff page) goes back to the overview
    expect(await screen.findByRole('heading', { name: /Welcome back, Alice/ })).toBeInTheDocument()
  })
})

describe('identity review', () => {
  it('approving needs a reason, sends it, and reloads the queue', async () => {
    let pending = [submission]
    const { fetch } = renderSignedIn(<App />, {
      roles: ['staff'],
      path: '/kyc',
      route: (method, url) => {
        if (method === 'GET' && url.pathname === '/v1/staff/kyc/pending') return { status: 200, body: { submissions: pending } }
        if (method === 'POST' && url.pathname === '/v1/staff/kyc/u1/approve') {
          pending = []
          return { status: 200, body: { status: 'verified' } }
        }
        return { status: 404 }
      },
    })
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Approve' }))
    const dialog = screen.getByRole('dialog', { name: 'Approve Amina Otieno?' })
    const confirm = within(dialog).getByRole('button', { name: 'Approve' })
    expect(confirm).toBeDisabled()
    await user.type(within(dialog).getByLabelText(/What you checked/), 'ID card seen; details match')
    await user.click(confirm)
    expect(await screen.findByRole('status')).toHaveTextContent('Amina Otieno is verified.')
    await waitFor(() => { expect(screen.getByText('No submission is waiting for review.')).toBeInTheDocument() })
    const post = fetch.mock.calls.find(([, init]) => init?.method === 'POST')
    expect(post?.[1]?.body).toBe(JSON.stringify({ reason: 'ID card seen; details match' }))
  })

  it('marks the submission an email linked to, and says when it is no longer waiting', async () => {
    const route = (method: string, url: URL) =>
      method === 'GET' && url.pathname === '/v1/staff/kyc/pending' ? { status: 200, body: { submissions: [submission] } } : { status: 404 }
    const first = renderSignedIn(<App />, { roles: ['staff'], path: '/kyc?user=u1', route })
    expect(await screen.findByText('From your email')).toBeInTheDocument()
    expect(screen.queryByText(/no longer waiting/)).not.toBeInTheDocument()
    first.unmount()
    renderSignedIn(<App />, { roles: ['staff'], path: '/kyc?user=u9', route })
    expect(await screen.findByText('The submission from your email is no longer waiting.')).toBeInTheDocument()
    expect(screen.queryByText('From your email')).not.toBeInTheDocument()
  })
})

const frozen: Draw = {
  id: 'd1', draw_type: 'daily', period_start: '2026-10-25', period_end: '2026-10-25', status: 'frozen', freeze_at: '2026-10-26T00:05:00+03:00',
  entries: 42, drand_round_at: '2026-10-26T09:00:00+03:00', voided_reason: null, results: [],
  pool_base_kes: 10_060, prize_fund_kes: 8_048, company_share_kes: 2_012, entry_list_hash: 'e'.repeat(64), seed_commit: 's'.repeat(64),
  drand_round: 33368212, certificate_hash: null,
  signoffs: [{ step: 'sign', attestation: 'a', signed_at: '2026-10-26T00:10:00Z' }],
}

describe('draws', () => {
  it('shows how many officials have signed, and the two-person refusal in the server’s words', async () => {
    renderSignedIn(<App />, {
      roles: ['staff'],
      path: '/draws',
      route: (method, url) => {
        if (url.pathname === '/v1/staff/draws') return { status: 200, body: { draws: [frozen] } }
        if (url.pathname === '/v1/staff/draws/overdue') return { status: 200, body: { overdue: [] } }
        if (method === 'POST') return problem(409, 'already-signed', 'You have already signed this step; a second official must')
        return { status: 404 }
      },
    })
    expect(await screen.findByText('1 of 2 signatures')).toBeInTheDocument()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Sign' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Sign' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('You have already signed this step; a second official must')
    expect(alert).toHaveTextContent('Nothing was changed.')
  })

  it('a draw shows its jackpot figures, and the reveal plays back only the recorded winners', async () => {
    const conducted: Draw = { ...frozen, id: 'd2', status: 'conducted', certificate_hash: 'c'.repeat(64), results: [
      { rank: 1, amount_kes: 4_024, entry_no: 3, ticket_number: '4D7K-M2QX-9H3A' },
      { rank: 2, amount_kes: 2_683, entry_no: 5, ticket_number: '8PRT-Z5WN-0C1E' },
      { rank: 3, amount_kes: 1_341, entry_no: 1, ticket_number: 'K9VB-3T6Q-W2HN' },
    ] }
    renderSignedIn(<App />, {
      roles: ['staff'],
      path: '/draws',
      route: (_m, url) => (url.pathname === '/v1/staff/draws' ? { status: 200, body: { draws: [conducted] } } : { status: 200, body: { overdue: [] } }),
    })
    expect(await screen.findByText(/jackpot KES 10,060: KES 8,048 to winners, KES 2,012 to the company/)).toBeInTheDocument()
    expect(screen.getByText('4D7K-M2QX-9H3A')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Reveal' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/only reveals them/)).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reveal prize 3' }))
    expect(await within(dialog).findByText('Ticket K9VB-3T6Q-W2HN wins prize 3, KES 1,341')).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reveal prize 2' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reveal prize 1' }))
    expect(await within(dialog).findByText('Ticket 4D7K-M2QX-9H3A wins prize 1, KES 4,024')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Done' })).toBeInTheDocument()
  })
})

describe('payouts', () => {
  it('a lost answer is shown as unknown and checked again with the same key', async () => {
    let calls = 0
    const held = { id: 'p1', user_id: 'u', kind: 'withdrawal', status: 'processing', state: 'held', gross_kes: 120000, tax_kes: 0, net_kes: 120000, debt_repaid_kes: 0, created_at: '2026-10-26T09:00:00Z' }
    const { fetch } = renderSignedIn(<App />, {
      roles: ['staff'],
      path: '/payouts',
      route: (method) => {
        if (method === 'GET') return { status: 200, body: { payouts: [held] } }
        calls++
        if (calls <= 2) return Promise.reject(new TypeError('network'))
        return { status: 200, body: { ...held, state: 'pending' } }
      },
    })
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Approve' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Approve' }))
    expect(await screen.findByText(/No answer from the server/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Confirmed by the server.')
    const keys = fetch.mock.calls.filter(([, i]) => i?.method === 'POST').map(([, i]) => new Headers(i?.headers).get('Idempotency-Key'))
    expect(keys).toHaveLength(3)
    expect(new Set(keys).size).toBe(1)
  })
})

describe('closures', () => {
  it('a refused closure explains why (money still in the account)', async () => {
    renderSignedIn(<App />, {
      roles: ['staff'],
      path: '/closures',
      route: (method) =>
        method === 'GET'
          ? { status: 200, body: { closures: [{ user_id: 'u1', msisdn: '254712345678', status: 'active', requested_at: '2026-10-26T09:00:00Z' }] } }
          : { status: 409, body: { type: 'https://lottery.example/problems/closure-blocked', title: 'The account cannot be closed yet', detail: 'the wallet still holds KES 950; pay it out first', status: 409 } },
    })
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Close account' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Close account' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('the wallet still holds KES 950')
  })
})


describe('Google photo and a first password (ADR 0035)', () => {
  const quiet = () => ({ status: 200, body: { waiting: 0, oldest_submitted_at: null } })

  it('the account menu shows the Google photo, never one from another host', () => {
    const { unmount } = renderSignedIn(<App />, { roles: ['staff'], route: quiet, me: { photo_url: 'https://lh3.googleusercontent.com/a/alice=s96-c' } })
    // in the sidebar's account menu and in the top bar
    for (const img of screen.getAllByTestId('member-photo')) expect(img).toHaveAttribute('src', 'https://lh3.googleusercontent.com/a/alice=s96-c')
    unmount()
    renderSignedIn(<App />, { roles: ['staff'], route: quiet, me: { photo_url: 'https://evil.example/pixel.png' } })
    expect(screen.queryByTestId('member-photo')).not.toBeInTheDocument()
  })

  it('a member who signs in with Google sets a password without a current one', async () => {
    const { fetch, session } = renderSignedIn(<App />, { roles: ['staff'], me: { has_password: false },
      route: (method, url) => (method === 'PUT' && url.pathname === '/v1/staff/password' ? { status: 204 } : quiet()) })
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /Alice/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Set a password' }))
    const dialog = await screen.findByRole('dialog', { name: 'Set a password' })
    expect(within(dialog).queryByLabelText('Current password')).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('New password'), 'a long first password')
    await user.type(within(dialog).getByLabelText('New password again'), 'a long first password')
    await user.click(within(dialog).getByRole('button', { name: 'Set password' }))
    expect(await within(dialog).findByText('Password set. Your other sessions were signed out.')).toBeInTheDocument()
    const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(put?.[1]?.body as string)).toEqual({ current_password: '', new_password: 'a long first password' })
    expect(session.updateMe).toHaveBeenCalledWith(expect.objectContaining({ has_password: true }))
  })
})

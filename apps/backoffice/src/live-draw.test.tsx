import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { RafflePage } from './pages/Raffle'
import { renderSignedIn } from './test/render'
import type { Draw } from './types'

// today in Nairobi, so the daily draw's period has not ended whenever the test runs
const today = new Date(Date.now() + 3 * 3600 * 1000).toISOString().slice(0, 10)
const draw = (over: Partial<Draw>): Draw => ({
  id: 'd1', draw_type: 'daily', period_start: today, period_end: today, status: 'open', freeze_at: '2026-12-07T21:05:00Z', entries: 3,
  drand_round_at: null, signoffs: [], results: [], voided_reason: null, pool_base_kes: null, prize_fund_kes: null, company_share_kes: null,
  entry_list_hash: null, seed_commit: null, drand_round: null, certificate_hash: null, ...over,
})
const entries = [
  { entry_no: 1, ticket_number: 'AB12-CD34-EF56', user_id: 'u1', msisdn: '254796992457', bought_at: '2026-12-07T10:00:00Z' },
  { entry_no: 2, ticket_number: 'GH78-JK90-MN12', user_id: 'u2', msisdn: '254705369005', bought_at: '2026-12-07T11:00:00Z' },
]
const board = (sandbox: boolean) => ({ draw_type: 'daily', draw_id: 'd1', period_start: today, period_end: today, tickets: 2, players: 2, entries,
  jackpot_kes: 1000, prizes: [{ rank: 1, amount_kes: 400 }], sandbox })

describe('Live draw (ADR 0053)', () => {
  it('lists the tickets entering now and runs a practice draw in sandbox mode', async () => {
    renderSignedIn(<RafflePage />, { roles: ['admin'], route: (method, url) => {
      if (method === 'GET' && url.pathname === '/v1/staff/raffle/daily') return { status: 200, body: board(true) }
      if (method === 'GET' && url.pathname === '/v1/staff/draws') return { status: 200, body: { draws: [draw({})], next_before: null } }
      if (method === 'POST' && url.pathname === '/v1/staff/raffle/daily/practice') return { status: 200, body: { board: board(true), key: 'ab'.repeat(32), wins: [{ rank: 1, amount_kes: 400, entry: entries[1] }] } }
      return { status: 404 }
    } })
    const user = userEvent.setup()
    expect(await screen.findByRole('table', { name: /Tickets in the daily draw/ })).toHaveTextContent('AB12-CD34-EF56')
    expect(screen.getByRole('button', { name: /Draw now \(sandbox\)/ })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Practice draw' }))
    const reveal = await screen.findByRole('dialog')
    expect(within(reveal).getByText(/A practice draw/)).toBeInTheDocument()
    await user.click(within(reveal).getByRole('button', { name: 'Reveal prize 1' }))
    expect(within(reveal).getByText(/Ticket GH78-JK90-MN12 wins prize 1/)).toBeInTheDocument()
  })

  it('in live mode: no practice or early close; a signed draw is revealed and the officials approve it', async () => {
    const signed = draw({ status: 'signed', drand_round_at: '2026-12-08T06:00:00Z', signoffs: [
      { step: 'sign', attestation: 'a', signed_at: '2026-12-08T05:00:00Z' }, { step: 'sign', attestation: 'b', signed_at: '2026-12-08T05:01:00Z' }] })
    const conducted = { ...signed, status: 'conducted', certificate_hash: 'c'.repeat(64), results: [{ rank: 1, amount_kes: 400, entry_no: 1, ticket_number: 'AB12-CD34-EF56' }] }
    let current: Draw = signed
    const { fetch } = renderSignedIn(<RafflePage />, { roles: ['staff'], route: (method, url) => {
      if (method === 'GET' && url.pathname === '/v1/staff/raffle/daily') return { status: 200, body: board(false) }
      if (method === 'GET' && url.pathname === '/v1/staff/draws') return { status: 200, body: { draws: [current], next_before: null } }
      if (method === 'POST' && url.pathname === '/v1/staff/raffle/draws/d1/reveal') { current = conducted as Draw; return { status: 200, body: conducted } }
      if (method === 'POST' && url.pathname === '/v1/staff/draws/d1/approve') return { status: 200, body: conducted }
      return { status: 404 }
    } })
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Reveal the winners' }))
    const reveal = await screen.findByRole('dialog')
    await user.click(within(reveal).getByRole('button', { name: 'Reveal prize 1' }))
    expect(within(reveal).getByText(/Ticket AB12-CD34-EF56 wins prize 1/)).toBeInTheDocument()
    await user.click(within(reveal).getByRole('button', { name: 'Done' }))
    expect(screen.queryByRole('button', { name: 'Practice draw' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Draw now/ })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Approve' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Approve' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Approval recorded.')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(2) // the reveal, then the approval
  })
})

import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { JackpotsPage } from './pages/Jackpots'
import { TicketsPage } from './pages/Tickets'
import { renderSignedIn } from './test/render'
import type { JackpotFunding, JackpotMovement, JackpotOverview, Ticket } from './types'

const pool = (p: JackpotOverview['pool'], available: number): JackpotOverview => ({
  pool: p, opening_funding_kes: 0, additional_funding_kes: 0, funding_reversed_kes: 0, ticket_contributions_kes: available, ticket_refunds_kes: 0,
  carried_forward_kes: 0, reserved_total_kes: 0, awarded_kes: 0, company_share_kes: 0, paid_kes: 0, available_kes: available, reserved_kes: 0,
  outstanding_kes: 0, net_kes: available,
})

const funding: JackpotFunding = {
  id: 'f1', pool: 'daily', funding_type: 'opening', amount_kes: 50_000, source: 'bank', reference: 'FT2610ABC', funded_on: '2026-12-03',
  entry_method: 'manual', independently_verified: false, recorded_by: 'staff:jm', recorded_by_name: 'Achieng Otieno', journal_id: 'j1', created_at: '2026-12-04T09:00:00Z',
}

const movement: JackpotMovement = {
  entry_id: 'e1', at: '2026-12-04T09:00:00Z', kind: 'jackpot_funding_opening', account: 'available', amount_kes: 50_000, reference_type: 'jackpot_funding',
  reference_id: 'f1', funding_source: 'bank', funding_reference: 'FT2610ABC', created_by: 'Achieng Otieno', journal_id: 'j1',
}

/** Answers the Jackpots page's reads and records its writes. */
function jackpotServer(posts: { url: URL; body: unknown }[]) {
  return (method: string, url: URL, body?: unknown) => {
    if (method === 'POST') { posts.push({ url, body }); return { status: 201, body: funding } }
    switch (url.pathname) {
      case '/v1/staff/jackpots': return { status: 200, body: { pools: [pool('daily', 10_060), pool('weekly', 48), pool('monthly', 36), pool('quarterly', 36)], funding_notice: 'not independently verified' } }
      case '/v1/staff/jackpots/fundings': return { status: 200, body: { fundings: [funding], next_before: null } }
      case '/v1/staff/jackpots/daily/history': return { status: 200, body: { entries: [movement], next_before: null } }
      case '/v1/staff/journals/j1': return { status: 200, body: { id: 'j1', kind: 'jackpot_funding_opening', reference_type: 'jackpot_funding', reference_id: 'f1', created_at: '2026-12-04T09:00:00Z',
        description: 'Manually recorded opening funding of the daily jackpot (not independently verified)',
        lines: [{ account: 'JACKPOT_FUNDING', account_name: 'Company jackpot funding (manually recorded)', account_type: 'expense', direction: 'D', amount_kes: 50_000 },
          { account: 'PRIZE_POOL_DAILY', account_name: 'Jackpot available - daily', account_type: 'liability', direction: 'C', amount_kes: 50_000 }] } }
      default: return { status: 200, body: { configs: [], rules: [] } }
    }
  }
}

describe('jackpots (ADR 0043, 0044)', () => {
  it('shows four separate jackpots from the ledger and says funding is not verified', async () => {
    renderSignedIn(<JackpotsPage />, { roles: ['staff'], route: jackpotServer([]) })
    expect(await screen.findByText('Funding is recorded by hand')).toBeInTheDocument()
    expect(await screen.findByText('Daily jackpot')).toBeInTheDocument()
    for (const name of ['Weekly jackpot', 'Monthly jackpot', 'Quarterly jackpot']) expect(screen.getByText(name)).toBeInTheDocument()
    expect(screen.getAllByText('KES 10,060').length).toBeGreaterThan(0)
  })

  it('only a jackpot manager records funding; an admin is told who can', async () => {
    const user = userEvent.setup()
    const { unmount } = renderSignedIn(<JackpotsPage />, { roles: ['admin'], route: jackpotServer([]), path: '/jackpots?tab=funding' })
    expect(await screen.findByText(/Only a jackpot manager records or reverses funding/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Record funding/ })).not.toBeInTheDocument()
    expect(await screen.findByText('Manual · not verified')).toBeInTheDocument()
    unmount()

    const posts: { url: URL; body: unknown }[] = []
    renderSignedIn(<JackpotsPage />, { roles: ['jackpot_manager'], route: jackpotServer(posts), path: '/jackpots?tab=funding' })
    await user.click(await screen.findByRole('button', { name: /Record funding/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Record jackpot funding' })
    expect(within(dialog).getByText(/manual and not independently verified/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('radio', { name: /Weekly/ }))
    await user.type(within(dialog).getByRole('textbox', { name: /Amount/ }), '25000')
    await user.type(within(dialog).getByRole('textbox', { name: /Transaction reference/ }), 'SJA1ABCDE2')
    await user.click(within(dialog).getByRole('button', { name: 'Record funding' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]?.url.pathname).toBe('/v1/staff/jackpots/fundings')
    expect(posts[0]?.body).toMatchObject({ pool: 'weekly', funding_type: 'additional', amount_kes: 25_000, source: 'bank', reference: 'SJA1ABCDE2' })
  })

  it('a movement in a jackpot’s history opens the journal behind it', async () => {
    const user = userEvent.setup()
    renderSignedIn(<JackpotsPage />, { roles: ['staff'], route: jackpotServer([]), path: '/jackpots?tab=history' })
    const table = await screen.findByRole('table', { name: /Daily jackpot history/ })
    expect(within(table).getByText('Opening funding (manual)')).toBeInTheDocument()
    await user.click(within(table).getByRole('button', { name: /Journal/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Ledger journal' })
    expect(await within(dialog).findByText('Company jackpot funding (manually recorded)')).toBeInTheDocument()
    expect(within(dialog).getByText(/not independently verified/)).toBeInTheDocument()
  })
})

const ticket: Ticket = {
  id: 't1', ticket_number: '4D7K-M2QX-9H3A', purchase_id: 'p1', player_id: 'u1', price_kes: 50, status: 'paid', purchased_at: '2026-12-04T09:00:00Z',
  purchase_date: '2026-12-04', config_version: 1, draws: [
    { draw_type: 'daily', period_start: '2026-12-04', period_end: '2026-12-04', draw_status: 'open', won: false },
    { draw_type: 'weekly', period_start: '2026-11-30', period_end: '2026-12-06', draw_status: 'open', won: false },
    { draw_type: 'monthly', period_start: '2026-12-01', period_end: '2026-12-31', draw_status: 'open', won: false },
    { draw_type: 'quarterly', period_start: '2026-10-01', period_end: '2026-12-31', draw_status: 'open', won: false },
  ],
}

describe('tickets', () => {
  it('lists tickets by number with their four draws; only admins refund, with a reason', async () => {
    const user = userEvent.setup()
    const asked: URL[] = []
    const posts: { url: URL; body: unknown }[] = []
    const route = (m: string, url: URL, body?: unknown) => {
      if (m === 'POST') { posts.push({ url, body }); return { status: 200, body: { ...ticket, status: 'refunded' } } }
      asked.push(url)
      return { status: 200, body: { tickets: [ticket], next_before: null } }
    }
    const { unmount } = renderSignedIn(<TicketsPage />, { roles: ['staff'], route })
    const table = await screen.findByRole('table', { name: /Tickets, newest first/ })
    expect(within(table).getByText('4D7K-M2QX-9H3A')).toBeInTheDocument()
    for (const d of ['Day', 'Week', 'Month', 'Quarter']) expect(within(table).getByText(d)).toBeInTheDocument()
    expect(within(table).queryByRole('button', { name: 'Refund' })).not.toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: /Ticket number/ }), '4d7k')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() => { expect(asked.at(-1)?.searchParams.get('number')).toBe('4D7K') })
    unmount()

    renderSignedIn(<TicketsPage />, { roles: ['admin'], route })
    const adminTable = await screen.findByRole('table', { name: /Tickets, newest first/ })
    await user.click(within(adminTable).getByRole('button', { name: 'Refund' }))
    const dialog = await screen.findByRole('dialog', { name: /Refund ticket 4D7K-M2QX-9H3A/ })
    await user.type(within(dialog).getByRole('textbox', { name: /Reason/ }), 'paid twice')
    await user.click(within(dialog).getByRole('button', { name: 'Refund' }))
    await waitFor(() => { expect(posts.at(-1)?.url.pathname).toBe('/v1/staff/tickets/t1/refund') })
    expect(posts.at(-1)?.body).toEqual({ reason: 'paid twice' })
  })

  it('reads the hour a number says it was issued, on each ticket and for any number searched (ADR 0059)', async () => {
    const user = userEvent.setup()
    const stamped: Ticket = { ...ticket, ticket_number: 'K7QM-W2ZD-9XHT', number_says: { issued_at: '2026-12-04T12:00:00+03:00', matches: true } }
    const route = (_m: string, url: URL) => {
      if (url.pathname === '/v1/staff/ticket-numbers/K7QM-W2ZD-9XHT') return { status: 200, body: { number: 'K7QM-W2ZD-9XHT', valid: true, issued_at: '2026-12-04T12:00:00+03:00', encoded: { year: 2026, month: 12, day: 4, weekday: 'Friday', hour: 12 } } }
      if (url.pathname === '/v1/staff/ticket-numbers/K7QM-W2ZD-9XHU') return { status: 200, body: { number: '', valid: false, reason: 'format' } }
      if (url.pathname.startsWith('/v1/staff/ticket-numbers/')) return { status: 200, body: { number: 'K7QM-W2ZD-9XH0', valid: false, reason: 'checksum' } }
      return { status: 200, body: { tickets: url.searchParams.get('number') === 'K7QM-W2ZD-9XH0' ? [] : [stamped], next_before: null } }
    }
    renderSignedIn(<TicketsPage />, { roles: ['staff'], route })
    const table = await screen.findByRole('table', { name: /Tickets, newest first/ })
    expect(within(table).getByText('Number checks out')).toBeInTheDocument()

    await user.type(screen.getByRole('textbox', { name: /Ticket number/ }), 'k7qm-w2zd-9xht')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    const said = await screen.findByText(/is a 4draws ticket number issued/)
    expect(said).toHaveTextContent('Friday, 4 Dec 2026, 12:00–13:00 EAT')
    expect(said).toHaveTextContent(/carries the hour only/)

    await user.clear(screen.getByRole('textbox', { name: /Ticket number/ }))
    await user.type(screen.getByRole('textbox', { name: /Ticket number/ }), 'K7QM-W2ZD-9XH0')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    expect(await screen.findByText(/is not a number 4draws issued/)).toBeInTheDocument()

    await user.clear(screen.getByRole('textbox', { name: /Ticket number/ }))
    await user.type(screen.getByRole('textbox', { name: /Ticket number/ }), 'K7QM-W2ZD-9XHU')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    expect(await screen.findByText(/cannot be a ticket number/)).toBeInTheDocument()
  })
})

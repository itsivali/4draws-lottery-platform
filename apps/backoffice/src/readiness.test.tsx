import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { cutoverNotes, type Readiness } from './components/physical/FourDrawReadiness'
import { RafflePage } from './pages/Raffle'
import { renderSignedIn } from './test/render'

const draw = (t: Readiness['draws'][number]['draw_type'], physical: boolean, start: string, end: string, next: string): Readiness['draws'][number] => ({
  draw_type: t, draw_id: `d-${t}`, reference: `${t.slice(0, 3).toUpperCase()}-${start}`, period_start: start, period_end: end,
  opens: `${start}T00:00:00+03:00`, closes: `${next}T00:00:00+03:00`, opened: true, method: physical ? 'physical' : 'drand', rule_method: 'physical',
  status: 'open', allocation: physical ? 'at_purchase' : 'at_freeze',
  counter: { status: physical ? 'consistent' : 'not_used', last_no: physical ? 12 : 0, max_given: physical ? 12 : 0, participations: 12, unnumbered: physical ? 0 : 12 },
  fell_back: false, next_period_start: next, next_opens: `${next}T00:00:00+03:00`, next_method: 'physical', physical,
  reason: physical ? 'Physical and open: its numbers are taken at payment.' : 'This period’s draw opened as digital (drand).',
})

const transition: Readiness = {
  state: 'transition', guaranteed: false, sales_open: true, policy: 'mixed_sandbox',
  policy_rule: { policy: 'mixed_sandbox', reason: 'v1.8.0 state', created_by: 'migration:00077', created_at: '2026-12-17T10:00:00Z' },
  operating_mode: 'sandbox', evaluated_at: '2026-12-17T10:00:00Z', eligible_from: '2026-12-31T21:00:00Z',
  reason: 'Every draw type is set to physical; the last digital draw ends and four-number tickets begin Fri 1 Jan 2027 00:00 Nairobi.',
  blockers: [{ code: 'current_draw_digital', draw_type: 'monthly', message: 'This period’s draw opened as digital (drand).', action: 'Nothing to do: the next monthly draw opens as physical on 2027-01-01.' },
    { code: 'mixed_sandbox', message: 'Sandbox practice: tickets sold now may enter digital draws.', action: 'Set the policy to four_distinct once every draw is physical.' }],
  draws: [draw('daily', true, '2026-12-17', '2026-12-17', '2026-12-18'), draw('weekly', false, '2026-12-14', '2026-12-20', '2026-12-21'),
    draw('monthly', false, '2026-12-01', '2026-12-31', '2027-01-01'), draw('quarterly', false, '2026-10-01', '2026-12-31', '2027-01-01')],
}

function server(puts: { url: URL; body: unknown }[]) {
  return (method: string, url: URL, body?: unknown) => {
    if (method === 'PUT') { puts.push({ url, body }); return { status: 200, body: {} } }
    switch (url.pathname) {
      case '/v1/staff/physical/readiness': return { status: 200, body: transition }
      case '/v1/staff/physical/methods': return { status: 200, body: { current: { daily: 'physical', weekly: 'physical', monthly: 'physical', quarterly: 'physical' }, history: [] } }
      case '/v1/staff/draws': return { status: 200, body: { draws: [], next_before: null } }
      case '/v1/staff/raffle/daily': return { status: 200, body: { draw_type: 'daily', period_start: '2026-12-17', period_end: '2026-12-17', tickets: 0, players: 0, entries: [], jackpot_kes: 0, prizes: [], sandbox: true, selection_method: 'physical' } }
      default: return { status: 404, body: {} }
    }
  }
}

describe('four-draw physical readiness (ADR 0062)', () => {
  it('shows the persisted method of each current draw, not the rule, with the blockers and when the guarantee begins', async () => {
    renderSignedIn(<RafflePage />, { roles: ['staff'], route: server([]) })
    const panel = await screen.findByRole('region', { name: 'Four-draw physical readiness' })
    expect(within(panel).getByText('Transition in progress')).toBeInTheDocument()
    expect(within(panel).getByText(/not guaranteed four different raffle numbers/)).toBeInTheDocument()
    const weekly = within(panel).getByRole('listitem', { name: 'weekly draw' })
    expect(within(weekly).getByText('Digital (drand)')).toBeInTheDocument()
    expect(within(weekly).getByText(/numbers at freeze/)).toBeInTheDocument()
    expect(within(weekly).getByText(/Rule for new draws: Physical/)).toBeInTheDocument()
    expect(within(within(panel).getByRole('listitem', { name: 'daily draw' })).getByText('Physical')).toBeInTheDocument()
    expect(within(panel).getByText('SANDBOX PRACTICE')).toBeInTheDocument()
    expect(within(panel).getByText(/the next monthly draw opens as physical on 2027-01-01/)).toBeInTheDocument()
    // staff read it; only an admin changes the policy
    expect(within(panel).queryByRole('button', { name: 'Change' })).not.toBeInTheDocument()
  })

  it('an admin sets the numbering policy with a reason', async () => {
    const user = userEvent.setup()
    const puts: { url: URL; body: unknown }[] = []
    renderSignedIn(<RafflePage />, { roles: ['admin'], route: server(puts) })
    const panel = await screen.findByRole('region', { name: 'Four-draw physical readiness' })
    await user.click(within(panel).getByRole('button', { name: 'Change' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('radio', { name: 'Four different numbers' }))
    await user.type(within(dialog).getByLabelText(/Reason/), 'all draws physical from 1 January')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Numbering policy saved.')).toBeInTheDocument()
    expect(puts[0]?.url.pathname).toBe('/v1/staff/physical/numbering')
    expect(puts[0]?.body).toEqual({ policy: 'four_distinct', reason: 'all draws physical from 1 January' })
  })

  it('the cutover notes say which draw keeps its method and which first takes the new one', () => {
    const notes = cutoverNotes(transition, 'weekly')
    expect(notes[0]).toMatch(/current weekly draw \(WEE-2026-12-14\) stays digital \(drand\) to its end/)
    expect(notes[1]).toMatch(/earliest weekly draw to use the new method: 2026-12-21/)
    expect(notes.join(' ')).toMatch(/none is renumbered/)
    expect(cutoverNotes({ ...transition, policy: 'four_distinct' }, 'weekly').join(' ')).toMatch(/every ticket purchase is refused/)
    expect(cutoverNotes(undefined, 'weekly')[0]).toMatch(/could not be read/)
  })
})

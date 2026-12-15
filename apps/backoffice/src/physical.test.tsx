import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { PhysicalPanel } from './components/physical/PhysicalPanel'
import { RafflePage } from './pages/Raffle'
import { DrawDisplayPage } from './pages/DrawDisplay'
import { DrawRoomPage } from './pages/DrawRoom'
import { StaffPage } from './pages/Staff'
import { can, visibleSections } from './roles'
import { problem, renderSignedIn } from './test/render'
import type { DrawDisplay, PhysicalState, PrintBatch, Selection } from './types'

const id = '01a27950-ba47-7ba9-bc86-10e1f060bf7f'

/** A fetch call's address, whatever form it was given in. */
const href = (u: string | URL | Request) => (typeof u === 'string' ? u : u instanceof URL ? u.href : u.url)

const batch = (over: Partial<PrintBatch> = {}): PrintBatch => ({
  id: 'b1', draw_id: id, manifest_id: 'm1', manifest_hash: 'a'.repeat(64), version: 1, reference: 'PB-DLY-20261214-V1', slip_count: 6, first_no: 1,
  last_no: 6, slips_per_page: 10, sandbox: true, pdf_sha256: 'b'.repeat(64), pdf_bytes: 4000, pdf_pages: 2, filename: 'PB-DLY-20261214-V1.pdf',
  status: 'generated', generated_by: 'staff:s2', generated_at: '2026-12-15T06:00:00Z', events: [], ...over,
})

const state = (over: Partial<PhysicalState> = {}, draw: Partial<PhysicalState['draw']> = {}): PhysicalState => ({
  draw: {
    id, draw_type: 'daily', period_start: '2026-12-14', period_end: '2026-12-14', status: 'frozen', selection_method: 'physical', reference: 'DLY-20261214',
    freeze_at: '2026-12-14T21:05:00Z', entries: 6, drand_round_at: null, signoffs: [], results: [], voided_reason: null, pool_base_kes: 10_084,
    prize_fund_kes: 8_067, company_share_kes: 2_016, entry_list_hash: 'a'.repeat(64), seed_commit: null, drand_round: null, certificate_hash: null, ...draw,
  },
  manifest: { id: 'm1', draw_id: id, reference: 'DLY-20261214', format: 'pm1', entry_count: 6, first_no: 1, last_no: 6, number_width: 6, hash_alg: 'sha256',
    manifest_hash: 'a'.repeat(64), generator: 'x', frozen_at: '2026-12-14T21:06:00Z', checks: [], verified: false },
  batches: [], session: null,
  checklist: [{ key: 'manifest_frozen', label: 'Entries frozen into the official manifest', done: true }, { key: 'manifest_verified', label: 'Manifest recomputed and verified by an official', done: false }],
  positions: [{ rank: 1, amount_kes: 4034, status: 'open' }, { rank: 2, amount_kes: 2689, status: 'open' }, { rank: 3, amount_kes: 1344, status: 'open' }],
  current_rank: 1, selections: [], exceptions: [], players: 3, remaining_entries: 6, can_complete: false, names: { 'staff:s2': 'Bob' }, ...over,
})

const serve = (st: PhysicalState, posts: { url: URL; body: unknown; key: string | null }[] = []) => (method: string, url: URL, body: unknown) => {
  if (method !== 'GET') { posts.push({ url, body, key: null }); return { status: 200, body: {} } }
  if (url.pathname === `/v1/staff/physical/draws/${id}`) return { status: 200, body: st }
  return { status: 404, body: {} }
}

describe('roles for physical draws (ADR 0060)', () => {
  it('draw officials and auditors open the live draw; nobody is one by being an admin', () => {
    expect(visibleSections(['draw_official']).map((s) => s.path)).toEqual(['/raffle'])
    expect(visibleSections(['auditor']).map((s) => s.path)).toEqual(['/raffle'])
    expect(can(['admin'], 'draw_official')).toBe(false)
    expect(can(['admin'], 'auditor')).toBe(false)
    expect(can(['admin'], 'staff')).toBe(true)
  })

  it('an admin grants draw official alone, with no other role', async () => {
    const user = userEvent.setup()
    const puts: unknown[] = []
    renderSignedIn(<StaffPage />, {
      roles: ['admin'],
      route: (method, _url, body) => {
        if (method === 'PUT') { puts.push(body); return { status: 200, body: {} } }
        return { status: 200, body: { members: [{ id: 'm2', email: 'wanjiru@4draws.co.ke', name: 'Wanjiru', roles: ['staff'], active: true, providers: [], has_password: true, must_change_password: false }] } }
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Change role' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText(/Only the roles ticked below/))
    expect(within(dialog).getByRole('button', { name: 'Save role' })).toBeDisabled()
    await user.click(within(dialog).getByRole('checkbox', { name: /Draw official/ }))
    await user.click(within(dialog).getByRole('button', { name: 'Save role' }))
    await waitFor(() => { expect(puts).toEqual([{ roles: ['draw_official'] }]) })
  })
})

describe('the physical draw panel', () => {
  it('a draw official verifies the manifest; staff only read', async () => {
    const user = userEvent.setup()
    const posts: { url: URL; body: unknown; key: string | null }[] = []
    const { unmount } = renderSignedIn(<PhysicalPanel drawId={id} />, { roles: ['staff'], route: serve(state()) })
    expect(await screen.findByText('DLY-20261214')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Recompute and verify/ })).not.toBeInTheDocument()
    expect(screen.getByText('Not verified yet')).toBeInTheDocument()
    unmount()

    renderSignedIn(<PhysicalPanel drawId={id} />, { roles: ['draw_official'], route: serve(state(), posts) })
    await user.click(await screen.findByRole('button', { name: /Recompute and verify/ }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Recompute and verify' }))
    await waitFor(() => { expect(posts.map((p) => p.url.pathname)).toEqual([`/v1/staff/physical/draws/${id}/manifest/verify`]) })
  })

  it('the official who counted cannot approve the batch; a second one can', async () => {
    const st = state({ batches: [batch({ status: 'reconciled', counted_by: 'staff:s1', counted: 6, missing: 0, damaged: 0, extra: 0, counted_at: '2026-12-15T07:00:00Z' })] })
    const { unmount } = renderSignedIn(<PhysicalPanel drawId={id} />, { roles: ['draw_official'], route: serve(st) })
    expect(await screen.findByRole('button', { name: 'A second official approves it' })).toBeDisabled()
    unmount()
    renderSignedIn(<PhysicalPanel drawId={id} />, { roles: ['draw_official'], route: serve(st), me: { id: 's9' } })
    expect(await screen.findByRole('button', { name: 'Approve the batch' })).toBeEnabled()
  })
})

const pending: Selection = { id: 'x1', seq: 1, entry_no: 3, entry_ref: '000003', outcome: 'winner', rank: 1, amount_kes: 4034, status: 'pending', recorded_by: 'staff:s2', recorded_at: '2026-12-15T08:00:00Z' }
const liveSession = { id: 'ss', draw_id: id, batch_id: 'b1', location: 'Studio', drum_ref: 'DRUM-01', slips_in_drum: 6, prepared_by: 'staff:s2', prepared_at: '2026-12-15T07:30:00Z',
  witnessed_by: 'staff:s1', witnessed_at: '2026-12-15T07:40:00Z', status: 'live' as const, started_at: '2026-12-15T08:00:00Z', events: [] }

describe('the draw room', () => {
  it('records the announced number with its leading zeros and an idempotency key', async () => {
    const user = userEvent.setup()
    const st = state({ session: liveSession, batches: [batch({ status: 'active' })] }, { status: 'signed' })
    const { fetch } = renderSignedIn(<DrawRoomPage drawId={id} />, { roles: ['draw_official'], route: serve(st) })
    const input = await screen.findByLabelText('Number announced for prize 1')
    await user.type(input, '00a1-2')
    expect(input).toHaveValue('0012')
    expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled() // six digits, exactly
    await user.type(input, '47')
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    await waitFor(() => {
      const call = fetch.mock.calls.find(([u, init]) => init?.method === 'POST' && href(u).endsWith('/selections'))
      expect(call?.[1]?.body).toBe(JSON.stringify({ number: '001247' }))
      expect(new Headers(call?.[1]?.headers).get('Idempotency-Key')).toBeTruthy()
    })
  })

  it('the official who recorded a number waits; a second one re-enters it to confirm', async () => {
    const st = state({ session: liveSession, selections: [pending], positions: [{ rank: 1, amount_kes: 4034, status: 'pending', entry_ref: '000003' }] }, { status: 'signed' })
    const { unmount } = renderSignedIn(<DrawRoomPage drawId={id} />, { roles: ['draw_official'], route: serve(st), me: { id: 's2' } })
    expect(await screen.findByText(/A second official re-enters it/)).toBeInTheDocument()
    expect(screen.getByText('Awaiting independent confirmation')).toBeInTheDocument()
    expect(screen.queryByLabelText('Confirm the number on the slip')).not.toBeInTheDocument()
    unmount()

    const user = userEvent.setup()
    const { fetch } = renderSignedIn(<DrawRoomPage drawId={id} />, { roles: ['draw_official'], route: serve(st) })
    await user.type(await screen.findByLabelText('Confirm the number on the slip'), '000003')
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    await waitFor(() => {
      expect(fetch.mock.calls.some(([u, init]) => init?.method === 'POST' && href(u).endsWith('/selections/x1/confirm') && init.body === JSON.stringify({ number: '000003' }))).toBe(true)
    })
  })

  it('a refused number is shown as invalid and nothing is recorded', async () => {
    const user = userEvent.setup()
    const st = state({ session: liveSession }, { status: 'signed' })
    renderSignedIn(<DrawRoomPage drawId={id} />, {
      roles: ['draw_official'],
      route: (method, url) => (method === 'POST' ? problem(422, 'no-such-entry', 'That number is not an entry of this draw') : serve(st)(method, url, undefined)),
    })
    await user.type(await screen.findByLabelText('Number announced for prize 1'), '000099')
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('That number is not an entry of this draw')
  })

  it('watchers see the draw but no controls', async () => {
    renderSignedIn(<DrawRoomPage drawId={id} />, { roles: ['auditor'], route: serve(state({ session: liveSession }, { status: 'signed' })) })
    expect(await screen.findByText(/You are watching/)).toBeInTheDocument()
    expect(screen.queryByLabelText(/Number announced/)).not.toBeInTheDocument()
  })
})

describe('the public display', () => {
  it('shows confirmed numbers only, and nothing about players', async () => {
    const d: DrawDisplay = { reference: 'DLY-20261214', draw_type: 'daily', period_start: '2026-12-14', period_end: '2026-12-14', status: 'signed', session_status: 'live',
      sandbox: true, entries: 6, prize_fund_kes: 8067, current_rank: 2, confirming: true,
      positions: [{ rank: 1, amount_kes: 4034, confirmed: true, entry_ref: '000003' }, { rank: 2, amount_kes: 2689, confirmed: false }] }
    renderSignedIn(<DrawDisplayPage drawId={id} />, { roles: ['auditor'], route: () => ({ status: 200, body: d }) })
    expect(await screen.findByText('000003')).toBeInTheDocument()
    expect(screen.getByText('Confirming the number drawn…')).toBeInTheDocument()
    expect(screen.getByText('PRACTICE DRAW · NOT A REAL RESULT')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })
})

describe('the raffle page with several draws in progress', () => {
  it('lists each one and opens the one the official picks', async () => {
    const user = userEvent.setup()
    const base = { draw_type: 'daily' as const, freeze_at: '', entries: 6, drand_round_at: null, signoffs: [], results: [], voided_reason: null, pool_base_kes: 100,
      prize_fund_kes: 80, company_share_kes: 20, entry_list_hash: 'a'.repeat(64), seed_commit: null, drand_round: null, certificate_hash: null }
    const drand = { ...base, id: 'd-old', period_start: '2026-12-15', period_end: '2026-12-15', status: 'frozen' as const, selection_method: 'drand' as const, reference: 'DLY-20261215', drand_round_at: '2026-12-16T06:00:00Z' }
    const physical = { ...base, id, period_start: '2026-12-16', period_end: '2026-12-16', status: 'signed' as const, selection_method: 'physical' as const, reference: 'DLY-20261216' }
    renderSignedIn(<RafflePage />, {
      roles: ['staff', 'draw_official'],
      route: (_m, url) => {
        if (url.pathname === '/v1/staff/draws') return { status: 200, body: { draws: [physical, drand], next_before: null } }
        if (url.pathname === '/v1/staff/physical/methods') return { status: 200, body: { current: { daily: 'physical', weekly: 'drand', monthly: 'drand', quarterly: 'drand' }, history: [] } }
        if (url.pathname === '/v1/staff/raffle/daily') return { status: 200, body: { draw_type: 'daily', period_start: '2026-12-17', period_end: '2026-12-17', tickets: 0, players: 0, entries: [], jackpot_kes: 0, prizes: [], sandbox: true, selection_method: 'physical' } }
        if (url.pathname === `/v1/staff/physical/draws/${id}`) return { status: 200, body: state({}, { status: 'signed', reference: 'DLY-20261216' }) }
        return { status: 404, body: {} }
      },
    })
    const group = await screen.findByRole('group', { name: 'daily draws in progress' })
    expect(within(group).getByRole('button', { name: /DLY-20261215 · digital · closed/ })).toHaveAttribute('aria-pressed', 'true')
    await user.click(within(group).getByRole('button', { name: /DLY-20261216 · physical · authorised/ }))
    expect(await screen.findByRole('link', { name: /Open the draw room/ })).toHaveAttribute('href', `/raffle/room/${id}`)
  })
})

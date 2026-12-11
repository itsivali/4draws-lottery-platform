import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SplitCalculator } from './components/SplitCalculator'
import { figures, parseWeights, problems, splitByWeights, type SplitInputs } from './split'
import { renderSignedIn } from './test/render'
import type { PoolRule, TicketConfig } from './types'

const each = <T,>(v: T) => ({ daily: v, weekly: v, monthly: v, quarterly: v })

const middle: SplitInputs = {
  price: 50, shares: { daily: 14, weekly: 11, monthly: 8, quarterly: 7 }, charity: 0, maxPerPurchase: 10, maxPerDay: 50,
  payoutBps: each(8000), companyBps: each(2000), weights: each([75, 50, 25]), ticketsPerDay: 1000, costPerTicket: 5, taxPercent: 20,
}

describe('the split model', () => {
  it('splits prize money exactly as the server does', () => {
    // the same cases as internal/draws: floors, then leftover shillings to the largest remainders, ties to the better rank
    expect(splitByWeights(1001, [75, 50, 25])).toEqual([500, 334, 167])
    expect(splitByWeights(1000, [75, 50, 25])).toEqual([500, 333, 167])
    expect(splitByWeights(2, [1, 1, 1])).toEqual([1, 1, 0])
    expect(splitByWeights(9_007_199_254, [3, 2, 1]).reduce((a, b) => a + b, 0)).toBe(9_007_199_254)
  })

  it('adds up the middle ground: 64% back to players, 36% to the company', () => {
    const f = figures(middle)
    expect(f.operator).toBe(10)
    expect(f.returnPercent).toBeCloseTo(64)
    expect(f.takePercent).toBeCloseTo(36)
    expect(f.profit).toBeCloseTo(13) // 10 a ticket + 8 at draws - 5 costs
    const daily = f.draws[0]
    expect(daily).toMatchObject({ tickets: 1000, jackpot: 14_000, toWinners: 11_200, toCompany: 2_800, stays: 0 })
    expect(daily?.prizes.map((p) => [p.gross, p.net])).toEqual([[5600, 4480], [3733, 2986], [1867, 1494]])
  })

  it('adds up the charity split (owner 2026-12-11): company 53.5%, charity 30%, players 16.5%', () => {
    const f = figures({ ...middle, shares: { daily: 5, weekly: 3, monthly: 2, quarterly: 1 }, charity: 15, payoutBps: each(7500), companyBps: each(2500) })
    expect(f.operator).toBe(24)
    expect(f.takePercent).toBeCloseTo(53.5)
    expect(f.charityPercent).toBeCloseTo(30)
    expect(f.returnPercent).toBeCloseTo(16.5)
    expect(f.draws[0]).toMatchObject({ jackpot: 5_000, toWinners: 3_750, toCompany: 1_250 })
    expect(problems({ ...middle, charity: 15 }).join(' ')).toMatch(/jackpots and charity take KES 55 of a KES 50 ticket/)
    expect(problems({ ...middle, charity: -1 }).join(' ')).toMatch(/charity share must be a whole number/)
  })

  it('counts what a draw leaves in the jackpot as paid later at the same ratio', () => {
    const f = figures({ ...middle, payoutBps: each(6000), companyBps: each(1500) })
    expect(f.returnPercent).toBeCloseTo(64) // 40/50 x 60/75
    expect(f.draws[0]?.stays).toBeGreaterThan(0)
  })

  it('names everything the server would refuse', () => {
    expect(problems(middle)).toEqual([])
    expect(problems({ ...middle, shares: { ...middle.shares, daily: 30 } }).join(' ')).toMatch(/jackpots and charity take KES 56 of a KES 50 ticket/)
    expect(problems({ ...middle, payoutBps: { ...middle.payoutBps, weekly: 9000 } }).join(' ')).toMatch(/Weekly draw: winners and company together take 110%/)
    expect(problems({ ...middle, maxPerDay: 5 }).join(' ')).toMatch(/Tickets a day/)
    expect(parseWeights('75, 50, 25')).toEqual([75, 50, 25])
    for (const bad of ['', '75, 0', '1.5', Array(21).fill('1').join(',')]) expect(parseWeights(bad)).toBeNull()
  })
})

const config: TicketConfig = {
  id: 'c1', version: 1, price_kes: 50, daily_kes: 10, weekly_kes: 8, monthly_kes: 6, quarterly_kes: 6, operator_kes: 20, charity_kes: 0, max_per_purchase: 10, max_per_day: 50,
  effective_from: '2026-01-01T00:00:00+03:00', reason: 'placeholder', created_by: 'migration', created_at: '2026-01-01T00:00:00+03:00',
}
const rule = (t: PoolRule['draw_type']): PoolRule => ({
  id: `r-${t}`, draw_type: t, version: 1, payout_bps: 8000, company_bps: 2000, carry_forward_bps: 0, weights: [75, 50, 25],
  effective_from: '2026-01-01T00:00:00+03:00', reason: 'v1', created_by: 'migration', created_at: '2026-01-01T00:00:00+03:00',
})

function server(posts: { url: URL; body: unknown }[]) {
  return (method: string, url: URL, body?: unknown) => {
    if (method === 'POST') { posts.push({ url, body }); return { status: 201, body: { config: { ...config, id: 'c2', version: 2 }, rules: [] } } }
    if (url.pathname === '/v1/staff/config/tickets') return { status: 200, body: { configs: [config] } }
    return { status: 200, body: { rules: (['daily', 'weekly', 'monthly', 'quarterly'] as const).map(rule) } }
  }
}

describe('the split calculator', () => {
  it('starts from what is in force, and an admin saves a new split in one request', async () => {
    const user = userEvent.setup()
    const posts: { url: URL; body: unknown }[] = []
    renderSignedIn(<SplitCalculator />, { roles: ['admin'], route: server(posts) })
    expect(await screen.findByText('48%')).toBeInTheDocument() // the old placeholder returns 48%
    expect(screen.getByRole('button', { name: /Save and apply/ })).toBeDisabled() // nothing changed yet

    await user.click(screen.getByRole('button', { name: 'Middle ground (no charity)' }))
    expect(await screen.findByText('64%')).toBeInTheDocument()
    expect(screen.getAllByText('KES 11,200')).toHaveLength(2) // the daily prize money at 1,000 tickets a day, in the bars and the table

    await user.click(screen.getByRole('button', { name: /Save and apply/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Save this split and apply it?' })
    await user.type(within(dialog).getByRole('textbox', { name: /Reason/ }), 'middle ground for now')
    await user.click(within(dialog).getByRole('button', { name: 'Save and apply' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]?.url.pathname).toBe('/v1/staff/config/split')
    expect(posts[0]?.body).toMatchObject({
      config: { price_kes: 50, daily_kes: 14, weekly_kes: 11, monthly_kes: 8, quarterly_kes: 7, operator_kes: 10, max_per_purchase: 10, max_per_day: 50 },
      rules: [
        { draw_type: 'daily', payout_bps: 8000, company_bps: 2000, weights: [75, 50, 25] },
        { draw_type: 'weekly' }, { draw_type: 'monthly' }, { draw_type: 'quarterly' },
      ],
      reason: 'middle ground for now',
    })
    expect((posts[0]?.body as { config: Record<string, unknown> }).config).not.toHaveProperty('effective_from') // applies now
  })

  it('the charity preset sets KES 15 to charity and sends it with the split', async () => {
    const user = userEvent.setup()
    const posts: { url: URL; body: unknown }[] = []
    renderSignedIn(<SplitCalculator />, { roles: ['admin'], route: server(posts) })
    expect(await screen.findByText('Below the 30% for a public lottery')).toBeInTheDocument() // version 1 gives charity nothing
    await user.click(screen.getByRole('button', { name: 'Company-heavy, 30% charity' }))
    expect(screen.getByRole('textbox', { name: 'Charity' })).toHaveValue('15')
    expect(await screen.findByText('30%')).toBeInTheDocument()
    expect(screen.queryByText('Below the 30% for a public lottery')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Save and apply/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Save this split and apply it?' })
    expect(within(dialog).getByText(/to charity/)).toBeInTheDocument()
    await user.type(within(dialog).getByRole('textbox', { name: /Reason/ }), 'charity share')
    await user.click(within(dialog).getByRole('button', { name: 'Save and apply' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]?.body).toMatchObject({ config: { daily_kes: 5, weekly_kes: 3, monthly_kes: 2, quarterly_kes: 1, operator_kes: 24, charity_kes: 15 } })
  })

  it('a split the server would refuse says why and cannot be saved', async () => {
    const user = userEvent.setup()
    renderSignedIn(<SplitCalculator />, { roles: ['admin'], route: server([]) })
    const daily = await screen.findByRole('textbox', { name: 'Daily jackpot' })
    await user.clear(daily)
    await user.type(daily, '40')
    expect(await screen.findByText(/jackpots and charity take KES 60 of a KES 50 ticket/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Save and apply/ })).toBeDisabled()
  })

  it('staff who are not admins can try figures but not save', async () => {
    renderSignedIn(<SplitCalculator />, { roles: ['staff'], route: server([]) })
    expect(await screen.findByText('48%')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Save and apply/ })).not.toBeInTheDocument()
    expect(screen.getAllByText(/Only an admin can save a split/).length).toBeGreaterThan(0)
  })
})

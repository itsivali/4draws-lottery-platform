import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SplitCalculator } from './components/SplitCalculator'
import { allocate, figures, parseWeights, percentOfPrice, percentsOf, problems, splitByWeights, type SplitInputs } from './split'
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

describe('percentages into whole shillings', () => {
  it('a percentage of the price rounds to the nearest shilling', () => {
    expect([percentOfPrice(50, 22), percentOfPrice(50, 30), percentOfPrice(50, 1), percentOfPrice(100, 22), percentOfPrice(50, 0)]).toEqual([11, 15, 1, 22, 0])
    expect(percentOfPrice(50, -1)).toBeNaN()
    expect(percentOfPrice(Number.NaN, 22)).toBeNaN()
  })

  it('the jackpot money is shared out whole and always adds up to the total', () => {
    expect(allocate(11, { daily: 45, weekly: 27, monthly: 18, quarterly: 10 })).toEqual({ daily: 5, weekly: 3, monthly: 2, quarterly: 1 })
    expect(allocate(40, { daily: 35, weekly: 27.5, monthly: 20, quarterly: 17.5 })).toEqual({ daily: 14, weekly: 11, monthly: 8, quarterly: 7 })
    expect(allocate(22, { daily: 45.45, weekly: 27.27, monthly: 18.18, quarterly: 9.09 })).toEqual({ daily: 10, weekly: 6, monthly: 4, quarterly: 2 })
    for (const total of [0, 1, 7, 13, 99, 1001]) {
      const a = allocate(total, { daily: 45, weekly: 27, monthly: 18, quarterly: 10 })
      expect(a.daily + a.weekly + a.monthly + a.quarterly).toBe(total)
    }
    // shares that do not add up to 100 are proportions
    expect(allocate(10, { daily: 1, weekly: 1, monthly: 0, quarterly: 0 })).toEqual({ daily: 5, weekly: 5, monthly: 0, quarterly: 0 })
    expect(allocate(10, each(0)).daily).toBeNaN()
    expect(allocate(10, { daily: -1, weekly: 1, monthly: 1, quarterly: 1 }).daily).toBeNaN()
  })

  it('a split in shillings reads back as the same split', () => {
    for (const [shares, charity] of [[{ daily: 5, weekly: 3, monthly: 2, quarterly: 1 }, 15], [{ daily: 14, weekly: 11, monthly: 8, quarterly: 7 }, 0], [{ daily: 10, weekly: 8, monthly: 6, quarterly: 6 }, 0]] as const) {
      const p = percentsOf(50, shares, charity)
      expect(allocate(percentOfPrice(50, p.jackpots), p.ratios)).toEqual(shares)
      expect(percentOfPrice(50, p.charity)).toBe(charity)
    }
  })
})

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
    expect(screen.getByRole('textbox', { name: 'Charity' })).toHaveValue('30')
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
    const jackpots = await screen.findByRole('textbox', { name: 'To the jackpots' })
    await user.clear(jackpots)
    await user.type(jackpots, '90')
    const charity = screen.getByRole('textbox', { name: 'Charity' })
    await user.clear(charity)
    await user.type(charity, '30')
    expect(await screen.findByText(/jackpots and charity take KES 60 of a KES 50 ticket/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Save and apply/ })).toBeDisabled()
  })

  it('the official types percentages and sees the shillings each jackpot gets', async () => {
    const user = userEvent.setup()
    const posts: { url: URL; body: unknown }[] = []
    renderSignedIn(<SplitCalculator />, { roles: ['admin'], route: server(posts) })
    const jackpots = await screen.findByRole('textbox', { name: 'To the jackpots' })
    await user.clear(jackpots)
    await user.type(jackpots, '22')
    for (const [name, v] of [['Daily jackpot', '45'], ['Weekly jackpot', '27'], ['Monthly jackpot', '18'], ['Quarterly jackpot', '10']] as const) {
      const f = screen.getByRole('textbox', { name })
      await user.clear(f)
      await user.type(f, v)
    }
    const charity = screen.getByRole('textbox', { name: 'Charity' })
    await user.clear(charity)
    await user.type(charity, '30')
    expect(screen.getByText('KES 11')).toBeInTheDocument() // 22% of KES 50
    for (const k of ['KES 5 a ticket', 'KES 3 a ticket', 'KES 2 a ticket', 'KES 1 a ticket']) expect(screen.getByText(k)).toBeInTheDocument()
    expect(screen.getByText('KES 24')).toBeInTheDocument() // the company keeps the rest

    // a new price recalculates every amount
    const price = screen.getByRole('textbox', { name: 'Ticket price' })
    await user.clear(price)
    await user.type(price, '100')
    expect(screen.getByText('KES 22')).toBeInTheDocument()
    for (const k of ['KES 10 a ticket', 'KES 6 a ticket', 'KES 4 a ticket', 'KES 2 a ticket']) expect(screen.getByText(k)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /Save and apply/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Save this split and apply it?' })
    await user.type(within(dialog).getByRole('textbox', { name: /Reason/ }), 'by percentages')
    await user.click(within(dialog).getByRole('button', { name: 'Save and apply' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]?.body).toMatchObject({ config: { price_kes: 100, daily_kes: 10, weekly_kes: 6, monthly_kes: 4, quarterly_kes: 2, charity_kes: 30, operator_kes: 48 } })
  }, 60_000) // it types into nine fields

  it('staff who are not admins can try figures but not save', async () => {
    renderSignedIn(<SplitCalculator />, { roles: ['staff'], route: server([]) })
    expect(await screen.findByText('48%')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Save and apply/ })).not.toBeInTheDocument()
    expect(screen.getAllByText(/Only an admin can save a split/).length).toBeGreaterThan(0)
  })
})

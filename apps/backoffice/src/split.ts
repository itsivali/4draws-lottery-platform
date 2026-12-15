import type { Pool } from './types'

/** The draw types in their fixed order, with how many days a period covers on average and how many draws a year. */
export const drawTypes: { pool: Pool; name: string; days: number; perYear: number }[] = [
  { pool: 'daily', name: 'Daily', days: 1, perYear: 365.25 },
  { pool: 'weekly', name: 'Weekly', days: 7, perYear: 365.25 / 7 },
  { pool: 'monthly', name: 'Monthly', days: 365.25 / 12, perYear: 12 },
  { pool: 'quarterly', name: 'Quarterly', days: 365.25 / 4, perYear: 4 },
]

export const MAX_WEIGHT = 1_000_000
export const MAX_RANKS = 20

/** A whole split as the calculator edits it: what is saved, plus the assumptions that only feed the figures. */
export interface SplitInputs {
  price: number
  shares: Record<Pool, number>
  /** KES of each ticket set aside for charity (ADR 0058) */
  charity: number
  maxPerPurchase: number
  maxPerDay: number
  payoutBps: Record<Pool, number>
  companyBps: Record<Pool, number>
  weights: Record<Pool, number[]>
  // assumptions: they change nothing on the platform
  ticketsPerDay: number
  costPerTicket: number
  taxPercent: number
}

export interface DrawFigures {
  pool: Pool
  name: string
  tickets: number
  jackpot: number
  toWinners: number
  toCompany: number
  stays: number
  prizes: { rank: number; gross: number; net: number }[]
}

export interface SplitFigures {
  operator: number
  charityPercent: number
  toPlayers: number
  drawCut: number
  profit: number
  returnPercent: number
  takePercent: number
  ticketsPerYear: number
  draws: DrawFigures[]
}

/**
 * The server's split of a prize fund (internal/draws SplitByWeights): every rank gets its floor share, then the
 * shillings left over go one each to the largest remainders, ties to the better rank. Exact for any fund the ledger
 * can hold.
 */
export function splitByWeights(total: number, weights: number[]): number[] {
  const T = BigInt(total)
  const sum = weights.reduce((a, w) => a + BigInt(w), 0n)
  const parts = weights.map((w) => (T * BigInt(w)) / sum)
  const rems = weights.map((w) => (T * BigInt(w)) % sum)
  let left = T - parts.reduce((a, p) => a + p, 0n)
  for (; left > 0n; left--) {
    let best = 0
    rems.forEach((r, i) => { if (r > (rems[best] ?? -1n)) best = i })
    parts[best] = (parts[best] ?? 0n) + 1n
    rems[best] = -1n
  }
  return parts.map(Number)
}

/** Tax withheld rounded half up, as the platform's tax rules do. */
const withheld = (amount: number, percent: number) => Math.floor((amount * percent) / 100 + 0.5)

/** Reads "75, 50, 25" as weights, or null when it is not 1 to 20 whole numbers from 1 to 1,000,000. */
export function parseWeights(text: string): number[] | null {
  const bits = text.split(/[\s,]+/).filter(Boolean)
  if (bits.length < 1 || bits.length > MAX_RANKS) return null
  const ws = bits.map(Number)
  return ws.every((w) => Number.isInteger(w) && w >= 1 && w <= MAX_WEIGHT) ? ws : null
}

/** What stops a split from being saved, in words; empty when the server would take it. */
export function problems(s: SplitInputs): string[] {
  const out: string[] = []
  if (!Number.isInteger(s.price) || s.price < 1) out.push('The ticket price must be a whole number of shillings, at least 1.')
  let sum = 0
  for (const d of drawTypes) {
    const v = s.shares[d.pool]
    if (!Number.isInteger(v) || v < 0) out.push(`The ${d.name.toLowerCase()} jackpot's share must be a whole number of shillings, 0 or more.`)
    else sum += v
    const p = s.payoutBps[d.pool], c = s.companyBps[d.pool]
    if (!Number.isInteger(p) || !Number.isInteger(c) || p < 0 || c < 0) out.push(`${d.name} draw: the shares must be 0% or more, to two decimal places.`)
    else if (p + c > 10_000) out.push(`${d.name} draw: winners and company together take ${(p + c) / 100}%; they can take at most 100%.`)
    else if (p + c === 0) out.push(`${d.name} draw: with nothing to winners or the company the jackpot would only grow.`)
    if (s.weights[d.pool].length === 0) out.push(`${d.name} draw: prize weights must be 1 to 20 whole numbers from 1 to 1,000,000, first prize first.`)
  }
  if (!Number.isInteger(s.charity) || s.charity < 0) out.push('The charity share must be a whole number of shillings, 0 or more.')
  else sum += s.charity
  if (Number.isInteger(s.price) && s.price >= 1 && sum > s.price) out.push(`The jackpots and charity take KES ${sum} of a KES ${s.price} ticket. Lower a share or raise the price.`)
  if (!Number.isInteger(s.maxPerPurchase) || s.maxPerPurchase < 1 || s.maxPerPurchase > 100) out.push('Tickets in one purchase must be 1 to 100.')
  if (!Number.isInteger(s.maxPerDay) || s.maxPerDay > 1000 || s.maxPerDay < s.maxPerPurchase) out.push('Tickets a day must be at least the most in one purchase, and at most 1,000.')
  return out
}

/** What a split adds up to, for a steady number of tickets a day once the jackpots have settled. */
export function figures(s: SplitInputs): SplitFigures {
  const poolSum = drawTypes.reduce((a, d) => a + s.shares[d.pool], 0)
  const operator = s.price - poolSum - s.charity
  let toPlayers = 0
  let drawCut = 0
  const draws = drawTypes.map((d) => {
    const pay = s.payoutBps[d.pool], comp = s.companyBps[d.pool]
    const taken = (pay + comp) / 10_000
    const share = s.shares[d.pool]
    // what neither winners nor company take stays in the jackpot, so over time it is paid out at the same ratio
    toPlayers += (share * pay) / 10_000 / taken
    drawCut += (share * comp) / 10_000 / taken
    const tickets = s.ticketsPerDay * d.days
    const jackpot = Math.round((share * tickets) / taken) // the settled jackpot at the close of a draw
    const toWinners = Math.floor((jackpot * pay) / 10_000)
    const toCompany = Math.floor((jackpot * comp) / 10_000)
    const prizes = splitByWeights(toWinners, s.weights[d.pool])
      .map((gross, i) => ({ rank: i + 1, gross, net: gross - withheld(gross, s.taxPercent) }))
      .filter((p) => p.gross > 0)
    return { pool: d.pool, name: d.name, tickets, jackpot, toWinners, toCompany, stays: jackpot - toWinners - toCompany, prizes }
  })
  return {
    operator, charityPercent: (s.charity / s.price) * 100, toPlayers, drawCut,
    profit: operator + drawCut - s.costPerTicket,
    returnPercent: (toPlayers / s.price) * 100,
    takePercent: ((operator + drawCut) / s.price) * 100,
    ticketsPerYear: s.ticketsPerDay * 365.25,
    draws,
  }
}

/** Starting points for the shares (KES of a KES 50 ticket). */
export const presets: { id: string; label: string; shares: Record<Pool, number>; charity: number }[] = [
  { id: 'charity', label: 'Company-heavy, 30% charity', shares: { daily: 5, weekly: 3, monthly: 2, quarterly: 1 }, charity: 15 },
  { id: 'middle', label: 'Middle ground (no charity)', shares: { daily: 14, weekly: 11, monthly: 8, quarterly: 7 }, charity: 0 },
  { id: 'placeholder', label: 'Old placeholder (no charity)', shares: { daily: 10, weekly: 8, monthly: 6, quarterly: 6 }, charity: 0 },
]

/** Starting points for the prize weights. */
export const shapes: { id: string; label: string; weights: Record<Pool, number[]> }[] = [
  { id: 'same', label: '75 / 50 / 25 everywhere', weights: { daily: [75, 50, 25], weekly: [75, 50, 25], monthly: [75, 50, 25], quarterly: [75, 50, 25] } },
  { id: 'graded', label: 'Flatter daily, top-heavy quarterly', weights: { daily: [40, 25, 15, 10, 10], weekly: [55, 30, 15], monthly: [55, 30, 15], quarterly: [60, 25, 15] } },
]

/** A percentage of the price in whole shillings, rounded to the nearest (NaN when either is not usable). */
export function percentOfPrice(price: number, percent: number): number {
  if (!Number.isInteger(price) || price < 1 || !Number.isFinite(percent) || percent < 0) return Number.NaN
  return Math.round((price * percent) / 100 + 1e-9)
}

/**
 * Shares out a whole number of shillings between the four jackpots in proportion to their shares (any positive
 * numbers; they need not add up to 100). Each gets the whole shillings of its part and the shillings left over go to
 * the largest remainders, so the four always add up to exactly the total. NaN everywhere when it cannot be done.
 */
export function allocate(total: number, ratios: Record<Pool, number>): Record<Pool, number> {
  const bad = Object.fromEntries(drawTypes.map((d) => [d.pool, Number.NaN])) as Record<Pool, number>
  const rs = drawTypes.map((d) => ratios[d.pool])
  const sum = rs.reduce((a, r) => a + r, 0)
  if (!Number.isInteger(total) || total < 0 || rs.some((r) => !Number.isFinite(r) || r < 0) || !(sum > 0)) return bad
  const parts = rs.map((r, i) => {
    const exact = (total * r) / sum
    const whole = Math.floor(exact + 1e-9)
    return { i, whole, rem: exact - whole }
  })
  let left = total - parts.reduce((a, p) => a + p.whole, 0)
  // the leftover shillings go to the largest remainders, ties to the earlier (more frequent) draw
  for (const p of [...parts].sort((a, b) => b.rem - a.rem || a.i - b.i)) {
    if (left <= 0) break
    p.whole += 1
    left -= 1
  }
  return Object.fromEntries(drawTypes.map((d, i) => [d.pool, parts[i]?.whole ?? Number.NaN])) as Record<Pool, number>
}

/** The calculator's percentages for a split given in shillings: to the jackpots and to charity (of the price), and
 *  each jackpot's share of the jackpot money. Rounded to two decimal places. */
export function percentsOf(price: number, shares: Record<Pool, number>, charity: number): { jackpots: number; charity: number; ratios: Record<Pool, number> } {
  const r2 = (n: number) => Math.round(n * 100) / 100
  const total = drawTypes.reduce((a, d) => a + shares[d.pool], 0)
  const ratios = Object.fromEntries(drawTypes.map((d) => [d.pool, total > 0 ? r2((shares[d.pool] / total) * 100) : defaultRatios[d.pool]])) as Record<Pool, number>
  return { jackpots: price > 0 ? r2((total / price) * 100) : 0, charity: price > 0 ? r2((charity / price) * 100) : 0, ratios }
}

/** How the jackpot money is shared when none is given yet: the more often a draw, the larger its part. */
export const defaultRatios: Record<Pool, number> = { daily: 45, weekly: 27, monthly: 18, quarterly: 10 }

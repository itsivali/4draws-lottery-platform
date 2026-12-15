import { Calculator, RotateCcw, Save } from 'lucide-react'
import { useId, useMemo, useState, type ReactNode } from 'react'
import { useSession } from '../context'
import { eat, kes } from '../format'
import { useLoad } from '../hooks'
import { can } from '../roles'
import { allocate, drawTypes, figures, parseWeights, percentOfPrice, percentsOf, presets, problems, shapes, type SplitInputs } from '../split'
import type { Pool, PoolRule, TicketConfig } from '../types'
import { useConfirmedAction } from './useConfirmedAction'
import { Loaded, Pill } from './ui'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'

/** The form's own text, so a half-typed number never jumps. */
type Draft = Record<string, string>

const ASSUMPTIONS_STORAGE = '4draws-split-assumptions'
const poolColor: Record<Pool, string> = { daily: 'bg-primary', weekly: 'bg-violet-400', monthly: 'bg-teal-500', quarterly: 'bg-amber-400' }

/** The version in force now: the newest that has started (a later one may be scheduled). */
function inForce<T extends { effective_from: string }>(list: T[]): T | undefined {
  const now = Date.now()
  return list.find((v) => Date.parse(v.effective_from) <= now) ?? list[list.length - 1]
}

function loadAssumptions(): Draft {
  try {
    const raw = localStorage.getItem(ASSUMPTIONS_STORAGE)
    const v: unknown = raw ? JSON.parse(raw) : null
    if (v && typeof v === 'object') return v as Draft
  } catch { /* storage unavailable */ }
  return {}
}

/** The percentage fields for a split given in shillings (the version in force, or a preset). */
function percentDraft(price: number, shares: Record<Pool, number>, charity: number): Draft {
  const p = percentsOf(price, shares, charity)
  return {
    jackpotPercent: String(p.jackpots), charityPercent: String(p.charity),
    ...Object.fromEntries(drawTypes.map((t) => [`ratio-${t.pool}`, String(p.ratios[t.pool])])),
  }
}

function draftFrom(c: TicketConfig, rules: Record<Pool, PoolRule>): Draft {
  const shares = Object.fromEntries(drawTypes.map((t) => [t.pool, c[`${t.pool}_kes`]])) as Record<Pool, number>
  const d: Draft = {
    price: String(c.price_kes), maxPerPurchase: String(c.max_per_purchase), maxPerDay: String(c.max_per_day),
    ...percentDraft(c.price_kes, shares, c.charity_kes),
    ticketsPerDay: '1000', costPerTicket: '5', taxPercent: '20', ...loadAssumptions(),
  }
  for (const t of drawTypes) {
    d[`payout-${t.pool}`] = String(rules[t.pool].payout_bps / 100)
    d[`company-${t.pool}`] = String(rules[t.pool].company_bps / 100)
    d[`weights-${t.pool}`] = rules[t.pool].weights.join(', ')
  }
  return d
}

const num = (s: string | undefined) => (s === undefined || s.trim() === '' ? Number.NaN : Number(s))
const bpsOf = (s: string | undefined) => {
  const n = num(s)
  const b = Math.round(n * 100)
  return Number.isFinite(n) && Math.abs(n * 100 - b) < 1e-6 ? b : Number.NaN
}

function inputsOf(d: Draft): SplitInputs {
  const per = <T,>(f: (p: Pool) => T) => Object.fromEntries(drawTypes.map((t) => [t.pool, f(t.pool)])) as Record<Pool, T>
  // the official gives percentages; the shillings follow from the price, the jackpots' part always shared out whole
  const price = num(d.price)
  return {
    price,
    shares: allocate(percentOfPrice(price, num(d.jackpotPercent)), per((p) => num(d[`ratio-${p}`]))),
    charity: percentOfPrice(price, num(d.charityPercent)),
    maxPerPurchase: num(d.maxPerPurchase),
    maxPerDay: num(d.maxPerDay),
    payoutBps: per((p) => bpsOf(d[`payout-${p}`])),
    companyBps: per((p) => bpsOf(d[`company-${p}`])),
    weights: per((p) => parseWeights(d[`weights-${p}`] ?? '') ?? []),
    ticketsPerDay: Math.max(0, num(d.ticketsPerDay) || 0),
    costPerTicket: Math.max(0, num(d.costPerTicket) || 0),
    taxPercent: Math.min(100, Math.max(0, num(d.taxPercent) || 0)),
  }
}

const pct = (n: number) => `${(Math.round(n * 10) / 10).toLocaleString('en-KE')}%`
const kesExact = (n: number) => `KES ${(Math.round(n * 100) / 100).toLocaleString('en-KE', { maximumFractionDigits: 2 })}`
const big = (n: number) => (Math.abs(n) >= 1e6 ? `KES ${(n / 1e6).toFixed(2)}m` : kes(Math.round(n)))
const ordinal = (n: number) => `${n}${n % 100 >= 11 && n % 100 <= 13 ? 'th' : ({ 1: 'st', 2: 'nd', 3: 'rd' } as Record<number, string>)[n % 10] ?? 'th'}`

function Field({ id, label, unit, prefix, value, onChange, hint, invalid }: {
  id: string; label: string; unit?: string; prefix?: string; value: string; onChange: (v: string) => void; hint?: ReactNode; invalid?: boolean
}) {
  return (
    <div className="grid gap-1">
      <label htmlFor={id} className="text-sm font-medium">{label}</label>
      <div className="relative">
        {prefix ? <span className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">{prefix}</span> : null}
        <Input id={id} inputMode="decimal" value={value} aria-invalid={invalid || undefined} onChange={(e) => { onChange(e.target.value) }}
          className={`h-10 text-right tabular-nums ${prefix ? 'pl-11' : ''} ${unit ? 'pr-9' : ''}`} />
        {unit ? <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">{unit}</span> : null}
      </div>
      {hint ? <p className="m-0 text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  )
}

function Tile({ label, value, note, lead = false }: { label: string; value: string; note: ReactNode; lead?: boolean }) {
  return (
    <div className={`grid gap-1 rounded-2xl border p-4 ${lead ? 'border-primary bg-primary text-primary-foreground' : 'bg-card'}`}>
      <span className={`text-xs font-semibold uppercase tracking-wider ${lead ? 'text-primary-foreground/80' : 'text-muted-foreground'}`}>{label}</span>
      <span className="font-display text-2xl font-bold tabular-nums">{value}</span>
      <span className={`text-xs ${lead ? 'text-primary-foreground/80' : 'text-muted-foreground'}`}>{note}</span>
    </div>
  )
}

/**
 * Try a ticket split, draw shares and prize weights, see what they add up to, and (admins) save them so they take
 * effect: one request writes the new ticket configuration and all four pool rules together (ADR 0043).
 */
export function SplitCalculator() {
  const { api } = useSession()
  const configs = useLoad((signal) => api.get<{ configs: TicketConfig[] }>('/v1/staff/config/tickets', undefined, { signal }))
  const rules = useLoad((signal) => api.get<{ rules: PoolRule[] }>('/v1/staff/config/pools', undefined, { signal }))
  const reload = () => { configs.reload(); rules.reload() }
  return (
    <Loaded load={configs} what="the ticket configuration">
      {({ configs: cs }) => (
        <Loaded load={rules} what="the pool rules">
          {({ rules: rs }) => {
            const config = inForce(cs)
            const byType = Object.fromEntries(drawTypes.map((t) => [t.pool, inForce(rs.filter((r) => r.draw_type === t.pool))])) as Record<Pool, PoolRule | undefined>
            if (!config || drawTypes.some((t) => !byType[t.pool])) return <p className="text-muted-foreground">There is no split in force yet.</p>
            const current = byType as Record<Pool, PoolRule>
            const scheduled = cs.find((c) => Date.parse(c.effective_from) > Date.now())
            // a new key when the versions in force change, so a save starts the form again from what was saved
            return <Form key={[config.id, ...drawTypes.map((t) => current[t.pool].id)].join()} config={config} rules={current} scheduled={scheduled} onSaved={reload} />
          }}
        </Loaded>
      )}
    </Loaded>
  )
}

function Form({ config, rules, scheduled, onSaved }: { config: TicketConfig; rules: Record<Pool, PoolRule>; scheduled: TicketConfig | undefined; onSaved: () => void }) {
  const { api, me } = useSession()
  const uid = useId()
  const admin = can(me.roles, 'admin')
  const initial = useMemo(() => draftFrom(config, rules), [config, rules])
  const [draft, setDraft] = useState<Draft>(initial)
  const { ask, busy, view } = useConfirmedAction(onSaved)
  const set = (k: string) => (v: string) => {
    setDraft((d) => {
      const next = { ...d, [k]: v }
      if (['ticketsPerDay', 'costPerTicket', 'taxPercent'].includes(k)) {
        try { localStorage.setItem(ASSUMPTIONS_STORAGE, JSON.stringify({ ticketsPerDay: next.ticketsPerDay, costPerTicket: next.costPerTicket, taxPercent: next.taxPercent })) } catch { /* not kept */ }
      }
      return next
    })
  }
  const s = inputsOf(draft)
  const errs = problems(s)
  const weightsBad = (p: Pool) => parseWeights(draft[`weights-${p}`] ?? '') === null
  const f = errs.length === 0 ? figures(s) : null

  // what differs from the versions in force (assumptions don't count: they are never saved as configuration)
  const changes: string[] = []
  if (s.price !== config.price_kes) changes.push(`price KES ${config.price_kes} → ${s.price}`)
  for (const t of drawTypes) {
    if (s.shares[t.pool] !== config[`${t.pool}_kes`]) changes.push(`${t.name.toLowerCase()} share KES ${config[`${t.pool}_kes`]} → ${s.shares[t.pool]}`)
    const r = rules[t.pool]
    if (s.payoutBps[t.pool] !== r.payout_bps || s.companyBps[t.pool] !== r.company_bps) changes.push(`${t.name.toLowerCase()} draw ${r.payout_bps / 100}/${r.company_bps / 100}% → ${s.payoutBps[t.pool] / 100}/${s.companyBps[t.pool] / 100}%`)
    if (s.weights[t.pool].join(',') !== r.weights.join(',')) changes.push(`${t.name.toLowerCase()} weights ${r.weights.join('/')} → ${s.weights[t.pool].join('/')}`)
  }
  if (s.charity !== config.charity_kes) changes.push(`charity KES ${config.charity_kes} → ${s.charity}`)
  if (s.maxPerPurchase !== config.max_per_purchase || s.maxPerDay !== config.max_per_day) changes.push(`limits ${config.max_per_purchase}/${config.max_per_day} → ${s.maxPerPurchase}/${s.maxPerDay}`)

  const save = () => {
    if (!f) return
    ask({
      title: 'Save this split and apply it?',
      body: (
        <div className="grid gap-2 text-sm">
          <p className="m-0">New tickets use this split from the moment it takes effect; tickets already sold keep the split they were bought under. Every draw whose entries close after that uses the new draw shares and prize weights, including draws open now.</p>
          <p className="m-0">Returned to players <strong>{pct(f.returnPercent)}</strong>, to charity <strong>{pct(f.charityPercent)}</strong>, company take <strong>{pct(f.takePercent)}</strong>. The ticket split and all four draw rules are saved together: either all take effect or none do.</p>
          <p className="m-0 text-muted-foreground">Changes: {changes.join('; ')}.</p>
        </div>
      ),
      fields: [
        { name: 'reason', label: 'Reason', required: true, help: 'Kept with the new versions and in the audit trail.' },
        { name: 'effective_from', label: 'Takes effect (optional)', help: 'Leave empty to apply now, or give a later time as YYYY-MM-DD HH:MM, Nairobi time.' },
      ],
      validate: (v) => (v.effective_from?.trim() && !/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/.test(v.effective_from.trim()) ? 'Write when it takes effect as YYYY-MM-DD HH:MM, or leave it empty.' : null),
      confirmLabel: 'Save and apply',
      success: 'The split was saved and takes effect as shown under Configuration.',
      act: (v) => {
        const from = v.effective_from?.trim()
        return api.post('/v1/staff/config/split', {
          config: {
            price_kes: s.price, daily_kes: s.shares.daily, weekly_kes: s.shares.weekly, monthly_kes: s.shares.monthly, quarterly_kes: s.shares.quarterly,
            operator_kes: f.operator, charity_kes: s.charity, max_per_purchase: s.maxPerPurchase, max_per_day: s.maxPerDay,
            ...(from ? { effective_from: `${from.replace(' ', 'T')}:00+03:00` } : {}),
          },
          rules: drawTypes.map((t) => ({ draw_type: t.pool, payout_bps: s.payoutBps[t.pool], company_bps: s.companyBps[t.pool], weights: s.weights[t.pool] })),
          assumptions: { tickets_per_day: s.ticketsPerDay, cost_per_ticket_kes: s.costPerTicket, tax_percent: s.taxPercent, return_to_players_percent: Math.round(f.returnPercent * 10) / 10, charity_percent: Math.round(f.charityPercent * 10) / 10 },
          reason: v.reason,
        })
      },
    })
  }

  const jackpotKes = percentOfPrice(s.price, num(draft.jackpotPercent))
  const ratioSum = drawTypes.reduce((a, t) => a + num(draft[`ratio-${t.pool}`]), 0)
  // when rounding to whole shillings moves the share, say what it really is
  const actual = (kesAmount: number, typed: string | undefined) => {
    const real = (kesAmount / (s.price || 1)) * 100
    return Math.abs(real - num(typed)) > 0.005 ? ` (${pct(real)} after rounding)` : ''
  }
  const charity = Number.isInteger(s.charity) ? s.charity : 0
  const operator = Number.isInteger(s.price) ? s.price - charity - drawTypes.reduce((a, t) => a + (Number.isInteger(s.shares[t.pool]) ? s.shares[t.pool] : 0), 0) : Number.NaN
  const matches = (shares: Record<Pool, number>, c: number) => s.charity === c && drawTypes.every((t) => s.shares[t.pool] === shares[t.pool])
  const shapeMatches = (w: Record<Pool, number[]>) => drawTypes.every((t) => s.weights[t.pool].join(',') === w[t.pool].join(','))
  const maxFund = f ? Math.max(1, ...f.draws.map((d) => d.toWinners)) : 1

  return (
    <div className="grid gap-6">
      {view}
      <Alert>
        <Calculator />
        <AlertTitle>Split calculator</AlertTitle>
        <AlertDescription>
          Starts from the split in force: version {config.version} from {eat(config.effective_from)}.
          {scheduled ? ` Version ${scheduled.version} is already scheduled from ${eat(scheduled.effective_from)}.` : ''}
          {' '}Tickets a day, running costs and tax only feed the figures; they are kept in this browser and with the saved version’s audit record.
          {admin ? '' : ' Only an admin can save a split.'}
        </AlertDescription>
      </Alert>

      <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Start from">
        <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Start from</span>
        {presets.map((p) => (
          <Button key={p.id} type="button" size="sm" variant={matches(p.shares, p.charity) ? 'default' : 'outline'} aria-pressed={matches(p.shares, p.charity)}
            onClick={() => { setDraft((d) => ({ ...d, price: '50', ...percentDraft(50, p.shares, p.charity) })) }}>{p.label}</Button>
        ))}
        <span className="ml-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">Prizes</span>
        {shapes.map((p) => (
          <Button key={p.id} type="button" size="sm" variant={shapeMatches(p.weights) ? 'default' : 'outline'} aria-pressed={shapeMatches(p.weights)}
            onClick={() => { setDraft((d) => ({ ...d, ...Object.fromEntries(drawTypes.map((t) => [`weights-${t.pool}`, p.weights[t.pool].join(', ')])) })) }}>{p.label}</Button>
        ))}
        <Button type="button" size="sm" variant="ghost" disabled={changes.length === 0} onClick={() => { setDraft(initial) }}><RotateCcw /> What’s in force</Button>
      </div>

      <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,400px)_minmax(0,1fr)]">
        <div className="grid gap-4">
          <Card className="shadow-card">
            <CardHeader className="pb-2"><CardTitle className="text-base">Where each ticket goes</CardTitle><CardDescription>Give percentages; the shillings are worked out from the price, rounded to whole shillings. What the jackpots and charity don’t take is the company’s.</CardDescription></CardHeader>
            <CardContent className="grid gap-3">
              <Field id={`${uid}-price`} label="Ticket price" prefix="KES" value={draft.price ?? ''} onChange={set('price')} invalid={!Number.isInteger(s.price) || s.price < 1} />
              <div className="flex h-3 overflow-hidden rounded-full bg-muted" aria-hidden="true">
                {drawTypes.map((t) => <div key={t.pool} className={poolColor[t.pool]} style={{ width: `${Math.max(0, (s.shares[t.pool] || 0) / (s.price || 1) * 100)}%` }} />)}
                <div className="bg-rose-400" style={{ width: `${Math.max(0, charity / (s.price || 1) * 100)}%` }} />
                <div className="bg-muted-foreground/40" style={{ width: `${Math.max(0, operator / (s.price || 1) * 100)}%` }} />
              </div>
              <Field id={`${uid}-jackpots`} label="To the jackpots" unit="%" value={draft.jackpotPercent ?? ''} onChange={set('jackpotPercent')}
                invalid={!Number.isInteger(jackpotKes) || operator < 0}
                hint={Number.isInteger(jackpotKes) ? <>= <strong>KES {jackpotKes}</strong> of every ticket{actual(jackpotKes, draft.jackpotPercent)}, shared between the four jackpots:</> : 'A percentage of the ticket price, 0 or more.'} />
              <div className="grid grid-cols-2 gap-3">
                {drawTypes.map((t) => (
                  <Field key={t.pool} id={`${uid}-ratio-${t.pool}`} label={`${t.name} jackpot`} unit="%" value={draft[`ratio-${t.pool}`] ?? ''} onChange={set(`ratio-${t.pool}`)}
                    invalid={!Number.isInteger(s.shares[t.pool]) || operator < 0}
                    hint={Number.isInteger(s.shares[t.pool]) ? <>KES {s.shares[t.pool]} a ticket</> : '—'} />
                ))}
              </div>
              {Number.isFinite(ratioSum) && Math.abs(ratioSum - 100) > 0.05 ? (
                <p className="m-0 text-xs text-muted-foreground">The four add up to {Math.round(ratioSum * 100) / 100}%; the jackpot money is shared in those proportions.</p>
              ) : null}
              <Field id={`${uid}-charity`} label="Charity" unit="%" value={draft.charityPercent ?? ''} onChange={set('charityPercent')}
                invalid={!Number.isInteger(s.charity) || operator < 0}
                hint={<>{Number.isInteger(s.charity) ? <>= <strong>KES {s.charity}</strong> of every ticket{actual(s.charity, draft.charityPercent)}. </> : null}A public lottery owes 30–45% of its gross proceeds to charity (LN 112 reg 27).</>} />
              <div className="flex items-center justify-between border-t border-dashed pt-3 text-sm">
                <span>Company, per ticket</span>
                <output className={`font-semibold tabular-nums ${operator < 0 ? 'text-destructive' : ''}`} htmlFor={`${uid}-price`}>{Number.isFinite(operator) ? `KES ${operator}` : '—'}</output>
              </div>
              <div className="grid grid-cols-2 gap-3">
                <Field id={`${uid}-mpp`} label="Most in one purchase" unit="tickets" value={draft.maxPerPurchase ?? ''} onChange={set('maxPerPurchase')} invalid={!Number.isInteger(s.maxPerPurchase) || s.maxPerPurchase < 1 || s.maxPerPurchase > 100} />
                <Field id={`${uid}-mpd`} label="Most a day" unit="tickets" value={draft.maxPerDay ?? ''} onChange={set('maxPerDay')} invalid={!Number.isInteger(s.maxPerDay) || s.maxPerDay < s.maxPerPurchase || s.maxPerDay > 1000} />
              </div>
            </CardContent>
          </Card>

          <Card className="shadow-card">
            <CardHeader className="pb-2"><CardTitle className="text-base">At each draw</CardTitle><CardDescription>Shares of the jackpot; anything left stays in it. Weights are relative prize sizes, first prize first.</CardDescription></CardHeader>
            <CardContent className="grid gap-3">
              {drawTypes.map((t) => (
                <fieldset key={t.pool} className="m-0 grid gap-2 rounded-xl bg-muted/60 p-3">
                  <legend className="sr-only">{t.name} draw</legend>
                  <div className="flex items-center gap-2 text-sm font-semibold" aria-hidden="true"><span className={`size-2.5 rounded-sm ${poolColor[t.pool]}`} />{t.name} draw</div>
                  <div className="grid grid-cols-2 gap-2">
                    <Field id={`${uid}-pay-${t.pool}`} label="To winners" unit="%" value={draft[`payout-${t.pool}`] ?? ''} onChange={set(`payout-${t.pool}`)} invalid={!Number.isInteger(s.payoutBps[t.pool]) || s.payoutBps[t.pool] + s.companyBps[t.pool] > 10_000} />
                    <Field id={`${uid}-comp-${t.pool}`} label="To company" unit="%" value={draft[`company-${t.pool}`] ?? ''} onChange={set(`company-${t.pool}`)} invalid={!Number.isInteger(s.companyBps[t.pool]) || s.payoutBps[t.pool] + s.companyBps[t.pool] > 10_000} />
                  </div>
                  <div className="grid gap-1">
                    <label htmlFor={`${uid}-w-${t.pool}`} className="text-sm font-medium">{t.name} prize weights</label>
                    <Input id={`${uid}-w-${t.pool}`} value={draft[`weights-${t.pool}`] ?? ''} aria-invalid={weightsBad(t.pool) || undefined} onChange={(e) => { set(`weights-${t.pool}`)(e.target.value) }} className="h-10 font-mono" spellCheck={false} />
                  </div>
                </fieldset>
              ))}
            </CardContent>
          </Card>

          <Card className="shadow-card">
            <CardHeader className="pb-2"><CardTitle className="text-base">Assumptions</CardTitle><CardDescription>For the figures only; never saved as configuration.</CardDescription></CardHeader>
            <CardContent className="grid grid-cols-3 gap-3">
              <Field id={`${uid}-tpd`} label="Tickets a day" value={draft.ticketsPerDay ?? ''} onChange={set('ticketsPerDay')} />
              <Field id={`${uid}-cost`} label="Costs per ticket" prefix="KES" value={draft.costPerTicket ?? ''} onChange={set('costPerTicket')} />
              <Field id={`${uid}-tax`} label="Prize tax" unit="%" value={draft.taxPercent ?? ''} onChange={set('taxPercent')} />
              <p className="col-span-3 m-0 text-xs text-muted-foreground">Costs are your own estimate (M-Pesa charges, SMS, hosting, staff, excise, gaming tax). 20% is the withholding rate in the platform’s tax rules.</p>
            </CardContent>
          </Card>
        </div>

        <div className="grid min-w-0 gap-4" aria-live="polite">
          {errs.length ? (
            <Alert variant="destructive">
              <AlertTitle>This split can’t be saved yet</AlertTitle>
              <AlertDescription><ul className="m-0 list-disc pl-4">{errs.map((e) => <li key={e}>{e}</li>)}</ul></AlertDescription>
            </Alert>
          ) : null}
          {f ? (
            <>
              <div className="grid grid-cols-2 gap-3 2xl:grid-cols-5">
                <Tile lead label="Returned to players" value={pct(f.returnPercent)} note={`${kesExact(f.toPlayers)} of every KES ${s.price}`} />
                <Tile label="Company take" value={pct(f.takePercent)} note={`KES ${f.operator} a ticket + ${kesExact(f.drawCut)} at draws`} />
                <Tile label="To charity" value={pct(f.charityPercent)}
                  note={f.charityPercent < 30 ? <Pill tone="warning">Below the 30% for a public lottery</Pill> : `KES ${s.charity} of every ticket`} />
                <Tile label="Profit per ticket" value={kesExact(f.profit)}
                  note={f.profit < 0 ? <Pill tone="error">Loses money</Pill> : <Pill tone={f.profit / s.price < 0.1 ? 'warning' : 'success'}>{pct((f.profit / s.price) * 100)} of the price</Pill>} />
                <Tile label="Profit a year" value={big(f.profit * f.ticketsPerYear)} note={`on ${Math.round(f.ticketsPerYear).toLocaleString('en-KE')} tickets`} />
              </div>

              <Card className="shadow-card">
                <CardHeader className="pb-2"><CardTitle className="text-base">Prize money per draw</CardTitle><CardDescription>Shared by each draw’s winners at {s.ticketsPerDay.toLocaleString('en-KE')} tickets a day, once the jackpots have settled.</CardDescription></CardHeader>
                <CardContent className="grid gap-2">
                  {f.draws.map((d) => (
                    <div key={d.pool} className="grid grid-cols-[80px_minmax(0,1fr)_120px] items-center gap-3 text-sm">
                      <span className="font-medium">{d.name}</span>
                      <div className="h-5 overflow-hidden rounded-md bg-muted" aria-hidden="true"><div className={`h-full rounded-md ${poolColor[d.pool]}`} style={{ width: `${(d.toWinners / maxFund) * 100}%` }} /></div>
                      <span className="text-right font-semibold tabular-nums">{kes(d.toWinners)}</span>
                    </div>
                  ))}
                </CardContent>
              </Card>

              <Card className="shadow-card">
                <CardHeader className="pb-2"><CardTitle className="text-base">Each draw in detail</CardTitle><CardDescription>Prizes before tax, with what the winner receives. Rounded exactly as the server rounds them.</CardDescription></CardHeader>
                <CardContent className="overflow-x-auto">
                  <table className="w-full min-w-[640px] text-sm">
                    <caption className="sr-only">Each draw at these settings</caption>
                    <thead className="text-xs uppercase tracking-wider text-muted-foreground">
                      <tr className="border-b">
                        {['Draw', 'Tickets in it', 'Jackpot at close', 'To winners', 'To company', 'Stays', 'Prizes'].map((h, i) => <th key={h} scope="col" className={`py-2 font-semibold ${i === 0 ? 'text-left' : 'text-right'}`}>{h}</th>)}
                      </tr>
                    </thead>
                    <tbody className="tabular-nums">
                      {f.draws.map((d) => (
                        <tr key={d.pool} className="border-b align-top last:border-0">
                          <th scope="row" className="py-2 text-left font-medium">{d.name}</th>
                          <td className="py-2 text-right">{Math.round(d.tickets).toLocaleString('en-KE')}</td>
                          <td className="py-2 text-right">{kes(d.jackpot)}</td>
                          <td className="py-2 text-right">{kes(d.toWinners)}</td>
                          <td className="py-2 text-right">{kes(d.toCompany)}</td>
                          <td className="py-2 text-right">{kes(d.stays)}</td>
                          <td className="py-2 text-right">
                            {d.prizes.length ? d.prizes.map((p) => <div key={p.rank}>{ordinal(p.rank)} {kes(p.gross)} <span className="text-xs text-muted-foreground">→ {kes(p.net)}</span></div>) : <span className="text-muted-foreground">None</span>}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </CardContent>
              </Card>
            </>
          ) : null}

          <Card className="shadow-card">
            <CardHeader className="pb-2">
              <CardTitle className="text-base">Save</CardTitle>
              <CardDescription>{changes.length ? `${changes.length} change${changes.length > 1 ? 's' : ''} from what’s in force: ${changes.join('; ')}.` : 'These are the settings in force now.'}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-wrap items-center gap-3">
              {admin ? (
                <Button type="button" disabled={busy || errs.length > 0 || changes.length === 0} onClick={save}><Save /> Save and apply</Button>
              ) : <p className="m-0 text-sm text-muted-foreground">Only an admin can save a split. You can still try figures here.</p>}
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  )
}

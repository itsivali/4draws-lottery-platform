import type { ColumnDef } from '@tanstack/react-table'
import { HandCoins, Info, Landmark, ScrollText } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { SplitCalculator } from '../components/SplitCalculator'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill, SectionTitle } from '../components/ui'
import { useSession } from '../context'
import { eat, kes } from '../format'
import { useLoad, usePages } from '../hooks'
import { can, holds } from '../roles'
import type { JackpotFunding, JackpotMovement, JackpotOverview, JournalDetail, Pool, PoolRule, TicketConfig } from '../types'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

const pools: Pool[] = ['daily', 'weekly', 'monthly', 'quarterly']
const poolName: Record<Pool, string> = { daily: 'Daily', weekly: 'Weekly', monthly: 'Monthly', quarterly: 'Quarterly' }
const sourceName: Record<JackpotFunding['source'], string> = { mpesa: 'M-Pesa', bank: 'Bank', other: 'Other' }

/** What a journal kind means on a jackpot's history. */
const kindName: Record<string, string> = {
  ticket_allocation: 'Ticket contribution',
  ticket_refund: 'Ticket refunded',
  jackpot_funding_opening: 'Opening funding (manual)',
  jackpot_funding_additional: 'Additional funding (manual)',
  jackpot_funding_reversal: 'Funding reversed',
  prize_reservation: 'Reserved for a draw',
  prize_reservation_release: 'Reservation released (draw voided)',
  prize_award: 'Prizes awarded',
  jackpot_carry_forward: 'Carried forward',
  prize_payout: 'Prize paid',
  prize_payout_failed: 'Prize payout failed (owed again)',
}

const percent = (part: number, whole: number) => (whole > 0 ? `${((part / whole) * 100).toFixed(1)}%` : '—')
const bps = (n: number) => `${(n / 100).toFixed(n % 100 === 0 ? 0 : 2)}%`

function Notice() {
  return (
    <Alert className="mb-4">
      <Info />
      <AlertTitle>Funding is recorded by hand</AlertTitle>
      <AlertDescription>
        Funding entries are typed in by a jackpot manager. The platform does not check them against M-Pesa or bank
        records, and they are not proof that money arrived anywhere. Reconcile them with the company’s own statements.
      </AlertDescription>
    </Alert>
  )
}

function Figure({ label, value, strong = false }: { label: string; value: number; strong?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-dashed py-1 last:border-0">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className={`m-0 tabular-nums ${strong ? 'font-display text-lg font-bold' : 'font-medium'}`}>{kes(value)}</dd>
    </div>
  )
}

function PoolCard({ o }: { o: JackpotOverview }) {
  return (
    <Card className="shadow-card">
      <CardHeader className="pb-2">
        <CardDescription>{poolName[o.pool]} jackpot</CardDescription>
        <CardTitle className="font-display text-3xl tabular-nums">{kes(o.available_kes)}</CardTitle>
        <p className="m-0 text-sm text-muted-foreground">
          {o.current_draw ? `Current draw ${o.current_draw.period_start}${o.current_draw.period_end !== o.current_draw.period_start ? ` – ${o.current_draw.period_end}` : ''} · ${o.current_draw.status}` : 'No draw open yet'}
        </p>
      </CardHeader>
      <CardContent>
        <dl className="m-0">
          <Figure label="Opening funding" value={o.opening_funding_kes} />
          <Figure label="Additional funding" value={o.additional_funding_kes} />
          {o.funding_reversed_kes > 0 ? <Figure label="Funding reversed" value={-o.funding_reversed_kes} /> : null}
          <Figure label="From tickets" value={o.ticket_contributions_kes - o.ticket_refunds_kes} />
          <Figure label="Carried forward" value={o.carried_forward_kes} />
          <Figure label="Reserved for draws now" value={o.reserved_kes} />
          <Figure label="Awarded to winners" value={o.awarded_kes} />
          <Figure label="Paid to winners" value={o.paid_kes} />
          <Figure label="Owed to winners now" value={o.outstanding_kes} />
          <Figure label="Company share taken" value={o.company_share_kes} />
          <Figure label="Net (available + reserved)" value={o.net_kes} strong />
        </dl>
      </CardContent>
    </Card>
  )
}

function JournalDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const { api } = useSession()
  const load = useLoad((signal) => api.get<JournalDetail>(`/v1/staff/journals/${id}`, undefined, { signal }), [id])
  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose() }}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Ledger journal</DialogTitle>
          <DialogDescription><Mono>{id}</Mono></DialogDescription>
        </DialogHeader>
        <Loaded load={load} what="the journal">
          {(j) => (
            <div className="grid gap-3 text-sm">
              <p className="m-0"><strong>{kindName[j.kind] ?? j.kind}</strong> · {eat(j.created_at)} · for {j.reference_type} <Mono>{j.reference_id}</Mono></p>
              {j.description ? <p className="m-0 text-muted-foreground">{j.description}</p> : null}
              <table className="w-full border-collapse">
                <caption className="sr-only">The journal's lines: debits and credits balance</caption>
                <thead><tr className="text-left text-muted-foreground"><th className="py-1">Account</th><th className="py-1 text-right">Debit</th><th className="py-1 text-right">Credit</th></tr></thead>
                <tbody>
                  {j.lines.map((l, i) => (
                    <tr key={i} className="border-t">
                      <td className="py-1"><Stack primary={l.account_name} secondary={<Mono>{l.account}</Mono>} /></td>
                      <td className="py-1 text-right tabular-nums">{l.direction === 'D' ? kes(l.amount_kes) : ''}</td>
                      <td className="py-1 text-right tabular-nums">{l.direction === 'C' ? kes(l.amount_kes) : ''}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Loaded>
      </DialogContent>
    </Dialog>
  )
}

function History({ openJournal }: { openJournal: (id: string) => void }) {
  const { api } = useSession()
  const [pool, setPool] = useState<Pool>('daily')
  const load = usePages((before, signal) =>
    api.get<{ entries: JackpotMovement[]; next_before: string | null }>(`/v1/staff/jackpots/${pool}/history`, { limit: '50', ...(before === null ? {} : { before }) }, { signal })
      .then((r) => ({ rows: r.entries, next: r.next_before })), [pool])
  const columns = useMemo<ColumnDef<JackpotMovement>[]>(() => [
    { id: 'at', header: 'When', accessorFn: (m) => m.at, cell: ({ row }) => <span className="tabular-nums">{eat(row.original.at)}</span> },
    {
      id: 'kind', header: 'Movement', accessorFn: (m) => kindName[m.kind] ?? m.kind,
      cell: ({ row }) => {
        const m = row.original
        const about = m.ticket_number ? `ticket ${m.ticket_number}` : m.draw_period_start ? `draw of ${m.draw_period_start}` : m.funding_source ? `${(sourceName as Record<string, string | undefined>)[m.funding_source] ?? m.funding_source}${m.funding_reference ? ` · ${m.funding_reference}` : ''}` : ''
        return <Stack primary={kindName[m.kind] ?? m.kind} secondary={about} />
      },
    },
    { id: 'account', header: 'Account', accessorFn: (m) => m.account, cell: ({ row }) => <Pill tone={row.original.account === 'available' ? 'neutral' : 'pending'}>{row.original.account}</Pill> },
    {
      id: 'amount', header: 'Amount', accessorFn: (m) => m.amount_kes, meta: { className: 'text-right tabular-nums' },
      cell: ({ row }) => <span className={row.original.amount_kes < 0 ? 'text-destructive' : ''}>{row.original.amount_kes > 0 ? '+' : ''}{kes(row.original.amount_kes)}</span>,
    },
    { id: 'by', header: 'Created by', accessorFn: (m) => m.created_by, cell: ({ row }) => <span className="text-sm">{row.original.created_by}</span> },
    {
      id: 'journal', header: () => <span className="sr-only">Journal</span>, enableSorting: false,
      cell: ({ row }) => <Actions><Button type="button" size="sm" variant="ghost" onClick={() => { openJournal(row.original.journal_id) }}><ScrollText aria-hidden="true" /> Journal</Button></Actions>,
    },
  ], [openJournal])
  return (
    <>
      <div className="mb-3 flex flex-wrap gap-2" role="group" aria-label="Jackpot">
        {pools.map((p) => <Button key={p} type="button" size="sm" variant={p === pool ? 'default' : 'outline'} aria-pressed={p === pool} onClick={() => { setPool(p) }}>{poolName[p]}</Button>)}
      </div>
      <Loaded load={load} what="the jackpot's history">
        {(rows) => rows.length === 0 ? <Empty icon={Landmark}>Nothing has moved in the {pool} jackpot yet.</Empty> : (
          <DataTable columns={columns} data={rows} rowId={(m) => m.entry_id} caption={`${poolName[pool]} jackpot history, newest first`}
            description="Every movement on the jackpot's available, reserved and owed-prizes accounts, with the journal behind it. Mistakes are reversed, never edited." filter="Filter these rows"
            more={{ has: load.more, loading: load.loadingMore, load: load.loadMore }} />
        )}
      </Loaded>
    </>
  )
}

function Funding({ manager, openJournal }: { manager: boolean; openJournal: (id: string) => void }) {
  const { api } = useSession()
  const load = usePages((before, signal) =>
    api.get<{ fundings: JackpotFunding[]; next_before: string | null }>('/v1/staff/jackpots/fundings', { limit: '50', ...(before === null ? {} : { before }) }, { signal })
      .then((r) => ({ rows: r.fundings, next: r.next_before })))
  const { ask, busy, view } = useConfirmedAction(load.reload)
  const today = new Date().toLocaleDateString('en-CA', { timeZone: 'Africa/Nairobi' })
  const record = () => {
    ask({
      title: 'Record jackpot funding',
      body: <p className="text-sm">This entry is recorded as <strong>manual and not independently verified</strong>. It credits the chosen jackpot from the company’s funding account in the ledger; a mistake is reversed with a reason, never edited.</p>,
      fields: [
        { name: 'pool', label: 'Jackpot', type: 'radio', required: true, options: pools.map((p) => ({ value: p, label: poolName[p] })) },
        { name: 'funding_type', label: 'Funding type', type: 'radio', required: true, options: [{ value: 'opening', label: 'Opening funding', description: 'once per jackpot' }, { value: 'additional', label: 'Additional funding' }] },
        { name: 'amount_kes', label: 'Amount (KES)', type: 'number', required: true },
        { name: 'source', label: 'Funding source', type: 'radio', required: true, options: [{ value: 'mpesa', label: 'M-Pesa' }, { value: 'bank', label: 'Bank' }, { value: 'other', label: 'Other' }] },
        { name: 'reference', label: 'Transaction reference (optional)', help: 'As the company’s own records show it; not checked.' },
        { name: 'funded_on', label: 'Funding date (YYYY-MM-DD)', required: true, help: 'Not in the future.' },
        { name: 'description', label: 'Description (optional)' },
      ],
      initial: { funded_on: today, funding_type: 'additional', source: 'bank' },
      validate: (v) => {
        if (v.funded_on && !/^\d{4}-\d{2}-\d{2}$/.test(v.funded_on.trim())) return 'Write the funding date as YYYY-MM-DD.'
        if (v.funded_on && v.funded_on.trim() > today) return 'The funding date cannot be in the future.'
        if ((v.reference ?? '').trim().length > 100) return 'The reference is at most 100 characters.'
        if ((v.description ?? '').trim().length > 500) return 'The description is at most 500 characters.'
        return null
      },
      confirmLabel: 'Record funding',
      success: 'The funding was recorded and posted to the ledger.',
      act: (v) => api.post('/v1/staff/jackpots/fundings', {
        pool: v.pool, funding_type: v.funding_type, amount_kes: Number(v.amount_kes), source: v.source,
        reference: v.reference?.trim() || undefined, funded_on: v.funded_on?.trim(), description: v.description?.trim() || undefined,
      }),
    })
  }
  const columns = useMemo<ColumnDef<JackpotFunding>[]>(() => [
    { id: 'at', header: 'Recorded', accessorFn: (f) => f.created_at, cell: ({ row }) => <Stack primary={<span className="tabular-nums">{eat(row.original.created_at)}</span>} secondary={`by ${row.original.recorded_by_name}`} /> },
    { id: 'pool', header: 'Jackpot', accessorFn: (f) => f.pool, cell: ({ row }) => <Stack primary={poolName[row.original.pool]} secondary={row.original.funding_type === 'opening' ? 'opening' : 'additional'} /> },
    { id: 'amount', header: 'Amount', accessorFn: (f) => f.amount_kes, meta: { className: 'text-right tabular-nums' }, cell: ({ row }) => kes(row.original.amount_kes) },
    {
      id: 'source', header: 'Source', accessorFn: (f) => `${f.source} ${f.reference ?? ''}`,
      cell: ({ row }) => <Stack primary={sourceName[row.original.source]} secondary={<span>{row.original.reference ? <Mono>{row.original.reference}</Mono> : 'no reference'} · funded {row.original.funded_on}</span>} />,
    },
    {
      id: 'state', header: 'Entry', accessorFn: (f) => (f.reversed_at ? 'reversed' : 'manual'),
      cell: ({ row }) => row.original.reversed_at
        ? <Stack primary={<Pill tone="warning">Reversed</Pill>} secondary={`${row.original.reversal_reason ?? ''} · ${row.original.reversed_by_name ?? ''}`} />
        : <Pill tone="neutral">Manual · not verified</Pill>,
    },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const f = row.original
        return (
          <Actions>
            <Button type="button" size="sm" variant="ghost" onClick={() => { openJournal(f.journal_id) }}><ScrollText aria-hidden="true" /> Journal</Button>
            {manager && !f.reversed_at ? (
              <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                ask({
                  title: `Reverse ${kes(f.amount_kes)} of ${f.pool} funding?`,
                  body: <p>A reversing journal takes the amount back out of the {f.pool} jackpot. The original entry stays in the history. Refused if the jackpot no longer holds the amount.</p>,
                  fields: [{ name: 'reason', label: 'Reason', required: true }],
                  confirmLabel: 'Reverse', danger: true, success: 'The funding was reversed.',
                  act: (v) => api.post(`/v1/staff/jackpots/fundings/${f.id}/reverse`, { reason: v.reason }),
                })
              }}>Reverse</Button>
            ) : null}
          </Actions>
        )
      },
    },
  ], [api, ask, busy, manager, openJournal])
  return (
    <>
      {view}
      <div className="mb-3 flex flex-wrap items-center gap-3">
        {manager
          ? <Button type="button" onClick={record} disabled={busy}><HandCoins aria-hidden="true" /> Record funding</Button>
          : <p className="m-0 text-sm text-muted-foreground">Only a jackpot manager records or reverses funding. An administrator grants the role on the Staff page.</p>}
      </div>
      <Loaded load={load} what="funding entries">
        {(rows) => rows.length === 0 ? <Empty icon={HandCoins}>No funding recorded yet.</Empty> : (
          <DataTable columns={columns} data={rows} rowId={(f) => f.id} caption="Funding entries, newest first"
            description="Every manually recorded funding entry, who recorded it and whether it was reversed." filter="Filter these rows"
            more={{ has: load.more, loading: load.loadingMore, load: load.loadMore }} />
        )}
      </Loaded>
    </>
  )
}

function Configuration() {
  const { api, me } = useSession()
  const configs = useLoad((signal) => api.get<{ configs: TicketConfig[] }>('/v1/staff/config/tickets', undefined, { signal }))
  const rules = useLoad((signal) => api.get<{ rules: PoolRule[] }>('/v1/staff/config/pools', undefined, { signal }))
  const { ask, busy, view } = useConfirmedAction(() => { configs.reload(); rules.reload() })
  const admin = can(me.roles, 'admin')
  const newConfig = (current: TicketConfig) => {
    const parts = ['daily_kes', 'weekly_kes', 'monthly_kes', 'quarterly_kes', 'operator_kes', 'charity_kes'] as const
    ask({
      title: 'New ticket price and split',
      body: <p>A new version takes effect from the time you give (not in the past). Tickets already sold keep their version. The split must add up to the price.</p>,
      fields: [
        { name: 'price_kes', label: 'Price (KES)', type: 'number', required: true },
        { name: 'daily_kes', label: 'To the daily jackpot (KES)', required: true },
        { name: 'weekly_kes', label: 'To the weekly jackpot (KES)', required: true },
        { name: 'monthly_kes', label: 'To the monthly jackpot (KES)', required: true },
        { name: 'quarterly_kes', label: 'To the quarterly jackpot (KES)', required: true },
        { name: 'operator_kes', label: 'To the operator (KES)', required: true },
        { name: 'charity_kes', label: 'To charity (KES)', required: true },
        { name: 'max_per_purchase', label: 'Most tickets in one purchase', type: 'number', unit: 'tickets', required: true },
        { name: 'max_per_day', label: 'Most tickets per player per day', type: 'number', unit: 'tickets', required: true },
        { name: 'effective_from', label: 'Takes effect (YYYY-MM-DD HH:MM, Nairobi time)', required: true },
        { name: 'reason', label: 'Reason', required: true },
      ],
      initial: {
        price_kes: String(current.price_kes), daily_kes: String(current.daily_kes), weekly_kes: String(current.weekly_kes), monthly_kes: String(current.monthly_kes),
        quarterly_kes: String(current.quarterly_kes), operator_kes: String(current.operator_kes), charity_kes: String(current.charity_kes), max_per_purchase: String(current.max_per_purchase), max_per_day: String(current.max_per_day),
      },
      validate: (v) => {
        if (parts.some((k) => v[k] !== undefined && v[k] !== '' && !/^\d+$/.test(v[k].trim()))) return 'Each part is a whole number of shillings, 0 or more.'
        const sum = parts.reduce((a, k) => a + Number(v[k] || 0), 0)
        if (v.price_kes && sum !== Number(v.price_kes)) return `The split adds up to KES ${sum}, not the price of KES ${v.price_kes}.`
        if (v.effective_from && !/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/.test(v.effective_from.trim())) return 'Write when it takes effect as YYYY-MM-DD HH:MM.'
        return null
      },
      confirmLabel: 'Add version', success: 'The new version was saved.',
      act: (v) => api.post('/v1/staff/config/tickets', {
        price_kes: Number(v.price_kes), daily_kes: Number(v.daily_kes), weekly_kes: Number(v.weekly_kes), monthly_kes: Number(v.monthly_kes),
        quarterly_kes: Number(v.quarterly_kes), operator_kes: Number(v.operator_kes), charity_kes: Number(v.charity_kes), max_per_purchase: Number(v.max_per_purchase), max_per_day: Number(v.max_per_day),
        effective_from: `${(v.effective_from ?? "").trim().replace(' ', 'T')}:00+03:00`, reason: v.reason,
      }),
    })
  }
  const newRule = (current: PoolRule) => {
    ask({
      title: `New ${current.draw_type} pool rule`,
      body: <p>What each {current.draw_type} draw pays out of its jackpot, what the company takes, and how the prize fund is split among the ranks. Draws already frozen keep the rule they had.</p>,
      fields: [
        { name: 'payout_bps', label: 'Paid out to winners (basis points, 8000 = 80%)', required: true },
        { name: 'company_bps', label: 'To the company (basis points)', required: true },
        { name: 'weights', label: 'Rank weights, best first (e.g. 75, 50, 25)', required: true },
        { name: 'effective_from', label: 'Takes effect (YYYY-MM-DD HH:MM, Nairobi time)', required: true },
        { name: 'reason', label: 'Reason', required: true },
      ],
      initial: { payout_bps: String(current.payout_bps), company_bps: String(current.company_bps), weights: current.weights.join(', ') },
      validate: (v) => {
        const p = Number(v.payout_bps), c = Number(v.company_bps)
        if (!/^\d+$/.test((v.payout_bps ?? '').trim()) || !/^\d+$/.test((v.company_bps ?? '').trim())) return 'Shares are whole basis points.'
        if (p + c > 10_000) return 'Winners and company together cannot take more than 10000 basis points (100%).'
        if (!/^\s*\d+(\s*,\s*\d+)*\s*$/.test(v.weights ?? '')) return 'Weights are whole numbers separated by commas.'
        if (v.effective_from && !/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/.test(v.effective_from.trim())) return 'Write when it takes effect as YYYY-MM-DD HH:MM.'
        return null
      },
      confirmLabel: 'Add rule', success: 'The new rule was saved.',
      act: (v) => api.post('/v1/staff/config/pools', {
        draw_type: current.draw_type, payout_bps: Number(v.payout_bps), company_bps: Number(v.company_bps),
        weights: (v.weights ?? "").split(',').map((w) => Number(w.trim())), effective_from: `${(v.effective_from ?? "").trim().replace(' ', 'T')}:00+03:00`, reason: v.reason,
      }),
    })
  }
  return (
    <>
      {view}
      <SectionTitle className="mt-2">Ticket price and split</SectionTitle>
      <Loaded load={configs} what="the ticket configuration">
        {({ configs: list }) => (
          <div className="grid gap-3">
            {list.map((c, i) => (
              <Card key={c.id} className={i === 0 ? 'shadow-card' : 'opacity-80'}>
                <CardHeader className="pb-2">
                  <CardTitle className="text-lg">Version {c.version} · {kes(c.price_kes)} a ticket</CardTitle>
                  <CardDescription>From {eat(c.effective_from)} · {c.reason} · by {c.created_by}</CardDescription>
                </CardHeader>
                <CardContent className="grid gap-2 text-sm sm:grid-cols-6">
                  {([['Daily', c.daily_kes], ['Weekly', c.weekly_kes], ['Monthly', c.monthly_kes], ['Quarterly', c.quarterly_kes], ['Operator', c.operator_kes], ['Charity', c.charity_kes]] as const).map(([l, v]) => (
                    <div key={l}><div className="text-muted-foreground">{l}</div><div className="font-medium tabular-nums">{kes(v)} <span className="text-muted-foreground">({percent(v, c.price_kes)})</span></div></div>
                  ))}
                  <p className="m-0 text-muted-foreground sm:col-span-5">At most {c.max_per_purchase} a purchase and {c.max_per_day} a day per player.</p>
                </CardContent>
              </Card>
            ))}
            {admin && list.length > 0 ? <div><Button type="button" variant="outline" disabled={busy} onClick={() => { const [current] = list; if (current) newConfig(current) }}>New version</Button></div> : null}
          </div>
        )}
      </Loaded>
      <SectionTitle>Pool rules</SectionTitle>
      <Loaded load={rules} what="the pool rules">
        {({ rules: list }) => (
          <div className="grid gap-3 md:grid-cols-2">
            {pools.map((p) => {
              const versions = list.filter((r) => r.draw_type === p)
              const current = versions[0]
              if (!current) return null
              return (
                <Card key={p} className="shadow-card">
                  <CardHeader className="pb-2">
                    <CardTitle className="text-lg">{poolName[p]} · version {current.version}</CardTitle>
                    <CardDescription>From {eat(current.effective_from)} · {current.reason}</CardDescription>
                  </CardHeader>
                  <CardContent className="grid gap-1 text-sm">
                    <p className="m-0">Each draw pays <strong>{bps(current.payout_bps)}</strong> of the jackpot to winners, gives <strong>{bps(current.company_bps)}</strong> to the company and carries <strong>{bps(current.carry_forward_bps)}</strong> forward.</p>
                    <p className="m-0">Prize weights {current.weights.join(' / ')}: rank 1 gets {percent(current.weights[0] ?? 0, current.weights.reduce((a, b) => a + b, 0))} of the prize fund.</p>
                    {versions.length > 1 ? <p className="m-0 text-muted-foreground">{versions.length - 1} earlier version{versions.length > 2 ? 's' : ''}.</p> : null}
                    {admin ? <div className="pt-2"><Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => { newRule(current) }}>New rule</Button></div> : null}
                  </CardContent>
                </Card>
              )
            })}
          </div>
        )}
      </Loaded>
    </>
  )
}

/** The four progressive jackpots (ADR 0043) and their manual funding (ADR 0044). */
export function JackpotsPage() {
  const { api, me } = useSession()
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') ?? 'overview'
  const [journal, setJournal] = useState<string | null>(null)
  const overview = useLoad((signal) => api.get<{ pools: JackpotOverview[]; funding_notice: string }>('/v1/staff/jackpots', undefined, { signal }))
  const manager = holds(me.roles, 'jackpot_manager')
  return (
    <section>
      <PageHeader title="Jackpots">
        Four separate jackpots: each grows from its share of every ticket and from funding the company records, and each
        draw pays out its share. Every figure is read from the ledger; nothing here can be edited.
      </PageHeader>
      <Notice />
      {journal ? <JournalDialog id={journal} onClose={() => { setJournal(null) }} /> : null}
      <Tabs value={tab} onValueChange={(v) => { const n = new URLSearchParams(params); n.set('tab', v); setParams(n, { replace: true }) }}>
        <TabsList>
          <TabsTrigger value="overview" className="cursor-pointer">Overview</TabsTrigger>
          <TabsTrigger value="funding" className="cursor-pointer">Funding</TabsTrigger>
          <TabsTrigger value="history" className="cursor-pointer">History</TabsTrigger>
          <TabsTrigger value="calculator" className="cursor-pointer">Split calculator</TabsTrigger>
          <TabsTrigger value="configuration" className="cursor-pointer">Configuration</TabsTrigger>
        </TabsList>
        <TabsContent value="overview" className="mt-4">
          <Loaded load={overview} what="the jackpots">
            {({ pools: list }) => <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">{list.map((o) => <PoolCard key={o.pool} o={o} />)}</div>}
          </Loaded>
        </TabsContent>
        <TabsContent value="funding" className="mt-4"><Funding manager={manager} openJournal={setJournal} /></TabsContent>
        <TabsContent value="history" className="mt-4"><History openJournal={setJournal} /></TabsContent>
        <TabsContent value="calculator" className="mt-4"><SplitCalculator /></TabsContent>
        <TabsContent value="configuration" className="mt-4"><Configuration /></TabsContent>
      </Tabs>
    </section>
  )
}

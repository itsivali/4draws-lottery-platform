import type { ColumnDef } from '@tanstack/react-table'
import { Dices, FlaskConical, Lock, PenLine, Sparkles, Trophy } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { ProblemError } from '../api'
import { RaffleReveal } from '../components/RaffleReveal'
import { FourDrawReadiness, cutoverNotes, type Readiness } from '../components/physical/FourDrawReadiness'
import { PhysicalPanel } from '../components/physical/PhysicalPanel'
import { DataTable } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill } from '../components/ui'
import { useSession } from '../context'
import { eat, kes, msisdn } from '../format'
import { useLoad } from '../hooks'
import { can } from '../roles'
import type { Draw } from '../types'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

type DrawType = Draw['draw_type']
const types: DrawType[] = ['daily', 'weekly', 'monthly', 'quarterly']

interface Entry { entry_no: number; ticket_number: string; user_id: string; msisdn: string; bought_at: string }
interface Board {
  draw_type: DrawType; draw_id?: string; period_start: string; period_end: string; tickets: number; players: number
  entries: Entry[]; jackpot_kes: number; prizes: { rank: number; amount_kes: number }[]; sandbox: boolean
  selection_method?: 'drand' | 'physical'
}
interface Methods { current: Record<DrawType, 'drand' | 'physical'>; history: { draw_type: DrawType; method: string; reason: string; created_by: string; created_at: string }[] }
const methodLabel = { drand: 'Digital: drand and a sealed seed', physical: 'Physical: a presenter draws printed slips' } as const
interface Practice { board: Board; key: string; wins: { rank: number; amount_kes: number; entry: Entry }[] }

const period = (d: { period_start: string; period_end: string }) => d.period_start === d.period_end ? d.period_start : `${d.period_start} – ${d.period_end}`
const count = (d: Draw, step: 'sign' | 'approve') => d.signoffs.filter((s) => s.step === step).length
/** The instant a period closes: 00:00 Nairobi the day after it ends. */
const cutoff = (periodEnd: string) => new Date(new Date(`${periodEnd}T00:00:00+03:00`).getTime() + 24 * 3600 * 1000)

/** One step of the ceremony, done, current or still to come. */
function Step({ n, title, state, icon: Icon, children }: { n: number; title: string; state: 'done' | 'now' | 'later'; icon: typeof Lock; children?: ReactNode }) {
  return (
    <li className={`flex gap-4 rounded-2xl border p-4 ${state === 'now' ? 'border-primary bg-primary/5 shadow-card' : 'bg-card'} ${state === 'later' ? 'opacity-60' : ''}`}>
      <span className={`grid size-10 shrink-0 place-items-center rounded-full ${state === 'done' ? 'bg-success/15 text-success' : state === 'now' ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground'}`}>
        <Icon aria-hidden="true" className="size-5" />
      </span>
      <div className="grid min-w-0 flex-1 gap-1.5">
        <p className="m-0 font-medium">{n}. {title} {state === 'done' ? <Pill tone="success">Done</Pill> : null}</p>
        {state === 'now' ? children : null}
      </div>
    </li>
  )
}

/**
 * The live draw (ADR 0053): for each of the four draws, the ceremony as officials run it in the room: close the draw
 * once its period has ended, two officials sign, reveal the winning tickets when the drand round is out, two officials
 * approve. The winners are picked by the server from the committed seed and the public round; this page only runs the
 * steps and plays the reveal. In sandbox mode admins can also run a practice draw and close the daily draw early.
 */
export function RafflePage() {
  const { api, me } = useSession()
  const admin = can(me.roles, 'admin')
  const [type, setType] = useState<DrawType>('daily')
  const board = useLoad((signal) => api.get<Board>(`/v1/staff/raffle/${type}`, undefined, { signal }), [type])
  const recent = useLoad((signal) => api.get<{ draws: Draw[] }>('/v1/staff/draws', { draw_type: type, limit: '10' }, { signal }), [type])
  const methods = useLoad((signal) => api.get<Methods>('/v1/staff/physical/methods', undefined, { signal }), [])
  const readiness = useLoad((signal) => api.get<Readiness>('/v1/staff/physical/readiness', undefined, { signal }), [])
  const reload = () => { board.reload(); recent.reload(); methods.reload(); readiness.reload() }
  const { ask, busy, view } = useConfirmedAction(reload)
  const [revealing, setRevealing] = useState<Draw | null>(null)
  const [practice, setPractice] = useState<Practice | null>(null)
  const [chosen, setChosen] = useState<string | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const [working, setWorking] = useState(false)

  // the ceremony's draw: the oldest one in progress, else the one tickets are entering now
  // every draw of the type between its close and its approval, oldest first: a physical draw waits for its ceremony,
  // so several can be in progress at once (and a last drand draw beside the first physical one); the official picks
  const inProgress = (recent.data?.draws ?? []).filter((d) => d.status === 'frozen' || d.status === 'signed' || d.status === 'conducted').reverse()
  const current = inProgress.find((d) => d.id === chosen) ?? inProgress[0] ?? (recent.data?.draws ?? []).find((d) => d.id === board.data?.draw_id) ?? null
  // a physical draw that fell back to the digital pick (ADR 0061) is finished with the digital steps
  const physical = current?.selection_method === 'physical' && !current.fallback_at

  const run = async (f: () => Promise<unknown>, after?: (r: unknown) => void) => {
    setProblem(null)
    setWorking(true)
    try {
      const r = await f()
      after?.(r)
      reload()
    } catch (e) {
      setProblem(e instanceof ProblemError ? `${e.title}${e.detail ? `: ${e.detail}` : ''}` : 'That did not work. Try again.')
    } finally {
      setWorking(false)
    }
  }

  const columns = useMemo<ColumnDef<Entry>[]>(() => [
    { id: 'no', header: 'Entry number', accessorFn: (e) => e.entry_no, cell: ({ row }) => <span className="font-mono tabular-nums">{String(row.original.entry_no).padStart(6, '0')}</span> },
    { id: 'ticket', header: 'Ticket', accessorFn: (e) => e.ticket_number, cell: ({ row }) => <Mono>{row.original.ticket_number}</Mono> },
    { id: 'player', header: 'Player', accessorFn: (e) => e.msisdn, cell: ({ row }) => <span className="tabular-nums">{msisdn(row.original.msisdn)}</span> },
    { id: 'bought', header: 'Bought', accessorFn: (e) => e.bought_at, cell: ({ row }) => <span className="text-muted-foreground">{eat(row.original.bought_at)}</span> },
  ], [])

  const ceremony = (d: Draw) => {
    const ended = Date.now() >= cutoff(d.period_end).getTime()
    const at = { open: 1, frozen: 2, signed: 3, conducted: 4, approved: 5, paid: 5, voided: 0 }[d.status]
    const state = (n: number) => (at > n ? 'done' : at === n ? 'now' : 'later')
    return (
      <ol className="m-0 grid list-none gap-3 p-0">
        <Step n={1} title="Close the draw" state={state(1)} icon={Lock}>
          <p className="m-0 text-sm text-muted-foreground">
            Closing fixes the {d.draw_type} draw’s tickets, its jackpot and prizes, the company’s sealed seed and the drand round the winners will come from.
            {ended ? ' The period has ended.' : ` It can be closed from ${eat(cutoff(d.period_end).toISOString())}; it closes by itself a few minutes after.`}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button type="button" disabled={!ended || busy || working} onClick={() => {
              ask({ title: `Close the ${d.draw_type} draw of ${period(d)}?`, body: <p>No ticket can join it afterwards. Two officials then sign it before its drand round.</p>,
                confirmLabel: 'Close the draw', success: 'The draw is closed.', act: () => api.post(`/v1/staff/raffle/draws/${d.id}/close`) })
            }}><Lock aria-hidden="true" /> Close the draw</Button>
            {admin && board.data?.sandbox && d.draw_type === 'daily' && !ended ? (
              <Button type="button" variant="outline" disabled={busy || working} onClick={() => {
                ask({ title: 'Close today’s daily draw now? (sandbox)', body: <p>For testing only. The draw closes now with a drand round ten minutes away: two officials must sign within ten minutes, or it is voided and re-run. Tickets bought from now on enter the next day’s daily draw.</p>,
                  confirmLabel: 'Close it now', success: 'The daily draw is closed. Two officials sign it next.', act: () => api.post('/v1/staff/raffle/daily/draw-now') })
              }}><FlaskConical aria-hidden="true" /> Draw now (sandbox)</Button>
            ) : null}
          </div>
        </Step>
        {d.fallback_at ? (
          <Step n={2} title="Two officials fell back to the digital pick" state={state(2)} icon={PenLine}>
            <p className="m-0 text-sm text-muted-foreground">
              This physical draw’s ceremony could not go ahead. On {eat(d.fallback_at)}, before its drand round, two draw officials had the server
              draw it instead: “{d.fallback_reason}”. Their decision stands for the two signatures.
            </p>
          </Step>
        ) : (
        <Step n={2} title="Two officials sign" state={state(2)} icon={PenLine}>
          <p className="m-0 text-sm text-muted-foreground">
            {count(d, 'sign')} of 2 signatures. Each official signs from their own back office, before the drand round
            {d.drand_round_at ? <> at <strong className="text-foreground">{eat(d.drand_round_at)}</strong></> : null}.
          </p>
          <div><Button type="button" disabled={busy || working} onClick={() => {
            ask({ title: `Sign the ${d.draw_type} draw of ${period(d)}?`, body: <p>You attest to its {d.entries.toLocaleString('en-KE')} tickets, the jackpot of {kes(d.pool_base_kes ?? 0)} with {kes(d.prize_fund_kes ?? 0)} to winners, the sealed seed and the drand round.</p>,
              confirmLabel: 'Sign', success: 'Signature recorded.', act: () => api.post(`/v1/staff/draws/${d.id}/sign`) })
          }}><PenLine aria-hidden="true" /> Sign</Button></div>
        </Step>
        )}
        <Step n={3} title="Reveal the winning tickets" state={state(3)} icon={Sparkles}>
          <p className="m-0 text-sm text-muted-foreground">
            {d.drand_round_at ? <>The drand round is out at <strong className="text-foreground">{eat(d.drand_round_at)}</strong>. </> : null}
            The server picks the winners from it and the sealed seed; the screen then reveals them one by one, last prize first.
          </p>
          <div><Button type="button" size="lg" disabled={working} onClick={() => {
            void run(() => api.post<Draw>(`/v1/staff/raffle/draws/${d.id}/reveal`), (r) => { setRevealing(r as Draw) })
          }}><Sparkles aria-hidden="true" /> {working ? 'Picking…' : 'Reveal the winners'}</Button></div>
        </Step>
        <Step n={4} title="Two officials approve" state={state(4)} icon={Trophy}>
          <p className="m-0 text-sm text-muted-foreground">{count(d, 'approve')} of 2 approvals. Approval makes the results final and the prizes owed to the winners.</p>
          <div className="flex flex-wrap gap-2">
            <Button type="button" disabled={busy || working} onClick={() => {
              ask({ title: `Approve the results of the ${d.draw_type} draw of ${period(d)}?`, body: <p>The prizes become owed to the winners and the company takes {kes(d.company_share_kes ?? 0)}.</p>,
                confirmLabel: 'Approve', success: 'Approval recorded.', act: () => api.post(`/v1/staff/draws/${d.id}/approve`) })
            }}><Trophy aria-hidden="true" /> Approve</Button>
            <Button type="button" variant="outline" onClick={() => { setRevealing(d) }}>Play the reveal again</Button>
          </div>
        </Step>
        {at === 5 ? (
          <li className="flex flex-wrap items-center gap-3 rounded-2xl border bg-card p-4">
            <Pill tone="success">Approved</Pill>
            <span className="text-sm text-muted-foreground">{d.results.map((r) => `#${r.rank} ${r.ticket_number}`).join(' · ') || 'No prizes awarded'}</span>
            <Button type="button" size="sm" variant="outline" onClick={() => { setRevealing(d) }}>Play the reveal</Button>
          </li>
        ) : null}
      </ol>
    )
  }

  return (
    <section>
      <PageHeader title="Live draw">
        Run each draw in front of two officials. A digital draw is closed, signed, revealed from its drand round and approved: the server picks the
        winners. A physical draw is frozen, printed, prepared, authorised and drawn by a presenter from a drum: officials record each slip and the
        server checks it. Each draw type’s method is set below and is fixed when a draw opens.
      </PageHeader>
      {view}
      <Tabs value={type} onValueChange={(v) => { setType(v as DrawType); setProblem(null); setChosen(null) }}>
        <TabsList aria-label="Draw" className="h-auto flex-wrap">
          {types.map((t) => <TabsTrigger key={t} value={t} className="cursor-pointer capitalize">{t}</TabsTrigger>)}
        </TabsList>
      </Tabs>
      <FourDrawReadiness load={readiness} ask={ask} busy={busy} />
      {problem ? <p role="alert" className="mt-3 text-sm text-destructive">{problem}</p> : null}
      {methods.data ? (
        <div className="mt-4 flex flex-wrap items-center gap-3 rounded-2xl border bg-card p-3 text-sm">
          <span className="text-muted-foreground">New {type} draws:</span>
          <strong>{methodLabel[methods.data.current[type]]}</strong>
          {current && current.selection_method !== methods.data.current[type] ? <span className="text-muted-foreground">(the draw in progress keeps its own: {methodLabel[current.selection_method ?? 'drand']})</span> : null}
          {admin ? (
            <Button type="button" size="sm" variant="outline" className="ml-auto" disabled={busy} onClick={() => {
              ask({ title: `Selection method for ${type} draws`, body: <><p>Applies to {type} draws that open from now on. A draw already open keeps its method to the end.</p>
                  <ul className="m-0 grid gap-1 pl-5">{cutoverNotes(readiness.data, type).map((n) => <li key={n}>{n}</li>)}</ul>
                  <p>Do not choose physical until the procedure, the venue, the drum and the officials are ready (docs/runbooks/physical-draws.md). Recorded in the audit trail with your reason.</p></>,
                fields: [{ name: 'method', label: 'Method', type: 'radio', required: true, options: [{ value: 'drand', label: methodLabel.drand }, { value: 'physical', label: methodLabel.physical }] },
                  { name: 'reason', label: 'Reason', required: true }],
                initial: { method: methods.data?.current[type] ?? 'drand' }, confirmLabel: 'Save', success: 'Selection method saved.',
                act: (v) => api.put(`/v1/staff/physical/methods/${type}`, { method: v.method, reason: v.reason }) })
            }}>Change</Button>
          ) : null}
        </div>
      ) : null}
      <div className={`mt-4 grid gap-6 ${physical ? '' : 'lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]'}`}>
        <div className="grid content-start gap-3">
          <h2 className="m-0 font-display text-xl capitalize">The {type} draw{current ? ` · ${period(current)}` : ''}</h2>
          {inProgress.length > 1 ? (
            <div role="group" aria-label={`${type} draws in progress`} className="flex flex-wrap items-center gap-2 text-sm">
              <span className="text-muted-foreground">{inProgress.length} draws in progress:</span>
              {inProgress.map((d) => (
                <Button key={d.id} type="button" size="sm" variant={d.id === current?.id ? 'default' : 'outline'} aria-pressed={d.id === current?.id}
                  onClick={() => { setChosen(d.id); setProblem(null) }}>
                  {d.reference ?? period(d)} · {d.selection_method === 'physical' ? (d.fallback_at ? 'physical, drawn digitally' : 'physical') : 'digital'} · {d.status === 'frozen' ? 'closed' : d.status === 'signed' ? (d.selection_method === 'physical' && !d.fallback_at ? 'authorised' : 'signed') : 'awaiting approval'}
                </Button>
              ))}
            </div>
          ) : null}
          <Loaded load={recent} what="the draw">
            {() => current ? (physical ? <PhysicalPanel key={current.id} drawId={current.id} /> : ceremony(current)) : <Empty icon={Dices}>No {type} draw yet: one opens with the first ticket of the period.</Empty>}
          </Loaded>
        </div>
        <div className="grid content-start gap-3">
          <Loaded load={board} what="the tickets">
            {(b) => (
              <>
                <h2 className="m-0 font-display text-xl">Tickets entering now · {period(b)}</h2>
                <div className="flex flex-wrap gap-x-6 gap-y-1 text-sm text-muted-foreground">
                  <span><strong className="tabular-nums text-foreground">{b.tickets.toLocaleString('en-KE')}</strong> tickets</span>
                  <span><strong className="tabular-nums text-foreground">{b.players.toLocaleString('en-KE')}</strong> players</span>
                  <span>Jackpot <strong className="tabular-nums text-foreground">{kes(b.jackpot_kes)}</strong></span>
                  {b.prizes.length > 0 ? <span>Prizes now {b.prizes.map((p) => kes(p.amount_kes)).join(' · ')}</span> : null}
                </div>
                {admin && b.sandbox && b.selection_method !== 'physical' ? (
                  <Alert>
                    <FlaskConical />
                    <AlertTitle>Practice draw (sandbox)</AlertTitle>
                    <AlertDescription className="grid gap-2">
                      <span>Picks winning tickets from these with the real method and a fresh random key. Nothing is paid and the real draw is unchanged.</span>
                      <span><Button type="button" size="sm" disabled={working || b.tickets === 0} onClick={() => {
                        void run(() => api.post<Practice>(`/v1/staff/raffle/${type}/practice`), (r) => { setPractice(r as Practice) })
                      }}><Dices aria-hidden="true" /> Practice draw</Button></span>
                    </AlertDescription>
                  </Alert>
                ) : null}
                {b.entries.length === 0 ? <Empty icon={Dices}>No tickets in this draw yet.</Empty> : (
                  <DataTable columns={columns} data={b.entries} rowId={(e) => String(e.entry_no)} caption={`Tickets in the ${type} draw`}
                    description={b.tickets > b.entries.length ? `The first ${b.entries.length.toLocaleString('en-KE')} of ${b.tickets.toLocaleString('en-KE')} tickets, in entry order.` : 'Every ticket in the draw, in entry order.'} filter="Search by ticket or number" />
                )}
              </>
            )}
          </Loaded>
        </div>
      </div>
      {revealing ? <RaffleReveal draw={revealing} open onOpenChange={(o) => { if (!o) setRevealing(null) }} /> : null}
      {practice ? (
        <RaffleReveal open onOpenChange={(o) => { if (!o) setPractice(null) }}
          note={<>A practice draw: picked by the server with a fresh random key (<Mono>{practice.key.slice(0, 12)}…</Mono>). Nothing is paid; the real draw is unchanged.</>}
          draw={{ id: 'practice', draw_type: practice.board.draw_type, period_start: practice.board.period_start, period_end: practice.board.period_end, status: 'conducted', freeze_at: '',
            entries: practice.board.tickets, drand_round_at: null, signoffs: [], voided_reason: null, pool_base_kes: null, prize_fund_kes: null, company_share_kes: null,
            entry_list_hash: null, seed_commit: null, drand_round: null, certificate_hash: null,
            results: practice.wins.map((w) => ({ rank: w.rank, amount_kes: w.amount_kes, entry_no: w.entry.entry_no, ticket_number: w.entry.ticket_number })) }} />
      ) : null}
    </section>
  )
}

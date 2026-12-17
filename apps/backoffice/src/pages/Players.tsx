import type { ColumnDef } from '@tanstack/react-table'
import { Ban, Download, FlaskConical, KeyRound, Search, Undo2, UserRound, UserRoundCheck, UserRoundX } from 'lucide-react'
import { useCallback, useMemo, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { ProblemError } from '../api'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction, type ActionSpec } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill, TableSkeleton, type Tone } from '../components/ui'
import { useSession } from '../context'
import { saveBlob } from '../download'
import { eat, kes, msisdn } from '../format'
import { useLoad } from '../hooks'
import { can } from '../roles'
import type { AuditEvent, Player, PlayerTimeline } from '../types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ReceiptCode } from '../components/polish'
import { ExportReceipt, type SavedFile } from '../components/polish'

const statuses = [['', 'All'], ['active', 'Active'], ['suspended', 'Suspended'], ['closed', 'Closed']] as const

const statusTone: Record<Player['status'], Tone> = { active: 'success', suspended: 'warning', closed: 'neutral' }

const kycLabel: Record<Player['kyc_status'], [Tone, string]> = {
  none: ['neutral', 'No ID yet'],
  pending: ['pending', 'ID pending'],
  manual_review: ['pending', 'ID in review'],
  verified: ['success', 'ID verified'],
  rejected: ['error', 'ID rejected'],
}

function StatusPills({ p }: { p: Player }) {
  const [tone, label] = kycLabel[p.kyc_status]
  return (
    <div className="flex flex-wrap gap-1">
      <Pill tone={statusTone[p.status]}><span className="capitalize">{p.status}</span></Pill>
      <Pill tone={tone}>{label}</Pill>
      {p.phone_verified ? null : <Pill tone="neutral">Phone not proved</Pill>}
      {p.email && !p.email_verified ? <Pill tone="neutral">Email not confirmed</Pill> : null}
      {p.closure_requested_at ? <Pill tone="pending">Asked to close</Pill> : null}
    </div>
  )
}

/** The actions on a player (ADR 0019), asked for with a reason that goes in the audit log. */
function playerActions(p: Player, post: (path: string, body: unknown) => Promise<unknown>, ask: (s: ActionSpec) => void, busy: boolean): ReactNode {
  if (p.status === 'closed') return null
  const who = msisdn(p.msisdn)
  return (
    <>
      {p.status === 'active' ? (
        <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
          ask({
            title: `Temporary password for ${who}`,
            body: <p>First check the caller against the name and ID number shown here. Tell them the password by phone, never by SMS or chat. Every session of theirs ends now, and the app makes them choose their own password when they next sign in.</p>,
            fields: [
              { name: 'reason', label: 'Reason (goes in the audit log)', required: true },
              { name: 'password', label: 'Temporary password', type: 'password', required: true, help: 'A short sentence works best. It is never stored in clear.' },
            ],
            confirmLabel: 'Set temporary password', success: `${who} has a temporary password.`,
            act: (v) => post(`/v1/staff/players/${p.user_id}/password`, { password: v.password, reason: v.reason }),
          })
        }}><KeyRound aria-hidden="true" /> Temporary password</Button>
      ) : null}
      {p.status === 'active' ? (
        <Button type="button" size="sm" variant="outline" className="border-destructive/50 text-destructive hover:bg-destructive/10 hover:text-destructive" disabled={busy} onClick={() => {
          ask({
            title: `Suspend ${who}?`,
            body: <p>Sign-in, play, top-ups and withdrawals stop and every session ends. The balance stays in the wallet. You can reinstate the account later.</p>,
            fields: [{ name: 'reason', label: 'Reason (goes in the audit log)', required: true }],
            confirmLabel: 'Suspend', danger: true, success: `${who} is suspended.`,
            act: (v) => post(`/v1/staff/players/${p.user_id}/suspend`, { reason: v.reason }),
          })
        }}><UserRoundX aria-hidden="true" /> Suspend</Button>
      ) : (
        <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
          ask({
            title: `Reinstate ${who}?`,
            body: <p>The player can sign in, play, top up and withdraw again.</p>,
            fields: [{ name: 'reason', label: 'Reason (goes in the audit log)', required: true }],
            confirmLabel: 'Reinstate', success: `${who} is active again.`,
            act: (v) => post(`/v1/staff/players/${p.user_id}/reinstate`, { reason: v.reason }),
          })
        }}><UserRoundCheck aria-hidden="true" /> Reinstate</Button>
      )}
    </>
  )
}

/**
 * A self-exclusion the player asked staff for, by phone or in person (ADR 0032). It is the player's own exclusion:
 * nobody can lift or shorten it afterwards, staff included.
 */
function selfExcludeAction(p: PlayerTimeline['player'], restricted: boolean, post: (path: string, body: unknown) => Promise<unknown>, ask: (s: ActionSpec) => void, busy: boolean): ReactNode {
  if (p.status === 'closed' || restricted) return null
  const who = msisdn(p.msisdn)
  return (
    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
      ask({
        title: `Self-exclude ${who}?`,
        body: <p>Only at the player’s own request, after checking it is them (name and ID number shown here). Play and top-ups stop, every session ends, and nobody can lift or shorten it, you included. They can still withdraw their balance.</p>,
        fields: [
          { name: 'term', label: 'For how long', type: 'radio', required: true, options: [
            { value: '6m', label: '6 months' }, { value: '1y', label: '1 year' }, { value: 'permanent', label: 'Permanently' },
          ] },
          { name: 'reason', label: 'How they asked (goes in the audit log)', required: true },
        ],
        confirmLabel: 'Self-exclude', danger: true, success: `${who} is self-excluded.`,
        act: (v) => post(`/v1/staff/players/${p.user_id}/self-exclusion`, { term: v.term, reason: v.reason }),
      })
    }}><Ban aria-hidden="true" /> Record self-exclusion</Button>
  )
}

/**
 * Refund to source (ADR 0031): a balance the account cannot withdraw goes back to the number that paid it in. Admins
 * ask; the payout waits in Payouts for a second staff member to approve.
 */
function refundAction(p: PlayerTimeline['player'], balance: number, post: (path: string, body: unknown) => Promise<unknown>, ask: (s: ActionSpec) => void, busy: boolean): ReactNode {
  if (p.status === 'closed' || balance <= 0) return null
  return (
    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
      ask({
        title: `Refund ${kes(balance)} to source?`,
        body: <p>For a balance this account cannot withdraw (suspended, identity refused or never verified). The whole balance goes back to the number that paid the latest top-up, as a withdrawal (the withdrawal tax applies). It waits in Payouts until someone else approves it; rejecting it there puts the money back.</p>,
        fields: [{ name: 'reason', label: 'Reason (goes on the payout and in the audit log)', required: true }],
        confirmLabel: 'Ask for the refund', danger: true, success: 'Refund asked for. A second person approves it in Payouts.',
        act: (v) => post(`/v1/staff/players/${p.user_id}/refund`, { reason: v.reason }),
      })
    }}><Undo2 aria-hidden="true" /> Refund to source</Button>
  )
}

/** Every registered player, newest first, with search, a status filter, suspension (ADR 0019) and each one's timeline. */
export function PlayersPage() {
  const { api } = useSession()
  const [params, setParams] = useSearchParams()
  const [typed, setTyped] = useState('')
  const [q, setQ] = useState('')
  const [status, setStatus] = useState<string>('')
  const load = useLoad((signal) => api.get<{ players: Player[]; next_before: string | null }>('/v1/staff/players',
    { limit: '100', ...(q ? { q } : {}), ...(status ? { status } : {}) }, { signal }), [q, status])
  // the open player: one picked from the list, else one linked to (?player= from the activity log) that the operator
  // has not closed; the URL mirrors it so the link can be shared
  const [picked, setPicked] = useState<string | null>(null)
  const [dismissed, setDismissed] = useState<string | null>(null)
  const linked = params.get('player')
  const open = picked ?? (linked && linked !== dismissed ? linked : null)
  const show = useCallback((id: string | null) => {
    setPicked(id)
    if (id === null) setDismissed(params.get('player'))
    setParams((p) => {
      const n = new URLSearchParams(p)
      if (id) n.set('player', id)
      else n.delete('player')
      return n
    }, { replace: true })
  }, [params, setParams])
  const [detailTick, setDetailTick] = useState(0)
  const reloadList = load.reload
  const reload = useCallback(() => { reloadList(); setDetailTick((t) => t + 1) }, [reloadList])
  const { ask, busy, view } = useConfirmedAction(reload)
  const post = useCallback((path: string, body: unknown) => api.post(path, body), [api])

  const columns = useMemo<ColumnDef<Player>[]>(() => [
    {
      id: 'player', header: 'Player', accessorFn: (p) => `${p.full_name} ${msisdn(p.msisdn)} ${p.email ?? ''} ${p.user_id}`,
      cell: ({ row }) => (
        <Stack primary={row.original.full_name || <span className="font-normal text-muted-foreground">No name yet</span>}
          secondary={<span><span className="tabular-nums">{msisdn(row.original.msisdn)}</span>{row.original.email ? <span className="text-muted-foreground"> · {row.original.email}</span> : null}</span>}>
          <Mono className="text-muted-foreground">{row.original.user_id}</Mono>
        </Stack>
      ),
    },
    {
      id: 'id', header: 'National ID', accessorFn: (p) => p.national_id,
      cell: ({ row }) => (row.original.national_id ? <Mono>{row.original.national_id}</Mono> : <span className="text-sm text-muted-foreground">—</span>),
    },
    { id: 'status', header: 'Status', accessorFn: (p) => `${p.status} ${p.kyc_status}`, cell: ({ row }) => <StatusPills p={row.original} /> },
    { id: 'balance', header: 'Balance', accessorFn: (p) => p.balance_kes, meta: { className: 'text-right tabular-nums' }, cell: ({ row }) => kes(row.original.balance_kes) },
    { id: 'tickets', header: 'Tickets', accessorFn: (p) => p.tickets, meta: { className: 'text-right tabular-nums' }, cell: ({ row }) => row.original.tickets.toLocaleString('en-KE') },
    {
      id: 'seen', header: 'Joined · last sign-in', accessorFn: (p) => p.created_at,
      cell: ({ row }) => <Stack primary={<span className="font-normal">{eat(row.original.created_at)}</span>} secondary={row.original.last_sign_in_at ? `last ${eat(row.original.last_sign_in_at)}` : 'never signed in'} />,
    },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => (
        <Actions>
          <Button type="button" size="sm" variant="secondary" onClick={() => { show(row.original.user_id) }} aria-label={`Open ${msisdn(row.original.msisdn)}`}>Open</Button>
          {playerActions(row.original, post, ask, busy)}
        </Actions>
      ),
    },
  ], [post, ask, busy, show])

  return (
    <section>
      <PageHeader title="Players">
        Every registered account, newest first. Identity decisions are made on the Identity review page and closures on
        Account closures; here you can look a player up, open their whole story (wallet, top-ups, plays, payouts,
        identity, limits and the audit records about them), and suspend or reinstate them. Names and ID numbers come
        from the player’s latest identity submission. Each view is recorded in the audit log, because it shows personal data.
      </PageHeader>
      <form className="mb-4 flex flex-wrap items-center gap-3" onSubmit={(e) => { e.preventDefault(); setQ(typed.trim()) }}>
        <div className="relative w-full max-w-sm">
          <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input aria-label="Phone number, email or user id" placeholder="Phone number, email or user id" value={typed} onChange={(e) => { setTyped(e.target.value) }} className="pl-8" />
        </div>
        <Button type="submit" variant="outline">Search</Button>
        {q ? <Button type="button" variant="ghost" onClick={() => { setTyped(''); setQ('') }}>Clear</Button> : null}
        <Tabs value={status} onValueChange={setStatus} className="ml-auto">
          <TabsList aria-label="Account status" className="h-auto flex-wrap">
            {statuses.map(([s, label]) => <TabsTrigger key={s} value={s} className="cursor-pointer">{label}</TabsTrigger>)}
          </TabsList>
        </Tabs>
      </form>
      {view}
      <Loaded load={load} what="players">
        {({ players, next_before }) =>
          players.length === 0 ? <Empty icon={UserRound}>{q || status ? 'No player matches.' : 'No players yet.'}</Empty> : (
            <>
              <DataTable columns={columns} data={players} rowId={(p) => p.user_id} caption="Players, newest first" description="Every registered player with their balance, plays and last sign-in. Open one for their full timeline." filter="Filter these rows" pageSize={25} highlight={open ?? undefined} />
              {next_before ? <p className="mt-3 text-sm text-muted-foreground">Showing the newest 100. Search by phone number, email or user id to find an older player.</p> : null}
            </>
          )
        }
      </Loaded>
      <Sheet open={open !== null} onOpenChange={(o) => { if (!o) show(null) }}>
        <SheetContent side="right" className="w-full overflow-y-auto sm:max-w-3xl">
          {open ? <PlayerSheet id={open} tick={detailTick} post={post} ask={ask} busy={busy} /> : null}
        </SheetContent>
      </Sheet>
    </section>
  )
}

const txKind: Record<string, string> = {
  deposit: 'Top-up', deposit_excise: 'Excise on top-up', ticket: 'Ticket', ticket_refund: 'Ticket refunded', test_credit: 'Test credit (not real money)', withdrawal: 'Withdrawal', prize: 'Prize', refund: 'Refund', adjustment: 'Adjustment', reversal: 'Reversal',
}
const payoutTone = (state: string): Tone => state === 'succeeded' || state === 'paid' ? 'success' : state === 'failed' || state === 'rejected' ? 'error' : 'pending'
const topUpTone = (status: string): Tone => status === 'credited' ? 'success' : status === 'failed' || status === 'cancelled' || status === 'expired' || status === 'reversed' ? 'error' : 'pending'

function When({ at }: { at: string }) { return <span className="tabular-nums text-muted-foreground">{eat(at)}</span> }

/** A short list on the player's timeline, with what it shows (every table has a description, 2026-11-11). */
function Rows({ children, caption, description }: { children: ReactNode; caption: string; description: string }) {
  return (
    <div className="grid gap-2">
      <p className="m-0 text-[14px] leading-relaxed text-muted-foreground">{description}</p>
      <div className="overflow-hidden rounded-2xl border bg-card shadow-card">
        <table className="w-full text-[14.5px]">
          <caption className="sr-only">{caption}</caption>
          <tbody className="divide-y">{children}</tbody>
        </table>
      </div>
    </div>
  )
}

function Nothing({ children }: { children: ReactNode }) { return <p className="py-6 text-center text-sm text-muted-foreground">{children}</p> }

/** One player's timeline, loaded when the sheet opens; tick reloads it after an action. */
function PlayerSheet({ id, tick, post, ask, busy }: { id: string; tick: number; post: (path: string, body: unknown) => Promise<unknown>; ask: (s: ActionSpec) => void; busy: boolean }) {
  const { api, me } = useSession()
  const admin = can(me.roles, 'admin')
  const load = useLoad((signal) => api.get<PlayerTimeline>(`/v1/staff/players/${encodeURIComponent(id)}`, undefined, { signal }), [id, tick])
  // test credits (ADR 0052): admins, sandbox mode only; the server answers whether they are allowed now
  const testCredit = useLoad((signal) => (admin ? api.get<{ allowed: boolean; max_kes: number }>('/v1/staff/test-credit', undefined, { signal }) : Promise.resolve({ allowed: false, max_kes: 0 })), [admin])
  const [exported, setExported] = useState<{ tone: 'error'; text: string } | { tone: 'success'; file: SavedFile } | null>(null)
  const [exporting, setExporting] = useState(false)
  const download = async () => {
    setExporting(true)
    setExported(null)
    const name = `player-${id}.csv`
    try {
      const { blob, sha256, rows } = await api.download(`/v1/staff/players/${encodeURIComponent(id)}/export`)
      saveBlob(blob, name)
      setExported({ tone: 'success', file: { name, sha256, rows, at: new Date(), note: 'The export is in the activity log.' } })
    } catch (e) {
      setExported({ tone: 'error', text: e instanceof ProblemError ? `${e.title}${e.detail ? `: ${e.detail}` : ''}` : e instanceof Error ? e.message : 'The export failed' })
    } finally {
      setExporting(false)
    }
  }
  const t = load.data
  const p = t?.player
  return (
    <div className="grid gap-5 p-6">
      <SheetHeader className="p-0">
        <SheetTitle className="font-display text-2xl">{p ? p.full_name || 'No name yet' : 'Player'}</SheetTitle>
        {t && p ? (
          <SheetDescription asChild>
            <div className="grid gap-2 text-sm">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span className="tabular-nums text-foreground">{msisdn(p.msisdn)}</span>
                {p.email ? <span>{p.email}</span> : null}
                {p.national_id ? <span>ID <Mono>{p.national_id}</Mono></span> : null}
                <Mono>{p.user_id}</Mono>
              </div>
              <StatusPills p={p} />
              <div className="flex flex-wrap gap-x-6 gap-y-1">
                <span>Balance <strong className="tabular-nums text-foreground">{kes(t.wallet.balance_kes)}</strong></span>
                <span>Owes <strong className={`tabular-nums ${t.wallet.debt_kes > 0 ? 'text-destructive' : 'text-foreground'}`}>{kes(t.wallet.debt_kes)}</strong></span>
                <span>{t.tickets.count.toLocaleString('en-KE')} tickets</span>
                <span>Joined {eat(p.created_at)}</span>
                {p.last_sign_in_at ? <span>Last sign-in {eat(p.last_sign_in_at)}</span> : <span>Never signed in</span>}
              </div>
            </div>
          </SheetDescription>
        ) : <SheetDescription>The player’s timeline: wallet, top-ups, plays, payouts, identity, limits and audit records.</SheetDescription>}
      </SheetHeader>
      <Loaded load={load} what="the player" skeleton={<TableSkeleton />}>
        {(t) => {
          const p = t.player
          return (
          <>
            <div className="flex flex-wrap gap-2">
              {playerActions(p, post, ask, busy)}
              {selfExcludeAction(p, t.limits.restriction?.kind === 'self_exclusion', post, ask, busy)}
              {admin ? refundAction(p, t.wallet.balance_kes, post, ask, busy) : null}
              {testCredit.data?.allowed && p.status !== 'closed' ? (
                <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                  ask({
                    title: 'Add test money to this wallet?',
                    body: <p>Sandbox mode only: for testing tickets while M-Pesa’s sandbox sends no prompts. It is not real money, shows in the wallet as a test credit, comes from its own account in the books and is in the activity log. The server refuses it once the platform is live.</p>,
                    fields: [
                      { name: 'amount', label: `Amount (KES 1 to ${(testCredit.data?.max_kes ?? 100_000).toLocaleString('en-KE')})`, type: 'number', required: true },
                      { name: 'reason', label: 'Reason', required: true },
                    ],
                    initial: { amount: '500', reason: 'Testing tickets: the Daraja sandbox sends no prompts' },
                    confirmLabel: 'Add test money', success: 'Test money added.',
                    act: (v) => post(`/v1/staff/players/${p.user_id}/test-credit`, { amount_kes: Number(v.amount), reason: v.reason }),
                  })
                }}><FlaskConical aria-hidden="true" /> Test credit</Button>
              ) : null}
              {testCredit.data?.allowed && p.status !== 'closed' && !p.phone_verified ? (
                <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                  ask({
                    title: 'Confirm this test account’s phone?',
                    body: <p>Sandbox mode only. In real use a phone is proved by the player’s first M-Pesa top-up, which the sandbox does not deliver; without it the account cannot buy tickets from its wallet. Use it for test accounts only. It is kept on record (the accounts to reset before going live), is in the activity log, and the server refuses it once the platform is live.</p>,
                    fields: [{ name: 'reason', label: 'Reason', required: true }],
                    initial: { reason: 'Test account: the Daraja sandbox sends no prompts' },
                    confirmLabel: 'Confirm the phone', success: 'Phone confirmed for testing.',
                    act: (v) => post(`/v1/staff/players/${p.user_id}/sandbox-phone`, { reason: v.reason }),
                  })
                }}><FlaskConical aria-hidden="true" /> Confirm phone (sandbox)</Button>
              ) : null}
              <Button type="button" size="sm" variant="outline" disabled={exporting} onClick={() => void download()}>
                <Download aria-hidden="true" />{exporting ? 'Preparing…' : 'Download player pack (CSV)'}
              </Button>
            </div>
            {exported?.tone === 'success' ? <ExportReceipt file={exported.file} className="my-0" /> : null}
            {exported?.tone === 'error' ? <p role="status" className="m-0 rounded-2xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-[14.5px] font-medium text-destructive">{exported.text}</p> : null}
            <Tabs defaultValue="wallet">
              <TabsList aria-label="Sections" className="h-auto flex-wrap">
                <TabsTrigger value="wallet">Wallet</TabsTrigger>
                <TabsTrigger value="topups">Top-ups</TabsTrigger>
                <TabsTrigger value="tickets">Tickets</TabsTrigger>
                <TabsTrigger value="payouts">Payouts</TabsTrigger>
                <TabsTrigger value="identity">Identity &amp; sessions</TabsTrigger>
                <TabsTrigger value="limits">Limits</TabsTrigger>
                <TabsTrigger value="activity">Activity</TabsTrigger>
              </TabsList>
              <TabsContent value="wallet" className="mt-3 grid gap-2">
                <p className="text-sm text-muted-foreground">The last {t.wallet.transactions.length} movements; credits positive, debits negative. The full list is in the player pack.</p>
                {t.wallet.transactions.length === 0 ? <Nothing>No money has moved yet.</Nothing> : (
                  <Rows caption="Wallet movements" description="The last 50 credits and debits of the wallet, each with the ledger journal behind it.">
                    {t.wallet.transactions.map((x) => (
                      <tr key={x.id} className="align-top">
                        <td className="px-3 py-2"><When at={x.created_at} /></td>
                        <td className="px-3 py-2"><Stack primary={txKind[x.kind] ?? x.kind} secondary={x.reference ? <Mono>{x.reference}</Mono> : undefined} /></td>
                        <td className={`px-3 py-2 text-right tabular-nums ${x.amount_kes < 0 ? '' : 'text-success'}`}>{kes(x.amount_kes)}</td>
                      </tr>
                    ))}
                  </Rows>
                )}
              </TabsContent>
              <TabsContent value="topups" className="mt-3 grid gap-2">
                {t.top_ups.length === 0 ? <Nothing>No top-ups yet.</Nothing> : (
                  <Rows caption="Top-ups" description="The last 20 M-Pesa top-ups, with what M-Pesa confirmed.">
                    {t.top_ups.map((x) => (
                      <tr key={x.id} className="align-top">
                        <td className="px-3 py-2"><When at={x.created_at} /></td>
                        <td className="px-3 py-2">
                          <Stack primary={<Pill tone={topUpTone(x.status)}>{x.status.replaceAll('_', ' ')}</Pill>} secondary={x.failure_reason ? x.failure_reason.replaceAll('_', ' ') : x.channel === 'stk' ? 'M-Pesa prompt' : 'Paybill'}>
                            {x.receipt ? <ReceiptCode value={x.receipt} /> : null}
                          </Stack>
                        </td>
                        <td className="px-3 py-2 text-right tabular-nums">{kes(x.amount_confirmed_kes ?? x.amount_requested_kes)}</td>
                        <td className="px-3 py-2 text-right"><Button asChild size="sm" variant="ghost"><Link to={`/topups?topup=${encodeURIComponent(x.id)}`}>Open top-up</Link></Button></td>
                      </tr>
                    ))}
                  </Rows>
                )}
              </TabsContent>
              <TabsContent value="tickets" className="mt-3 grid gap-2">
                <p className="text-sm text-muted-foreground">{t.tickets.count.toLocaleString('en-KE')} paid tickets in all; the last {t.tickets.last.length} here.</p>
                {t.tickets.last.length === 0 ? <Nothing>No tickets yet.</Nothing> : (
                  <Rows caption="Tickets" description="The last 20 tickets, with what each has won so far.">
                    {t.tickets.last.map((x) => (
                      <tr key={x.ticket_id} className="align-top">
                        <td className="px-3 py-2"><When at={x.created_at} /></td>
                        <td className="px-3 py-2"><Stack primary={<Link to={`/tickets?ticket=${encodeURIComponent(x.ticket_number)}`} className="font-mono">{x.ticket_number}</Link>} secondary={x.won_kes > 0 ? `won ${kes(x.won_kes)}` : `bought ${x.purchase_date}`} /></td>
                        <td className="px-3 py-2"><Pill tone={x.status === 'paid' ? 'success' : 'warning'}>{x.status}</Pill></td>
                        <td className="px-3 py-2 text-right tabular-nums">{kes(x.price_kes)}</td>
                      </tr>
                    ))}
                  </Rows>
                )}
              </TabsContent>
              <TabsContent value="payouts" className="mt-3 grid gap-2">
                {t.payouts.length === 0 ? <Nothing>No payouts yet.</Nothing> : (
                  <Rows caption="Payouts" description="Withdrawals, prizes and refunds paid to the player, with the M-Pesa receipt once paid.">
                    {t.payouts.map((x) => (
                      <tr key={x.id} className="align-top">
                        <td className="px-3 py-2"><When at={x.created_at} /></td>
                        <td className="px-3 py-2"><Stack primary={<span className="capitalize">{x.kind}</span>} secondary={x.receipt ? <ReceiptCode value={x.receipt} /> : <Mono className="text-muted-foreground">{x.id}</Mono>} /></td>
                        <td className="px-3 py-2"><Pill tone={payoutTone(x.state)}>{x.state.replaceAll('_', ' ')}</Pill></td>
                        <td className="px-3 py-2 text-right tabular-nums"><Stack primary={kes(x.net_kes)} secondary={x.tax_kes > 0 ? `${kes(x.gross_kes)} less ${kes(x.tax_kes)} tax` : undefined} /></td>
                      </tr>
                    ))}
                  </Rows>
                )}
                <Button asChild size="sm" variant="ghost" className="justify-self-start"><Link to="/payouts">Open payouts</Link></Button>
              </TabsContent>
              <TabsContent value="identity" className="mt-3 grid gap-4">
                <section className="grid gap-2">
                  <h3 className="text-sm font-semibold">Identity submissions</h3>
                  {t.identity.kyc.length === 0 ? <Nothing>No submission yet.</Nothing> : (
                    <Rows caption="Identity submissions" description="Each identity check: its outcome, and who reviewed it.">
                      {t.identity.kyc.map((x) => (
                        <tr key={x.id} className="align-top">
                          <td className="px-3 py-2"><When at={x.created_at} /></td>
                          <td className="px-3 py-2"><Stack primary={<Pill tone={x.status === 'verified' ? 'success' : x.status === 'rejected' || x.status === 'mismatch' ? 'error' : 'pending'}>{x.status.replaceAll('_', ' ')}</Pill>} secondary={x.reviewed_by ? <>by <Mono>{x.reviewed_by}</Mono>{x.reason ? ` · ${x.reason}` : ''}</> : x.provider} /></td>
                        </tr>
                      ))}
                    </Rows>
                  )}
                </section>
                <section className="grid gap-2">
                  <h3 className="text-sm font-semibold">Sign-ins</h3>
                  {t.identity.sessions.length === 0 ? <Nothing>Never signed in.</Nothing> : (
                    <Rows caption="Sign-ins" description="The last 10 sessions, with the device and its attestation verdict.">
                      {t.identity.sessions.map((x) => (
                        <tr key={x.id} className="align-top">
                          <td className="px-3 py-2"><When at={x.created_at} /></td>
                          <td className="px-3 py-2"><Stack primary={<span className="capitalize">{x.platform || 'unknown platform'}</span>} secondary={x.revoked_at ? `ended ${eat(x.revoked_at)} (${(x.revoked_reason ?? '').replaceAll('_', ' ')})` : 'still open'} /></td>
                          <td className="px-3 py-2">{x.device_verdict === 'none' ? null : <Pill tone={x.device_verdict === 'passed' ? 'success' : 'error'}>device {x.device_verdict}</Pill>}</td>
                        </tr>
                      ))}
                    </Rows>
                  )}
                </section>
                <section className="grid gap-2">
                  <h3 className="text-sm font-semibold">Account status</h3>
                  {t.identity.status_history.length === 0 ? <Nothing>No status change recorded.</Nothing> : (
                    <Rows caption="Account status" description="Every change of the account’s status, with who made it and why.">
                      {t.identity.status_history.map((x) => (
                        <tr key={x.id} className="align-top">
                          <td className="px-3 py-2"><When at={x.at} /></td>
                          <td className="px-3 py-2"><Stack primary={<Pill tone={x.to === 'active' ? 'success' : 'error'}>{x.from ? `${x.from} → ${x.to}` : x.to}</Pill>} secondary={<>{x.actor_type === 'staff' && x.actor ? <>by <Mono>{x.actor}</Mono></> : x.actor_type ?? 'not named'}{x.reason ? ` · ${x.reason}` : ''}</>} /></td>
                        </tr>
                      ))}
                    </Rows>
                  )}
                </section>
                <section className="grid gap-2">
                  <h3 className="text-sm font-semibold">Where from</h3>
                  {t.identity.locations.length === 0 ? <Nothing>No location recorded.</Nothing> : (
                    <Rows caption="Where from" description="The country the network reported for sign-ups and money moves.">
                      {t.identity.locations.map((x) => (
                        <tr key={x.id} className="align-top">
                          <td className="px-3 py-2"><When at={x.at} /></td>
                          <td className="px-3 py-2"><Stack primary={<Mono>{x.country ?? 'unknown'}</Mono>} secondary={x.action === 'topup' ? 'top-up' : x.action} /></td>
                          <td className="px-3 py-2">{x.refused ? <Pill tone="error">refused</Pill> : null}</td>
                        </tr>
                      ))}
                    </Rows>
                  )}
                  <p className="text-xs text-muted-foreground">The country the network edge reports for the address. A signal, not proof: a VPN changes it.</p>
                </section>
                {t.identity.closure_requested_at ? <p className="text-sm">Asked to close the account on {eat(t.identity.closure_requested_at)}. <Link to="/closures">Open closures</Link></p> : null}
              </TabsContent>
              <TabsContent value="limits" className="mt-3 grid gap-3">
                {t.limits.restriction ? (
                  <p className="rounded-xl border border-warning/40 bg-warning/10 px-3 py-2 text-sm">
                    {t.limits.restriction.kind === 'timeout' ? 'In a time-out' : 'Self-excluded'}{t.limits.restriction.until ? ` until ${eat(t.limits.restriction.until)}` : ' permanently'}. Top-ups and ticket purchases are refused.
                  </p>
                ) : <p className="text-sm text-muted-foreground">No time-out or self-exclusion in force.</p>}
                {([['deposit', 'Deposit limits', 'No deposit limits set.', 'The deposit limits the player set, and raises waiting out their cooling-off.', t.limits.deposit],
                  ['spend', 'Spending limits', 'No spending limits set.', 'What the player allows themselves to spend on tickets, and raises waiting out their cooling-off.', t.limits.spend ?? []],
                  ['loss', 'Loss limits', 'No loss limits set.', 'What the player allows themselves to lose: spent on tickets less prizes won, and raises waiting out their cooling-off.', t.limits.loss ?? []],
                  ['session', 'Play-time limits', 'No play-time limit set.', 'How many minutes a day the player allows themselves to be active; at the limit, ticket purchases and top-ups are refused until midnight.', t.limits.session ?? []]] as const).map(([key, caption, none, description, list]) => (
                  list.length === 0 ? <p key={key} className="text-sm text-muted-foreground">{none}</p> : (
                    <Rows key={key} caption={caption} description={description}>
                      {list.map((x) => (
                        <tr key={`${x.period}-${x.pending ? 'pending' : 'current'}`}>
                          <td className="px-3 py-2 capitalize">{x.period}</td>
                          <td className="px-3 py-2 tabular-nums">{key === 'session' ? `${x.amount_kes} min a day` : kes(x.amount_kes)}</td>
                          <td className="px-3 py-2 text-muted-foreground">{x.pending ? `a raise, from ${eat(x.effective_from)}` : `since ${eat(x.effective_from)}`}</td>
                        </tr>
                      ))}
                    </Rows>
                  )
                ))}
                {t.limits.reality_check_minutes === undefined ? null : (
                  <p className="text-sm text-muted-foreground">
                    {t.limits.reality_check_minutes === 0
                      ? 'The player turned off the reminders of how long they have played.'
                      : `The app reminds the player how long they have played every ${t.limits.reality_check_minutes} minutes.`}
                  </p>
                )}
              </TabsContent>
              <TabsContent value="activity" className="mt-3 grid gap-2">
                <p className="text-sm text-muted-foreground">The last {t.events.length} audit records about this player. <Link to={`/activity?entity_id=${encodeURIComponent(p.user_id)}`}>Everything, in the activity log</Link>.</p>
                {t.events.length === 0 ? <Nothing>Nothing recorded yet.</Nothing> : (
                  <Rows caption="Audit records about the player" description="The last 50 actions in the audit log by or about the player.">
                    {t.events.map((e: AuditEvent) => (
                      <tr key={e.id} className="align-top">
                        <td className="px-3 py-2"><When at={e.at} /></td>
                        <td className="px-3 py-2">
                          <Stack primary={<Mono>{e.action}</Mono>} secondary={<span><span className="capitalize">{e.actor_type}</span>{e.actor_id && e.actor_id !== p.user_id ? <> <Mono>{e.actor_id}</Mono></> : null}</span>}>
                            {Object.keys(e.details).length > 0 ? <span className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{Object.entries(e.details).map(([k, v]) => `${k.replaceAll('_', ' ')}: ${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' · ')}</span> : null}
                          </Stack>
                        </td>
                      </tr>
                    ))}
                  </Rows>
                )}
              </TabsContent>
            </Tabs>
          </>
          )
        }}
      </Loaded>
    </div>
  )
}

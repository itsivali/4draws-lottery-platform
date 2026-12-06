import type { ColumnDef } from '@tanstack/react-table'
import { Search, Ticket as TicketIcon, Trophy } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill, type Tone } from '../components/ui'
import { useSession } from '../context'
import { eat, kes } from '../format'
import { usePages } from '../hooks'
import { can } from '../roles'
import type { Participation, Ticket } from '../types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

const drawTone: Record<Participation['draw_status'], Tone> = {
  scheduled: 'neutral', open: 'neutral', frozen: 'pending', signed: 'pending', conducted: 'pending', approved: 'success', paid: 'success', voided: 'error',
}

const short: Record<Participation['draw_type'], string> = { daily: 'Day', weekly: 'Week', monthly: 'Month', quarterly: 'Quarter' }

/** A ticket's four draws, each with its state and any prize the ticket won in it. */
export function TicketDraws({ draws }: { draws: Participation[] }) {
  return (
    <ul className="m-0 flex list-none flex-wrap gap-1 p-0">
      {draws.map((p) => (
        <li key={p.draw_type}>
          <Pill tone={p.won ? 'success' : drawTone[p.draw_status]}>
            {p.won ? <Trophy aria-hidden="true" className="size-3" /> : null}
            {short[p.draw_type]}
            <span className="sr-only"> draw {p.period_start} to {p.period_end}, {p.draw_status}</span>
            {p.won ? <span> · #{p.prize_rank} {kes(p.prize_kes ?? 0)}</span> : null}
          </Pill>
        </li>
      ))}
    </ul>
  )
}

/** Every ticket, newest first, by number, player or status (ADR 0043). Admins may refund one while its draws are open. */
export function TicketsPage() {
  const { api, me } = useSession()
  const [params, setParams] = useSearchParams()
  const [typed, setTyped] = useState(params.get('ticket') ?? '')
  const number = params.get('ticket') ?? ''
  const player = params.get('player') ?? ''
  const status = params.get('status') ?? ''
  const load = usePages((before, signal) =>
    api.get<{ tickets: Ticket[]; next_before: string | null }>('/v1/staff/tickets',
      { limit: '50', ...(number ? { number } : {}), ...(player ? { player } : {}), ...(status ? { status } : {}), ...(before === null ? {} : { before }) }, { signal })
      .then((r) => ({ rows: r.tickets, next: r.next_before })), [number, player, status])
  const { ask, busy, view } = useConfirmedAction(load.reload)
  const admin = can(me.roles, 'admin')

  const columns = useMemo<ColumnDef<Ticket>[]>(() => [
    {
      id: 'number', header: 'Ticket', accessorFn: (t) => t.ticket_number,
      cell: ({ row }) => <Stack primary={<span className="font-mono font-semibold tracking-wider">{row.original.ticket_number}</span>} secondary={`bought ${eat(row.original.purchased_at)}`} />,
    },
    {
      id: 'player', header: 'Player', accessorFn: (t) => t.player_id,
      cell: ({ row }) => <Link to={`/players?player=${encodeURIComponent(row.original.player_id)}`}><Mono>{row.original.player_id}</Mono></Link>,
    },
    { id: 'price', header: 'Price', accessorFn: (t) => t.price_kes, meta: { className: 'text-right tabular-nums' }, cell: ({ row }) => kes(row.original.price_kes) },
    {
      id: 'status', header: 'Status', accessorFn: (t) => t.status,
      cell: ({ row }) => (
        <Stack primary={<Pill tone={row.original.status === 'paid' ? 'neutral' : 'warning'}><span className="capitalize">{row.original.status}</span></Pill>}
          secondary={row.original.refund_reason ? `refunded: ${row.original.refund_reason}` : `price version ${row.original.config_version}`} />
      ),
    },
    { id: 'draws', header: 'Draws', enableSorting: false, accessorFn: (t) => t.draws.map((d) => d.draw_status).join(' '), cell: ({ row }) => <TicketDraws draws={row.original.draws} /> },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const t = row.original
        const refundable = admin && t.status === 'paid' && t.draws.every((d) => d.draw_status === 'open')
        if (!refundable) return null
        return (
          <Actions>
            <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
              ask({
                title: `Refund ticket ${t.ticket_number}?`,
                body: <p>{kes(t.price_kes)} goes back to the player’s wallet and exactly what the ticket gave each jackpot and the operator is taken back. The ticket leaves its four draws. Allowed only while all four are still open.</p>,
                fields: [{ name: 'reason', label: 'Reason', required: true }],
                confirmLabel: 'Refund',
                danger: true,
                success: 'The ticket was refunded.',
                act: (v) => api.post(`/v1/staff/tickets/${t.id}/refund`, { reason: v.reason }),
              })
            }}>Refund</Button>
          </Actions>
        )
      },
    },
  ], [admin, api, ask, busy])

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params)
    if (v) next.set(k, v)
    else next.delete(k)
    setParams(next, { replace: true })
  }

  return (
    <section>
      <PageHeader title="Tickets">
        Every ticket, newest first. Each ticket is one entry in the draw of the day, week, month and quarter it was bought
        in; its number is drawn at random by the server and never changes.
      </PageHeader>
      {view}
      <form className="mb-4 flex flex-wrap items-center gap-3" onSubmit={(e) => { e.preventDefault(); set('ticket', typed.trim().toUpperCase()) }}>
        <div className="relative w-full max-w-sm">
          <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input aria-label="Ticket number (or its start)" placeholder="Ticket number, e.g. 4D7K-M2QX" value={typed} onChange={(e) => { setTyped(e.target.value) }} className="pl-8 font-mono uppercase" />
        </div>
        <select aria-label="Status" className="h-9 rounded-md border bg-background px-2 text-sm" value={status} onChange={(e) => { set('status', e.target.value) }}>
          <option value="">Paid and refunded</option>
          <option value="paid">Paid</option>
          <option value="refunded">Refunded</option>
        </select>
        <Button type="submit" variant="outline">Search</Button>
        {number || player || status ? <Button type="button" variant="ghost" onClick={() => { setTyped(''); setParams(new URLSearchParams(), { replace: true }) }}>Clear</Button> : null}
      </form>
      <Loaded load={load} what="tickets">
        {(list) =>
          list.length === 0 ? <Empty icon={TicketIcon}>{number || player || status ? 'No ticket matches.' : 'No tickets yet.'}</Empty> : (
            <DataTable columns={columns} data={list} rowId={(t) => t.id} caption="Tickets, newest first" description="Each ticket with its player, price, status and its four draws." filter="Filter these rows"
              more={{ has: load.more, loading: load.loadingMore, load: load.loadMore }} />
          )
        }
      </Loaded>
    </section>
  )
}

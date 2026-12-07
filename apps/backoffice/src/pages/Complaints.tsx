import type { ColumnDef } from '@tanstack/react-table'
import { MessageSquareWarning } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { useSession } from '../context'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill, type Tone } from '../components/ui'
import { eat } from '../format'
import { useLoad } from '../hooks'
import type { Complaint } from '../types'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

export const categoryLabels: Record<string, string> = {
  payment: 'Payment', ticket: 'Ticket', draw: 'Draw', prize: 'Prize', withdrawal: 'Withdrawal', account: 'Account',
  responsible_gambling: 'Responsible gambling', other: 'Other',
}
const statusLabels: Record<string, [Tone, string]> = {
  open: ['error', 'New'], acknowledged: ['pending', 'In progress'], awaiting_player: ['neutral', 'Waiting for the player'],
  resolved: ['success', 'Resolved'], escalated: ['warning', 'Referred to the regulator'],
}
const stepLabels: Record<string, string> = {
  lodged: 'Lodged', acknowledged: 'Acknowledged', assigned: 'Assigned', note: 'Staff note', reply: 'Reply to the player',
  player_message: 'From the player', resolved: 'Resolved', escalated: 'Referred to the regulator', reopened: 'Reopened',
}

function due(c: Complaint): { text: string; late: boolean } {
  if (c.status === 'resolved' || c.status === 'escalated') return { text: c.resolved_at ? `Answered ${eat(c.resolved_at)}` : 'Answered', late: false }
  const now = Date.now()
  if (!c.acknowledged_at && Date.parse(c.acknowledge_by) < now) return { text: `Not acknowledged; was due ${eat(c.acknowledge_by)}`, late: true }
  const late = Date.parse(c.answer_by) < now
  return { text: `${late ? 'Answer was due' : 'Answer by'} ${eat(c.answer_by)}`, late }
}

/**
 * Complaints and disputes (ADR 0050): lodged by players in the app or logged here from an email or a call. Acknowledge
 * within 48 hours, answer in writing within 14 days; replies and the outcome reach the player, notes stay here.
 */
export function ComplaintsPage() {
  const { api } = useSession()
  const [view, setView] = useState('open')
  const load = useLoad((signal) => api.get<{ complaints: Complaint[] }>('/v1/staff/complaints', { view }, { signal }), [view])
  const [open, setOpen] = useState<Complaint | null>(null)
  const refresh = () => {
    load.reload()
    if (open) void api.get<Complaint>(`/v1/staff/complaints/${open.id}`).then(setOpen)
  }
  const { ask, busy, view: dialog } = useConfirmedAction(refresh)
  const act = (c: Complaint, body: Record<string, unknown>) => api.post(`/v1/staff/complaints/${c.id}/actions`, body)

  const columns = useMemo<ColumnDef<Complaint>[]>(() => [
    {
      id: 'complaint', header: 'Complaint', accessorFn: (c) => `${c.reference} ${c.subject} ${c.related}`,
      cell: ({ row }) => <Stack primary={<span className="font-normal">{row.original.subject}</span>} secondary={<><Mono>{row.original.reference}</Mono> · {categoryLabels[row.original.category] ?? row.original.category}</>} />,
    },
    {
      id: 'who', header: 'From', accessorFn: (c) => c.user_id ?? c.contact,
      cell: ({ row }) => row.original.user_id
        ? <Link className="underline-offset-4 hover:underline" to={`/players?player=${row.original.user_id}`}>Player</Link>
        : <span>{row.original.contact} <span className="text-xs text-muted-foreground">({row.original.channel})</span></span>,
    },
    {
      id: 'status', header: 'Status', accessorFn: (c) => c.status,
      cell: ({ row }) => {
        const [tone, label] = statusLabels[row.original.status] ?? ['neutral', row.original.status]
        const d = due(row.original)
        return <Stack primary={<Pill tone={tone}>{label}</Pill>} secondary={<span className={d.late ? 'text-destructive' : ''}>{d.text}</span>} />
      },
    },
    { id: 'assigned', header: 'Handled by', accessorFn: (c) => c.assigned_to ?? '', cell: ({ row }) => (row.original.assigned_to ? <Mono>{row.original.assigned_to}</Mono> : <span className="text-muted-foreground">Nobody yet</span>) },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => (
        <Actions>
          <Button type="button" size="sm" variant="outline" onClick={() => { void api.get<Complaint>(`/v1/staff/complaints/${row.original.id}`).then(setOpen) }}>Open {row.original.reference}</Button>
        </Actions>
      ),
    },
  ], [api])

  const closed = open !== null && (open.status === 'resolved' || open.status === 'escalated')

  return (
    <section>
      <PageHeader title="Complaints" actions={
        <Button type="button" disabled={busy} onClick={() => {
          ask({
            title: 'Log a complaint', body: <p>One that came by email, phone or in person. Give the player’s id if they have an account, otherwise how to reach them.</p>,
            fields: [
              { name: 'channel', label: 'How it came', type: 'radio', required: true, options: [{ value: 'email', label: 'Email' }, { value: 'phone', label: 'Phone' }, { value: 'other', label: 'Other' }] },
              { name: 'category', label: 'About', type: 'radio', required: true, options: Object.entries(categoryLabels).map(([value, label]) => ({ value, label })) },
              { name: 'user_id', label: 'Player id (if they have an account)' },
              { name: 'contact', label: 'Email or phone to answer (without an account)' },
              { name: 'subject', label: 'Subject', required: true },
              { name: 'description', label: 'What happened', required: true },
              { name: 'related', label: 'Receipt, ticket or draw it concerns' },
            ],
            initial: { channel: 'email' }, confirmLabel: 'Log complaint', success: 'Complaint logged.',
            act: (v) => api.post('/v1/staff/complaints', { channel: v.channel, category: v.category, user_id: v.user_id || null, contact: v.contact ?? '',
              subject: v.subject, description: v.description, related: v.related ?? '' }),
          })
        }}>Log a complaint</Button>
      }>
        Players’ complaints, the oldest deadline first. Acknowledge within 48 hours and answer in writing within 14 days; an alert goes out when
        either is missed. Replies and the outcome reach the player; notes stay here.
      </PageHeader>
      {dialog}
      <Tabs value={view} onValueChange={setView}>
        <TabsList aria-label="Complaints" className="h-auto flex-wrap">
          <TabsTrigger value="open" className="cursor-pointer">Open</TabsTrigger>
          <TabsTrigger value="closed" className="cursor-pointer">Answered</TabsTrigger>
        </TabsList>
      </Tabs>
      <div className="mt-3">
        <Loaded load={load} what="complaints">
          {({ complaints }) => complaints.length === 0 ? <Empty icon={MessageSquareWarning}>{view === 'open' ? 'No open complaints.' : 'No answered complaints yet.'}</Empty> : (
            <DataTable columns={columns} data={complaints} rowId={(c) => c.id} caption="Complaints" description="Each complaint with who it is from, where it stands and its deadline." filter="Search by reference, subject or receipt" />
          )}
        </Loaded>
      </div>
      <Dialog open={open !== null} onOpenChange={(o) => { if (!o) setOpen(null) }}>
        <DialogContent className="max-h-[88vh] overflow-y-auto sm:max-w-[680px]">
          {open ? (
            <>
              <DialogHeader>
                <DialogTitle>{open.reference}: {open.subject}</DialogTitle>
                <DialogDescription>{categoryLabels[open.category] ?? open.category} · {(statusLabels[open.status] ?? ['neutral', open.status])[1]} · {due(open).text}{open.related ? ` · ${open.related}` : ''}</DialogDescription>
              </DialogHeader>
              <ol className="grid gap-2 text-sm">
                {(open.events ?? []).map((e) => (
                  <li key={e.id} className={`rounded-lg border p-2 ${e.to_player ? '' : 'border-dashed bg-muted/40'}`}>
                    <div className="text-xs text-muted-foreground">{stepLabels[e.kind] ?? e.kind} · {eat(e.at)} · <Mono>{e.actor}</Mono>{e.to_player ? '' : ' · not shown to the player'}</div>
                    {e.body ? <div className="whitespace-pre-wrap">{e.body}</div> : null}
                  </li>
                ))}
              </ol>
              {open.outcome ? <p className="text-sm"><strong>Outcome{open.upheld === null ? '' : open.upheld ? ' (upheld)' : ' (not upheld)'}:</strong> {open.outcome}</p> : null}
              <div className="flex flex-wrap gap-2">
                {closed ? (
                  <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                    ask({ title: `Reopen ${open.reference}?`, body: <p>The earlier answer no longer stands; the player is told it is being looked at again.</p>, fields: [{ name: 'body', label: 'Why (the player sees this)', required: true }],
                      confirmLabel: 'Reopen', success: 'Reopened.', act: (v) => act(open, { kind: 'reopen', body: v.body }) })
                  }}>Reopen</Button>
                ) : (
                  <>
                    {!open.acknowledged_at ? (
                      <Button type="button" size="sm" disabled={busy} onClick={() => {
                        ask({ title: `Acknowledge ${open.reference}`, body: <p>The player is told we have it and when to expect the answer. Leave the message empty for the usual words.</p>,
                          fields: [{ name: 'body', label: 'Message to the player (optional)' }], confirmLabel: 'Acknowledge', success: 'Acknowledged.',
                          act: (v) => act(open, { kind: 'acknowledge', body: v.body ?? '' }) })
                      }}>Acknowledge</Button>
                    ) : null}
                    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                      ask({ title: `Take ${open.reference}?`, body: <p>It is assigned to you.</p>, confirmLabel: 'Take it', success: 'It is yours.', act: () => act(open, { kind: 'assign' }) })
                    }}>Take it</Button>
                    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                      ask({ title: 'Add a note', body: <p>For staff only: what was found or done.</p>, fields: [{ name: 'body', label: 'Note', required: true }],
                        confirmLabel: 'Add note', success: 'Note added.', act: (v) => act(open, { kind: 'note', body: v.body }) })
                    }}>Note</Button>
                    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                      ask({ title: 'Reply to the player', body: <p>The player sees this in the app.</p>,
                        fields: [{ name: 'body', label: 'Reply', required: true }, { name: 'await_player', label: 'Wait for the player to answer', type: 'checkbox' }],
                        confirmLabel: 'Send reply', success: 'Reply sent.', act: (v) => act(open, { kind: 'reply', body: v.body, await_player: v.await_player === 'true' }) })
                    }}>Reply</Button>
                    <Button type="button" size="sm" disabled={busy} onClick={() => {
                      ask({ title: `Resolve ${open.reference}`, body: <p>The written answer, with the reasons. The player sees it; it closes the complaint.</p>,
                        fields: [{ name: 'upheld', label: 'Was the complaint upheld?', type: 'radio', required: true, options: [{ value: 'yes', label: 'Upheld' }, { value: 'no', label: 'Not upheld' }] },
                          { name: 'body', label: 'Outcome and reasons', required: true }],
                        confirmLabel: 'Resolve', success: 'Resolved.', act: (v) => act(open, { kind: 'resolve', body: v.body, upheld: v.upheld === 'yes' }) })
                    }}>Resolve</Button>
                    <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                      ask({ title: `Refer ${open.reference} to the regulator?`, body: <p>When the player is not satisfied with our answer and takes it to the regulator, or we refer it ourselves.</p>,
                        fields: [{ name: 'body', label: 'What was referred and to whom', required: true }], confirmLabel: 'Record referral', success: 'Referral recorded.',
                        act: (v) => act(open, { kind: 'escalate', body: v.body }) })
                    }}>Refer to regulator</Button>
                  </>
                )}
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </section>
  )
}

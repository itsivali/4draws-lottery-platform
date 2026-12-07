import type { ColumnDef } from '@tanstack/react-table'
import { ClipboardCheck, FileCheck2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useSession } from '../context'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill, type ConfirmField, type Tone } from '../components/ui'
import { eat } from '../format'
import { can } from '../roles'
import { useLoad } from '../hooks'
import type { ChangeRecord, Licence, Requirement, RequirementDetail } from '../types'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

export const statusLabels: Record<string, string> = {
  gap: 'Gap', planned: 'Planned', partial: 'Partly done', implemented: 'Implemented', technically_verified: 'Technically verified',
  awaiting_external_evidence: 'Awaiting external evidence', externally_approved: 'Externally approved', blocked: 'Blocked',
  counsel: 'Needs counsel', owner: 'Owner to act', review: 'To review', not_applicable: 'Not applicable',
}
const statusTone: Record<string, Tone> = {
  gap: 'error', blocked: 'error', planned: 'pending', partial: 'warning', counsel: 'warning', owner: 'warning', review: 'warning',
  implemented: 'success', technically_verified: 'success', awaiting_external_evidence: 'pending', externally_approved: 'success', not_applicable: 'neutral',
}
const licenceLabels: Record<string, string> = {
  not_applied: 'Not applied for', applied: 'Applied', active: 'Active', renewal_due: 'Renewal due', expired: 'Expired', revoked: 'Revoked',
}
const licenceTone: Record<string, Tone> = { not_applied: 'neutral', applied: 'pending', active: 'success', renewal_due: 'warning', expired: 'error', revoked: 'error' }

const today = () => new Date().toISOString().slice(0, 10)
const daysUntil = (date: string) => Math.round((Date.parse(`${date}T00:00:00Z`) - Date.parse(`${today()}T00:00:00Z`)) / 86_400_000)
const reasonField: ConfirmField = { name: 'reason', label: 'Reason (kept with the change)', required: true }

function History({ items }: { items: ChangeRecord[] }) {
  if (items.length === 0) return <p className="text-sm text-muted-foreground">No changes since the register was seeded.</p>
  return (
    <ol className="grid gap-2 text-sm">
      {items.map((h) => (
        <li key={h.id} className="rounded-lg border p-2">
          <div className="text-xs text-muted-foreground">{eat(h.at)} · <Mono>{h.changed_by}</Mono></div>
          <div>{h.reason}</div>
          <ul className="mt-1 text-xs text-muted-foreground">
            {Object.entries(h.changes).map(([field, [from, to]]) => (
              <li key={field}><strong>{field.replaceAll('_', ' ')}</strong>: {String(from) || '—'} → {String(to) || '—'}</li>
            ))}
          </ul>
        </li>
      ))}
    </ol>
  )
}

/**
 * The compliance register (ADR 0049): every requirement the platform must meet, where it stands and what proves it, and
 * the licences and registrations held. Everyone reads it; admins change it, each change with a reason. It records
 * what counsel and the regulator say; it does not decide what the law requires.
 */
export function RegisterPage() {
  const { api, me } = useSession()
  const admin = can(me.roles, 'admin')
  const [tab, setTab] = useState('requirements')
  const reqs = useLoad((signal) => api.get<{ requirements: Requirement[]; statuses: string[] }>('/v1/staff/register/requirements', undefined, { signal }))
  const lics = useLoad((signal) => api.get<{ licences: Licence[]; statuses: string[] }>('/v1/staff/register/licences', undefined, { signal }))
  const { ask, busy, view: dialog } = useConfirmedAction(() => { reqs.reload(); lics.reload() })
  const [detail, setDetail] = useState<RequirementDetail | null>(null)
  const [licHistory, setLicHistory] = useState<{ licence: Licence; history: ChangeRecord[] } | null>(null)

  const columns = useMemo<ColumnDef<Requirement>[]>(() => [
    { id: 'id', header: 'ID', accessorFn: (r) => r.id, cell: ({ row }) => <Mono>{row.original.id}</Mono> },
    {
      id: 'requirement', header: 'Requirement', accessorFn: (r) => `${r.requirement} ${r.area} ${r.source}`,
      cell: ({ row }) => <Stack primary={<span className="font-normal">{row.original.requirement}</span>} secondary={`${row.original.area}${row.original.source ? ` · ${row.original.source}` : ''}`} />,
    },
    { id: 'status', header: 'Status', accessorFn: (r) => statusLabels[r.status] ?? r.status, cell: ({ row }) => <Pill tone={statusTone[row.original.status] ?? 'neutral'}>{statusLabels[row.original.status] ?? row.original.status}</Pill> },
    {
      id: 'owner', header: 'Owner and review', accessorFn: (r) => `${r.owner} ${r.review_due ?? ''}`,
      cell: ({ row }) => {
        const r = row.original
        const overdue = r.review_due !== null && r.review_due < today() && r.status !== 'externally_approved' && r.status !== 'not_applicable'
        return <Stack primary={r.owner || <span className="text-muted-foreground">No owner</span>} secondary={r.review_due ? <span className={overdue ? 'text-destructive' : ''}>{overdue ? 'Review overdue since ' : 'Review by '}{r.review_due}</span> : 'No review date'} />
      },
    },
    { id: 'evidence', header: 'Evidence', accessorFn: (r) => r.evidence, cell: ({ row }) => <span className="tabular-nums">{row.original.evidence}</span> },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const r = row.original
        return (
          <Actions>
            <Button type="button" size="sm" variant="outline" onClick={() => {
              void api.get<RequirementDetail>(`/v1/staff/register/requirements/${r.id}`).then(setDetail)
            }}>Open {r.id}</Button>
            {admin ? (
              <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                ask({
                  title: `Update ${r.id}`,
                  body: <p>Change what you need; the rest stays as it is. A review date is YYYY-MM-DD (leave it empty for none).</p>,
                  fields: [
                    { name: 'status', label: 'Status', type: 'radio', required: true, options: Object.entries(statusLabels).map(([value, label]) => ({ value, label })) },
                    { name: 'owner', label: 'Owner' },
                    { name: 'review_due', label: 'Review by (YYYY-MM-DD)' },
                    { name: 'control', label: 'How the platform meets it' },
                    { name: 'notes', label: 'Notes' },
                    reasonField,
                  ],
                  initial: { status: r.status, owner: r.owner, review_due: r.review_due ?? '', control: r.control, notes: r.notes },
                  confirmLabel: 'Save', success: `${r.id} updated.`,
                  act: (v) => api.patch(`/v1/staff/register/requirements/${r.id}`, {
                    status: v.status, owner: v.owner ?? '', review_due: v.review_due ?? '', control: v.control ?? '', notes: v.notes ?? '', reason: v.reason,
                  }),
                })
              }}>Update</Button>
            ) : null}
            {admin ? (
              <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                ask({
                  title: `Add evidence for ${r.id}`,
                  body: <p>Where the document, test or letter is kept. Evidence is never edited or removed: add a better one instead.</p>,
                  fields: [{ name: 'title', label: 'What it is', required: true }, { name: 'location', label: 'Where it is kept', required: true },
                    { name: 'sha256', label: 'SHA-256 of the file (optional)' }],
                  confirmLabel: 'Add evidence', success: 'Evidence added.',
                  act: (v) => api.post(`/v1/staff/register/requirements/${r.id}/evidence`, { title: v.title, location: v.location, sha256: v.sha256 || null }),
                })
              }}>Add evidence</Button>
            ) : null}
          </Actions>
        )
      },
    },
  ], [admin, api, ask, busy])

  const licenceFields: ConfirmField[] = [
    { name: 'name', label: 'Licence, permit or registration', required: true },
    { name: 'issuer', label: 'Issued by', required: true },
    { name: 'reference', label: 'Reference number' },
    { name: 'status', label: 'Status', type: 'radio', required: true, options: Object.entries(licenceLabels).map(([value, label]) => ({ value, label })) },
    { name: 'issued_on', label: 'Issued on (YYYY-MM-DD)' },
    { name: 'expires_on', label: 'Expires on (YYYY-MM-DD)' },
    { name: 'document_location', label: 'Where the document is kept' },
    { name: 'notes', label: 'Notes' },
    reasonField,
  ]
  const licenceBody = (v: Record<string, string>) => ({
    name: v.name, issuer: v.issuer, reference: v.reference ?? '', status: v.status, issued_on: v.issued_on || null, expires_on: v.expires_on || null,
    document_location: v.document_location ?? '', notes: v.notes ?? '', reason: v.reason,
  })

  const licenceColumns = useMemo<ColumnDef<Licence>[]>(() => [
    { id: 'name', header: 'Licence', accessorFn: (l) => `${l.name} ${l.issuer} ${l.reference}`, cell: ({ row }) => <Stack primary={row.original.name} secondary={`${row.original.issuer}${row.original.reference ? ` · ${row.original.reference}` : ''}`} /> },
    { id: 'status', header: 'Status', accessorFn: (l) => licenceLabels[l.status] ?? l.status, cell: ({ row }) => <Pill tone={licenceTone[row.original.status] ?? 'neutral'}>{licenceLabels[row.original.status] ?? row.original.status}</Pill> },
    {
      id: 'expires', header: 'Expires', accessorFn: (l) => l.expires_on ?? '9999',
      cell: ({ row }) => {
        const e = row.original.expires_on
        if (!e) return <span className="text-muted-foreground">No expiry recorded</span>
        const d = daysUntil(e)
        return <Stack primary={e} secondary={<span className={d < 0 ? 'text-destructive' : d <= 60 ? 'text-warning' : ''}>{d < 0 ? `${-d} days ago` : `in ${d} days`}</span>} />
      },
    },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const l = row.original
        return (
          <Actions>
            <Button type="button" size="sm" variant="outline" onClick={() => {
              void api.get<{ history: ChangeRecord[] }>(`/v1/staff/register/licences/${l.id}/history`).then((h) => { setLicHistory({ licence: l, history: h.history }) })
            }}>History</Button>
            {admin ? (
              <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                ask({
                  title: `Update ${l.name}`, body: <p>Record the licence as it stands now.</p>, fields: licenceFields,
                  initial: { name: l.name, issuer: l.issuer, reference: l.reference, status: l.status, issued_on: l.issued_on ?? '', expires_on: l.expires_on ?? '',
                    document_location: l.document_location, notes: l.notes },
                  confirmLabel: 'Save', success: 'Licence updated.', act: (v) => api.put(`/v1/staff/register/licences/${l.id}`, licenceBody(v)),
                })
              }}>Update</Button>
            ) : null}
          </Actions>
        )
      },
    },
  ], [admin, api, ask, busy]) // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <section>
      <PageHeader title="Compliance register" actions={admin && tab === 'licences' ? (
        <Button type="button" disabled={busy} onClick={() => {
          ask({ title: 'Add a licence', body: <p>A licence, permit or registration the operator holds or has applied for.</p>, fields: licenceFields,
            initial: { status: 'applied' }, confirmLabel: 'Add licence', success: 'Licence added.', act: (v) => api.post('/v1/staff/register/licences', licenceBody(v)) })
        }}>Add a licence</Button>
      ) : undefined}>
        What the law and the stores require, where each requirement stands and what proves it; and the licences held. It
        records what counsel and the regulator say: technical work alone never makes a requirement externally approved.
        An alert goes out when a licence nears expiry or a review is overdue.
      </PageHeader>
      {dialog}
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList aria-label="Register" className="h-auto flex-wrap">
          <TabsTrigger value="requirements" className="cursor-pointer">Requirements</TabsTrigger>
          <TabsTrigger value="licences" className="cursor-pointer">Licences</TabsTrigger>
        </TabsList>
      </Tabs>
      <div className="mt-3">
        {tab === 'requirements' ? (
          <Loaded load={reqs} what="requirements">
            {({ requirements }) => requirements.length === 0 ? <Empty icon={ClipboardCheck}>The register is empty.</Empty> : (
              <DataTable columns={columns} data={requirements} rowId={(r) => r.id} caption="Requirements, by area" description="Every requirement in the register, with its status, owner, review date and how much evidence backs it." filter="Search by id, text or source" />
            )}
          </Loaded>
        ) : (
          <Loaded load={lics} what="licences">
            {({ licences }) => licences.length === 0 ? <Empty icon={FileCheck2}>No licences recorded.</Empty> : (
              <DataTable columns={licenceColumns} data={licences} rowId={(l) => l.id} caption="Licences, the soonest to expire first" description="Licences, permits and registrations, with their status and expiry." filter="Search by name, issuer or reference" />
            )}
          </Loaded>
        )}
      </div>
      <Dialog open={detail !== null} onOpenChange={(o) => { if (!o) setDetail(null) }}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-[640px]">
          {detail ? (
            <>
              <DialogHeader>
                <DialogTitle>{detail.id}: {statusLabels[detail.status] ?? detail.status}</DialogTitle>
                <DialogDescription>{detail.requirement}</DialogDescription>
              </DialogHeader>
              <dl className="grid gap-1 text-sm">
                <div><dt className="inline font-medium">Source: </dt><dd className="inline">{detail.source || '—'} ({detail.basis || 'basis not given'})</dd></div>
                <div><dt className="inline font-medium">How the platform meets it: </dt><dd className="inline">{detail.control || '—'}</dd></div>
                {detail.notes ? <div><dt className="inline font-medium">Notes: </dt><dd className="inline">{detail.notes}</dd></div> : null}
              </dl>
              <h3 className="mt-2 font-medium">Evidence</h3>
              {detail.evidence_list.length === 0 ? <p className="text-sm text-muted-foreground">No evidence recorded yet.</p> : (
                <ul className="grid gap-1 text-sm">
                  {detail.evidence_list.map((e) => (
                    <li key={e.id}><strong>{e.title}</strong>, {e.location}{e.sha256 ? <> · <Mono>{e.sha256.slice(0, 12)}…</Mono></> : null} <span className="text-xs text-muted-foreground">({eat(e.added_at)})</span></li>
                  ))}
                </ul>
              )}
              <h3 className="mt-2 font-medium">History</h3>
              <History items={detail.history} />
            </>
          ) : null}
        </DialogContent>
      </Dialog>
      <Dialog open={licHistory !== null} onOpenChange={(o) => { if (!o) setLicHistory(null) }}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-[560px]">
          {licHistory ? (
            <>
              <DialogHeader>
                <DialogTitle>{licHistory.licence.name}</DialogTitle>
                <DialogDescription>Every change, newest first.</DialogDescription>
              </DialogHeader>
              <History items={licHistory.history} />
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </section>
  )
}

import type { ColumnDef } from '@tanstack/react-table'
import { Landmark } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useSession } from '../context'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, Mono, PageHeader, Pill } from '../components/ui'
import { saveBlob } from '../download'
import { eat } from '../format'
import { useLoad } from '../hooks'
import type { RegulatorReport } from '../types'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

export const kindLabels: Record<string, string> = {
  draw_result: 'Draw result', daily_return: 'Daily return', audit_anchor: 'Audit log anchor', complaint_referral: 'Complaint referred',
}

/**
 * Reports for the Gambling Regulatory Authority (ADR 0051). They are collected every hour; until the Authority publishes
 * an interface nothing sends them, so an admin downloads a report, submits it as the Authority asks, and records the
 * reference it gave.
 */
export function RegulatorPage() {
  const { api } = useSession()
  const [state, setState] = useState('waiting')
  const load = useLoad((signal) => api.get<{ reports: RegulatorReport[]; sending: boolean }>('/v1/staff/regulator/reports', { state }, { signal }), [state])
  const { ask, busy, view: dialog } = useConfirmedAction(load.reload)
  const [shown, setShown] = useState<RegulatorReport | null>(null)
  const [problem, setProblem] = useState<string | null>(null)

  const columns = useMemo<ColumnDef<RegulatorReport>[]>(() => [
    { id: 'kind', header: 'Report', accessorFn: (r) => `${kindLabels[r.kind] ?? r.kind} ${r.subject}`, cell: ({ row }) => <Stack primary={kindLabels[row.original.kind] ?? row.original.kind} secondary={<Mono>{row.original.subject}</Mono>} /> },
    { id: 'collected', header: 'Collected', accessorFn: (r) => r.created_at, cell: ({ row }) => <span className="text-muted-foreground">{eat(row.original.created_at)}</span> },
    {
      id: 'status', header: 'Status', accessorFn: (r) => (r.submitted_at ? 'submitted' : 'waiting'),
      cell: ({ row }) => {
        const r = row.original
        if (r.submitted_at) return <Stack primary={<Pill tone="success">Submitted</Pill>} secondary={<>{r.receipt} · {eat(r.submitted_at)}</>} />
        return <Stack primary={<Pill tone="pending">Waiting</Pill>} secondary={r.last_error ? <span className="text-destructive">{r.last_error}</span> : null} />
      },
    },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const r = row.original
        return (
          <Actions>
            <Button type="button" size="sm" variant="outline" onClick={() => { setShown(r) }}>View</Button>
            <Button type="button" size="sm" variant="outline" onClick={() => {
              setProblem(null)
              api.download(`/v1/staff/regulator/reports/${r.id}/file`).then(
                ({ blob }) => { saveBlob(blob, `4draws-${r.kind}-${r.subject}.json`) },
                () => { setProblem('The report could not be downloaded. Try again.') },
              )
            }}>Download</Button>
            {r.submitted_at ? null : (
              <Button type="button" size="sm" disabled={busy} onClick={() => {
                ask({
                  title: `Record the submission of the ${(kindLabels[r.kind] ?? r.kind).toLowerCase()} for ${r.subject}`,
                  body: <p>After submitting the downloaded file as the Authority asks, record the reference it gave. This is kept and cannot be changed.</p>,
                  fields: [{ name: 'reference', label: 'The Authority’s reference', required: true }],
                  confirmLabel: 'Record submission', success: 'Submission recorded.',
                  act: (v) => api.post(`/v1/staff/regulator/reports/${r.id}/submitted`, { reference: v.reference }),
                })
              }}>Record submission</Button>
            )}
          </Actions>
        )
      },
    },
  ], [api, ask, busy])

  return (
    <section>
      <PageHeader title="Regulator reports">
        What the Gambling Regulatory Authority will receive: each approved draw’s result, a daily return, the audit log’s anchor for each day, and
        complaints referred to it. Collected every hour; each file’s SHA-256 is fixed when it is collected.
      </PageHeader>
      {dialog}
      {load.data && !load.data.sending ? (
        <Alert className="mb-3">
          <Landmark />
          <AlertTitle>Not sent automatically</AlertTitle>
          <AlertDescription>The Authority has not published an interface yet. Download a report, submit it as the Authority asks, then record its reference here.</AlertDescription>
        </Alert>
      ) : null}
      {problem ? <p role="alert" className="mb-2 text-sm text-destructive">{problem}</p> : null}
      <Tabs value={state} onValueChange={setState}>
        <TabsList aria-label="Reports" className="h-auto flex-wrap">
          <TabsTrigger value="waiting" className="cursor-pointer">Waiting</TabsTrigger>
          <TabsTrigger value="submitted" className="cursor-pointer">Submitted</TabsTrigger>
        </TabsList>
      </Tabs>
      <div className="mt-3">
        <Loaded load={load} what="reports">
          {({ reports }) => reports.length === 0 ? <Empty icon={Landmark}>{state === 'waiting' ? 'Nothing waiting.' : 'Nothing submitted yet.'}</Empty> : (
            <DataTable columns={columns} data={reports} rowId={(r) => r.id} caption="Reports for the regulator" description="Each report, when it was collected and whether it was submitted." filter="Search by kind or subject" />
          )}
        </Loaded>
      </div>
      <Dialog open={shown !== null} onOpenChange={(o) => { if (!o) setShown(null) }}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-[720px]">
          {shown ? (
            <>
              <DialogHeader>
                <DialogTitle>{kindLabels[shown.kind] ?? shown.kind}: {shown.subject}</DialogTitle>
                <DialogDescription>SHA-256 <Mono>{shown.sha256}</Mono></DialogDescription>
              </DialogHeader>
              <pre className="overflow-x-auto rounded-lg bg-muted p-3 text-xs">{JSON.stringify(shown.payload, null, 2)}</pre>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </section>
  )
}

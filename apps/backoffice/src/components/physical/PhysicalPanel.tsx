import type { ColumnDef } from '@tanstack/react-table'
import {
  Ban, CheckCircle2, ClipboardCheck, Cpu, Download, ExternalLink, FileCheck2, FileText, Monitor, PackageCheck, Printer, RefreshCw, Search,
  ShieldCheck, Trash2, Trophy, XCircle,
} from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { ProblemError } from '../../api'
import { saveBlob } from '../../download'
import { useSession } from '../../context'
import { eat, kes } from '../../format'
import { useLoad } from '../../hooks'
import { holds } from '../../roles'
import type { BatchStatus, PhysicalState, PrintBatch, RegisterEntry, Selection, SessionStatus, Verification } from '../../types'
import { DataTable } from '../DataTable'
import { useConfirmedAction } from '../useConfirmedAction'
import { Empty, Loaded, Mono, Pill, type Tone } from '../ui'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

export const drawStatus: Record<string, [string, Tone]> = {
  open: ['Sales open', 'neutral'], frozen: ['Entries frozen', 'pending'], signed: ['Authorised', 'pending'], conducted: ['Awaiting approval', 'warning'],
  approved: ['Published', 'success'], paid: ['Paid', 'success'], voided: ['Voided', 'error'],
}
export const sessionStatus: Record<SessionStatus, [string, Tone]> = {
  preparing: ['Drum prepared · awaiting witness', 'pending'], ready: ['Ready', 'success'], live: ['Live', 'success'], paused: ['Paused', 'warning'],
  on_hold: ['On hold', 'error'], completed: ['Completed', 'success'], cancelled: ['Cancelled', 'error'],
}
const batchStatus: Record<BatchStatus, [string, Tone]> = {
  generated: ['PDF generated', 'pending'], downloaded: ['Downloaded · print it once', 'pending'], printed: ['Printed · count the slips', 'pending'],
  discrepancy: ['Count does not reconcile', 'error'], reconciled: ['Reconciled · awaiting approval', 'pending'], active: ['Approved for the draw', 'success'],
  revoked: ['Revoked · destroy the paper', 'warning'], destroyed: ['Destroyed', 'neutral'],
}

/** A titled card of the panel. */
function Card({ title, icon: Icon, children, actions }: { title: string; icon: typeof FileText; children: ReactNode; actions?: ReactNode }) {
  return (
    <section className="grid gap-3 rounded-2xl border bg-card p-4 shadow-card">
      <div className="flex flex-wrap items-center gap-2">
        <Icon aria-hidden="true" className="size-5 text-primary" />
        <h3 className="m-0 font-display text-lg">{title}</h3>
        {actions ? <div className="ml-auto flex flex-wrap gap-2">{actions}</div> : null}
      </div>
      {children}
    </section>
  )
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="m-0 grid grid-cols-[minmax(0,10rem)_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="m-0 min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

const problemText = (e: unknown) => (e instanceof ProblemError ? `${e.title}${e.detail ? `: ${e.detail}` : ''}` : 'That did not work. Try again.')

/**
 * A physical draw (ADR 0060), as draw officials run it before and after the ceremony: the manifest, the print batches,
 * the drum's preparation and the authorisation checklist, the entry register, the results and their approval, and the
 * evidence trail. The ceremony itself runs in the draw room. Every step is checked again by the server; buttons only
 * show what the reader's role and the draw's state allow.
 */
export function PhysicalPanel({ drawId }: { drawId: string }) {
  const { api, me } = useSession()
  const official = holds(me.roles, 'draw_official')
  const reader = official || holds(me.roles, 'auditor')
  const state = useLoad((signal) => api.get<PhysicalState>(`/v1/staff/physical/draws/${drawId}`, undefined, { signal }), [drawId])
  const { ask, busy, view } = useConfirmedAction(state.reload)
  const [problem, setProblem] = useState<string | null>(null)
  const [verification, setVerification] = useState<Verification | null>(null)

  const who = (s: PhysicalState, op?: string | null) => (op ? (op === `staff:${me.id}` ? 'you' : (s.names[op] ?? op)) : '—')
  const base = `/v1/staff/physical/draws/${drawId}`
  const fetchFile = async (path: string, name: string) => {
    setProblem(null)
    try {
      const { blob } = await api.download(path)
      saveBlob(blob, name)
      state.reload()
    } catch (e) {
      setProblem(problemText(e))
    }
  }
  const verify = async () => {
    setProblem(null)
    try { setVerification(await api.get<Verification>(`${base}/verify`)) } catch (e) { setProblem(problemText(e)) }
  }

  return (
    <div className="grid gap-4">
      {view}
      {problem ? <p role="alert" className="m-0 text-sm text-destructive">{problem}</p> : null}
      <Loaded load={state} what="the physical draw">
        {(s) => {
          const d = s.draw
          const [label, tone] = drawStatus[d.status] ?? [d.status, 'neutral']
          const active = s.batches.find((b) => b.status === 'active')
          const inUse = s.batches.find((b) => b.status !== 'revoked' && b.status !== 'destroyed')
          const signs = d.signoffs.filter((x) => x.step === 'sign')
          const approvals = d.signoffs.filter((x) => x.step === 'approve')
          const cancels = d.signoffs.filter((x) => x.step === 'void')
          const fallbacks = d.signoffs.filter((x) => x.step === 'fallback')
          const mine = (list: { official?: string }[]) => list.some((x) => x.official === `staff:${me.id}`)
          const prepDone = s.checklist.filter((c) => !c.key.endsWith('_authorisation')).every((c) => c.done)
          return (
            <>
              <div className="flex flex-wrap items-center gap-3 rounded-2xl border bg-card p-4">
                <div className="grid gap-0.5">
                  <span className="text-xs uppercase tracking-wide text-muted-foreground">Physical draw · {d.draw_type}</span>
                  <span className="font-mono text-xl font-semibold tracking-wide">{d.reference}</span>
                </div>
                <Pill tone={tone}>{label}</Pill>
                {s.session ? <Pill tone={sessionStatus[s.session.status][1]}>{sessionStatus[s.session.status][0]}</Pill> : null}
                {s.batches.some((b) => b.sandbox) ? <Pill tone="warning">Sandbox · practice only</Pill> : null}
                <div className="ml-auto flex flex-wrap gap-2">
                  {d.status === 'signed' || d.status === 'conducted' ? (
                    <Button asChild><Link to={`/raffle/room/${d.id}`}><Trophy aria-hidden="true" /> Open the draw room</Link></Button>
                  ) : null}
                  <Button asChild variant="outline">
                    <a href={`/raffle/display/${d.id}`} target="_blank" rel="noopener noreferrer"><Monitor aria-hidden="true" /> Public display</a>
                  </Button>
                  <Button type="button" variant="ghost" onClick={state.reload} aria-label="Refresh"><RefreshCw aria-hidden="true" /></Button>
                </div>
              </div>
              <Facts rows={[
                ['Period', d.period_start === d.period_end ? d.period_start : `${d.period_start} – ${d.period_end}`],
                ['Eligible entries', d.entries.toLocaleString('en-KE')],
                ['Prize fund', d.prize_fund_kes === null ? '—' : kes(d.prize_fund_kes)],
                ['Prizes', s.positions.map((p) => `#${p.rank} ${kes(p.amount_kes)}`).join(' · ') || '—'],
              ]} />

              <Tabs defaultValue={d.status === 'frozen' ? 'prepare' : d.status === 'open' ? 'entries' : 'results'}>
                <TabsList aria-label="Physical draw" className="h-auto flex-wrap">
                  <TabsTrigger value="prepare" className="cursor-pointer">Preparation</TabsTrigger>
                  <TabsTrigger value="entries" className="cursor-pointer">Entry register</TabsTrigger>
                  <TabsTrigger value="results" className="cursor-pointer">Results</TabsTrigger>
                  <TabsTrigger value="evidence" className="cursor-pointer">Evidence</TabsTrigger>
                </TabsList>

                <TabsContent value="prepare" className="mt-4 grid gap-4">
                  {d.status === 'open' ? (
                    <Empty icon={ClipboardCheck}>Sales are open. The entries are frozen into the manifest a few minutes after the period ends; preparation starts then.</Empty>
                  ) : null}
                  {s.checklist.length > 0 ? (
                    <Card title="Before the draw" icon={ClipboardCheck} actions={official && d.status === 'frozen' ? (
                      <Button type="button" disabled={busy || !prepDone || mine(signs)} onClick={() => {
                        ask({ title: `Authorise ${d.reference}?`, body: <><p>You attest that the slips in the drum are batch <strong>{active?.reference}</strong>, one per entry of manifest <Mono>{s.manifest?.manifest_hash.slice(0, 16)}…</Mono>, and that the drum was prepared as recorded.</p><p>A second official authorises from their own back office; the draw may then go live.</p></>,
                          confirmLabel: 'Authorise', success: 'Authorisation recorded.', act: () => api.post(`${base}/authorise`) })
                      }}><ShieldCheck aria-hidden="true" /> {mine(signs) ? 'You have authorised' : 'Authorise'}</Button>
                    ) : null}>
                      <ul className="m-0 grid list-none gap-1.5 p-0">
                        {s.checklist.map((c) => (
                          <li key={c.key} className="flex items-start gap-2 text-sm">
                            {c.done ? <CheckCircle2 aria-hidden="true" className="mt-0.5 size-4 text-success" /> : <XCircle aria-hidden="true" className="mt-0.5 size-4 text-muted-foreground" />}
                            <span><span className="sr-only">{c.done ? 'Done: ' : 'Outstanding: '}</span>{c.label}{c.detail ? <span className="block text-destructive">{c.detail}</span> : null}</span>
                          </li>
                        ))}
                      </ul>
                      <p className="m-0 text-xs text-muted-foreground">These record what officials declare and witness. The platform cannot see the paper or the drum.</p>
                    </Card>
                  ) : null}

                  {s.manifest ? (
                    <Card title="Official manifest" icon={FileCheck2} actions={<>
                      {official && d.status === 'frozen' ? (
                        <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
                          ask({ title: 'Recompute the manifest?', body: <p>The server rebuilds the manifest from the stored entries and compares its hash. The check is recorded under your name.</p>,
                            confirmLabel: 'Recompute and verify', success: 'Manifest checked.', act: () => api.post(`${base}/manifest/verify`) })
                        }}><RefreshCw aria-hidden="true" /> Recompute and verify</Button>
                      ) : null}
                      {reader ? <Button type="button" size="sm" variant="outline" onClick={() => void fetchFile(`${base}/manifest`, `manifest-${d.reference}.txt`)}><Download aria-hidden="true" /> Download</Button> : null}
                    </>}>
                      <Facts rows={[
                        ['Status', s.manifest.verified ? <Pill tone="success">Verified</Pill> : s.manifest.checks.length ? <Pill tone="error">A check did not match</Pill> : <Pill tone="pending">Not verified yet</Pill>],
                        ['Entries', `${s.manifest.entry_count.toLocaleString('en-KE')} (numbers ${String(s.manifest.first_no).padStart(s.manifest.number_width, '0')} to ${String(s.manifest.last_no).padStart(s.manifest.number_width, '0')}, ${s.manifest.number_width} digits)`],
                        ['Hash', <Mono key="h" className="break-all text-xs">{s.manifest.hash_alg}:{s.manifest.manifest_hash}</Mono>],
                        ['Frozen', eat(s.manifest.frozen_at)],
                        ['Format', `${s.manifest.format} · ${s.manifest.generator}`],
                        ['Checks', s.manifest.checks.length ? s.manifest.checks.map((c) => `${c.ok ? 'matched' : 'DID NOT MATCH'} (${who(s, c.checked_by)}, ${eat(c.checked_at)})`).join('; ') : 'none yet'],
                      ]} />
                    </Card>
                  ) : null}

                  {s.manifest ? (
                    <Card title="Print batches" icon={Printer} actions={official && d.status === 'frozen' && !inUse ? (
                      <Button type="button" size="sm" disabled={busy || !s.manifest.verified} onClick={() => {
                        ask({ title: s.batches.length ? 'Generate a replacement batch?' : 'Generate the slip PDF?',
                          body: <p>One slip per entry of the manifest ({s.manifest?.entry_count.toLocaleString('en-KE')} slips), checked against it before it is offered. Slips carry the entry number and the draw reference only.</p>,
                          fields: [{ name: 'per', label: 'Slips per A4 page', type: 'radio', required: true, options: [{ value: '8', label: '8 (2 × 4, largest)' }, { value: '10', label: '10 (2 × 5)' }, { value: '12', label: '12 (3 × 4)' }] }],
                          initial: { per: '10' }, confirmLabel: 'Generate', success: 'Batch generated. Download it once and print it once.',
                          act: (v) => api.post(`${base}/batches`, { slips_per_page: Number(v.per) }) })
                      }}><FileText aria-hidden="true" /> {s.batches.length ? 'Generate a replacement' : 'Generate the slip PDF'}</Button>
                    ) : null}>
                      {!s.manifest.verified && d.status === 'frozen' ? <p className="m-0 text-sm text-muted-foreground">An official must verify the manifest before slips are printed.</p> : null}
                      {s.batches.length === 0 ? <Empty icon={Printer}>No batch yet.</Empty> : (
                        <ul className="m-0 grid list-none gap-3 p-0">
                          {s.batches.slice().reverse().map((b) => <BatchRow key={b.id} b={b} s={s} official={official} busy={busy} ask={ask} who={(op) => who(s, op)}
                            download={() => void fetchFile(`/v1/staff/physical/batches/${b.id}/pdf`, b.filename)} />)}
                        </ul>
                      )}
                    </Card>
                  ) : null}

                  {s.manifest && d.status !== 'open' ? (
                    <Card title="Drum preparation" icon={PackageCheck} actions={official && d.status === 'frozen' && active && !s.session ? (
                      <Button type="button" size="sm" disabled={busy} onClick={() => {
                        ask({ title: 'Record the drum’s preparation', body: <p>Record what was done: every slip of batch <strong>{active.reference}</strong> counted, folded the same way and placed in the drum, which was checked empty and then mixed. A second official witnesses it.</p>,
                          fields: [{ name: 'location', label: 'Location', required: true }, { name: 'drum', label: 'Drum (identifier or description)', required: true },
                            { name: 'slips', label: 'Slips placed in the drum', type: 'number', unit: 'slips', required: true, help: `Exactly ${active.slip_count.toLocaleString('en-KE')}.` }, { name: 'note', label: 'Note (seals, camera, observers)' }],
                          confirmLabel: 'Record preparation', success: 'Preparation recorded. A second official witnesses it next.',
                          act: (v) => api.post(`${base}/prepare`, { location: v.location, drum_ref: v.drum, slips_in_drum: Number(v.slips), note: v.note ?? '' }) })
                      }}><PackageCheck aria-hidden="true" /> Record preparation</Button>
                    ) : null}>
                      {s.session ? (
                        <>
                          <Facts rows={[
                            ['Status', <Pill key="s" tone={sessionStatus[s.session.status][1]}>{sessionStatus[s.session.status][0]}</Pill>],
                            ['Location', s.session.location], ['Drum', s.session.drum_ref], ['Slips in the drum', s.session.slips_in_drum.toLocaleString('en-KE')],
                            ['Prepared by', `${who(s, s.session.prepared_by)}, ${eat(s.session.prepared_at)}`],
                            ['Witnessed by', s.session.witnessed_by ? `${who(s, s.session.witnessed_by)}, ${eat(s.session.witnessed_at ?? '')}` : 'not yet'],
                            ...(s.session.prep_note ? [['Note', s.session.prep_note] as [string, ReactNode]] : []),
                          ]} />
                          {official && s.session.status === 'preparing' ? (
                            <div><Button type="button" size="sm" disabled={busy || s.session.prepared_by === `staff:${me.id}`} onClick={() => {
                              ask({ title: 'Witness the drum’s preparation?', body: <p>You confirm, as a second official, that you saw the preparation recorded above.</p>, confirmLabel: 'I witnessed it', success: 'Preparation witnessed.',
                                act: () => api.post(`${base}/prepare-witness`) })
                            }}>{s.session.prepared_by === `staff:${me.id}` ? 'A second official witnesses it' : 'Witness the preparation'}</Button></div>
                          ) : null}
                        </>
                      ) : <p className="m-0 text-sm text-muted-foreground">{active ? 'The batch is approved: prepare the drum.' : 'Prepare the drum once a print batch is approved.'}</p>}
                    </Card>
                  ) : null}

                  {d.status === 'frozen' && d.fallback_by ? (
                    <Card title="Digital fallback" icon={Cpu}>
                      <p className="m-0 text-sm text-muted-foreground">
                        If the ceremony cannot go ahead, two officials can have the server draw this draw instead, until{' '}
                        <strong className="text-foreground">{eat(d.fallback_by)}</strong>: the winners are then picked from this manifest
                        with the seed sealed at the close and that drand round, exactly as a digital draw is, and approved by two officials.
                        It is only possible before the draw is authorised, and it cannot be undone. The certificate and the apps say so.
                      </p>
                      {fallbacks[0] ? (
                        <p className="m-0 text-sm">
                          <strong>{who(s, fallbacks[0].official)}</strong> asked to fall back ({eat(fallbacks[0].signed_at)}). A second official confirms it.
                        </p>
                      ) : null}
                      {official ? (
                        <div><Button type="button" size="sm" variant="outline" disabled={busy || mine(fallbacks)} onClick={() => {
                          ask({
                            title: fallbacks.length ? `Confirm the digital fallback of ${d.reference}?` : `Ask to fall back ${d.reference} to the digital pick?`,
                            body: <><p>{fallbacks.length ? 'You are the second official: the draw is then drawn by the server from its drand round, not from the drum.' : 'A second, different official must confirm it.'}</p>
                              <p>Do this only when the ceremony cannot go ahead (no venue, no officials, equipment). Any printed slips must still be revoked and destroyed.</p></>,
                            fields: [{ name: 'reason', label: 'Reason', required: true }], confirmLabel: fallbacks.length ? 'Confirm the fallback' : 'Ask to fall back', danger: true,
                            success: fallbacks.length ? 'The draw will be drawn digitally from its drand round.' : 'Recorded. A second official confirms it.',
                            act: (v) => api.post(`${base}/fallback`, { reason: v.reason }),
                          })
                        }}><Cpu aria-hidden="true" /> {fallbacks.length ? 'Confirm the fallback' : 'Fall back to the digital pick'}</Button></div>
                      ) : null}
                    </Card>
                  ) : null}

                  {official && (d.status === 'frozen' || d.status === 'signed') && !(s.session && ['live', 'paused', 'on_hold'].includes(s.session.status)) ? (
                    <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                      <Button type="button" size="sm" variant="outline" disabled={busy || mine(cancels)} onClick={() => {
                        ask({ title: `Cancel ${d.reference}?`, body: <p>Two officials must each cancel it, with a reason. The draw is then voided and re-run under a new manifest with the same entry numbers; any printed slips must be revoked and destroyed.</p>,
                          fields: [{ name: 'reason', label: 'Reason', required: true }], confirmLabel: 'Cancel the draw', danger: true, success: 'Cancellation recorded.',
                          act: (v) => api.post(`${base}/cancel`, { reason: v.reason }) })
                      }}><Ban aria-hidden="true" /> Cancel the draw</Button>
                      {cancels.length ? <span>{cancels.length} of 2 officials have cancelled it.</span> : null}
                    </div>
                  ) : null}
                </TabsContent>

                <TabsContent value="entries" className="mt-4">
                  <Register drawId={d.id} />
                </TabsContent>

                <TabsContent value="results" className="mt-4 grid gap-4">
                  <Card title="Prizes" icon={Trophy} actions={<>
                    {official && d.status === 'conducted' ? (
                      <Button type="button" size="sm" disabled={busy || mine(approvals)} onClick={() => {
                        ask({ title: `Approve the results of ${d.reference}?`, body: <><p>You approve the certificate and each prize as drawn and confirmed. The prizes become owed to the winners and the result is published.</p><p>A second official approves from their own back office.</p></>,
                          confirmLabel: 'Approve', success: 'Approval recorded.', act: () => api.post(`${base}/approve`) })
                      }}><ShieldCheck aria-hidden="true" /> {mine(approvals) ? 'You have approved' : 'Approve results'}</Button>
                    ) : null}
                    {reader && d.status !== 'open' ? <Button type="button" size="sm" variant="outline" onClick={() => void verify()}><ShieldCheck aria-hidden="true" /> Verify records</Button> : null}
                  </>}>
                    {d.status === 'conducted' ? <p className="m-0 text-sm">{approvals.length} of 2 approvals. Nothing is public until both are in.</p> : null}
                    <ol className="m-0 grid list-none gap-2 p-0">
                      {s.positions.map((p) => {
                        const sel = s.selections.find((x) => x.rank === p.rank && x.status !== 'rejected')
                        return (
                          <li key={p.rank} className="flex flex-wrap items-center gap-3 rounded-xl border p-3">
                            <span className="font-medium">Prize {p.rank}</span>
                            <span className="tabular-nums text-muted-foreground">{kes(p.amount_kes)}</span>
                            {p.entry_ref ? <span className="font-mono text-lg font-semibold tracking-widest">{p.entry_ref}</span> : null}
                            <Pill tone={p.status === 'confirmed' ? 'success' : p.status === 'pending' ? 'pending' : 'neutral'}>{p.status === 'confirmed' ? 'Confirmed' : p.status === 'pending' ? 'Awaiting confirmation' : 'Not drawn yet'}</Pill>
                            {sel?.ticket_number ? <span className="text-sm text-muted-foreground">ticket <Mono>{sel.ticket_number}</Mono></span> : null}
                          </li>
                        )
                      })}
                    </ol>
                    {verification ? (
                      <div className="grid gap-2 rounded-xl border p-3" role="status">
                        <p className="m-0 font-medium">{verification.ok ? 'Every check passed.' : 'A check failed: stop and investigate before anything is paid.'}</p>
                        <ul className="m-0 grid list-none gap-1 p-0 text-sm">
                          {verification.checks.map((c) => (
                            <li key={c.check} className="flex gap-2">{c.ok ? <CheckCircle2 aria-hidden="true" className="size-4 text-success" /> : <XCircle aria-hidden="true" className="size-4 text-destructive" />}<span><span className="sr-only">{c.ok ? 'Passed: ' : 'Failed: '}</span>{c.check}{c.detail ? ` — ${c.detail}` : ''}</span></li>
                          ))}
                        </ul>
                        <p className="m-0 text-xs text-muted-foreground">{verification.statement}</p>
                      </div>
                    ) : null}
                  </Card>
                  <SelectionsTable s={s} who={(op) => who(s, op)} />
                  {s.exceptions.length ? (
                    <Card title="Exceptions" icon={Ban}>
                      <ul className="m-0 grid list-none gap-2 p-0">
                        {s.exceptions.map((x) => (
                          <li key={x.id} className="grid gap-1 rounded-xl border p-3 text-sm">
                            <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{x.kind.replaceAll('_', ' ')}</span>
                              <Pill tone={x.status === 'open' ? 'error' : 'neutral'}>{x.status === 'open' ? 'Open' : (x.resolution ?? '').replaceAll('_', ' ')}</Pill>
                              {x.announced_no ? <Mono>{x.announced_no}</Mono> : null}</div>
                            <span>{x.description}</span>
                            <span className="text-muted-foreground">Raised by {who(s, x.reported_by)}, {eat(x.reported_at)} · witnesses: {x.witnesses}{x.evidence ? ` · evidence: ${x.evidence}` : ''}</span>
                            {x.resolved_by ? <span className="text-muted-foreground">Resolved by {who(s, x.resolved_by)}, {eat(x.resolved_at ?? '')}: {x.resolution_note}</span> : null}
                          </li>
                        ))}
                      </ul>
                    </Card>
                  ) : null}
                </TabsContent>

                <TabsContent value="evidence" className="mt-4">
                  <Evidence s={s} who={(op) => who(s, op)} />
                </TabsContent>
              </Tabs>
            </>
          )
        }}
      </Loaded>
    </div>
  )
}

type Ask = ReturnType<typeof useConfirmedAction>['ask']

/** One print batch and the step its paper is at. */
function BatchRow({ b, s, official, busy, ask, who, download }: { b: PrintBatch; s: PhysicalState; official: boolean; busy: boolean; ask: Ask; who: (op?: string | null) => string; download: () => void }) {
  const { api, me } = useSession()
  const path = `/v1/staff/physical/batches/${b.id}`
  const [label, tone] = batchStatus[b.status]
  const frozen = s.draw.status === 'frozen' || s.draw.status === 'voided'
  const me_ = `staff:${me.id}`
  const step = (title: string, body: ReactNode, confirmLabel: string, success: string, url: string, fields?: Parameters<Ask>[0]['fields'], toBody?: (v: Record<string, string>) => unknown, danger = false) =>
    { ask({ title, body, ...(fields ? { fields } : {}), confirmLabel, success, danger, act: (v) => api.post(url, toBody ? toBody(v) : {}) }); }
  return (
    <li className="grid gap-2 rounded-xl border p-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-mono font-semibold">{b.reference}</span>
        <Pill tone={tone}>{label}</Pill>
        {b.sandbox ? <Pill tone="warning">Sandbox</Pill> : null}
      </div>
      <Facts rows={[
        ['Slips', `${b.slip_count.toLocaleString('en-KE')} on ${(b.pdf_pages - 1).toLocaleString('en-KE')} pages (${b.slips_per_page} a page) + cover`],
        ['PDF SHA-256', <Mono key="h" className="break-all text-xs">{b.pdf_sha256}</Mono>],
        ['Generated', `${who(b.generated_by)}, ${eat(b.generated_at)}`],
        ...(b.printed_at ? [['Printed', `${b.printed_count ?? 0} slips by ${who(b.printed_by)}, ${eat(b.printed_at)}`] as [string, ReactNode]] : []),
        ...(b.counted_at ? [['Count', `${b.counted} counted, ${b.missing} missing, ${b.damaged} damaged, ${b.extra} extra (${who(b.counted_by)}, ${eat(b.counted_at)})${b.count_note ? ` — ${b.count_note}` : ''}`] as [string, ReactNode]] : []),
        ...(b.approved_at ? [['Approved', `${who(b.approved_by)}, ${eat(b.approved_at)}`] as [string, ReactNode]] : []),
        ...(b.revoke_requested_at ? [['Revocation', `asked by ${who(b.revoke_requested_by)}: ${b.revoke_reason ?? ''}${b.revoked_at ? `; confirmed by ${who(b.revoked_by)}` : ''}`] as [string, ReactNode]] : []),
        ...(b.destruction_at ? [['Destruction', `${b.destruction_note ?? ''} (${who(b.destruction_by)}${b.destroyed_at ? `, witnessed by ${who(b.destruction_witness)}` : ', awaiting a witness'})`] as [string, ReactNode]] : []),
        ['Downloads', String(b.events.filter((e) => e.action === 'downloaded').length)],
      ]} />
      {official ? (
        <div className="flex flex-wrap gap-2">
          {b.status === 'generated' || b.status === 'downloaded' ? <Button type="button" size="sm" variant="outline" onClick={download}><Download aria-hidden="true" /> Download PDF</Button> : null}
          {b.status === 'downloaded' ? <Button type="button" size="sm" disabled={busy} onClick={() => {
            step('Record the printing', <p>Record that this PDF was printed, once. After this it cannot be downloaded again: a reprint needs a replacement batch.</p>, 'Record printing', 'Printing recorded. Cut and count the slips next.',
              `${path}/printed`, [{ name: 'printed', label: 'Slips that came out of the printer', type: 'number', unit: 'slips', required: true }], (v) => ({ printed_count: Number(v.printed) }))
          }}><Printer aria-hidden="true" /> Record printing</Button> : null}
          {b.status === 'printed' || b.status === 'discrepancy' ? <Button type="button" size="sm" disabled={busy} onClick={() => {
            step('Record the count of the cut slips', <p>Count with a second official, against the entry register. Expected: <strong>{b.slip_count.toLocaleString('en-KE')}</strong> slips, each number once.</p>, 'Record the count', 'Count recorded.',
              `${path}/count`, [
                { name: 'counted', label: 'Slips counted', type: 'number', unit: 'slips', required: true }, { name: 'missing', label: 'Missing', type: 'text' },
                { name: 'damaged', label: 'Damaged or illegible', type: 'text' }, { name: 'extra', label: 'Extra or duplicated', type: 'text' },
                { name: 'note', label: 'Note (required when the count does not reconcile)' },
              ], (v) => ({ counted: Number(v.counted), missing: Number(v.missing || 0), damaged: Number(v.damaged || 0), extra: Number(v.extra || 0), note: v.note ?? '' }))
          }}><ClipboardCheck aria-hidden="true" /> Record the count</Button> : null}
          {b.status === 'reconciled' ? <Button type="button" size="sm" disabled={busy || b.counted_by === me_} onClick={() => {
            step(`Approve ${b.reference} for the draw?`, <p>You confirm, as a second official, that the {b.slip_count.toLocaleString('en-KE')} slips were counted and reconcile. They are the only slips that go into the drum.</p>, 'Approve the batch', 'Batch approved.', `${path}/approve`)
          }}>{b.counted_by === me_ ? 'A second official approves it' : 'Approve the batch'}</Button> : null}
          {frozen && b.status !== 'revoked' && b.status !== 'destroyed' && !b.revoke_requested_at ? <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => {
            step(`Ask to revoke ${b.reference}?`, <p>For damaged, missing, misprinted or extra slips: a second official confirms, a replacement batch can then be generated, and this batch’s paper must be destroyed before two witnesses.</p>, 'Ask to revoke', 'Revocation asked. A second official confirms it.',
              `${path}/revoke`, [{ name: 'reason', label: 'Reason', required: true }], (v) => ({ reason: v.reason }), true)
          }}><Ban aria-hidden="true" /> Revoke</Button> : null}
          {b.revoke_requested_at && !b.revoked_at ? <Button type="button" size="sm" variant="destructive" disabled={busy || b.revoke_requested_by === me_} onClick={() => {
            step(`Revoke ${b.reference}?`, <p>Asked by {who(b.revoke_requested_by)}: “{b.revoke_reason}”. Revoking cancels any preparation made with it.</p>, 'Confirm revocation', 'Batch revoked. Destroy its paper and record it.', `${path}/revoke-confirm`, undefined, undefined, true)
          }}>{b.revoke_requested_by === me_ ? 'A second official confirms' : 'Confirm revocation'}</Button> : null}
          {b.status === 'revoked' && !b.destruction_at ? <Button type="button" size="sm" disabled={busy} onClick={() => {
            step('Record the destruction of the paper', <p>Every printed slip of this batch, and any offcuts, destroyed before a second official. Say how and where.</p>, 'Record destruction', 'Destruction recorded. The witness confirms it.',
              `${path}/destruction`, [{ name: 'note', label: 'How, where and when', required: true }], (v) => ({ note: v.note }))
          }}><Trash2 aria-hidden="true" /> Record destruction</Button> : null}
          {b.status === 'revoked' && b.destruction_at ? <Button type="button" size="sm" disabled={busy || b.destruction_by === me_} onClick={() => {
            step('Witness the destruction?', <p>You confirm you saw the paper destroyed as recorded: “{b.destruction_note}”.</p>, 'I witnessed it', 'Destruction witnessed.', `${path}/destruction-witness`)
          }}>{b.destruction_by === me_ ? 'A second official witnesses it' : 'Witness the destruction'}</Button> : null}
        </div>
      ) : null}
    </li>
  )
}

/** Every slip drawn, in order, with who recorded and confirmed it. */
function SelectionsTable({ s, who }: { s: PhysicalState; who: (op?: string | null) => string }) {
  const columns = useMemo<ColumnDef<Selection>[]>(() => [
    { id: 'seq', header: '#', accessorFn: (x) => x.seq, meta: { className: 'tabular-nums' } },
    { id: 'no', header: 'Entry number', accessorFn: (x) => x.entry_ref, cell: ({ row }) => <span className="font-mono text-base font-semibold tracking-widest">{row.original.entry_ref}</span> },
    { id: 'outcome', header: 'Outcome', accessorFn: (x) => x.outcome, cell: ({ row }) => (row.original.outcome === 'winner' ? `Prize ${row.original.rank ?? ''} · ${kes(row.original.amount_kes ?? 0)}` : 'Set aside: player already holds a prize') },
    { id: 'status', header: 'Status', accessorFn: (x) => x.status, cell: ({ row }) => <Pill tone={row.original.status === 'confirmed' ? 'success' : row.original.status === 'pending' ? 'pending' : 'error'}>{row.original.status === 'confirmed' ? 'Confirmed' : row.original.status === 'pending' ? 'Awaiting confirmation' : `Rejected: ${row.original.reject_reason ?? ''}`}</Pill> },
    { id: 'ticket', header: 'Ticket', accessorFn: (x) => x.ticket_number ?? '', cell: ({ row }) => (row.original.ticket_number ? <Mono>{row.original.ticket_number}</Mono> : <span className="text-muted-foreground">—</span>) },
    { id: 'recorded', header: 'Recorded', accessorFn: (x) => x.recorded_at, cell: ({ row }) => <span className="text-sm">{who(row.original.recorded_by)}<br /><span className="text-muted-foreground">{eat(row.original.recorded_at)}</span></span> },
    { id: 'confirmed', header: 'Confirmed', accessorFn: (x) => x.confirmed_at ?? '', cell: ({ row }) => (row.original.confirmed_by ? <span className="text-sm">{who(row.original.confirmed_by)}<br /><span className="text-muted-foreground">{eat(row.original.confirmed_at ?? '')}</span></span> : '—') },
  ], [who])
  if (s.selections.length === 0) return <Empty icon={Trophy}>No slip drawn yet.</Empty>
  return <DataTable columns={columns} data={s.selections} rowId={(x) => x.id} caption="Slips drawn" description="Every slip drawn, in the order drawn: the number announced, what it won, and the two officials who recorded and confirmed it." />
}

/** The draw's evidence trail: manifest checks, batch steps and downloads, session steps and authorisations, in time order. */
function Evidence({ s, who }: { s: PhysicalState; who: (op?: string | null) => string }) {
  const rows: { at: string; what: string; by: string }[] = []
  for (const c of s.manifest?.checks ?? []) rows.push({ at: c.checked_at, what: `Manifest recomputed: ${c.ok ? 'matched' : 'DID NOT MATCH'}`, by: c.checked_by })
  for (const b of s.batches) for (const e of b.events) rows.push({ at: e.at, what: `${b.reference}: ${e.action.replaceAll('_', ' ')}`, by: e.actor })
  for (const e of s.session?.events ?? []) rows.push({ at: e.at, what: `Session ${e.action}${e.reason ? `: ${e.reason}` : ''}`, by: e.actor })
  for (const so of s.draw.signoffs) rows.push({ at: so.signed_at, what: so.step === 'sign' ? 'Authorised' : so.step === 'approve' ? 'Approved the results' : so.step === 'fallback' ? 'Fell back to the digital pick' : 'Cancelled', by: so.official ?? '' })
  for (const x of s.selections) {
    rows.push({ at: x.recorded_at, what: `Slip ${x.seq} recorded: ${x.entry_ref}`, by: x.recorded_by })
    if (x.confirmed_at) rows.push({ at: x.confirmed_at, what: `Slip ${x.seq} confirmed`, by: x.confirmed_by ?? '' })
    if (x.rejected_at) rows.push({ at: x.rejected_at, what: `Slip ${x.seq} rejected: ${x.reject_reason ?? ''}`, by: x.rejected_by ?? '' })
  }
  rows.sort((a, b) => a.at.localeCompare(b.at))
  if (rows.length === 0) return <Empty icon={FileText}>Nothing recorded yet.</Empty>
  return (
    <ol className="m-0 grid list-none gap-1 p-0 text-sm">
      {rows.map((r, i) => (
        <li key={i} className="grid grid-cols-[minmax(0,11rem)_minmax(0,1fr)] gap-3 border-b py-1.5 last:border-0">
          <span className="tabular-nums text-muted-foreground">{eat(r.at)}</span>
          <span>{r.what} <span className="text-muted-foreground">· {who(r.by)}</span></span>
        </li>
      ))}
    </ol>
  )
}

/** The entry register: searched and paged on the server; players masked. */
function Register({ drawId }: { drawId: string }) {
  const { api } = useSession()
  const [query, setQuery] = useState({ entry_no: '', ticket_number: '' })
  const [form, setForm] = useState(query)
  const [pages, setPages] = useState<number[]>([0])
  const load = useLoad(async (signal) => {
    const all: RegisterEntry[] = []
    let next = 0
    for (const after of pages) {
      const r = await api.get<{ entries: RegisterEntry[]; next_after?: number; frozen: boolean }>(`/v1/staff/physical/draws/${drawId}/register`,
        { ...(query.entry_no ? { entry_no: query.entry_no } : {}), ...(query.ticket_number ? { ticket_number: query.ticket_number } : {}), after: String(after), limit: '200' }, { signal })
      all.push(...r.entries)
      next = r.next_after ?? 0
    }
    return { entries: all, next }
  }, [drawId, query, pages])
  const columns = useMemo<ColumnDef<RegisterEntry>[]>(() => [
    { id: 'no', header: 'Entry number', accessorFn: (e) => e.entry_no, cell: ({ row }) => <span className="font-mono text-base font-semibold tracking-widest">{row.original.entry_ref}</span> },
    { id: 'ticket', header: 'Ticket number', accessorFn: (e) => e.ticket_number, cell: ({ row }) => <Mono>{row.original.ticket_number}</Mono> },
    { id: 'player', header: 'Player', accessorFn: (e) => e.player, cell: ({ row }) => <span className="tabular-nums">{row.original.player}</span> },
    { id: 'paid', header: 'Paid', accessorFn: (e) => e.paid_at, cell: ({ row }) => <span className="text-muted-foreground">{eat(row.original.paid_at)}</span> },
    { id: 'status', header: 'Status', accessorFn: (e) => e.status, cell: ({ row }) => <Pill tone={row.original.status === 'refunded' ? 'error' : 'success'}>{row.original.status}</Pill> },
  ], [])
  return (
    <div className="grid gap-3">
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); setPages([0]); setQuery(form) }}>
        <div className="grid gap-1"><Label htmlFor="reg-no">Entry number</Label><Input id="reg-no" inputMode="numeric" value={form.entry_no} onChange={(e) => { setForm({ ...form, entry_no: e.target.value.replace(/\D/g, '') }) }} className="w-40 font-mono" /></div>
        <div className="grid gap-1"><Label htmlFor="reg-ticket">Ticket number</Label><Input id="reg-ticket" value={form.ticket_number} onChange={(e) => { setForm({ ...form, ticket_number: e.target.value }) }} className="w-52 font-mono" /></div>
        <Button type="submit" variant="outline"><Search aria-hidden="true" /> Search</Button>
        {query.entry_no || query.ticket_number ? <Button type="button" variant="ghost" onClick={() => { setForm({ entry_no: '', ticket_number: '' }); setPages([0]); setQuery({ entry_no: '', ticket_number: '' }) }}>Clear</Button> : null}
      </form>
      <Loaded load={load} what="the entry register">
        {(r) => r.entries.length === 0 ? <Empty icon={Search}>No entry matches.</Empty> : (
          <DataTable columns={columns} data={r.entries} rowId={(e) => String(e.entry_no)} caption="Entry register" pageSize={50}
            description="Each entry's draw-entry number (on its slip), the ticket behind it and the player, masked. Refunded tickets keep their numbers unused."
            more={{ has: r.next > 0, loading: load.loading, load: () => { setPages((p) => [...p, r.next]) } }} />
        )}
      </Loaded>
      <p className="m-0 flex items-center gap-1 text-xs text-muted-foreground"><ExternalLink aria-hidden="true" className="size-3.5" /> The full register, with player ids, is the manifest download (draw officials and auditors).</p>
    </div>
  )
}

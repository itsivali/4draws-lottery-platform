import { CirclePause, CirclePlay, Flag, LogOut, Monitor, ShieldAlert, Trophy } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { ProblemError, UncertainError, newIdempotencyKey } from '../api'
import { BrandGlyph } from '../components/BrandGlyph'
import { drawStatus, sessionStatus } from '../components/physical/PhysicalPanel'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Loaded, Pill } from '../components/ui'
import { useSession } from '../context'
import { kes } from '../format'
import { useLoad } from '../hooks'
import { holds } from '../roles'
import type { PhysicalState, Selection } from '../types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const kinds = [
  ['illegible', 'Illegible number'], ['damaged', 'Damaged slip'], ['no_matching_entry', 'No matching entry'], ['other_draw', 'Slip of another draw'],
  ['already_selected', 'Entry already drawn'], ['ineligible', 'Entry voided or ineligible'], ['duplicate_slip', 'Suspected duplicate slip'],
  ['tampered', 'Slip appears tampered with'], ['misprinted', 'Misprinted slip'], ['other', 'Other'],
] as const
const resolutions = [
  ['selection_accepted', 'Selection accepted', 'The pending slip stands; it still needs its confirmation.'],
  ['selection_invalidated', 'Selection invalidated', 'The pending slip is rejected and kept as evidence; draw again.'],
  ['procedure_repeated', 'Repeat the selection', 'Any pending slip is rejected; the presenter draws again.'],
  ['draw_held', 'Hold the draw', 'Nothing more is drawn until the hold is lifted.'],
  ['draw_cancelled', 'Cancel the draw', 'The draw is voided and re-run with a new manifest and batch.'],
] as const

const problemText = (e: unknown) => (e instanceof ProblemError ? `${e.title}${e.detail ? `: ${e.detail}` : ''}` : 'The server did not answer. Try again: it is safe.')

/** The number entry: digits only, exactly the draw's width, leading zeros kept. */
function NumberForm({ width, label, submit, busy, autoFocus }: { width: number; label: string; submit: (n: string) => Promise<void>; busy: boolean; autoFocus?: boolean }) {
  const id = useId()
  const [value, setValue] = useState('')
  const ready = value.length === width
  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready || busy) return
    void submit(value).then(() => { setValue('') })
  }
  return (
    <form onSubmit={onSubmit} className="grid gap-2">
      <Label htmlFor={id} className="text-base">{label}</Label>
      <div className="flex gap-2">
        <Input id={id} value={value} inputMode="numeric" autoComplete="off" spellCheck={false} maxLength={width} autoFocus={autoFocus}
          aria-describedby={`${id}-help`} placeholder={'0'.repeat(width)}
          onChange={(e) => { setValue(e.target.value.replace(/\D/g, '').slice(0, width)) }}
          className="h-14 flex-1 text-center font-mono text-3xl font-bold tracking-[0.3em]" />
        <Button type="submit" size="lg" className="h-14" disabled={!ready || busy}>{busy ? 'Sending…' : 'Submit'}</Button>
      </div>
      <p id={`${id}-help`} className="m-0 text-sm text-muted-foreground">{width} digits, exactly as printed, with the leading zeros.{value && !ready ? ` ${width - value.length} more.` : ''}</p>
    </form>
  )
}

/**
 * The physical draw room (ADR 0060), full screen for the ceremony. The left side is for the room: the prize being
 * drawn, the number on the slip, its state, and the prizes so far. The right side is the draw officials': one records
 * the number the presenter announces, a different one re-enters it to confirm. The server checks everything; nothing
 * here suggests or chooses a number.
 */
export function DrawRoomPage({ drawId }: { drawId: string }) {
  const { api, me } = useSession()
  const official = holds(me.roles, 'draw_official')
  const state = useLoad((signal) => api.get<PhysicalState>(`/v1/staff/physical/draws/${drawId}`, undefined, { signal }), [drawId])
  const { ask, busy, view } = useConfirmedAction(state.reload)
  const [sending, setSending] = useState(false)
  const [notice, setNotice] = useState<{ tone: 'error' | 'success'; text: string } | null>(null)
  const attempt = useRef<{ number: string; key: string } | null>(null) // a retry after no answer reuses its key
  const base = `/v1/staff/physical/draws/${drawId}`

  const { reload } = state
  useEffect(() => {
    const t = window.setInterval(reload, 2000) // every official's screen follows the others' steps
    return () => { window.clearInterval(t) }
  }, [reload])

  const send = async (f: () => Promise<unknown>, ok: string) => {
    setSending(true)
    setNotice(null)
    try {
      await f()
      setNotice({ tone: 'success', text: ok })
      attempt.current = null
    } catch (e) {
      if (!(e instanceof UncertainError)) attempt.current = null
      setNotice({ tone: 'error', text: problemText(e) })
    } finally {
      setSending(false)
      state.reload()
    }
  }
  const record = (n: string) => {
    const key = attempt.current?.number === n ? attempt.current.key : newIdempotencyKey()
    attempt.current = { number: n, key }
    return send(() => api.post(`${base}/selections`, { number: n }, key), `${n} recorded. A second official confirms it.`)
  }

  return (
    <div className="min-h-dvh bg-background text-foreground">
      {view}
      <Loaded load={state} what="the draw room">
        {(s) => {
          const d = s.draw
          const width = s.manifest?.number_width ?? 6
          const sess = s.session
          const pending: Selection | undefined = s.selections.find((x) => x.status === 'pending')
          const last = s.selections.filter((x) => x.status === 'confirmed').at(-1)
          const current = s.positions.find((p) => p.rank === s.current_rank)
          const openExceptions = s.exceptions.filter((x) => x.status === 'open')
          const live = sess?.status === 'live'
          const shown = pending ?? last
          const big = shown?.entry_ref ?? '—'.repeat(1)
          const stateLabel = !sess ? 'Not prepared'
            : sess.status === 'on_hold' ? 'Draw on hold'
              : sess.status === 'paused' ? 'Draw paused'
                : pending ? (pending.outcome === 'set_aside' ? 'Set aside: awaiting confirmation' : 'Awaiting independent confirmation')
                  : last ? (last.outcome === 'set_aside' ? 'Set aside: the player already holds a prize. Draw again.' : `Confirmed winner · prize ${last.rank ?? ''}`)
                    : live ? 'Not yet drawn' : sessionStatus[sess.status][0]
          return (
            <div className="grid min-h-dvh grid-rows-[auto_1fr]">
              <header className="flex flex-wrap items-center gap-4 bg-hero px-6 py-4 text-primary-foreground">
                <span className="flex items-center gap-2 font-display text-xl font-bold"><BrandGlyph className="size-8" /> 4DRAWS</span>
                <span className="font-mono text-lg tracking-wide">{d.reference}</span>
                <span className="capitalize">{d.draw_type} draw · {d.period_start === d.period_end ? d.period_start : `${d.period_start} – ${d.period_end}`}</span>
                <span>Prize fund <strong>{kes(d.prize_fund_kes ?? 0)}</strong></span>
                <span>{d.entries.toLocaleString('en-KE')} eligible entries</span>
                <span>{s.selections.filter((x) => x.status === 'confirmed' && x.outcome === 'winner').length} of {s.positions.length} prizes drawn</span>
                <div className="ml-auto flex items-center gap-2">
                  <Pill tone={drawStatus[d.status]?.[1] ?? 'neutral'} className="bg-white/90">{drawStatus[d.status]?.[0] ?? d.status}</Pill>
                  {sess ? <Pill tone={sessionStatus[sess.status][1]} className="bg-white/90">{sessionStatus[sess.status][0]}</Pill> : null}
                  <Button asChild size="sm" variant="secondary"><a href={`/raffle/display/${d.id}`} target="_blank" rel="noopener noreferrer"><Monitor aria-hidden="true" /> Public display</a></Button>
                  <Button asChild size="sm" variant="secondary"><Link to="/raffle"><LogOut aria-hidden="true" /> Exit</Link></Button>
                </div>
              </header>
              <main className="grid gap-6 p-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(22rem,1fr)]">
                <section aria-label="The draw" className="grid content-start gap-6">
                  <div className="grid justify-items-center gap-3 rounded-3xl border bg-card p-8 text-center shadow-card">
                    <p className="m-0 text-2xl text-muted-foreground">
                      {current ? <>Now drawing <strong className="text-foreground">prize {current.rank}</strong> · {kes(current.amount_kes)}</> : s.can_complete ? 'Every prize is drawn' : d.status === 'conducted' ? 'The draw is complete' : ' '}
                    </p>
                    <output aria-live="polite" aria-label="Entry number" className={`font-mono text-[clamp(4rem,14vw,11rem)] font-black leading-none tracking-[0.12em] tabular-nums ${pending ? 'text-pending' : 'text-foreground'}`}>{big}</output>
                    <p className="m-0 text-2xl font-semibold" role="status">{stateLabel}</p>
                    {openExceptions.length ? <p className="m-0 flex items-center gap-2 text-lg text-destructive"><ShieldAlert aria-hidden="true" /> {openExceptions.length} exception{openExceptions.length > 1 ? 's' : ''} open: the draw is held until resolved.</p> : null}
                  </div>
                  <ol className="m-0 grid list-none gap-2 p-0">
                    {s.positions.map((p) => (
                      <li key={p.rank} className={`flex flex-wrap items-center gap-4 rounded-2xl border p-4 text-lg ${p.rank === s.current_rank ? 'border-primary bg-primary/5' : 'bg-card'}`}>
                        <Trophy aria-hidden="true" className="size-6 text-primary" />
                        <span className="font-semibold">Prize {p.rank}</span>
                        <span className="tabular-nums text-muted-foreground">{kes(p.amount_kes)}</span>
                        <span className="ml-auto font-mono text-2xl font-bold tracking-widest">{p.entry_ref ?? ''}</span>
                        <Pill tone={p.status === 'confirmed' ? 'success' : p.status === 'pending' ? 'pending' : 'neutral'}>{p.status === 'confirmed' ? 'Confirmed' : p.status === 'pending' ? 'Awaiting confirmation' : 'Not yet drawn'}</Pill>
                      </li>
                    ))}
                  </ol>
                </section>

                <aside aria-label="Official controls" className="grid content-start gap-4 rounded-3xl border bg-card p-5 shadow-card">
                  <h2 className="m-0 font-display text-xl">Official controls</h2>
                  {!official ? <p className="m-0 text-muted-foreground">Only draw officials record and confirm numbers. You are watching.</p> : null}
                  {notice ? <p role={notice.tone === 'error' ? 'alert' : 'status'} className={`m-0 rounded-xl p-3 text-base ${notice.tone === 'error' ? 'bg-destructive/10 text-destructive' : 'bg-success/10 text-success'}`}>{notice.text}</p> : null}

                  {official && d.status === 'signed' && sess?.status === 'ready' ? (
                    <Button type="button" size="lg" disabled={sending} onClick={() => void send(() => api.post(`${base}/start`), 'The draw is live.')}><CirclePlay aria-hidden="true" /> Start the draw</Button>
                  ) : null}

                  {official && live && !pending && current ? (
                    <NumberForm width={width} label={`Number announced for prize ${current.rank}`} busy={sending} submit={record} autoFocus />
                  ) : null}

                  {official && pending ? (
                    pending.recorded_by === `staff:${me.id}` ? (
                      <p className="m-0 rounded-xl bg-pending/10 p-3 text-base">You recorded <strong className="font-mono">{pending.entry_ref}</strong>. A second official re-enters it from the slip to confirm.</p>
                    ) : (
                      <div className="grid gap-3">
                        <p className="m-0 text-base">Recorded by {s.names[pending.recorded_by] ?? pending.recorded_by}: <strong className="font-mono text-xl">{pending.entry_ref}</strong>{pending.outcome === 'set_aside' ? ' (set aside: its player already holds a prize)' : ''}. Read the slip and enter its number yourself.</p>
                        {live ? <NumberForm width={width} label="Confirm the number on the slip" busy={sending} submit={(n) => send(() => api.post(`/v1/staff/physical/selections/${pending.id}/confirm`, { number: n }), `${n} confirmed.`)} /> : <p className="m-0 text-muted-foreground">Confirmation waits until the draw is live again.</p>}
                        <Button type="button" variant="outline" disabled={busy || sending} onClick={() => {
                          ask({ title: `Reject ${pending.entry_ref}?`, body: <p>For a mistyped number: the record stays as rejected, and the number on the slip is recorded again. For anything wrong with the slip itself, raise an exception instead.</p>,
                            fields: [{ name: 'reason', label: 'Reason', required: true }], confirmLabel: 'Reject', danger: true, success: 'Rejected. Record the number again.',
                            act: (v) => api.post(`/v1/staff/physical/selections/${pending.id}/reject`, { reason: v.reason }) })
                        }}>Reject this record</Button>
                      </div>
                    )
                  ) : null}

                  {official && s.can_complete ? (
                    <Button type="button" size="lg" disabled={busy || sending} onClick={() => {
                      ask({ title: 'Complete the draw?', body: <p>Every prize is drawn and confirmed. The results and the certificate are written; two officials then approve them before anything is published.</p>,
                        confirmLabel: 'Complete the draw', success: 'The draw is complete. Two officials approve it next.', act: () => api.post(`${base}/complete`) })
                    }}><Flag aria-hidden="true" /> Complete the draw</Button>
                  ) : null}

                  {official && sess && ['live', 'paused', 'on_hold'].includes(sess.status) ? (
                    <div className="grid gap-2 border-t pt-4">
                      <div className="flex flex-wrap gap-2">
                        {sess.status === 'live' ? <Button type="button" variant="outline" disabled={busy} onClick={() => {
                          ask({ title: 'Pause the draw?', body: <p>Nothing is recorded or confirmed while paused.</p>, fields: [{ name: 'reason', label: 'Reason', required: true }], confirmLabel: 'Pause', success: 'Paused.',
                            act: (v) => api.post(`${base}/pause`, { reason: v.reason }) })
                        }}><CirclePause aria-hidden="true" /> Pause</Button> : null}
                        {sess.status === 'paused' ? <Button type="button" variant="outline" disabled={sending} onClick={() => void send(() => api.post(`${base}/resume`), 'Live again.')}><CirclePlay aria-hidden="true" /> Resume</Button> : null}
                        {sess.status === 'on_hold' && openExceptions.length === 0 ? <Button type="button" variant="outline" disabled={busy} onClick={() => {
                          ask({ title: 'Lift the hold?', body: <p>Every exception is resolved. The draw becomes paused; resume it to go on.</p>, fields: [{ name: 'reason', label: 'Reason', required: true }], confirmLabel: 'Lift the hold', success: 'Hold lifted.',
                            act: (v) => api.post(`${base}/release`, { reason: v.reason }) })
                        }}>Lift the hold</Button> : null}
                        <Button type="button" variant="destructive" disabled={busy} onClick={() => {
                          ask({ title: 'Raise an exception', body: <p>The draw is held at once. Keep the slip; do not draw another until a second official resolves this.</p>,
                            fields: [
                              { name: 'kind', label: 'What happened', type: 'radio', required: true, options: kinds.map(([value, label]) => ({ value, label })) },
                              { name: 'announced', label: 'Number announced or read (digits, if any)' },
                              ...(pending ? [{ name: 'link', label: `About the pending record ${pending.entry_ref}`, type: 'checkbox' as const }] : []),
                              { name: 'description', label: 'Description', required: true },
                              { name: 'witnesses', label: 'Witnesses present', required: true },
                              { name: 'evidence', label: 'Where the evidence is kept (camera, time code, sealed envelope…)' },
                            ],
                            ...(pending ? { initial: { link: 'true' } } : {}),
                            confirmLabel: 'Raise the exception', danger: true, success: 'Exception raised. The draw is on hold.',
                            act: (v) => api.post(`${base}/exceptions`, { kind: v.kind, announced_no: (v.announced ?? '').replace(/\D/g, ''), description: v.description,
                              witnesses: v.witnesses, evidence: v.evidence ?? '', ...(pending && v.link === 'true' ? { selection_id: pending.id } : {}) }) })
                        }}><ShieldAlert aria-hidden="true" /> Raise an exception</Button>
                      </div>
                      {openExceptions.map((x) => (
                        <div key={x.id} className="grid gap-2 rounded-xl border border-destructive/40 p-3">
                          <p className="m-0 font-medium">{kinds.find(([k]) => k === x.kind)?.[1] ?? x.kind}{x.announced_no ? ` · ${x.announced_no}` : ''}</p>
                          <p className="m-0 text-sm">{x.description}</p>
                          <p className="m-0 text-sm text-muted-foreground">Raised by {s.names[x.reported_by] ?? x.reported_by} · witnesses: {x.witnesses}</p>
                          <Button type="button" size="sm" disabled={busy || x.reported_by === `staff:${me.id}`} onClick={() => {
                            ask({ title: 'Resolve the exception', body: <p>As a second official, under the approved draw rules. Your decision and note are kept with the draw.</p>,
                              fields: [{ name: 'resolution', label: 'Decision', type: 'radio', required: true, options: resolutions.map(([value, label, description]) => ({ value, label, description })) },
                                { name: 'note', label: 'Note', required: true }],
                              confirmLabel: 'Resolve', danger: true, success: 'Exception resolved.',
                              act: (v) => api.post(`/v1/staff/physical/exceptions/${x.id}/resolve`, { resolution: v.resolution, note: v.note }) })
                          }}>{x.reported_by === `staff:${me.id}` ? 'A second official resolves it' : 'Resolve'}</Button>
                        </div>
                      ))}
                    </div>
                  ) : null}

                  <div className="grid gap-1 border-t pt-4 text-sm text-muted-foreground">
                    <span>{s.remaining_entries.toLocaleString('en-KE')} entries not drawn · {s.players.toLocaleString('en-KE')} players</span>
                    <span>One prize per player per draw: a slip of a player who already holds one is set aside.</span>
                  </div>
                </aside>
              </main>
            </div>
          )
        }}
      </Loaded>
    </div>
  )
}

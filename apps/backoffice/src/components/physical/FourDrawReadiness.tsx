import { ShieldCheck } from 'lucide-react'
import { useSession } from '../../context'
import { eat } from '../../format'
import type { Load } from '../../hooks'
import { can } from '../../roles'
import { Loaded, Pill, type Tone } from '../ui'
import type { ActionSpec } from '../useConfirmedAction'
import { Button } from '@/components/ui/button'

type DrawType = 'daily' | 'weekly' | 'monthly' | 'quarterly'
type Method = 'drand' | 'physical'

/** The four-draw readiness check (ADR 0062), as GET /v1/staff/physical/readiness answers it. */
export interface Readiness {
  state: 'ready' | 'not_ready' | 'transition' | 'blocked' | 'inconsistent'
  guaranteed: boolean
  sales_open: boolean
  policy: 'four_distinct' | 'mixed_sandbox'
  policy_rule: { policy: string; reason: string; created_by: string; created_at: string } | null
  operating_mode: string
  evaluated_at: string
  eligible_from: string | null
  reason: string
  blockers: { code: string; draw_type?: DrawType; message: string; action: string }[]
  draws: {
    draw_type: DrawType; draw_id?: string; reference?: string; period_start: string; period_end: string; opens: string; closes: string
    opened: boolean; method?: Method; rule_method: Method; status?: string; allocation: 'at_purchase' | 'at_freeze'
    counter: { status: string; last_no: number; max_given: number; participations: number; unnumbered: number }
    fell_back: boolean; next_period_start: string; next_opens: string; next_method: Method; physical: boolean; reason: string
  }[]
}

const stateView: Record<Readiness['state'], { tone: Tone; label: string }> = {
  ready: { tone: 'success', label: 'Ready' },
  not_ready: { tone: 'warning', label: 'Not ready' },
  transition: { tone: 'pending', label: 'Transition in progress' },
  blocked: { tone: 'error', label: 'Blocked' },
  inconsistent: { tone: 'error', label: 'Configuration inconsistent' },
}
const methodName = { drand: 'Digital (drand)', physical: 'Physical' } as const
const period = (d: { period_start: string; period_end: string }) => d.period_start === d.period_end ? d.period_start : `${d.period_start} – ${d.period_end}`

/** What changing a draw type's method does, from the readiness the server reported: shown before an admin confirms. */
export function cutoverNotes(r: Readiness | undefined, type: DrawType): string[] {
  const d = r?.draws.find((x) => x.draw_type === type)
  if (!r || !d) return ['The four-draw readiness could not be read: check it before changing a method.']
  return [
    d.opened
      ? `The current ${type} draw (${d.reference ?? period(d)}) stays ${methodName[d.method ?? 'drand'].toLowerCase()} to its end: a draw’s method never changes once it opens.`
      : `The current ${type} period (${period(d)}) has no draw yet: it opens with the method in force then.`,
    `The earliest ${type} draw to use the new method: ${d.opened ? `${d.next_period_start} (opens ${eat(d.next_opens)})` : `${d.period_start}, if it opens after this change`}.`,
    'Tickets already sold keep their draws and numbers; none is renumbered, and mixed tickets stay mixed.',
    `Physical: new ${type} numbers are taken at purchase; four different numbers per ticket start once all four current draws are physical.`,
    r.policy === 'four_distinct'
      ? `Digital: the numbering policy is four_distinct, so once a digital ${type} draw opens every ticket purchase is refused until the method is physical again.`
      : `Digital: tickets get their ${type} number at the freeze, not at purchase, and are not promised four different numbers.`,
  ]
}

/**
 * Whether a ticket bought now gets four different raffle numbers (ADR 0062), read from the draws as persisted (not the
 * method rules), with what blocks it and how to resolve it. Admins set the numbering policy here.
 */
export function FourDrawReadiness({ load, ask, busy }: { load: Load<Readiness>; ask: (a: ActionSpec) => void; busy: boolean }) {
  const { api, me } = useSession()
  const admin = can(me.roles, 'admin')
  return (
    <section aria-labelledby="four-draw-readiness" className="mt-4 grid gap-3 rounded-2xl border bg-card p-4">
      <Loaded load={load} what="the four-draw readiness">
        {(r) => (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <ShieldCheck aria-hidden="true" className="size-5 text-muted-foreground" />
              <h2 id="four-draw-readiness" className="m-0 font-display text-lg">Four-draw physical readiness</h2>
              <Pill tone={stateView[r.state].tone}>{stateView[r.state].label}</Pill>
              <span className="text-sm text-muted-foreground">Checked {eat(r.evaluated_at)} · mode {r.operating_mode}</span>
            </div>
            <p className="m-0 text-sm">{r.reason}</p>
            <p className="m-0 text-sm text-muted-foreground">
              {r.guaranteed ? 'A ticket bought now gets four different raffle numbers, all at purchase.' : 'A ticket bought now is not guaranteed four different raffle numbers.'}{' '}
              {r.sales_open ? 'Ticket sales are open.' : 'Ticket sales are refused now.'}
              {r.eligible_from ? <> Four-number tickets begin <strong className="text-foreground">{eat(r.eligible_from)}</strong>.</> : null}
            </p>
            <div className="flex flex-wrap items-center gap-3 text-sm">
              <span className="text-muted-foreground">Numbering policy:</span>
              <strong>{r.policy === 'four_distinct' ? 'Four different numbers (all draws physical)' : 'Mixed allowed (sandbox practice)'}</strong>
              {r.policy === 'mixed_sandbox' ? <Pill tone="warning">SANDBOX PRACTICE</Pill> : null}
              {admin ? (
                <Button type="button" size="sm" variant="outline" className="ml-auto" disabled={busy} onClick={() => {
                  ask({ title: 'Numbering policy', body: <>
                    <p>Four different numbers: a ticket is sold only when the four draws it would enter are all physical; otherwise the purchase is refused before any money moves.</p>
                    <p>Mixed (sandbox only): tickets may also enter digital draws, numbered at their freeze, and are never promised four different numbers. Live operation refuses it.</p>
                    <p>Tickets already sold keep their numbers.</p></>,
                  fields: [{ name: 'policy', label: 'Policy', type: 'radio', required: true, options: [{ value: 'four_distinct', label: 'Four different numbers' }, { value: 'mixed_sandbox', label: 'Mixed (sandbox practice)' }] },
                    { name: 'reason', label: 'Reason', required: true }],
                  initial: { policy: r.policy }, confirmLabel: 'Save', success: 'Numbering policy saved.',
                  act: (v) => api.put('/v1/staff/physical/numbering', { policy: v.policy, reason: v.reason }) })
                }}>Change</Button>
              ) : null}
            </div>
            <ul className="m-0 grid list-none gap-3 p-0 sm:grid-cols-2 xl:grid-cols-4" aria-label="The four draws a ticket enters now">
              {r.draws.map((d) => (
                <li key={d.draw_type} aria-label={`${d.draw_type} draw`} className="grid content-start gap-1 rounded-xl border p-3 text-sm">
                  <div className="flex items-center justify-between gap-2">
                    <strong className="capitalize">{d.draw_type}</strong>
                    <Pill tone={d.physical ? 'success' : d.counter.status === 'inconsistent' ? 'error' : 'warning'}>{d.physical ? 'Physical' : d.opened ? methodName[d.method ?? 'drand'] : 'Not opened'}</Pill>
                  </div>
                  <span className="text-muted-foreground">{d.reference ?? 'No draw yet'} · {period(d)}</span>
                  <span>Opens {eat(d.opens)} · closes {eat(d.closes)}</span>
                  <span>Status: {d.status ?? '—'} · numbers {d.allocation === 'at_purchase' ? 'at purchase' : 'at freeze'}</span>
                  <span>Counter: {d.counter.status.replace('_', ' ')}{d.counter.last_no > 0 ? ` (last ${d.counter.last_no})` : ''}</span>
                  <span className="text-muted-foreground">Rule for new draws: {methodName[d.rule_method]} · next from {d.next_period_start}</span>
                  <span className="text-muted-foreground">{d.reason}</span>
                </li>
              ))}
            </ul>
            {r.blockers.length > 0 ? (
              <div>
                <h3 className="m-0 text-sm font-medium">What stands in the way</h3>
                <ul className="m-0 mt-1 grid gap-1 pl-5 text-sm">
                  {r.blockers.map((b, i) => (
                    <li key={`${b.code}-${b.draw_type ?? ''}-${i}`}><span className="capitalize">{b.draw_type ? `${b.draw_type}: ` : ''}</span>{b.message} <span className="text-muted-foreground">{b.action}</span></li>
                  ))}
                </ul>
              </div>
            ) : null}
          </>
        )}
      </Loaded>
    </section>
  )
}

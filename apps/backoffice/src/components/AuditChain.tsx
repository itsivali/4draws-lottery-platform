import { ShieldAlert, ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { ProblemError } from '../api'
import { useSession } from '../context'
import { eat } from '../format'
import { useLoad } from '../hooks'
import type { AuditChainReport } from '../types'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

const kinds: Record<string, string> = {
  row_or_link_changed: 'Changed after it was sealed',
  row_removed: 'Removed after it was sealed',
  gap: 'Links missing from the chain',
  never_sealed: 'Never sealed (slipped in, or written very late)',
}

/**
 * The audit log's chain (ADR 0048): when it was last checked, whether every record is as it was sealed, and the head,
 * which pins the log up to it when noted down elsewhere. An admin can check it now.
 */
export function AuditChain() {
  const { api } = useSession()
  const last = useLoad((signal) => api.get<{ last_check: AuditChainReport | null }>('/v1/staff/activity/chain', undefined, { signal }))
  const [checking, setChecking] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const [fresh, setFresh] = useState<AuditChainReport | null>(null)
  const r = fresh ?? last.data?.last_check ?? null
  return (
    <section aria-labelledby="chain-title" className="mb-4 grid gap-3 rounded-xl border p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h2 id="chain-title" className="flex items-center gap-2 font-medium">
            {r && !r.ok ? <ShieldAlert aria-hidden="true" className="size-4 text-destructive" /> : <ShieldCheck aria-hidden="true" className="size-4" />}
            Tamper check
          </h2>
          <p className="text-sm text-muted-foreground">
            Every record is sealed into a chain within a minute of being written; any record changed, removed or slipped in
            afterwards breaks it. Checked every day.
          </p>
        </div>
        <Button type="button" variant="outline" size="sm" disabled={checking} onClick={() => {
          setChecking(true)
          setProblem(null)
          api.post<AuditChainReport>('/v1/staff/activity/chain/verify').then(
            (rep) => { setChecking(false); setFresh(rep) },
            (err: unknown) => { setChecking(false); setProblem(err instanceof ProblemError ? err.title : 'The server could not be reached. Try again.') },
          )
        }}>{checking ? 'Checking…' : 'Check now'}</Button>
      </div>
      {problem ? <p role="alert" className="text-sm text-destructive">{problem}</p> : null}
      {r === null ? (
        last.data ? <p className="text-sm text-muted-foreground">Not checked yet.</p> : null
      ) : r.ok ? (
        <p role="status" className="text-sm">
          <strong>Intact</strong> at {eat(r.ran_at)}: {r.links.toLocaleString('en-KE')} records sealed, as written.
          <span className="mt-1 block text-xs text-muted-foreground">
            Head <code className="select-all font-mono [overflow-wrap:anywhere]" aria-label="Chain head">{r.head}</code>
          </span>
        </p>
      ) : (
        <Alert variant="destructive">
          <ShieldAlert />
          <AlertTitle>The audit log was tampered with (checked {eat(r.ran_at)})</AlertTitle>
          <AlertDescription>
            <ul className="mt-1 grid gap-1">
              {Object.entries(r.problems).map(([kind, items]) => (
                <li key={kind}><strong>{kinds[kind] ?? kind}:</strong> {items.join('; ')}</li>
              ))}
            </ul>
            <p className="mt-2">Treat this as a security incident: see the incidents runbook.</p>
          </AlertDescription>
        </Alert>
      )}
    </section>
  )
}

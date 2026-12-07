import { CircleX, KeyRound, ShieldCheck } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import { ProblemError } from '../api'
import { useSession } from '../context'
import type { Me } from '../types'
import { AuthShell } from './AuthShell'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

interface Enrolment { secret: string; uri: string; qr_svg: string; issuer: string }
type Problem = { title: string; detail?: string | undefined }

const problemOf = (err: unknown): Problem =>
  err instanceof ProblemError ? { title: err.title, detail: err.detail } : { title: 'The server could not be reached. Try again.' }

/** The secret in groups of four, as it is easiest to type. */
const grouped = (s: string) => s.replace(/(.{4})/g, '$1 ').trim()

/** Six digits from the authenticator app; the session's second step is done when the server takes them (ADR 0047). */
function CodeForm({ onDone, label }: { onDone: (me: Me) => void; label: string }) {
  const { api } = useSession()
  const id = useId()
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<Problem | null>(null)
  const digits = code.replace(/\s/g, '')
  const blocked = busy || !/^\d{6}$/.test(digits)
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (blocked) return
        setBusy(true)
        setProblem(null)
        api.post<Me>('/v1/staff/two-step/code', { code: digits }).then(
          (me) => { setBusy(false); onDone(me) },
          (err: unknown) => { setBusy(false); setCode(''); setProblem(problemOf(err)) },
        )
      }}
    >
      <div className="grid gap-1.5">
        <Label htmlFor={`${id}-code`}>Code from your authenticator app</Label>
        <Input
          id={`${id}-code`} inputMode="numeric" autoComplete="one-time-code" maxLength={7} required autoFocus
          className="font-mono text-lg tracking-[0.3em]" aria-describedby={`${id}-help`}
          value={code} onChange={(e) => { setCode(e.target.value.replace(/[^\d ]/g, '')) }}
        />
        <p id={`${id}-help`} className="text-xs text-muted-foreground">Six digits. A new one shows every 30 seconds.</p>
      </div>
      {problem ? (
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>{problem.title}</AlertTitle>
          {problem.detail ? <AlertDescription>{problem.detail}</AlertDescription> : null}
        </Alert>
      ) : null}
      <Button type="submit" disabled={blocked}>{busy ? 'Checking…' : label}</Button>
    </form>
  )
}

/** A member without an authenticator sets one up before anything else: scan or type the secret, then a first code. */
export function TwoStepEnrol({ onDone }: { onDone: (me: Me) => void }) {
  const { api, signOut } = useSession()
  const [enrolment, setEnrolment] = useState<Enrolment | null>(null)
  const [problem, setProblem] = useState<Problem | null>(null)
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let live = true
    api.post<Enrolment>('/v1/staff/two-step').then(
      (e) => { if (live) setEnrolment(e) },
      (err: unknown) => { if (live) setProblem(problemOf(err)) },
    )
    return () => { live = false }
  }, [api, attempt])
  return (
    <AuthShell bare>
      <Card className="w-full border-0 shadow-sheet animate-swing-in">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-xl"><ShieldCheck aria-hidden="true" /> Set up two-step sign-in</CardTitle>
          <CardDescription>
            Each time you sign in, the back office will also ask for a code from an authenticator app on your phone, such as
            Google Authenticator, Microsoft Authenticator or 1Password.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          {problem && !enrolment ? (
            <Alert variant="destructive">
              <CircleX />
              <AlertTitle>{problem.title}</AlertTitle>
              <AlertDescription><button type="button" className="underline" onClick={() => { setProblem(null); setAttempt((n) => n + 1) }}>Try again</button></AlertDescription>
            </Alert>
          ) : null}
          {enrolment ? (
            <>
              <ol className="grid list-decimal gap-3 pl-5 text-sm">
                <li>
                  In the app, add an account and scan this code.
                  <img
                    src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(enrolment.qr_svg)}`}
                    alt={`QR code for ${enrolment.issuer}`} width={176} height={176}
                    className="mt-2 rounded-lg border bg-white p-1"
                  />
                </li>
                <li>
                  Or type this key instead:{' '}
                  <code className="select-all rounded bg-muted px-1.5 py-0.5 font-mono text-xs [overflow-wrap:anywhere]" aria-label="Setup key">{grouped(enrolment.secret)}</code>
                </li>
                <li>Enter the six-digit code the app shows.</li>
              </ol>
              <CodeForm onDone={onDone} label="Turn on two-step sign-in" />
            </>
          ) : !problem ? <p className="text-sm text-muted-foreground" role="status">Preparing your key…</p> : null}
          <button type="button" className="justify-self-start text-sm text-muted-foreground underline-offset-4 hover:underline" onClick={signOut}>Sign out instead</button>
        </CardContent>
      </Card>
    </AuthShell>
  )
}

/** A member with an authenticator gives a code from it to finish signing in. */
export function TwoStepCode({ onDone }: { onDone: (me: Me) => void }) {
  const { signOut } = useSession()
  return (
    <AuthShell bare>
      <Card className="w-full border-0 shadow-sheet animate-swing-in">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-xl"><KeyRound aria-hidden="true" /> Two-step sign-in</CardTitle>
          <CardDescription>Open your authenticator app and enter the code it shows for the 4draws back office.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <CodeForm onDone={onDone} label="Continue" />
          <p className="text-xs text-muted-foreground">Lost your phone? Ask an administrator to reset your two-step sign-in.</p>
          <button type="button" className="justify-self-start text-sm text-muted-foreground underline-offset-4 hover:underline" onClick={signOut}>Sign out instead</button>
        </CardContent>
      </Card>
    </AuthShell>
  )
}

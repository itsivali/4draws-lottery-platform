import { CircleX, KeyRound, LockKeyhole, Mail, MailCheck, ShieldCheck } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { ProblemError, type ApiClient } from './api'
import { AuthShell } from './components/AuthShell'
import { rememberCredential } from './credentials'
import type { Config } from './config'
import { cancelled, renderGoogle, signInWithDevRealm, type IDToken } from './providers'
import { BOT_CHECK_HEADER, renderTurnstile, type BotCheckWidget } from './turnstile'
import type { Me } from './types'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** What POST /v1/staff/session returns. */
export interface StaffSession { token: string; expires_at: string; member: Me }

export interface Providers {
  google: (clientId: string, el: HTMLElement, onToken: (t: IDToken) => void) => Promise<void> | void
  dev: (dev: NonNullable<Config['dev']>) => Promise<IDToken>
  /** Cloudflare Turnstile, the security check before a password sign-in or a reset link */
  turnstile?: (siteKey: string, el: HTMLElement, onToken: (t: string | null) => void) => Promise<BotCheckWidget>
}

const realProviders: Providers = { google: renderGoogle, dev: signInWithDevRealm, turnstile: renderTurnstile }

/**
 * The sign-in page: email address and password (ADR 0019), with Google and the local staff realm offered when
 * configured (ADR 0018). The API decides who is staff and what they may do.
 */
export function SignIn({ config, api, onSignedIn, providers = realProviders, notice }: {
  config: Config
  api: ApiClient
  onSignedIn: (s: StaffSession) => void
  providers?: Providers
  notice?: string | undefined
}) {
  const id = useId()
  const google = useRef<HTMLDivElement>(null)
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<{ title: string; detail?: string | undefined } | null>(null)
  // a forgotten password: the member asks for an emailed link (answered the same whether or not the address is known)
  const [forgot, setForgot] = useState(false)
  const [forgotSent, setForgotSent] = useState(false)

  // the security check (when the build has a site key): a token is good for one request, so each use asks for a new one
  const check = useRef<HTMLDivElement>(null)
  const widget = useRef<BotCheckWidget | null>(null)
  const [botToken, setBotToken] = useState<string | null>(null)
  const siteKey = config.turnstile?.siteKey
  useEffect(() => {
    const el = check.current
    if (!siteKey || !el || !providers.turnstile) return
    let gone = false
    providers.turnstile(siteKey, el, (t) => { if (!gone) setBotToken(t) })
      .then((w) => { if (gone) w.remove(); else widget.current = w })
      .catch(() => { if (!gone) setProblem({ title: 'The security check could not load. Check the connection and reload.' }) })
    return () => { gone = true; widget.current?.remove(); widget.current = null }
  }, [siteKey, providers])
  /** The token as a header, used up; or null when the check is on and has not finished (the problem says so). */
  const spendBotToken = (): Record<string, string> | null => {
    if (!siteKey) return {}
    if (!botToken) {
      setProblem({ title: 'Wait for the security check to finish, then try again.' })
      return null
    }
    const h = { [BOT_CHECK_HEADER]: botToken }
    setBotToken(null)
    widget.current?.reset()
    return h
  }

  const askForLink = async () => {
    if (busy || !email.trim()) return
    const bot = spendBotToken()
    if (!bot) return
    setBusy(true)
    setProblem(null)
    try {
      await api.post('/v1/staff/password/forgot', { email: email.trim() }, undefined, bot)
      setForgotSent(true)
    } catch (e) {
      if (e instanceof ProblemError && e.status === 503) setProblem({ title: 'Password reset by email is not set up.', detail: 'An administrator can give you a temporary password.' })
      else setProblem(e instanceof ProblemError ? { title: e.title, detail: e.detail } : { title: 'The server could not be reached. Try again.' })
    } finally {
      setBusy(false)
    }
  }

  // one sign-in at a time: a second click (or Google's callback during another sign-in) is ignored, not run alongside
  const running = useRef(false)
  const exchange = async (provider: string, body: () => Promise<Record<string, string>>) => {
    if (running.current) return
    // only a password sign-in is checked: Google's own sign-in already proves a person
    const bot = provider === 'password' ? spendBotToken() : {}
    if (!bot) return
    running.current = true
    setBusy(true)
    setProblem(null)
    try {
      let b: Record<string, string>
      try {
        b = await body()
      } catch (e) {
        if (!cancelled(e)) setProblem({ title: 'The sign-in window could not sign you in. Try again.' })
        return
      }
      try {
        const s = await api.post<StaffSession>('/v1/staff/session', { provider, ...b }, undefined, bot)
        if (provider === 'password') rememberCredential(b.email ?? '', b.password ?? '', s.member.name || undefined)
        onSignedIn(s)
      } catch (e) {
        setProblem(e instanceof ProblemError ? { title: e.title, detail: e.detail } : { title: 'The server could not be reached. Try again.' })
      }
    } finally {
      running.current = false
      setBusy(false)
    }
  }
  const exchangeRef = useRef(exchange)
  exchangeRef.current = exchange
  const withToken = (t: IDToken) => Promise.resolve({ id_token: t.idToken, nonce: t.nonce })

  useEffect(() => {
    const el = google.current
    if (!config.google || !el) return
    void Promise.resolve(providers.google(config.google.clientId, el, (t) => { void exchangeRef.current('google', () => withToken(t)) }))
      .catch(() => { setProblem({ title: 'Google sign-in could not load. Check the connection and reload.' }) })
  }, [config.google, providers])

  const { dev } = config
  const others = Boolean(config.google || dev)
  return (
    <AuthShell labelledBy="signin-title">
          <h1 id="signin-title" className="font-display text-3xl font-extrabold tracking-tight">Sign in</h1>
          <p className="mt-2 text-[15px] leading-relaxed text-muted-foreground">Use your staff email and password. Your actions are logged under your name.</p>
          {notice ? (
            <Alert role="status" className="mt-6 border-pending/40 bg-pending/10 [&>svg]:text-pending">
              <ShieldCheck />
              <AlertTitle>{notice}</AlertTitle>
            </Alert>
          ) : null}
          <form
            className="mt-7 grid gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              if (!email.trim() || !password) return
              void exchange('password', () => Promise.resolve({ email: email.trim(), password }))
            }}
          >
            <div className="grid gap-1.5">
              <Label htmlFor={`${id}-email`}>Email address</Label>
              <div className="relative">
                <Mail aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input id={`${id}-email`} name="username" type="email" inputMode="email" autoComplete="username" required value={email} onChange={(e) => { setEmail(e.target.value) }} className="h-12 rounded-xl bg-card pl-10 shadow-none" />
              </div>
            </div>
            <div className="grid gap-1.5">
              <div className="flex items-baseline justify-between">
                <Label htmlFor={`${id}-password`}>Password</Label>
                {forgot ? null : (
                  <button type="button" className="text-xs font-medium text-primary underline-offset-4 hover:underline" onClick={() => { setForgot(true); setProblem(null) }}>Forgotten it?</button>
                )}
              </div>
              <div className="relative">
                <LockKeyhole aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input id={`${id}-password`} name="password" type="password" autoComplete="current-password" required value={password} onChange={(e) => { setPassword(e.target.value) }} className="h-12 rounded-xl bg-card pl-10 shadow-none" />
              </div>
            </div>
            {forgot ? (
              forgotSent ? (
                <Alert role="status" className="border-success/40 bg-success/10 [&>svg]:text-success">
                  <MailCheck />
                  <AlertTitle>If that address belongs to a staff member, a reset link is on its way.</AlertTitle>
                  <AlertDescription>It works for 30 minutes. Check the junk folder if nothing arrives.</AlertDescription>
                </Alert>
              ) : (
                <div className="grid gap-2 rounded-xl border bg-muted/40 p-3">
                  <p className="text-sm">Enter the email address above and we will email you a link to choose a new password. An administrator can also give you a temporary one.</p>
                  <div className="flex gap-2">
                    <Button type="button" size="sm" variant="outline" disabled={busy || !email.trim()} onClick={() => { void askForLink() }}>Email me a reset link</Button>
                    <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => { setForgot(false) }}>Cancel</Button>
                  </div>
                </div>
              )
            ) : null}
            {siteKey ? <div ref={check} className="min-h-[65px]" aria-label="Security check" /> : null}
            <Button type="submit" size="lg" className="mt-1 h-12 w-full rounded-full text-base" disabled={busy || !email.trim() || !password}>
              <KeyRound aria-hidden="true" /> {busy ? 'Signing in…' : 'Sign in'}
            </Button>
          </form>
          {others ? (
            <div className="mt-6 grid gap-3">
              <p className="flex items-center gap-3 text-xs uppercase tracking-wide text-muted-foreground before:h-px before:flex-1 before:bg-border after:h-px after:flex-1 after:bg-border">or continue with</p>
              {config.google ? <div ref={google} className="min-h-10" /> : null}
              {dev ? (
                <Button type="button" variant="outline" size="lg" disabled={busy} className="h-11 w-full rounded-xl" onClick={() => { void exchange('dev', () => providers.dev(dev).then(withToken)) }}>
                  Sign in with the local staff realm (development)
                </Button>
              ) : null}
            </div>
          ) : null}
          {busy ? <p className="mt-4 text-sm text-muted-foreground" aria-live="polite">Signing in…</p> : null}
          {problem ? (
            <Alert variant="destructive" className="mt-6">
              <CircleX />
              <AlertTitle>{problem.title}</AlertTitle>
              {problem.detail ? <AlertDescription>{problem.detail}</AlertDescription> : null}
            </Alert>
          ) : null}
    </AuthShell>
  )
}

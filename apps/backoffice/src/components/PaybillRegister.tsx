import { Link2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useSession } from '../context'
import { eat } from '../format'
import { Pill } from './ui'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

/** One registration of the paybill's addresses (POST /v1/staff/paybill/register); the callback secret shows as "…". */
export interface PaybillRegistration {
  at: string
  operator: string
  ok: boolean
  error?: string
  validation_url: string
  confirmation_url: string
}

/** What this API would register, and the last attempt (GET /v1/staff/paybill). */
export interface PaybillStatus {
  shortcode: string
  environment: 'sandbox' | 'production'
  validation_url: string
  confirmation_url: string
  last?: PaybillRegistration
}

/**
 * Registers the paybill's validation and confirmation addresses with Daraja on this API's host, with the credentials
 * the API already holds (admins). Used after a domain change; production asks for the shortcode to be typed back.
 */
export function PaybillRegister() {
  const { api } = useSession()
  const [status, setStatus] = useState<PaybillStatus | null>(null)
  const [unavailable, setUnavailable] = useState<string | null>(null)
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<PaybillRegistration | null>(null)
  const [failed, setFailed] = useState<string | null>(null)

  useEffect(() => {
    let live = true
    api.get<PaybillStatus>('/v1/staff/paybill')
      .then((s) => { if (live) setStatus(s.shortcode ? s : null) })
      .catch((e: unknown) => { if (live) setUnavailable(e instanceof Error ? e.message : 'Could not read the paybill') })
    return () => { live = false }
  }, [api])

  if (unavailable) return <span className="text-muted-foreground">{unavailable}</span>
  if (!status) return <span className="text-muted-foreground">Loading…</span>

  const production = status.environment === 'production'
  const ready = !production || confirm.trim() === status.shortcode
  const register = async () => {
    setBusy(true)
    setFailed(null)
    try {
      const r = await api.post<PaybillRegistration>('/v1/staff/paybill/register', production ? { confirm: confirm.trim() } : {})
      setResult(r)
      setStatus({ ...status, last: r })
    } catch (e) {
      setResult(null)
      setFailed(e instanceof Error ? e.message : 'The registration could not be sent')
    } finally {
      setBusy(false)
    }
  }
  const last = status.last

  return (
    <div className="grid gap-2 text-sm">
      <p className="m-0 break-all text-muted-foreground">
        Shortcode {status.shortcode}: validation <code>{status.validation_url}</code>, confirmation <code>{status.confirmation_url}</code>
      </p>
      {last ? (
        <p className="m-0 flex flex-wrap items-center gap-2">
          <span className="text-muted-foreground">Last registered</span>
          <Pill tone={last.ok ? 'success' : 'error'}>{last.ok ? 'accepted' : 'refused'}</Pill>
          <span className="text-muted-foreground">{eat(last.at)} by {last.operator}</span>
        </p>
      ) : <p className="m-0 text-muted-foreground">Not registered from the back office yet.</p>}
      {production ? (
        <label className="grid max-w-xs gap-1">
          <span>Production registers once; changing it later needs Safaricom. Type the shortcode to confirm.</span>
          <Input value={confirm} onChange={(e) => { setConfirm(e.target.value) }} inputMode="numeric" autoComplete="off" aria-label="Shortcode to confirm" />
        </label>
      ) : null}
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={busy || !ready} onClick={() => void register()}>
        <Link2 aria-hidden="true" /> {busy ? 'Registering…' : 'Re-register paybill URLs'}
      </Button>
      <div aria-live="polite" className="grid gap-1">
        {failed ? <p className="m-0 text-destructive">{failed}</p> : null}
        {result ? (
          <p className="m-0 flex flex-wrap items-center gap-2">
            <Pill tone={result.ok ? 'success' : 'error'}>{result.ok ? 'Daraja accepted the addresses' : 'Daraja refused'}</Pill>
            {result.error ? <span className="text-muted-foreground">{result.error}</span> : null}
          </p>
        ) : null}
      </div>
    </div>
  )
}

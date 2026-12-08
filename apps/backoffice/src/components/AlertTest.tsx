import { Send } from 'lucide-react'
import { useState } from 'react'
import { useSession } from '../context'
import { Pill } from './ui'
import { Button } from '@/components/ui/button'

/** What one alert channel did with a test (POST /v1/staff/alerts/test). */
export interface ChannelResult { channel: string; ok: boolean; error?: string }

const names: Record<string, string> = { telegram: 'Telegram', webhook: 'Webhook', email: 'Email', log: 'Logs only' }

/** Sends a test to every alert channel and shows what each did (admins; ADR 0056). */
export function AlertTest() {
  const { api } = useSession()
  const [busy, setBusy] = useState(false)
  const [results, setResults] = useState<ChannelResult[] | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const send = async () => {
    setBusy(true)
    setFailed(null)
    try {
      const r = await api.post<{ channels: ChannelResult[] }>('/v1/staff/alerts/test')
      setResults(r.channels)
    } catch (e) {
      setResults(null)
      setFailed(e instanceof Error ? e.message : 'The test could not be sent')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="grid gap-2">
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={busy} onClick={() => void send()}>
        <Send aria-hidden="true" /> {busy ? 'Sending…' : 'Send a test alert'}
      </Button>
      <div aria-live="polite" className="grid gap-1 text-sm">
        {failed ? <p className="m-0 text-destructive">{failed}</p> : null}
        {results?.map((r) => (
          <p key={r.channel} className="m-0 flex flex-wrap items-center gap-2">
            <Pill tone={r.ok ? 'success' : 'error'}>{names[r.channel] ?? r.channel}: {r.ok ? 'delivered' : 'not delivered'}</Pill>
            {r.error ? <span className="text-muted-foreground">{r.error}</span> : null}
          </p>
        ))}
      </div>
    </div>
  )
}

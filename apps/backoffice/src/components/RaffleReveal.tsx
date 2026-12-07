import { Trophy } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { kes } from '../format'
import type { Draw } from '../types'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'

const alphabet = '0123456789ABCDEFGHJKMNPQRSTVWXYZ'

/** Whether the viewer asked the system for less motion. */
function reducedMotion(): boolean {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

/**
 * A ticket number settling into place, for display only: it always ends on `value`, the number the server recorded.
 * The characters shown while it settles follow a fixed pattern (no randomness at all): nothing here can choose,
 * influence or reorder a winner.
 */
export function RollingNumber({ value, rolling }: { value: string; rolling: boolean }) {
  const [settled, setSettled] = useState(rolling ? 0 : value.length)
  useEffect(() => {
    if (!rolling) return
    const id = window.setInterval(() => {
      setSettled((n) => {
        if (n + 1 >= value.length) window.clearInterval(id)
        return n + 1
      })
    }, 70)
    return () => { window.clearInterval(id) }
  }, [rolling, value.length])
  const done = settled >= value.length
  const shown = done ? value : Array.from(value).map((c, i) => (c === '-' || i < settled ? c : alphabet[(i * 7 + settled * 13) % alphabet.length] ?? c)).join('')
  return <span className="font-mono text-2xl font-bold tracking-widest tabular-nums" aria-hidden={!done}>{shown}</span>
}

/**
 * The raffle reveal (ADR 0043): plays back a conducted draw's recorded winners, lowest prize first, so the room sees
 * each winning ticket number arrive. It reads only `draw.results`, which the certificate already fixes.
 */
export function RaffleReveal({ draw, open, onOpenChange, note }: { draw: Draw; open: boolean; onOpenChange: (open: boolean) => void; note?: ReactNode }) {
  const order = [...draw.results].sort((a, b) => b.rank - a.rank) // third, then second, then first
  const [still] = useState(reducedMotion)
  const [revealed, setRevealed] = useState(still ? order.length : 0)
  const next = order[revealed]
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="capitalize">{draw.draw_type} draw · {draw.period_start}{draw.period_end !== draw.period_start ? ` – ${draw.period_end}` : ''}</DialogTitle>
          <DialogDescription>
            {note ?? <>The winning tickets were picked by the server from the drand beacon and the committed seed, and are fixed by
            the certificate ({draw.certificate_hash?.slice(0, 12)}…). This screen only reveals them.</>}
          </DialogDescription>
        </DialogHeader>
        <ol className="m-0 grid list-none gap-3 p-0" aria-live="polite">
          {order.slice(0, revealed).map((r) => (
            <li key={r.rank} className="flex items-center gap-4 rounded-xl border bg-card p-4 shadow-card">
              <Trophy aria-hidden="true" className={r.rank === 1 ? 'size-8 text-gold' : 'size-6 text-muted-foreground'} />
              <div className="grid gap-0.5">
                <span className="text-sm text-muted-foreground">Prize {r.rank} · {kes(r.amount_kes)}</span>
                <RollingNumber value={r.ticket_number} rolling={!still} />
                <span className="sr-only">Ticket {r.ticket_number} wins prize {r.rank}, {kes(r.amount_kes)}</span>
              </div>
            </li>
          ))}
          {order.length === 0 ? <li className="text-sm text-muted-foreground">This draw awarded no prizes.</li> : null}
        </ol>
        <DialogFooter>
          {next ? <Button type="button" onClick={() => { setRevealed((n) => n + 1) }}>Reveal prize {next.rank}</Button> : <Button type="button" variant="outline" onClick={() => { onOpenChange(false) }}>Done</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

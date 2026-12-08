/**
 * The Alerts counter takes the back office's indigo, like the identity-review counter, while every open alert has been
 * taken on; a soft amber tint while a warning waits for someone, and a soft red tint only while a page (or an alert that
 * freezes payouts) is unacknowledged. Never a solid red block.
 */
export function counterTone(open: { severity: string; freezes_payouts: boolean; acknowledged_at?: string | null }[]): {
  tone: 'brand' | 'warning' | 'page'; className: string; needs: string
} {
  const waiting = open.filter((a) => !a.acknowledged_at)
  const pages = waiting.filter((a) => a.severity === 'page' || a.freezes_payouts).length
  if (pages > 0) return { tone: 'page', className: 'bg-destructive/12 text-destructive ring-1 ring-inset ring-destructive/35', needs: `${pages} page${pages === 1 ? '' : 's'} not acknowledged` }
  if (waiting.length > 0) return { tone: 'warning', className: 'bg-warning/12 text-warning ring-1 ring-inset ring-warning/35', needs: `${waiting.length} not acknowledged` }
  return { tone: 'brand', className: 'bg-primary text-primary-foreground', needs: '' }
}

import { describe, expect, it } from 'vitest'
import { counterTone } from './alertTone'

const alert = (severity: string, extra: { freezes_payouts?: boolean; acknowledged_at?: string } = {}) =>
  ({ severity, freezes_payouts: false, ...extra })

describe('the Alerts counter', () => {
  it('is the back office indigo once every open alert has been taken on', () => {
    expect(counterTone([alert('page', { acknowledged_at: '2026-12-08T10:00:00Z' }), alert('warn', { acknowledged_at: '2026-12-08T10:00:00Z' })]))
      .toMatchObject({ tone: 'brand', className: expect.stringContaining('bg-primary') as string, needs: '' })
    expect(counterTone([]).tone).toBe('brand')
  })
  it('is a soft amber while only warnings wait', () => {
    const t = counterTone([alert('warn'), alert('warn'), alert('page', { acknowledged_at: '2026-12-08T10:00:00Z' })])
    expect(t.tone).toBe('warning')
    expect(t.needs).toBe('2 not acknowledged')
    expect(t.className).not.toContain('bg-destructive ')
  })
  it('is a soft red tint, never a solid block, while a page or a payout freeze waits', () => {
    for (const open of [[alert('page'), alert('warn')], [alert('warn', { freezes_payouts: true })]]) {
      const t = counterTone(open)
      expect(t.tone).toBe('page')
      expect(t.className).toContain('bg-destructive/12')
      expect(t.className).not.toMatch(/(^| )bg-destructive( |$)/)
    }
    expect(counterTone([alert('page'), alert('page')]).needs).toBe('2 pages not acknowledged')
  })
})

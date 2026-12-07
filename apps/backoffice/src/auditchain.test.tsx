import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { AuditChain } from './components/AuditChain'
import { problem, renderSignedIn } from './test/render'
import type { AuditChainReport } from './types'

const intact: AuditChainReport = { ran_at: '2026-12-07T06:00:00Z', ok: true, links: 12345, head: 'ab'.repeat(32), head_seq: 12345, problems: {} }
const broken: AuditChainReport = {
  ran_at: '2026-12-07T09:00:00Z', ok: false, links: 12346, head: 'cd'.repeat(32), head_seq: 12346,
  problems: { row_or_link_changed: ['audit row 42 (link 40)'], never_sealed: ['audit row 7'] },
}

describe('the tamper check', () => {
  it('shows the last check, and an admin checks again and sees tampering named', async () => {
    const user = userEvent.setup()
    renderSignedIn(<AuditChain />, {
      roles: ['admin'],
      route: (method) => (method === 'POST' ? { status: 200, body: broken } : { status: 200, body: { last_check: intact } }),
    })
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('Intact')
    expect(status).toHaveTextContent('12,345 records sealed')
    expect(screen.getByLabelText('Chain head')).toHaveTextContent('ab'.repeat(32))
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('The audit log was tampered with')
    expect(within(alert).getByText(/Changed after it was sealed/).closest('li')).toHaveTextContent('audit row 42 (link 40)')
    expect(alert).toHaveTextContent('Never sealed')
    expect(alert).toHaveTextContent('incidents runbook')
  })

  it('before the first check it says so; a refused check says why', async () => {
    const user = userEvent.setup()
    renderSignedIn(<AuditChain />, {
      roles: ['admin'],
      route: (method) => (method === 'POST' ? problem(409, 'busy', 'A check is already running') : { status: 200, body: { last_check: null } }),
    })
    expect(await screen.findByText('Not checked yet.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('A check is already running')
  })
})

import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { RegulatorPage } from './pages/Regulator'
import { renderSignedIn } from './test/render'
import type { RegulatorReport } from './types'

const report: RegulatorReport = {
  id: 'r1', kind: 'daily_return', subject: '2026-12-07', payload: { day: '2026-12-07', figures: { tickets_sold: 12 } }, sha256: 'ab'.repeat(32),
  created_at: '2026-12-08T00:10:00Z', submitted_at: null, submitted_by: null, receipt: '', attempts: 0, last_error: '',
}

describe('regulator reports', () => {
  it('says nothing is sent yet, shows a report, and records its manual submission with the reference', async () => {
    const user = userEvent.setup()
    const posts: unknown[] = []
    renderSignedIn(<RegulatorPage />, {
      roles: ['admin'],
      route: (method, _url, body) => {
        if (method === 'POST') { posts.push(body); return { status: 200, body: { ...report, submitted_at: '2026-12-08T09:00:00Z', receipt: 'GRA/1' } } }
        return { status: 200, body: { reports: [report], sending: false } }
      },
    })
    expect(await screen.findByText('Not sent automatically')).toBeInTheDocument()
    const row = screen.getByRole('row', { name: /Daily return/ })
    await user.click(within(row).getByRole('button', { name: 'View' }))
    const view = await screen.findByRole('dialog', { name: /Daily return: 2026-12-07/ })
    expect(within(view).getByText(/"tickets_sold": 12/)).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await user.click(within(row).getByRole('button', { name: 'Record submission' }))
    const dialog = await screen.findByRole('dialog', { name: /Record the submission/ })
    await user.type(within(dialog).getByLabelText(/Authority’s reference/), 'GRA/1')
    await user.click(within(dialog).getByRole('button', { name: 'Record submission' }))
    await waitFor(() => { expect(posts).toEqual([{ reference: 'GRA/1' }]) })
  })
})

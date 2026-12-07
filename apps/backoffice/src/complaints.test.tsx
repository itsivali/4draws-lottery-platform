import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { ComplaintsPage } from './pages/Complaints'
import { renderSignedIn } from './test/render'
import type { Complaint } from './types'

const base: Complaint = {
  id: 'c1', reference: 'C-2026-00001', user_id: 'u1', contact: '', channel: 'app', category: 'payment', subject: 'Top-up not credited',
  description: 'I paid KES 50', related: 'UJT6YBR9IQ', status: 'open', assigned_to: null, acknowledge_by: '2000-01-01T00:00:00Z',
  answer_by: '2099-01-01T00:00:00Z', acknowledged_at: null, resolved_at: null, outcome: '', upheld: null, created_by: 'u1',
  created_at: '2026-12-07T09:00:00Z', updated_at: '2026-12-07T09:00:00Z',
  events: [
    { id: 1, kind: 'lodged', body: 'I paid KES 50', to_player: true, actor: 'u1', at: '2026-12-07T09:00:00Z' },
    { id: 2, kind: 'note', body: 'No callback came', to_player: false, actor: 'staff:s1', at: '2026-12-07T09:10:00Z' },
  ],
}

describe('complaints', () => {
  it('shows late acknowledgements, the timeline with staff notes marked, and resolves with the outcome', async () => {
    const user = userEvent.setup()
    const posts: { path: string; body: unknown }[] = []
    renderSignedIn(<ComplaintsPage />, {
      roles: ['staff'],
      route: (method, url, body) => {
        if (method === 'POST') { posts.push({ path: url.pathname, body }); return { status: 200, body: base } }
        if (url.pathname === '/v1/staff/complaints/c1') return { status: 200, body: base }
        return { status: 200, body: { complaints: [base] } }
      },
    })
    const row = await screen.findByRole('row', { name: /C-2026-00001/ })
    expect(row).toHaveTextContent('New')
    expect(row).toHaveTextContent(/Not acknowledged; was due/)
    await user.click(within(row).getByRole('button', { name: 'Open C-2026-00001' }))
    const dialog = await screen.findByRole('dialog', { name: /C-2026-00001/ })
    expect(within(dialog).getByText(/Staff note .* not shown to the player/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Resolve' }))
    const resolve = await screen.findByRole('dialog', { name: 'Resolve C-2026-00001' })
    await user.click(within(resolve).getByRole('radio', { name: 'Upheld' }))
    await user.type(within(resolve).getByLabelText(/^Outcome and reasons/), 'Credited from the statement')
    await user.click(within(resolve).getByRole('button', { name: 'Resolve' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]).toEqual({ path: '/v1/staff/complaints/c1/actions', body: { kind: 'resolve', body: 'Credited from the statement', upheld: true } })
  })

  it('logs a complaint that came by email from someone without an account', async () => {
    const user = userEvent.setup()
    const posts: unknown[] = []
    renderSignedIn(<ComplaintsPage />, {
      roles: ['staff'],
      route: (method, _url, body) => {
        if (method === 'POST') { posts.push(body); return { status: 201, body: { ...base, user_id: null, contact: 'jane@example.com' } } }
        return { status: 200, body: { complaints: [] } }
      },
    })
    expect(await screen.findByText('No open complaints.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Log a complaint' }))
    const dialog = await screen.findByRole('dialog', { name: 'Log a complaint' })
    // the channel defaults to email; the category is the second set of choices
    await user.click(within(dialog).getAllByRole('radio', { name: 'Other' })[1] as HTMLElement)
    await user.type(within(dialog).getByLabelText(/^Email or phone/), 'jane@example.com')
    await user.type(within(dialog).getByLabelText(/^Subject/), 'Advert')
    await user.type(within(dialog).getByLabelText(/^What happened/), 'An advert on a children’s channel')
    await user.click(within(dialog).getByRole('button', { name: 'Log complaint' }))
    await waitFor(() => { expect(posts).toHaveLength(1) })
    expect(posts[0]).toMatchObject({ channel: 'email', category: 'other', user_id: null, contact: 'jane@example.com', subject: 'Advert' })
  })
})

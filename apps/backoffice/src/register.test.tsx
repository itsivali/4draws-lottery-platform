import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { RegisterPage } from './pages/Register'
import { renderSignedIn } from './test/render'
import type { Licence, Requirement } from './types'

const req = (id: string, status: string, extra: Partial<Requirement> = {}): Requirement => ({
  id, area: 'Gambling law', requirement: `Requirement ${id}`, source: 'LN 112', basis: 'P', kind: 'M', control: '', status, owner: '',
  review_due: null, notes: '', updated_at: '2026-12-07T09:00:00Z', updated_by: 'migration', evidence: 0, ...extra,
})
const licence: Licence = {
  id: 'l1', name: 'Public lottery licence', issuer: 'Gambling Regulatory Authority', reference: 'GRA/PL/1', status: 'active', issued_on: '2026-01-01',
  expires_on: '2000-01-01', document_location: '', document_sha256: null, notes: '', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', updated_by: 'x',
}

function server(patches: unknown[]) {
  return (method: string, url: URL, body?: unknown) => {
    if (method === 'PATCH') { patches.push({ path: url.pathname, body }); return { status: 200, body: req('GCA-21', 'implemented') } }
    if (url.pathname === '/v1/staff/register/licences') return { status: 200, body: { licences: [licence], statuses: [] } }
    if (url.pathname === '/v1/staff/register/requirements/GCA-21') {
      return { status: 200, body: { ...req('GCA-21', 'partial'), evidence_list: [{ id: 'e1', title: 'Complaints runbook', location: 'docs/runbooks', sha256: null, added_by: 'x', added_at: '2026-12-07T09:00:00Z' }],
        history: [{ id: 1, changes: { status: ['gap', 'partial'] }, reason: 'AML monitoring shipped', changed_by: 'staff:s1', at: '2026-12-07T09:00:00Z' }] } }
    }
    return { status: 200, body: { requirements: [req('GCA-08', 'partial', { owner: 'Engineering', review_due: '2000-01-01' }), req('GCA-21', 'gap'), req('TAX-01', 'not_applicable')], statuses: [] } }
  }
}

describe('the compliance register', () => {
  it('shows each requirement’s status, an overdue review, its detail and history; an admin updates one with a reason', async () => {
    const user = userEvent.setup()
    const patches: unknown[] = []
    renderSignedIn(<RegisterPage />, { roles: ['admin'], route: server(patches) })
    const row = await screen.findByRole('row', { name: /GCA-08/ })
    expect(row).toHaveTextContent('Partly done')
    expect(row).toHaveTextContent('Review overdue since 2000-01-01')
    expect(screen.getByRole('row', { name: /TAX-01/ })).toHaveTextContent('Not applicable')

    await user.click(screen.getByRole('button', { name: 'Open GCA-21' }))
    const detail = await screen.findByRole('dialog', { name: /GCA-21/ })
    expect(within(detail).getByText('Complaints runbook')).toBeInTheDocument()
    expect(within(detail).getByText('AML monitoring shipped')).toBeInTheDocument()
    await user.keyboard('{Escape}')

    await user.click(within(screen.getByRole('row', { name: /GCA-21/ })).getByRole('button', { name: 'Update' }))
    const dialog = await screen.findByRole('dialog', { name: 'Update GCA-21' })
    await user.click(within(dialog).getByRole('radio', { name: 'Implemented' }))
    await user.type(within(dialog).getByRole('textbox', { name: /^Owner/ }), 'Compliance officer')
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled() // a reason first
    await user.type(within(dialog).getByLabelText(/^Reason/), 'complaints log shipped')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => { expect(patches).toHaveLength(1) })
    expect(patches[0]).toMatchObject({ path: '/v1/staff/register/requirements/GCA-21', body: { status: 'implemented', owner: 'Compliance officer', reason: 'complaints log shipped', review_due: '' } })

    await user.click(screen.getByRole('tab', { name: 'Licences' }))
    const lic = await screen.findByRole('row', { name: /Public lottery licence/ })
    expect(lic).toHaveTextContent('Active')
    expect(lic).toHaveTextContent(/days ago/)
    expect(screen.getByRole('button', { name: 'Add a licence' })).toBeInTheDocument()
  })

  it('staff read it but cannot change it', async () => {
    renderSignedIn(<RegisterPage />, { roles: ['staff'], route: server([]) })
    expect(await screen.findByRole('row', { name: /GCA-08/ })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add evidence' })).not.toBeInTheDocument()
  })
})

import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { TwoStepCode, TwoStepEnrol } from './components/TwoStep'
import { problem, renderSignedIn } from './test/render'

const enrolment = {
  secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
  uri: 'otpauth://totp/4draws%20back%20office:alice@staff.local?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
  qr_svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 29 29"><rect width="29" height="29" fill="#fff"/></svg>',
  issuer: '4draws back office',
}
const done = { id: 's1', name: 'Alice', email: 'alice@staff.local', roles: ['staff'], must_change_password: false, two_step: 'done' }

describe('two-step sign-in', () => {
  it('a member sets up an authenticator: the QR code, the key to type, then a first code', async () => {
    const user = userEvent.setup()
    const onDone = vi.fn()
    const codes: unknown[] = []
    renderSignedIn(<TwoStepEnrol onDone={onDone} />, {
      roles: ['staff'],
      me: { two_step: 'enrol' },
      route: (_method, url, body) => {
        if (url.pathname === '/v1/staff/two-step') return { status: 200, body: enrolment }
        codes.push(body)
        return codes.length === 1 ? problem(400, 'wrong-code', 'That code is wrong or was already used') : { status: 200, body: done }
      },
    })
    expect(await screen.findByRole('img', { name: 'QR code for 4draws back office' })).toHaveAttribute('src', expect.stringMatching(/^data:image\/svg\+xml/))
    expect(screen.getByLabelText('Setup key')).toHaveTextContent('JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP')
    const button = screen.getByRole('button', { name: 'Turn on two-step sign-in' })
    const field = screen.getByLabelText('Code from your authenticator app')
    await user.type(field, '12a34')
    expect(field).toHaveValue('1234') // digits only
    expect(button).toBeDisabled()
    await user.type(field, '56')
    await user.click(button)
    expect(await screen.findByText('That code is wrong or was already used')).toBeInTheDocument()
    expect(field).toHaveValue('') // a refused code is cleared for the next one
    expect(onDone).not.toHaveBeenCalled()
    await user.type(field, '654 321')
    await user.click(button)
    await waitFor(() => { expect(onDone).toHaveBeenCalledWith(expect.objectContaining({ two_step: 'done' })) })
    expect(codes).toEqual([{ code: '123456' }, { code: '654321' }])
  })

  it('a member with an authenticator gives a code; one who cannot start is told and can try again', async () => {
    const user = userEvent.setup()
    const onDone = vi.fn()
    renderSignedIn(<TwoStepCode onDone={onDone} />, { roles: ['staff'], me: { two_step: 'code' }, route: () => ({ status: 200, body: done }) })
    expect(screen.getByText(/ask an administrator to reset/i)).toBeInTheDocument()
    await user.type(screen.getByLabelText('Code from your authenticator app'), '000111')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => { expect(onDone).toHaveBeenCalled() })

    let calls = 0
    renderSignedIn(<TwoStepEnrol onDone={vi.fn()} />, {
      roles: ['staff'], me: { two_step: 'enrol' },
      route: () => (++calls === 1 ? problem(409, 'two-step-set-up', 'Two-step sign-in is already set up; an admin can reset it') : { status: 200, body: enrolment }),
    })
    expect(await screen.findByText('Two-step sign-in is already set up; an admin can reset it')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByLabelText('Setup key')).toBeInTheDocument()
  })
})

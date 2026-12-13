import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiClient } from './api'
import { loadConfig } from './config'
import { SignIn, type Providers } from './SignIn'
import { BOT_CHECK_HEADER } from './turnstile'

describe('the security check on the sign-in page (Cloudflare Turnstile)', () => {
  it('is configured by a site key', () => {
    expect(loadConfig({ VITE_API_BASE_URL: 'https://api.example.com', VITE_TURNSTILE_SITE_KEY: '0x4AAA' })?.turnstile).toEqual({ siteKey: '0x4AAA' })
    expect(loadConfig({ VITE_API_BASE_URL: 'https://api.example.com' })?.turnstile).toBeUndefined()
  })

  it('a password sign-in waits for the check, sends its token once, and then asks for a fresh one', async () => {
    const sent: (string | null)[] = []
    const fetch = vi.fn<typeof globalThis.fetch>((_input, init) => {
      sent.push(new Headers(init?.headers).get(BOT_CHECK_HEADER))
      return Promise.resolve(new Response(JSON.stringify({ type: 'https://lottery.example/problems/invalid-credentials', title: 'Wrong email address or password', status: 401 }), {
        status: 401, headers: { 'content-type': 'application/problem+json' },
      }))
    })
    let give: (t: string | null) => void = () => undefined
    const reset = vi.fn()
    const providers: Providers = {
      google: vi.fn(),
      dev: vi.fn(),
      turnstile: vi.fn((_key: string, _el: HTMLElement, onToken: (t: string | null) => void) => {
        give = onToken
        return Promise.resolve({ reset, remove: vi.fn() })
      }),
    }
    render(<SignIn config={{ apiBaseUrl: 'https://api.test', turnstile: { siteKey: 'site-key' } }}
      api={new ApiClient('https://api.test', () => Promise.resolve(null), fetch)} providers={providers} onSignedIn={vi.fn()} />)
    expect(providers.turnstile).toHaveBeenCalledWith('site-key', expect.any(HTMLElement), expect.any(Function))
    const user = userEvent.setup()
    await user.type(screen.getByLabelText('Email address'), 'owner@example.com')
    await user.type(screen.getByLabelText('Password'), 'a guess at it')
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wait for the security check to finish')
    expect(fetch).not.toHaveBeenCalled()

    act(() => { give('tok-1') })
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByText('Wrong email address or password')).toBeInTheDocument()
    expect(sent).toEqual(['tok-1'])
    expect(reset).toHaveBeenCalledTimes(1)

    // the token was used up: the next try waits for a new one
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByText(/Wait for the security check/)).toBeInTheDocument()
    expect(sent).toEqual(['tok-1'])
  })
})

// Cloudflare Turnstile on the sign-in page: proof that a password sign-in or reset-link request comes from a person,
// not a script trying passwords. The widget renders into an element and hands over a token, good for one request.
import { loadScript } from './providers'

/** The header the API reads the token from (internal/platform/turnstile). */
export const BOT_CHECK_HEADER = 'X-Turnstile-Token'

interface TurnstileApi {
  render(el: HTMLElement, o: {
    sitekey: string
    theme: 'light'
    callback: (token: string) => void
    'expired-callback': () => void
    'error-callback': () => boolean
  }): string
  reset(id: string): void
  remove(id: string): void
}

declare global {
  interface Window { turnstile?: TurnstileApi }
}

/** A rendered widget: reset() asks for a fresh token (each is good once); remove() takes the widget away. */
export interface BotCheckWidget { reset: () => void; remove: () => void }

/** Renders the widget into el. onToken gets each token, or null when it lapsed or failed (a fresh one follows). */
export async function renderTurnstile(siteKey: string, el: HTMLElement, onToken: (t: string | null) => void): Promise<BotCheckWidget> {
  await loadScript('https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit')
  const t = window.turnstile
  if (!t) throw new Error('the security check did not load')
  const id = t.render(el, {
    sitekey: siteKey,
    theme: 'light',
    callback: (token) => { onToken(token) },
    'expired-callback': () => { onToken(null) },
    'error-callback': () => { onToken(null); return true },
  })
  return { reset: () => { onToken(null); t.reset(id) }, remove: () => { t.remove(id) } }
}

/** Build-time configuration (Vite env). Staff sign in with email and password (ADR 0019); Google and, in
 *  development, the local staff realm are offered when configured. A missing or insecure server stops the app. */
export interface Config {
  apiBaseUrl: string
  google?: { clientId: string }
  /** Cloudflare Turnstile's site key (public): with it, password sign-in and reset links need the security check */
  turnstile?: { siteKey: string }
  /** the local staff realm (Keycloak in compose); never set in a deployed build */
  dev?: { authority: string; clientId: string }
}

function secure(u: string): boolean {
  try {
    const url = new URL(u)
    const local = url.hostname === 'localhost' || url.hostname === '127.0.0.1'
    return url.protocol === 'https:' || (url.protocol === 'http:' && local)
  } catch {
    return false
  }
}

export function loadConfig(env: Record<string, string | undefined> = import.meta.env): Config | null {
  const apiBaseUrl = env.VITE_API_BASE_URL
  if (!apiBaseUrl || !secure(apiBaseUrl)) return null
  const c: Config = { apiBaseUrl }
  if (env.VITE_GOOGLE_CLIENT_ID) c.google = { clientId: env.VITE_GOOGLE_CLIENT_ID }
  if (env.VITE_TURNSTILE_SITE_KEY) c.turnstile = { siteKey: env.VITE_TURNSTILE_SITE_KEY }
  if (env.VITE_DEV_OIDC_AUTHORITY && env.VITE_DEV_OIDC_CLIENT_ID) {
    if (!secure(env.VITE_DEV_OIDC_AUTHORITY)) return null
    c.dev = { authority: env.VITE_DEV_OIDC_AUTHORITY, clientId: env.VITE_DEV_OIDC_CLIENT_ID }
  }
  return c
}

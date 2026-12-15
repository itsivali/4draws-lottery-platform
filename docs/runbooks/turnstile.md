# Cloudflare Turnstile (bot check on sign-in)

Sign-up, sign-in and "forgot password" (players), and password sign-in and reset links (staff), can require a
Cloudflare Turnstile token: proof the request comes from a person, not a script trying passwords or numbers at scale.
Signing in with Google or Apple is not checked (the provider already proves a person); creating an account with one is.

- **API** (`internal/platform/turnstile`, `internal/api/turnstile.go`): reads `X-Turnstile-Token`, asks Cloudflare's
  siteverify, and accepts only tokens issued on `TURNSTILE_HOSTNAMES`. Checked after the route's rate limits.
- **Web app**: renders the widget in its own page, in a dialog, just before the request.
- **Android / iOS**: show `https://4draws.co.ke/turnstile.html?k=<site key>` (from the web app's build) in a web
  view; the page hands the token back through a JavaScript channel.
- **Back office**: the widget sits above the Sign in button; each sign-in or reset link uses one token.

## Settings

| Where | Variable | Value |
|---|---|---|
| lottery-api | `TURNSTILE_SECRET_KEY` | the widget's secret key (secret) |
| lottery-api | `TURNSTILE_MODE` | `off`, `record` or `require` (unset: `record` with a secret, `off` without) |
| lottery-api | `TURNSTILE_HOSTNAMES` | `4draws.co.ke,backoffice.4draws.co.ke` (render.yaml) |
| lottery-web | `TURNSTILE_SITE_KEY` | the widget's site key (public) |
| lottery-backoffice | `VITE_TURNSTILE_SITE_KEY` | the same site key |
| mobile release builds (`.github/workflows/mobile.yml`) | GitHub variable `MOBILE_TURNSTILE_SITE_KEY`, passed as `--dart-define=TURNSTILE_SITE_KEY` | the same site key |

## Turning it on

1. Cloudflare dashboard → Turnstile → Add widget: hostnames `4draws.co.ke` and `backoffice.4draws.co.ke`, mode
   Managed. Copy the site key and the secret key.
2. Render: set the site key on lottery-web and lottery-backoffice and redeploy both (it is compiled in); set
   `TURNSTILE_SECRET_KEY` on lottery-api. With no `TURNSTILE_MODE` the API is in `record`: it checks and logs
   (`turnstile check failed`) but refuses nothing.
3. Build the Android and iOS apps with the site key and ship them.
4. Once the apps that send the token are what players use, set `TURNSTILE_MODE=require`. Older app builds then get
   "Confirm you are a person" on sign-in until they update.

If Cloudflare cannot be reached the API lets the request through (logged as `turnstile unavailable`), so a Cloudflare
outage does not lock everyone out; the per-number, per-email and per-address limits still apply.

Cloudflare's test keys (always pass, any hostname) for local work: site key `1x00000000000000000000AA`, secret
`1x0000000000000000000000000000000AA`.

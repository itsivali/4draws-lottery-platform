# API hardening (2026-12-08)

What protects `api.4draws.co.ke` from common attacks, layer by layer, and what is still open. The 2026-11-07
baseline is `security-audit.md`; what waits on the owner is in `docs/release/readiness.md`.

## In place

| Threat | Protection | Where |
|---|---|---|
| Eavesdropping, downgrade | HTTPS only at the edge; `Strict-Transport-Security` for two years, with subdomains | `httpx/health.go` |
| Clickjacking, framing | `X-Frame-Options: DENY`, `frame-ancestors 'none'` | `httpx/health.go`, `api/home.go` |
| Cross-site scripting | `default-src 'none'` on every answer; the status page allows one script from this host only, no inline script, no `eval`; the script writes text, never HTML (tested) | `api/home.go`, `api/home.js`, `home_test.go` |
| MIME sniffing, cross-origin leaks | `nosniff`, `Cross-Origin-Opener-Policy: same-origin`, `Cross-Origin-Resource-Policy: same-site`, `Referrer-Policy: no-referrer`, a `Permissions-Policy` that turns off camera, microphone, location and the rest | `httpx/health.go` |
| Cross-site requests | CORS only for the listed player web origins; tokens are bearer headers, never cookies | `httpx/cors.go`, `CORS_ORIGINS` |
| Floods from one source | A limit on every client address over everything served (1,200 a minute, generous for mobile networks behind one address); tighter fail-closed limits on sign-in, codes, money and play routes; larger floods are for the edge | `api/api.go`, `ratelimit` |
| Slow or oversized requests | Headers within 5 seconds and 32 KiB; idle connections closed after 2 minutes; every JSON body at most 1 MiB, strictly decoded (unknown fields, trailing data and wrong types refused) | `cmd/api/main.go`, `httpx/request.go` |
| Replayed or doubled writes | An `Idempotency-Key` on every write, scoped to the caller | `idempotency` |
| Broken authentication | Player tokens with refresh rotation; staff sessions with a second step (TOTP, ADR 0047) and roles checked on every request; device attestation on money routes | `identity`, `staff`, ADR 0047 |
| Forged M-Pesa callbacks | A secret path compared in constant time, never logged or traced; a callback is a claim checked against M-Pesa's Transaction Status before anything is credited (ADR 0028) | `api/payments.go`, `payments` |
| SQL injection | Every query is parameterised (sqlc and pgx); no SQL is built from input | `db/queries` |
| Information leaks | Errors are RFC 7807 problems without internals; a panic answers a bare 500 and its stack goes only to the log (tested); the public health report says one word per component; API answers are `no-store` unless a handler says otherwise | `httpx`, `api/health.go` |
| Tampering by insiders | Double-entry ledger with database triggers; the audit log is a hash chain verified daily (ADR 0048); draws need two officials | `ledger`, `audit` |
| Vulnerable dependencies, leaked secrets | `osv-scanner`, `govulncheck` and `gitleaks` on every pull request; CodeQL | `.github/workflows` |

## The status page

`GET /` shows the service's health (from `GET /v1/health`, recomputed at most every 10 seconds so it cannot be used to
load the database), runs read-only checks of the public endpoints and checks that protected ones refuse callers who
are not signed in, and lists every operation of the contract. It reads only public information.

## Still open

- **Least-privilege database roles** (SEC-08): production runs in single-role mode, so the grants that stop the API
  from changing draws or deleting records are not applied. Needs a database plan with separate roles.
- **An address allowlist for M-Pesa callbacks** (SEC-03): the secret path is the only gate today.
- **A web application firewall and bot rules at the edge** (Cloudflare): rate rules per path, managed rules, and
  "under attack" mode for large floods. Configured in the Cloudflare dashboard, not in code.
- **An independent penetration test** before real money, as the licence conditions will expect.

No system is secure against every attack; these layers make the common ones fail and the rest visible.

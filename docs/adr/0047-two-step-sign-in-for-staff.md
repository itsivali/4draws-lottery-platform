# 0047. Two-step sign-in for staff

Status: accepted
Date: 2026-12-07

## Context
Staff sign in with a password, or with Google or Apple (ADR 0018, 0019). A stolen staff password opens the back
office: player data, refunds, payouts and draw sign-offs. The brief's compliance controls ask for multi-factor
authentication for staff, and the platform could not require one: Google and Apple accounts may or may not have their
own, and passwords had none.

## Decision
- Every back-office session passes a **second step**, whichever way the member signed in: a six-digit time-based code
  (RFC 6238: HMAC-SHA1, 30-second steps) from an authenticator app. It is implemented in `internal/platform/totp`,
  with no outside service, and the codes work with any authenticator app.
- A session starts with its second step pending (`staff.sessions.mfa_at` null). Until it is done, the API answers
  `403 two-step-required` to everything except `/me`, sign-out, changing a temporary password, and the two-step routes.
  A temporary password is changed first, then the second step, then the member's name if they have none.
- **Setting up:** a member without an authenticator gets a new secret (`POST /v1/staff/two-step`), as a QR code (an
  SVG drawn by the server, so the back office needs no QR package) and as a key to type. Their first code confirms it
  (`POST /v1/staff/two-step/code`). Starting again replaces a secret not yet confirmed. Once confirmed, only an admin
  can change it.
- **Codes:** a code is taken within one step either side of now, for a phone clock a little off. Each code works once:
  the member's last used step is stored, and only a later step is taken. Five tries a minute per member, then `429`.
- The **secret** is encrypted at rest with the deployment's keyring (`DATA_KEYS`, as KYC data), bound to the member's
  id. A secret the keys cannot open is refused, never skipped.
- **Recovery:** an admin resets another member's two-step sign-in with a reason
  (`POST /v1/staff/members/{id}/two-step/reset`). Their sessions end and they set it up again at the next sign-in.
  Nobody resets their own. The lockout paths (`lotteryctl staff password`, `STAFF_BOOTSTRAP_RESET`) also clear it,
  because the lost phone may be why the admin is locked out. There are no recovery codes: two admins (the runbook
  already asks for two) can always restore each other.
- **Audit:** `staff.two_step.started`, `.enrolled`, `.passed` and `.reset`. The *Staff* page shows who has it set up.
- `lotteryctl`'s operator sign-in (ADR 0032) asks for a code too. A member without two-step is sent to the back office
  to set it up first.

## Consequences
- After this deploys, every member is asked to set up an authenticator at their next request. Their current session
  waits at the setup screen until they do.
- The local seed script (`scripts/seed-staff.sh`) sets up an authenticator for each local member and works out codes
  from keys it keeps in a temporary folder, so the e2e journey runs as before.
- Losing `DATA_KEYS` now also means every member sets up two-step sign-in again (already the case for KYC data).

# Privacy data inventory

What personal data the platform holds about players, where, why, and who else sees it. This is the source for the
privacy policy (`apps/mobile/web/privacy/`), the App Store privacy label and manifest
(`docs/mobile/privacy-manifests.md`) and the Play data safety form (S10). **For counsel to confirm.**

Retention periods are not decided. ADR 0015 (data retention) is proposed and waits for counsel on what the Data
Protection Act 2019, the Gambling Control Act and POCAMLA require. Until then no kept record is deleted when it
ages. Since ADR 0037 (2026-11-11), closing an account erases what the law does not require at once: its password,
sessions, devices, Google or Apple links, photo, email and reset links. The records listed below as legal obligations
stay.

## Player data

| Data | Where | Why | Notes |
|---|---|---|---|
| Phone number (M-Pesa) | `identity.users.msisdn` | Account, sign-in, top-ups and payouts | Proved by the first top-up |
| Email address, and when it was confirmed | `identity.users.email`, `email_verified_at` | Password reset links, copies of the player's data, finding the account at Google sign-in (ADR 0040) | |
| Links sent to confirm an address (the token's hash, the address, expiry) | `identity.email_verifications` | Confirming the address is the player's (ADR 0040) | Erased when the account is closed |
| Whether a winner was emailed about a prize, or why not (no content) | `draws.prize_notices` | Telling a winner once (ADR 0042) | |
| In-app notices: the player's raffle numbers, draws they are in and results; read or not; which kinds they switched off | `notices.*` | Telling the player about their tickets and draws (ADR 0066) | Shown only to the player; no names or phone numbers in them |
| Password | `identity.users.password_hash` | Sign-in | Argon2id hash with a server pepper; never the password |
| First and second name, national ID number | `kyc.declared_identities` (sign-up), `kyc.kyc_checks` (verification) | Identity (ADR 0009, 0022) | Encrypted at rest (AES-GCM, `DATA_KEYS`); ID number also as a keyed hash for lookups |
| Date of birth, 18+ declaration | `kyc.age_declarations` | Age (ADR 0029) | Encrypted |
| Google/Apple account link | `identity.auth_identities` | Sign-in (ADR 0020) | The provider's subject id only |
| Google account photo link | `identity.users.photo_url` | Shown on the account (ADR 0035) | A link to Google's image host; the image is not stored |
| Devices and sessions | `identity.devices`, `identity.sessions`, `identity.refresh_tokens` | Device limit, attestation, signing out | Device fingerprint and tokens as hashes; platform; attestation verdict |
| Top-ups | `payments.payments`, `payments.c2b_*` | M-Pesa payments | Amounts, M-Pesa receipts, paying number, Daraja callbacks |
| Wallet and ledger | `wallet.*`, `ledger.*` | Balances, double-entry books | |
| Tickets and draws | `tickets.purchases`, `tickets.tickets`, `tickets.ticket_draws`, `draws.draw_entries`, `draws.draw_results` | The game and its fairness proofs | Certificates name winning tickets, never players |
| Payouts | `payouts.*` | Withdrawals, prizes, refunds; withholding tax | Receipts, numbers paid |
| Responsible-gambling limits (deposit, spending, loss), the reminder setting, breaks, self-exclusions | `rg.*` | Player protection (LN 112) | |
| Complaints: what the player wrote, our replies and the outcome | `complaints.*` | Handling complaints; the regulator's records (LN 112 reg 90; ADR 0050) | Staff notes are not shown to the player; a complaint referred to the regulator goes to it as a report (without the player's name) |
| Account status history, closure requests | `identity.user_status_history`, `identity.closure_requests` | Audit (ADR 0030) | |
| When a copy of the player's data was emailed (time, size, hash; not the contents) | `identity.data_exports` | Legal obligation (showing an access request was answered; ADR 0038) | |
| Country of the connection | `compliance.geo_signals` | Kenya-only rule (ADR 0031) | From the IP address, via Cloudflare; the address itself is not stored |
| Monitoring cases | `compliance.aml_*` | Anti-money-laundering (ADR 0033) | Not shown to the player |
| Audit log | `audit.audit_log`, `audit.audit_chain` | Who did what, for regulators and disputes | Append-only and tamper-evident (ADR 0048) |
| On the phone | Secure storage (tokens), shared preferences (settings) | Staying signed in | Not backed up (S6) |

## Who else receives it (processors and recipients)

| Recipient | What | Why | Where |
|---|---|---|---|
| Safaricom (M-Pesa Daraja) | Phone number, amounts, receipts | Payments | Kenya |
| Render (hosting) | Everything above (database, api, workers) | Hosting | **United States (Oregon)**: a cross-border transfer; S12 moves hosting to Kenya (LN 112 reg 42) |
| Cloudflare | Connection metadata (IP, country) | TLS, protection | Global edge |
| Google, Apple | The sign-in exchange | Sign in with Google or Apple | |
| The SMTP provider (`SMTP_HOST`) | Email address, reset and confirmation links, the player's copy of their data | Password resets, confirming addresses, data copies, staff notices | Whichever the owner configures |
| Staff (back office) | What their role needs; identity documents are audited when viewed | Operations, KYC review | |
| The Gambling Regulatory Authority | Daily returns (counts and sums only), draw certificates (ticket numbers, never players' names), each day's audit-log anchor, complaints referred to it (reference, category, what happened; no name) | Licence conditions (ADR 0051) | Submitted by an admin until the Authority publishes an interface |
| Regulators, the FRC, KRA | As the law requires | Licensing, AML reports, tax | |

No advertising, analytics or tracking SDK is used.

## Logs, traces and alerts (reviewed 2026-12-17)

These leave the database: Render's log stream, an OTLP collector if one is set, Telegram and email. The rules:

- **Logs** name user ids, draw and payment ids and masked values, never names, phone numbers, email addresses, ID
  numbers, dates of birth, passwords, tokens or balances. `TestLogs_NameNoPersonalData`
  (`internal/platform/privacy`) parses every log call and fails on a key that names personal data. It reads key
  names, so a reviewer still checks values logged under generic keys. The review of 2026-12-17 found one such case:
  the log-only mail sender wrote the recipient's address under `to`. It now logs masked addresses
  (`a***@example.com`).
- **Traces** name the request path with the M-Pesa hooks' secret redacted (`httpx.RedactPath`); server spans do not
  record the query string, where staff searches by phone number or ticket.
- **Alerts** mask phone numbers (`254705***005`). The physical-draw and numbering alerts name draws, never players
  (`internal/draws/alerts_integration_test.go`).
- **Public endpoints** (draws, certificates, jackpots) carry ticket numbers and entry numbers only, never user ids or
  names (`TestAPI_DrawsArePublicAndPlayersSeeOnlyTheirOwnEntries`). Slips and certificates carry no ticket number
  or phone number (`TestAcceptance_FourDrawPhysicalCycle`).

## Players' rights (Data Protection Act 2019)

- **Access:** players can request a copy of their data; the back office's player pack (CSV) is the export.
- **Correction:** of names and ID number, through support. Declared identities are append-only, so a correction is
  a new verified submission.
- **Deletion:** the account closes on request (in the app, or `/delete-account/`). Records the law requires are kept
  for their periods, then pseudonymised (ADR 0015, pending).
- **Objection and complaints:** to the operator first, then the Office of the Data Protection Commissioner.

Open items for counsel are listed in the drafts themselves (`[TO CONFIRM]`).

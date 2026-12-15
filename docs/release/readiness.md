# Readiness for real money (2026-12-16)

The platform runs in **sandbox** mode: Daraja's sandbox, no real money, on Render. This is what has to be true before
an admin requests `live` and a second admin approves it (ADR 0027). Each item names who it waits on.

## Built and running

- **The game:** KES 50 numbered tickets in four progressive jackpots, drawn from a committed seed and a drand beacon,
  certificates anyone can verify; refunds before a draw freezes; manual jackpot funding (ADR 0043, 0044). Presenter-led
  physical draws as a per-draw-type choice: entry numbers, frozen manifests, printed slips, two officials (ADR 0060).
- **Money:** STK top-ups, B2C withdrawals and prizes, a double-entry ledger with daily reconciliations (tickets,
  draws, payments, payouts), reversals and player debt, payout approval by two people.
- **Player protection:** deposit, spending and loss limits; reality-check reminders; time-outs and self-exclusion;
  identity verification before money in when live (ADR 0029); the country signal (ADR 0031).
- **Operations:** the back office for every queue; alerts that page for what needs a person; operating mode (stop and
  resume); runbooks for each area. Cloudflare Turnstile on sign-up, sign-in and resets (recording; `TURNSTILE_MODE=require`
  once the v1.4.0 apps are in players' hands).
- **Compliance:** staff two-step sign-in, a tamper-evident audit log, the compliance register, complaints, and the
  regulator's reports collected for manual submission.

## Before real money

| # | Item | Waits on |
|---|---|---|
| 1 | The licence, and its reference set as `REGULATORY_LICENCE_REFERENCE` | owner, the GRA |
| 2 | The final ticket split and prize weights, including any charity share (gap report, GCA-16) | owner, counsel |
| 3 | A production paybill or till; production Daraja credentials; C2B URLs registered; a B2C initiator for withdrawals and prizes | owner, Safaricom |
| 4 | Remove `DARAJA_SANDBOX_SETTLE` and point `DARAJA_BASE_URL` at production (`DARAJA_ALLOW_PRODUCTION=true`) | engineering, on the owner's word |
| 5 | Counsel's review of the terms, privacy, responsible-gambling and account-deletion pages | owner, counsel |
| 6 | The complaints deadlines and reminder defaults confirmed against the regulator's timelines | owner, counsel |
| 7 | The register brought up to date (gap report, first table) and the open counsel questions answered | owner |
| 8 | ODPC registration; a decision on hosting player data in Kenya (GCA-12) | owner |
| 9 | Two administrators with two-step sign-in, so one can always restore the other | **done** 2026-12-16 (admin@4draws.co.ke and the owner, both with two-step) |
| 10 | `AUTH_KEY`, `DATA_KEYS` and `IDENTITY_KEY` copied somewhere safe outside Render (`docs/runbooks/secrets-and-keys.md`) | owner |
| 11 | Mail from the 4draws domain (verify 4draws.co.ke with the mail provider, then change `SMTP_FROM`) so win notices, alerts and resets arrive | **done** 2026-12-11 (`noreply@4draws.co.ke`) |
| 12 | A rehearsal on production Daraja with a small amount: top-up, ticket, a draw signed and approved by two officials, a prize paid, a withdrawal | engineering and owner |
| 13 | The public 4draws-fairness repository updated to the ticket draws' verifier | **done** 2026-12-15 (digital and physical) |
| 14 | Test money cleared: balances and tickets bought with test credits (ADR 0052; `SANDBOX_TEST_CREDITS` on the trial balance) closed out or kept apart, as the owner decides; new test credits stop by themselves at the first live change; the accounts whose phones were confirmed in sandbox (`identity.sandbox_phone_confirmations`) closed | owner, engineering |

## Going live

1. An admin requests live mode in the back office (*System status → Operating mode*) with the licence and approval
   references and the evidence's SHA-256; a second admin checks the evidence and approves (ADR 0027).
2. Watch *Alerts* and the payments runbook's checks for the first day; `topup.prompts_unanswered` pages if prompts
   stop reaching phones.
3. Submit the first regulator reports (`docs/runbooks/regulator-reports.md`).

Stopping is one person's decision at any time: *System status → Operating mode → Stop now* (`docs/runbooks/operating-mode.md`).

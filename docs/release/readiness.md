# Readiness for real money (2026-12-18)

The platform runs in **sandbox** mode: Daraja's sandbox, no real money, on Render. This is what has to be true before
an admin requests `live` and a second admin approves it (ADR 0027). Each item names who it waits on.

## Built and running

- **The game:** KES 50 numbered tickets in four progressive jackpots, drawn from a committed seed and a drand beacon,
  certificates anyone can verify; refunds before a draw freezes; manual jackpot funding (ADR 0043, 0044). Presenter-led
  physical draws as a per-draw-type choice: entry numbers, frozen manifests, printed slips, two officials (ADR 0060);
  the digital fallback (ADR 0061); four different raffle numbers per ticket, enforced by the numbering policy (ADR 0062).
- **Money:** STK top-ups, B2C withdrawals and prizes, a double-entry ledger with daily reconciliations (tickets,
  draws, payments, payouts), reversals and player debt, payout approval by two people.
- **Player protection:** deposit, spending and loss limits; reality-check reminders; time-outs and self-exclusion;
  identity verification before money in when live (ADR 0029); the country signal (ADR 0031).
- **Operations:** the back office for every queue; alerts that page for what needs a person; operating mode (stop and
  resume); runbooks for each area. Cloudflare Turnstile on sign-up, sign-in and resets (recording; `TURNSTILE_MODE=require`
  once the v1.4.0 apps are in players' hands).
- **Compliance:** staff two-step sign-in, a tamper-evident audit log, the compliance register, complaints, and the
  regulator's reports collected for manual submission.

## Readiness by track

Software being merged does not make the platform ready. Each track moves on its own evidence.

| Track | State (2026-12-18) | Evidence | Next, and whose |
|---|---|---|---|
| 1. Software implementation | four-draw physical raffle complete: four-number allocation, numbering policy and readiness (ADR 0062), physical draws (0060), fallback (0061) | v1.9.0 live in sandbox; ADRs | the live sandbox runs `mixed_sandbox` (owner, set back on 2026-12-17 for testing): sales are open, digital draws included. Before the four-draw rehearsal an admin sets `four_distinct` again and waits for the readiness panel to say Ready |
| 2. Automated testing | **four-draw physical software acceptance passed**: all four draw types from purchase to paid prizes; AT-01 to AT-35 automated | `make acceptance` (evidence package); `docs/release/acceptance-matrix.md`; CI on every PR | keep green |
| 3. Sandbox rehearsal (people, paper, live sandbox) | one physical draw rehearsed 2026-12-15; **no four-draw cycle yet** | ADR 0060 | owner and two officials, **on the owner's go-ahead (no date set)**: run one cycle of all four on paper in the sandbox (`docs/release/four-draw-rehearsal.md`, part 1) |
| 4. Venue rehearsal | **not done** | none | owner: two appointed officials, printer, paper, drum, seals, camera; checklist and sign-off in `docs/release/four-draw-rehearsal.md`, part 2 |
| 5. Infrastructure and hosting | Render, Oregon (US); **staying on Render for now** (owner, 2026-12-18: no Kenyan provider available yet) | `render.yaml` | owner, before live: LN 112 reg 42 asks for player data in Kenya, so either a Kenyan provider (then `docs/runbooks/kenya-hosting.md`) or counsel's written view that Render may be kept. Not needed for the sandbox |
| 6. Regulatory approval | no licence | — | owner, the GRA |
| 7. Production payment approval | Daraja sandbox only | — | owner, Safaricom, the GRA (GCA-18); the paybill comes **after** the licence (track 6) |
| 8. Real-money launch | **blocked** by 3 to 7 | ADR 0027 needs a licence reference and two admins | — |

## Before real money

| # | Item | Waits on |
|---|---|---|
| 1 | The licence, and its reference set as `REGULATORY_LICENCE_REFERENCE` | owner, the GRA |
| 2 | The final ticket split and prize weights, including any charity share (gap report, GCA-16) | owner, counsel |
| 3 | A production paybill or till; production Daraja credentials; C2B URLs registered; a B2C initiator for withdrawals and prizes | owner, Safaricom, after the licence (item 1) |
| 4 | Remove `DARAJA_SANDBOX_SETTLE` and point `DARAJA_BASE_URL` at production (`DARAJA_ALLOW_PRODUCTION=true`); set `STATEMENT_CHECK_DAYS=7` and import each day's M-Pesa statement (ADR 0065) | engineering, on the owner's word |
| 5 | Counsel's review of the terms, privacy, responsible-gambling and account-deletion pages | owner, counsel |
| 6 | The complaints deadlines and reminder defaults confirmed against the regulator's timelines | owner, counsel |
| 7 | The register brought up to date (gap report, first table) and the open counsel questions answered | owner |
| 8 | ODPC registration; a decision on hosting player data in Kenya (GCA-12) | owner |
| 9 | Two administrators with two-step sign-in, so one can always restore the other | **done** 2026-12-16 (admin@4draws.co.ke and the owner, both with two-step) |
| 10 | `AUTH_KEY`, `DATA_KEY` and `IDENTITY_KEY` copied somewhere safe outside Render (`docs/runbooks/secrets-and-keys.md`) | **done** 2026-12-18 (all three, and `TOKEN_SEED`, in the owner's password manager; each checked against Render by hash) |
| 11 | Mail from the 4draws domain (verify 4draws.co.ke with the mail provider, then change `SMTP_FROM`) so win notices, alerts and resets arrive | **done** 2026-12-11 (`noreply@4draws.co.ke`) |
| 12 | A rehearsal on production Daraja with a small amount: top-up, ticket, a draw signed and approved by two officials, a prize paid, a withdrawal | engineering and owner |
| 13 | The public 4draws-fairness repository updated to the ticket draws' verifier | **done** 2026-12-15 (digital and physical); the physical fallback (ADR 0061) added 2026-12-17 (4draws-fairness #2). The nightly CI now fails if the public verifier differs from `tools/verifier` |
| 14 | Test money cleared: balances and tickets bought with test credits (ADR 0052; `SANDBOX_TEST_CREDITS` on the trial balance) closed out or kept apart, as the owner decides; new test credits stop by themselves at the first live change; the accounts whose phones were confirmed in sandbox (`identity.sandbox_phone_confirmations`) closed | owner, engineering |

## Going live

1. An admin requests live mode in the back office (*System status → Operating mode*) with the licence and approval
   references and the evidence's SHA-256; a second admin checks the evidence and approves (ADR 0027).
2. Watch *Alerts* and the payments runbook's checks for the first day; `topup.prompts_unanswered` pages if prompts
   stop reaching phones.
3. Submit the first regulator reports (`docs/runbooks/regulator-reports.md`).

Stopping is one person's decision at any time: *System status → Operating mode → Stop now* (`docs/runbooks/operating-mode.md`).

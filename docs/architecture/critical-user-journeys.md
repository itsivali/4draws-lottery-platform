# Critical user journeys (2026-12-07)

Each journey runs from the Flutter screen through the API route (all under `/v1`) to the module and its tables. What
the platform still lacks is in `docs/compliance/gap-report.md` and `docs/release/readiness.md`. The baseline of
2026-11-07, written around the spinning wheel, is in the git history.

| # | Journey | Screen | Route | Module | Tables | Money effect | Tests |
|---|---|---|---|---|---|---|---|
| 1 | Account creation | sign-in (create) | `POST /auth/signup`, `POST /auth/sso/{provider}/signup` | `identity`, `kyc` (age) | `identity.users`, `kyc.declared_identities` | none | `identity_integration_test.go` |
| 2 | Sign-in | sign-in | `POST /auth/login`, `/auth/refresh`, `/auth/sso/{provider}` | `identity` | `identity.sessions` | none | `identity_integration_test.go` |
| 3 | Identity verification | Account → Verify | `GET/POST /kyc` | `kyc` | `kyc.kyc_checks` (append-only) | none | `kyc_integration_test.go` |
| 4 | Eligibility | — | every money route | `identity` eligibility, `rg`, `compliance` gate and geo, `aml` holds | `identity.users`, `rg.restrictions`, `compliance.*` | refuses | `eligibility`, `operating`, `geo` tests |
| 5 | STK top-up | Wallet → Top up | `POST /payments/topups` | `payments` | `payments.payments` | none until credited | `payments_integration_test.go`, e2e |
| 6 | STK callback and credit | — | `POST /hooks/mpesa/stk/{path}` | `payments` → `wallet` | `payments.payments`, `wallet.*`, `ledger.*` | +balance, deposit journal | `payments_integration_test.go` |
| 7 | A failed top-up explained | Wallet → Top up | `GET /payments/{id}` (`reason`) | `payments.PublicReason` | `payments.payments` | none | `reason_test.go`, app flows |
| 8 | Buying tickets | Tickets → Buy | `POST /tickets` | `tickets` (limits from `rg`, prizes from `draws`) | `tickets.purchases`, `tickets.tickets`, `tickets.ticket_draws` | −price; allocation to four jackpots and the operator | `tickets_integration_test.go`, e2e |
| 8a | Buying tickets with M-Pesa in one step (wallet short) | Tickets → Buy with M-Pesa | `POST /tickets/mpesa`, then `GET /payments/events` | `tickets` + `payments` (credit hook, ADR 0057) | `tickets.mpesa_orders`, `payments.payments`, then as row 8 | +deposit, then −price in the credit's transaction; refused → stays in the wallet | `tickets_mpesa_integration_test.go`, app flows |
| 9 | My tickets | Tickets → My tickets | `GET /tickets`, `GET /tickets/{ticket}` | `tickets` | `tickets.*` | none | app flows |
| 10 | Draw: freeze, sign, conduct, approve | back office Draws | `/v1/staff/draws/...`; job `draws.schedule` | `draws` (drand) | `draws.*` (append-only) | reserves the prize fund and the company share | `draws_integration_test.go` |
| 11 | Prizes and win notices | Draws; email | job `payouts.prizes` | `payouts`, `winnotice` | `payouts.payouts`, `draws.prize_notices` | prize journal | payouts and win-notice tests |
| 12 | Public verification | the public verifier | `GET /draws/{id}`, certificate | `draws` | `draws.draws` | none | `tools/verifier` tests |
| 13 | Withdrawal | Wallet → Withdraw | `POST /payouts/withdrawals` | `payouts` | `payouts.payouts` | −balance held, then B2C | `payouts_integration_test.go` |
| 14 | Limits and reminders | Account → Play safely | `GET/PUT /rg/limits`, `GET/PUT /rg/reality-check` | `rg` | `rg.limits`, `rg.reality_checks` | refuses purchases over a limit | `rg_integration_test.go`, app flows |
| 15 | Time-out and self-exclusion | Account → Play safely | `POST /rg/timeout`, `POST /rg/self-exclusion` | `rg`, `identity` (sessions end) | `rg.restrictions` (append-only) | blocks money in and tickets | `rg_integration_test.go` |
| 16 | A complaint | Account → Help → Complaints | `GET/POST /complaints`, `POST /complaints/{id}/messages` | `complaints` | `complaints.*` | none | `complaints_integration_test.go`, app flows |
| 17 | Account closure | Account → Close | `POST /account/closure` → staff close | `identity` | `identity.closure_requests` | balance paid out first | `account_integration_test.go` |
| 18 | Staff sign-in | back office | `POST /staff/session`, `POST /staff/two-step[/code]` | `staff` | `staff.sessions`, `staff.members` | none | `staff_twostep_integration_test.go` |
| 19 | Manual jackpot funding | back office Jackpots | `POST /staff/jackpots/fundings` | `jackpots` | `ledger.jackpot_fundings` | +jackpot | `jackpots` tests |
| 20 | The regulator's reports | back office Regulator reports | `/staff/regulator/reports` | `regulator` | `regulator.outbox` | none | `regulator_integration_test.go` |
| 21 | Test money (sandbox) | back office Players | `POST /staff/players/{user}/test-credit` | `testcredit` | `wallet.*`, `ledger.*` | +balance from SANDBOX_TEST_CREDITS | `staff_testcredit_integration_test.go` |
| 22 | The live draw | back office Live draw | `/staff/raffle/{type}`, `/staff/raffle/draws/{id}/close`, `/reveal`; sandbox: `/practice`, `/daily/draw-now` | `raffle`, `draws` | `draws.*` | as a draw | `staff_raffle_integration_test.go`, `live-draw.test.tsx` |

# Ticket raffle transformation: repository assessment and plan (2026-12-04)

> **The plan of 2026-12-04, now carried out.** Phases 1–6 and 8 are merged (`docs/STATUS.md`, *Now*); the decisions are ADR 0043–0051. Where this plan and the ADRs differ, the ADRs are what was built.

Phase 1 of the owner's brief of 2026-12-04: replace the spinning wheel with numbered tickets, run four progressive
jackpot pools on shared calendar periods, record manual jackpot funding, and strengthen finance, compliance and audit
around them. Assessed on `main` at `627f663`. Every finding cites the code it comes from.

Decisions: ADR 0043 (numbered tickets and four progressive pools; supersedes ADR 0017) and ADR 0044 (manual
jackpot funding). Owner decisions of 2026-12-04: the existing tax code stays as it is and nothing tax-related is
added (`docs/compliance/out-of-scope-tax.md`); each draw pays out 80% of its pool and 20% goes to the company.

## 1. What exists and how it is reused

| Component | What it does today | Verdict |
|---|---|---|
| `internal/game/game.go` | `Play`: one KES-priced play per request (max 4 per Nairobi day, `tickets_seq_range`), debits the wallet (`ledger.Stake` → `STAKES_REVENUE`), spins a provably fair wheel (`game/fair`), marks a "lucky" day | **Deprecated.** `POST /v1/plays` answers 410. History, fairness pages and reconciliation of past spins stay readable. |
| `tickets.tickets` (00006) | One row per play: `play_date`, `seq` 1–4, `price_kes`, `status paid/refunded`, idempotency key | **Extended**, not replaced: raffle tickets are rows of the same table (`kind = 'raffle'`), so draw entries, payouts and player exports keep one ticket table. |
| `tickets.player_days`, `game.chance_tiers`, lucky days | Per-day play count and "chances" that become draw entries | Legacy only. A raffle ticket is exactly one entry in each draw it belongs to. |
| `internal/draws/draws.go` | open → frozen → signed → conducted → approved → paid; drand quicknet beacon + committed company seed; two officials sign and two approve; `Pick` with rejection sampling; one prize per player per draw; append-only entries, results, sign-offs; transitions enforced by trigger (00021) | **Kept.** New draws use a ticket-based entry list (algorithm v2) and progressive pool amounts. The randomness, the commitment, the sign-off rules and the state machine are unchanged. |
| ADR 0017, `tickets.player_starts`, `basis = 'personal'` | Weekly/monthly/quarterly periods counted from each player's first play | **Superseded** by ADR 0043: shared calendar periods. Personal draws already open finish as they are; no new ones open. |
| `draws.prize_structures` (00021) | Prize pool = `pool_share` × the period's stakes; rank shares 50/30/20 | Legacy only. Progressive draws read versioned `draws.pool_rules` (payout share, company share, rank weights). |
| `internal/ledger/ledger.go` | Pure posting rules; `Validate` balances; DB re-checks at commit (deferred constraint triggers) and forbids UPDATE/DELETE on journals and entries | **Kept and extended**: new accounts and posting rules (ticket purchase, allocation, funding, reservation, award, carry-forward, refund). |
| `ledger.PrizePoolFunding` | At draw approval moves the pool from `STAKES_REVENUE` to `PRIZE_POOL_*` | Legacy only. Pools now grow at purchase time. |
| `ledger.PrizePayout*` | Payout debits `PRIZE_POOL_*` | **Changed**: prizes are debited from `PRIZES_PAYABLE_*` (awarded, owed), so a failed payout returns to the obligation rather than to the pool. |
| `internal/payouts` | Prize payouts with two-person approval above the threshold, debt offset, B2C, receipt checks, retry | Kept; only the debited account changes. |
| `internal/wallet` | Wallet balance reconciled to its transactions at commit (00004) | Kept. Ticket purchases add the wallet kind `ticket`. |
| `internal/finance` | Summary (stakes, GGR, pools, payouts), trial balance, ledger export | Extended for ticket sales, contributions, pool movements and jackpot statements. |
| `internal/audit` | Append-only `audit.audit_log`, written in the action's transaction | Kept; gains a hash chain (tamper evidence, not tamper proof). |
| `internal/staff` | Two roles, `admin` and `staff` (ADR 0019); nobody changes their own roles | Extended with least-privilege roles. Two-person rules still compare people, not roles. |
| `StatementImport.tsx`, payments reconciliation | M-Pesa statement matching for **top-ups** | Kept untouched. Jackpot funding has no statement, upload or matching (ADR 0044). |
| `internal/compliance`, `internal/rg`, `internal/aml`, `internal/kyc` | Operating mode, switches, geo, age, KYC, deposit limits, time-outs, self-exclusion, AML cases and holds | Kept; purchases call the same gates as plays did. Loss/spend limits and reality checks are gaps (GCA-08). |
| `tools/verifier draw` | Independent re-implementation of draw verification | Extended to algorithm v2. The public `4draws-fairness` repository needs the same change (owner). |

## 2. Weaknesses found

1. **Prizes owed from old draws sit in the pool accounts.** `PrizePoolFunding` credits `PRIZE_POOL_*` at approval and
   payouts debit it later, so the pool balance includes unpaid legacy prizes. A progressive draw that pays out a
   share of the pool would spend money owed to earlier winners. Migration 00062 moves exactly the legacy obligations
   (awarded minus non-failed payouts) into `PRIZES_PAYABLE_*` before any progressive draw exists.
2. **A failed prize payout returns the money to the pool** (`PrizePayoutFailed`), where a progressive draw could
   distribute it. With payable accounts it returns to the winner's obligation.
3. **A draw could be frozen before its period ended** (`Freeze` checks only `status = 'open'`). Progressive draws
   refuse to freeze before the period's cut-off.
4. **The audit log has no tamper evidence** (GCA-13). Rows are append-only by trigger, but an edited or deleted row
   by a privileged database user leaves no trace. A hash chain makes that detectable (not impossible).
5. **Two staff roles only** (ADR 0019): every staff member can sign draws, approve payouts and see finance. The brief
   asks for least privilege. No staff MFA exists.
6. **Responsible gambling gaps** (`requirements-matrix.md` GCA-08): no loss/spend limit, no reality check.
7. **No complaints log** (GCA-21).
8. **Pool balances were a share of stakes decided at approval**, not money accumulated over time; there was no
   record of where a pool's money came from.

## 3. Plan (one PR per phase, stacked; none merged without the owner's word)

| Phase | Content | Migrations |
|---|---|---|
| 1 | This assessment, ADR 0043, ADR 0044, ADR 0017 superseded | — |
| 2–4 | Chart of accounts, ticket config, purchase, numbers, participation, progressive draws, reservation/award/carry-forward, legacy reclass, payouts from payables, manual funding, reversals, pool history, verifier v2, API | 00062–00063 |
| 5 | Back office: tickets, jackpots (overview, funding, history, configuration), draws (raffle reveal), finance (journals, trial balance, jackpot statements), dashboard | — |
| 6 | Roles and permissions, audit hash chain, regulatory register and licence workspace, complaints, regulator adapter boundary, RG spend limits and reality checks | 00064+ |
| 7 | Flutter: ticket purchase, confirmation, history, details, draws and results; wheel removed | — |
| 8 | Full test run, reconciliation, gap report, documentation set | — |

## 4. Migration risks

- Forward-only. Nothing is dropped: wheel tables, spins and legacy draws stay readable; constraints are relaxed only
  where raffle rows need it (`tickets.seq` may be null for a raffle ticket, enforced by a new CHECK).
- Legacy draws still open at the switch (daily calendar, personal weekly/monthly/quarterly) keep model
  `stakes_share` and finish exactly as before; the unique index of live draws gains `model` so the same calendar day
  can also have its progressive draw.
- The legacy reclass journal is computed in SQL inside the migration; if a pool holds less than its legacy
  obligations the migration stops (a reconciliation failure to investigate, not to paper over).
- Existing tests of the wheel (`internal/game`, play API, mobile wheel tests) remain for the legacy paths that stay;
  tests of new purchases replace those of `POST /v1/plays`.

# 0065. The daily M-Pesa statement check

Status: accepted, with the owner's decision of 2026-12-18
Date: 2026-12-18

## Context
The platform already checks itself: a daily reconciliation holds payments against the ledger and the wallets
(`payments.reconcile`, ADR 0024) and pages on a mismatch. An operator can import Safaricom's statement CSV to match it
with top-ups (Back office → Payments). Nothing makes sure the statement is imported at all. Nothing holds a whole day
against it either: a credit M-Pesa never paid, or money M-Pesa received that no player got, is found only if someone
imports that day's file and reads the report. The report the back office sends back on apply is also the client's
copy, so it is not evidence of what M-Pesa printed.

Owner's decision (2026-12-18): add a daily *statement coverage* check, reusing the existing import. Nothing is
credited automatically.

## Decision
- **Keep what the statement says.** When a statement is matched, the server keeps the file's span
  (`payments.statement_files`: hash, first and last completion time, rows) and each receipt as first seen
  (`payments.statement_rows`: completion time, paid in, withdrawn, status). It parses these itself from the uploaded
  file. They are append-only and carry no names or phone numbers (migration 00079).
- **The check** (`statement`, in the alert watch) looks at each of the last `STATEMENT_CHECK_DAYS` Nairobi days, once
  12 hours have passed since the day ended:
  - `statement.missing`: the platform credited M-Pesa money that day (receipts, not the sandbox's `SANDBOX-` ones) and
    no statement spans it. Warn; page 60 hours after the day ended.
  - `statement.credit_not_on_statement`: on a covered day, a credit whose receipt no statement shows, once some
    statement reaches 2 hours past the credit (M-Pesa may complete a prompt that late). Page.
  - `statement.paid_not_credited`: on a covered day, money paid in whose receipt the platform does not know: not a
    credit, not a player's claim, not in suspense, not a paybill confirmation. Page.
  Each alert is per day and lists up to 20 receipts with the day's totals (credited and paid in on the statement). It
  clears when the statement is imported or the money is settled.
- **Off by default** (`STATEMENT_CHECK_DAYS=0`). The Daraja sandbox has no statements, so it would only warn. It is
  switched on with production Daraja (readiness item 4), which needs the paybill, which needs the licence.

## Consequences
- An operator must import every day's statement by noon the next day; the alert says so when it is late.
- A file counts as covering every Nairobi day from its first to its last completion. A partial export therefore still
  covers its days, and its gaps show up as credits not on the statement, which is the point.
- Only money paid in is checked. Withdrawals (B2C) are usually on another shortcode's statement, and a paybill
  statement also carries bank settlements and charges. Holding payouts against a B2C statement is left for later.
- A day older than the window drops out, and its alerts clear with it. Keep the window at 7 days or more.
- Tests: `internal/alerts/checks_integration_test.go` (`TestStatementCheck_*`) and the statement test in
  `internal/payments/reconcile_topups_integration_test.go` (rows kept once, append-only).

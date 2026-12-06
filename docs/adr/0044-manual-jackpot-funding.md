# 0044. Manual jackpot funding

Status: accepted
Date: 2026-12-04

## Context
The company opens each jackpot with money of its own and may add more later. The owner's brief (2026-12-04) asks for
a deliberately simple record of this: no verification against M-Pesa or a bank, no uploaded statements or receipts,
no approval by a second person.

## Decision
- A staff member with the **`jackpot_manager`** role records a funding entry: pool (daily, weekly, monthly,
  quarterly), type (opening or additional), amount (whole KES, positive), source (M-Pesa, bank, other), an optional
  transaction reference, the funding date (not in the future), an optional description. `Idempotency-Key` is required.
- In one transaction: the row in `jackpot.fundings` (append-only, `entry_method = 'manual'`, recorded by and at), the
  journal `jackpot_funding_opening` or `jackpot_funding_additional` (debit `JACKPOT_FUNDING`, credit
  `PRIZE_POOL_<type>`), and an audit event. Either all three persist or none.
- **Counterpart account.** `JACKPOT_FUNDING` is an expense account: the company's contribution to prize money. The
  entry records that the company has committed the money to the jackpot; it does not claim that cash reached any
  account the ledger models (`MPESA_CLEARING` is player money and stays reconcilable to Safaricom statements;
  `OPERATOR_BANK` is used only for KRA remittances). The source and reference are descriptive. Finance may reclassify
  it with an ordinary journal once the company's own books treat it differently.
- An opening funding may be recorded once per pool (again only after the earlier one is reversed).
- **Mistakes are reversed, never edited.** A reversal (reason required) posts `jackpot_funding_reversal` (debit the
  pool, credit `JACKPOT_FUNDING`), is append-only in `jackpot.funding_reversals`, one per entry, and is refused if
  the pool's available balance is below the amount (the money was already reserved or paid).
- The back office says on the form, in the history and in exports that these entries are **manually recorded and not
  independently verified**.

## Consequences
- No pending, verified or rejected states exist; there is nothing to approve.
- A single person can add money to a jackpot. That is the owner's choice for this version; every entry names who made
  it and is in the audit log and the finance reports. Draw approvals and payouts keep their two-person rules.
- An auditor reconciling the jackpot must match funding entries to the company's own bank or M-Pesa records outside
  the platform.

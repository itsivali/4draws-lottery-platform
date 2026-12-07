# Tax: out of scope for the ticket raffle programme

**Owner's instruction (2026-12-04):** the ticket raffle programme adds **no tax functionality**. The tax code that
already existed stays as it is, unchanged and still running. Nothing in ADR 0043–0051 calculates, withholds, reports
or remits a tax that the platform did not already handle.

## What the platform already does, and keeps doing

| Rule (`ledger.tax_rules`) | What it does | Where |
|---|---|---|
| `deposit_excise` | Excise on deposits, paid by the operator out of the deposit (the player is credited in full) | `internal/payments` |
| `winnings_wht` / withholding on withdrawals | Withholding tax on withdrawals and prizes, collected when they are paid | `internal/payouts` |
| KRA batches | The withholding collected is batched, filed and remitted (a second officer records the remittance) | back office *KRA tax*, `docs/runbooks/tax.md` |

These rules are versioned data: a rate changes with a new rule version, not with code.

## What is not done, and is not part of this programme

- **Excise on lottery tickets** (5% of the ticket price is reported; requirement TAX-01). Ticket sales carry no tax
  journal.
- Any tax on the operator's share of a draw or on jackpot funding.
- Tax figures in the regulator's daily return (ADR 0051): it reports sales and payouts, not tax.
- Any change to how prizes are taxed under the raffle (the prize payouts use the existing withholding).

TAX-01 is marked *not applicable* in the compliance register with this decision. **Before real money,** the owner and
a tax adviser should confirm what ticket sales owe and decide whether to add it; until then, any amount owed is a
liability the operator carries outside the platform.

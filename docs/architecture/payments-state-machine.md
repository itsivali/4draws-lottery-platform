# STK top-up states

The database is the source of truth: `payments.payments.status`, guarded by the `payments.check_transition` trigger
(migration 00046, ADR 0028), which lets a status only move forward, keeps the first callback, and keeps a credited
payment's amount and receipt. Money moves only inside `creditPayment` (deposit posting, debt recovery, status, phone
proof and audit in one transaction); the ledger's `(kind, reference)` uniqueness and the receipt's uniqueness make a
second credit impossible. ADR 0054 sets the timing rules below.

## States

| Status | Player sees (`status` / `stage`) | Meaning | Final |
|---|---|---|---|
| `initiated` | pending / `requested` | recorded with its idempotency key; the push job will send one prompt | no |
| `stk_sent` | pending / `prompt_sent` | Safaricom accepted the prompt (CheckoutRequestID); waiting for the customer | no |
| `callback_received` | pending / `confirming` | Safaricom's callback is stored; it is being settled | no |
| `verified` | pending / `confirming` | reserved (never set today) | no |
| `credited` | credited | the confirmed amount is in the wallet, with Safaricom's receipt | yes |
| `failed` | failed | nothing was taken (M-Pesa said so, or the prompt was never sent) | yes, may still be credited |
| `cancelled` | failed (`reason: cancelled`) | the customer cancelled the prompt (1032) | yes, may still be credited |
| `expired` | failed | legacy | yes |
| `unconfirmed` | unconfirmed, `needs_attention` | the outcome is unknown: money may have moved; an operator, a late callback or the player's receipt settles it | yes, may still be credited or failed |
| `reversed` | reversed | credited, then taken back by M-Pesa (`Reverse`) | yes, never changes |

"Final" means no job works on it any more. The uncredited final states may still be credited (late callback, confirmed
receipt claim, statement, operator) or corrected (an operator's recheck or dismissal), never moved back to pending.

## Transitions

| From → to | Who | When |
|---|---|---|
| — → `initiated` | API (`StartTopUp`) | account, device, operating mode, holds, limits, cooldown and amount pass; one row per idempotency key; the push job is enqueued in the same transaction |
| `initiated` → `stk_sent` | push job | Daraja accepted the prompt; the job claimed the payment's one push attempt first |
| `initiated` → `failed` | push job | refused before sending (operations stopped, account ineligible, number changed: `operations_stopped`, `account_ineligible`, ...), Daraja refused it (`push_rejected`), or it never left (`push_throttled`, `push_not_sent`) |
| `initiated` → `unconfirmed` | push job | the push may have reached the phone but no answer was read (`push_outcome_unknown`) |
| `initiated`/`stk_sent` → `callback_received` | callback handler | a parseable callback for the checkout id is stored (first one kept), and the verify job brought forward, in one transaction |
| pending → `credited` | verify job | sandbox: a paid callback that names the requested amount and a valid, unused receipt. Production: the status query says paid **and** such a callback carries the receipt |
| pending → `cancelled` / `failed` | verify job | sandbox: the callback's result code (1032 cancelled, others failed). Production: the status query's result code |
| pending → `unconfirmed` | verify job | at the deadline without a confirmed outcome (see reasons below), or a callback that does not describe the payment (`amount_mismatch`, `receipt_invalid`, `receipt_reused`) |
| uncredited final → `credited` | callback handler (sandbox), claim check (Transaction Status), operator (statement, receipt) | a late callback, the player's receipt confirmed by M-Pesa, or the statement; every one checks amount, receipt uniqueness and payer |
| `unconfirmed` → `failed` / `cancelled` | operator | dismissed as not on the statement, or a recheck finds M-Pesa's failure |
| `credited` → `reversed` | operator (`Reverse`) | M-Pesa took the money back |

## Deadline reasons (`failure_reason` when `unconfirmed`)

| Reason | Meaning | Player's `reason` |
|---|---|---|
| `no_callback` | sandbox settlement: Safaricom never called back | `no_reply` |
| `still_pending_at_expiry` | the status query still said "processing" | `no_reply` |
| `provider_unavailable` | Daraja was unavailable or throttling until the deadline | `mpesa_unavailable` |
| `query_rejected` | Daraja refused the status query | `unconfirmed` |
| `callback_unverified` | a callback came but no status query could confirm it | `unconfirmed` |
| `paid_without_callback` | the status query said paid; no callback brought the receipt | `unconfirmed` |
| `not_verified` | no status query answered before the deadline | `unconfirmed` |
| `push_outcome_unknown` | the push got no readable answer | `mpesa_unreachable` |

## Duplicates and late arrivals

- **Same request twice**: the idempotency key returns the first payment; a per-player advisory lock serialises
  decisions.
- **Same callback twice**: the first is kept; an identical repeat is ignored; a different one is audited
  (`payment.topup.callback_ignored`) and not used.
- **Callback before the push recorded its checkout id**: kept as an orphan; verification reads it.
- **Callback after the payment settled**: `lateCallback` (ADR 0024): sandbox credits it (after the same checks);
  production asks M-Pesa's Transaction Status about its receipt first.
- **Two verify runs at once**: one takes the lease; the other waits.
- **Two credits**: impossible: the payment row is locked, a final status is left alone, the receipt and the ledger
  posting are unique.

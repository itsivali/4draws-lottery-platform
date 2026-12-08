# 0054. Payment verification that ends, and requests to Daraja that are coordinated

Status: accepted
Date: 2026-12-08

## Context
On 2026-12-07 the Render logs showed a KES 50 top-up accepted (202), its STK push accepted by Daraja (a
CheckoutRequestID), and then the status query answered `HTTP 500 500.002.1001 "Service is temporarily unavailable"`.
Some top-ups stayed unconfirmed for hours and `topup.overdue_pending` kept firing. The causes, found in the code:

1. **Sandbox settlement still queried.** With `DARAJA_SANDBOX_SETTLE=true`, `Verify` settled from a callback when one
   existed and otherwise fell through to `/mpesa/stkpushquery/v1/query`: the query the setting existed to avoid.
2. **An outage after the deadline became a job error.** Once a payment passed its 15-minute expiry, any query failure
   (429, 500, timeout) was returned as an error, so River retried the job with its own backoff (attempt⁴ seconds, 20
   attempts: days). The payment stayed `stk_sent` all that time.
3. **The sweep restarted given-up jobs.** River's default unique states do not include `discarded`, so once a job
   exhausted its attempts, the one-minute sweep enqueued a fresh one for the still-pending payment, and the cycle
   began again.
4. **Nothing coordinated requests across instances or after a 429.** Each request went out on its own; there was no
   shared rate limit, no hold after throttling and no circuit breaker, and the token was refreshed by every caller
   that saw a 401.
5. **A push whose outcome was unknown was called failed**, telling the player nothing was taken when it may have been.

The player app's polling (2, 3, 5, 8, 13, then 15 s for three minutes) reads the API's database only; it never reached
Daraja and was not a cause. Neither Render nor the API's own limiter returned the 429s: those were Daraja's.

## Decision
- **The deadline outranks every retry.** A top-up's deadline is its start plus `Expiry` (15 minutes). No status query
  is made after it; the verify job settles the payment at it from what was learnt before, and completes. Upstream
  troubles (429, 5xx, timeouts, refusals by the limiter) are snoozes, never job errors: River's attempts are spent only
  by faults of this platform (the database). At the deadline an unknown outcome is `unconfirmed` with the reason
  (`still_pending_at_expiry`, `provider_unavailable`, `query_rejected`, `callback_unverified`, `paid_without_callback`,
  `not_verified`), never credited and never declared unpaid.
- **Sandbox settlement never queries.** With `DARAJA_SANDBOX_SETTLE=true` only Safaricom's callback settles a top-up
  (validated against the payment: amount, receipt format, receipt not used elsewhere). Without a callback the job
  re-reads the database every 10 seconds (never Daraja), and at the deadline the top-up is `unconfirmed` (`no_callback`). A
  late callback still settles it, as before (ADR 0024). The setting changes nothing else: paybill confirmation, receipt
  claims (Transaction Status), payouts (B2C) and an operator's recheck still call Daraja.
- **Status queries back off** from `STK_QUERY_BACKOFF` base (30 s) doubling to its maximum (4 min), spread over the
  upper half of each wait (jitter), never sooner than Daraja's `Retry-After`, never past the deadline, at most
  `STK_QUERY_MAX` (8) per payment. Each step is recorded on the payment: attempts, last result, next check.
- **One query per payment at a time.** The verify job and an operator's recheck take a lease on the payment row
  (`verify_lease_until`, two minutes, lapses on its own) before asking; the job's lease is granted only when the
  payment is due and its budget not spent, checked in the same statement, so a worker acting on a stale read cannot
  query again. While waiting for a callback the job re-reads the database every 10 seconds, so a callback that arrived
  before the push recorded its checkout id (kept as an orphan) is not left waiting for minutes. A verify run that finds the payment's next
  check still ahead (an extra job after a lost one) waits for it, unless a callback came since the last query.
- **One push per payment, ever.** The push job claims the payment's one attempt (`push_attempted_at`) before calling
  Daraja. A push that never left (held back here, connection or DNS failure, credentials refused) or that Daraja
  throttled is retried within the same job while the customer waits, then fails as not sent. A push whose outcome is
  unknown (timeout, 5xx, unreadable answer) is never sent again and is `unconfirmed`, not failed.
- **A shared limiter in front of Daraja** (`internal/payments/darajaguard`, Valkey): a token bucket per operation
  (OAuth, STK Push, STK query, C2B, Transaction Status, B2C) and one for all of Daraja; a hold for every operation after
  a 429 (`Retry-After` or `DARAJA_THROTTLE_COOLDOWN`); a cap on requests in flight, each under a lease; a circuit
  breaker per operation that opens after repeated outages and lets one probe through at a time. Keys are separate for
  sandbox and production. **If Valkey cannot be reached, nothing goes out**: the request is refused as not sent and the
  payment waits; nothing is marked paid or failed because of it. The limits are this platform's choices
  (`DARAJA_LIMITS`), not Safaricom quotas, which Safaricom does not publish.
- **Typed errors.** Every Daraja failure is a `*daraja.Error` with a category (throttled, unavailable, not sent,
  outcome unknown, credentials, rejected, invalid) and `Retry-After`. `500.002.1001` is an outage; `500.001.1001` is
  "still processing" (pending). Callers decide with `errors.Is`, never by reading text. A token refused early is
  refreshed once for all callers that saw it.
- **The API reads; it never asks Daraja.** `GET /v1/payments/{id}` adds `stage`, `settled`, `needs_attention`,
  `next_check_in_s` and `expires_at`; the app follows the server's pace, never runs two polls at once, and warns a
  player whose last top-up is unconfirmed before they start another.
- **Visible.** Metrics for every Daraja request and every lifecycle step (low-cardinality labels only); alerts
  `daraja.unavailable`, `daraja.circuit_open` and `daraja.limiter_unavailable`; `daraja.throttled` now also reads what
  verification recorded; the back office shows how each top-up was followed and the limiter's state.

## Consequences
- An outage at Daraja now ends in `unconfirmed` top-ups at their deadline, for an operator (statement, receipt claim
  or late callback), instead of jobs retrying for days. Operators see which were left unresolved by an outage.
- A push timeout now needs an operator too (`unconfirmed`, `push_outcome_unknown`): correct, since money may have
  moved, but more work during outages.
- Valkey is on the payment path: without it no request reaches Daraja. Render's Valkey is already required by the API.
- A payout whose B2C request the limiter held back is treated as before for an unknown outcome (`timed_out`, then
  checked with Transaction Status), never sent twice. Returning it to `pending` would need the payouts transition
  guard (migration 00050) to allow `sending → pending`, which this decision does not loosen; operators may see such
  payouts in *manual* during a long outage.
- Migration 00071 adds verification columns to `payments.payments` (nullable, or default 0: no rewrite) and marks
  existing STK top-ups as attempted (all but those initiated in the last minute, whose push is still queued), so none
  is failed as "never sent" by the new rule.

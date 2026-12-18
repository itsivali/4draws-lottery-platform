# Runbook: payments operator actions

Operators use the back office (`docs/runbooks/back-office.md`, *Payments*), audited as `staff:<id>`. The `lotteryctl`
commands below remain for emergencies, with the database URL (the external URL from the Render dashboard; never commit
it); they take `-operator <your back-office email>`, ask for your back-office password (members who sign in only with
Google or Apple set one first) and are audited as `staff:<id>` (ADR 0032).

```sh
export DATABASE_URL='postgres://...'          # external connection string of lottery-db
go run ./cmd/lotteryctl payments reconcile    # prints the report; exit 1 if there are mismatches
```

## The daily reconciliation

Runs in the api's job workers every 24 hours (and on start); each run is stored in `payments.reconciliation_runs` and
logged: `ERROR payments reconciliation found mismatches` or `WARN ... items need an operator`.

- **Mismatches** break an invariant between payments, ledger and wallets (`credited_without_deposit`,
  `deposit_without_credit`, `deposit_amount_mismatch`, `reversal_mismatch`, `clearing_vs_credited` (now credited +
  open suspense), `liability_vs_wallets`, `suspense_vs_items`, `suspense_without_journal`). They should never happen: stop and investigate (a bug or tampering).
- **Attention** lists work for an operator:
  - `unconfirmed`: settlement reached the top-up's deadline without M-Pesa's confirmation (`paid_without_callback`:
    the status query said paid but no receipt arrived; `still_pending_at_expiry`; `query_rejected`; `no_callback`
    (sandbox settlement); `provider_unavailable`, `push_outcome_unknown`, `callback_unverified`, `not_verified`:
    **M-Pesa could not be asked, so the outcome is unknown, not failed**; `amount_mismatch` or `receipt_invalid`:
    the callback named another amount than the prompt, or no M-Pesa receipt, so it was not used (ADR 0028). Trust
    only the statement for these, and if the amount differs, suspect a leaked hook secret and rotate it). Open the top-up in the back office
    (Top-ups → the row): a late callback or the player's receipt may already have settled it. Otherwise import the
    M-Pesa statement (below), or resolve it from the receipt by hand, or dismiss it as not on the statement.
  - `receipt_claims`: receipts players gave for uncredited top-ups that M-Pesa has not confirmed (`claimed`,
    `checking`) or did not confirm (`unverified`, with M-Pesa's reason on the top-up). Check the statement for the
    receipt and resolve or dismiss.
  - `overdue_pending`: pending past the expiry window: the sweep should settle these; persistent ones are a bug.
  - `orphan_callbacks`: callbacks for pushes we never recorded. Check the statement for a matching receipt.
  - `players_in_debt`: players who owe after a reversal; recovered automatically from their next top-ups.
  - `suspense_open`: paybill payments Daraja confirmed that could not be credited (see below).
  - `c2b_unverified`: paybill confirmations Daraja did not confirm. Check the statement; if the payment is there,
    fix the cause (initiator, credential) and run `c2b-recheck`.
  - `c2b_overdue`: paybill confirmations still being verified after an hour: Transaction Status is not answering.
  - `c2b_conflict_after_credit`: a second, different confirmation arrived for a receipt already credited. Possible
    forgery: compare with the statement, reverse if credited to the wrong player, and rotate `DARAJA_CALLBACK_TOKEN`.

### A top-up that stays "Waiting for M-Pesa"

The lifecycle and its states are in [the state machine](../architecture/payments-state-machine.md); the rules are
ADR 0054. In short: after the customer's PIN, Safaricom calls back `/hooks/mpesa/stk/…` (logged as `stk callback
received` with the checkout id and result code; one for a payment we do not know is kept as an orphan and logged as a
warning). The callback is stored and brings the payment's one verify job forward, in the same transaction.

- **Production settlement** (`stk_settlement=status_query` in the start-up log): the verify job confirms the callback
  with the status query. It does not ask before `VerifyAfter` (2 minutes) unless a callback came; then it backs off
  30 s, 1, 2, 4, 4 … minutes (`STK_QUERY_BACKOFF`), spread by jitter, never sooner than Daraja's `Retry-After`, at
  most 8 queries (`STK_QUERY_MAX`). `500.001.1001` ("being processed") and result code 4999 are *pending*;
  `500.002.1001` ("temporarily unavailable"), 502, 503, 504 and timeouts are *outages*; 429 is *throttling*.
- **The deadline outranks every retry.** 15 minutes after the top-up started no status query is made: the job settles
  it from what it learnt (credited only with M-Pesa's confirmation and Safaricom's receipt; otherwise `unconfirmed`
  with the reason) and completes. It never retries for hours, whatever Daraja is doing.
- The player app shows `pending` as "Waiting for M-Pesa" with the stage (sending, approve on your phone, confirming),
  asks the API again when the API says (`next_check_in_s`), and shows `unconfirmed` as "Not confirmed yet": credited
  once checked if M-Pesa took the money; nothing paid otherwise; **do not pay again**. Reading a top-up never calls
  Daraja.
- **A push is sent once.** The push job claims the top-up's one attempt before calling Daraja. A push that never left
  (held back by the limiter or an open circuit, no connection, credentials refused) or that Daraja throttled is asked
  again after 2, 4 and 8 seconds while the customer waits, then fails as `push_not_sent` / `push_throttled` (nothing
  was sent). A push with no readable answer (timeout, 5xx) is never sent again: it is `unconfirmed`
  (`push_outcome_unknown`) because the prompt may have reached the phone.

Production Daraja answers within seconds; the **sandbox** sends real prompts but often calls back a timeout (1037) for
an answered prompt, or nothing, and throttles queries routinely.

While a top-up is being followed the app also holds `GET /v1/payments/events` open (ADR 0055): the change shows
the moment the server settles it, and polling drops to a 30-second safety net. The stream closes when the top-up
settles or the app goes to the background, and reconnects after deploys; nothing depends on it.

### Following one top-up

Back office → Top-ups → the row → **Verification**: when the prompt was attempted and accepted, when Safaricom called
back, how many status queries were made and what the last one found (throttled, unavailable, held back here,
pending, paid…), the next check, the deadline and when it settled. A banner says when **M-Pesa could not be asked**:
such a top-up did not fail; find it on the statement before crediting or dismissing it. *Background jobs* below it
shows the push and verify jobs; a verify job snoozes between checks and completes at the deadline at the latest.

### Sandbox settlement (`DARAJA_SANDBOX_SETTLE=true`)

The Daraja sandbox carries real M-Pesa payments: an approved prompt deducts the money, M-Pesa sends its usual
confirmation SMS with a real receipt, and Safaricom reverses the payment a few hours later (owner, 2026-10-30;
Daisy Irungu's KES 1 on 2026-10-29, receipt UJT6YBR9IQ). It throttles the status query (429), so with
`DARAJA_SANDBOX_SETTLE=true` a top-up is settled from Safaricom's callback without asking, and only real payments are
credited:

| Callback | Settled as |
| --- | --- |
| paid (0) | credited with the callback's amount and Safaricom's receipt; proves the number, as in production |
| cancelled by the customer (1032) | cancelled |
| any other code (1037 the phone did not answer, 2001 wrong PIN, 1 insufficient balance...) | failed, nothing credited |
| a paid callback naming another amount, or no valid receipt, or a receipt already used | `unconfirmed` (`amount_mismatch`, `receipt_invalid`, `receipt_reused`), nothing credited, audited |
| none by the deadline | `unconfirmed` (`no_callback`): nothing credited; the record waits for a late callback, the player's receipt or an operator |

**The status query is never asked** in sandbox settlement (ADR 0054): before 2026-12-08 a top-up without a callback
fell through to it, and the sandbox's `500.002.1001` answers kept such top-ups retrying for hours. The setting
concerns STK top-ups only: paybill confirmation, receipt claims (Transaction Status), payouts (B2C) and an operator's
*Ask M-Pesa again* still call Daraja.

Safaricom's later reversal of a sandbox payment is not reported to the platform: the wallet keeps the credit. Before
2026-10-30 afternoon, sandbox settlement also credited timed-out prompts under a `SANDBOX-<payment id>` receipt; those
rows stay, marked *Sandbox* on the back office's Top-ups page, and migration 00040 proved those accounts' numbers.

It is set in render.yaml and docker-compose.sandbox.yml; the api logs `payments configured … stk_settlement=callback
sandbox_settle=true daraja_environment=sandbox` at start. **The api refuses
to start with it and production Daraja** (`DARAJA_ALLOW_PRODUCTION` or `api.safaricom.co.ke`), where the status query
confirms every payment: delete the key from render.yaml and the dashboard when switching to production.

**Prompts that never arrive (2026-12-07).** The sandbox can accept every push (no `stk push failed` in the logs;
since then each accepted push logs `stk push sent` with its checkout id) and then neither send the prompt nor call
back, even for its own test number 254708374149, while the status query answers 429 or 500. Those top-ups end
`unconfirmed` (`no_callback` with sandbox settlement, else `still_pending_at_expiry` or `provider_unavailable`) at their
15-minute deadline; the player is told M-Pesa never said what happened (reason `no_reply` or `mpesa_unavailable`), and
three or more in an hour raise `topup.prompts_unanswered`. Nothing on the platform side can fix it: it ends when
Safaricom's sandbox recovers, or for good with production Daraja and the operator's own paybill or till.

The smallest top-up is KES 50, the price of a ticket (`TOP_UP_MIN_KES`, owner 2026-12-07).

If every prompt to one number times out (1037) about 26 seconds after the PIN, with no deduction and no SMS, the PIN
is not reaching M-Pesa: check that the line is the phone's M-Pesa SIM, try another number, or ask Safaricom (100).

## A top-up M-Pesa completed but the platform never credited (ADR 0024)

Money is credited only against an M-Pesa receipt. For a top-up that settled uncredited the receipt comes from one of:

1. **A late callback.** Safaricom retries callbacks. One that arrives after the top-up settled becomes the top-up's
   receipt claim (audit `payment.topup.late_callback`), and M-Pesa is asked to confirm it, as in 2 (ADR 0028). Nothing
   to do unless the claim ends `unverified`, or Transaction Status is not configured: then check the statement. In the
   sandbox (`DARAJA_SANDBOX_SETTLE`) it credits at once. A late callback naming another amount than the prompt is
   ignored and audited (`payment.topup.callback_ignored`).
2. **The player's M-Pesa message.** The app asks the player for the receipt code once a top-up settles uncredited
   (`POST /v1/payments/{id}/receipt`). With the paybill initiator configured (`DARAJA_C2B_SHORTCODE`,
   `DARAJA_INITIATOR_NAME`, `DARAJA_SECURITY_CREDENTIAL`) the platform asks M-Pesa about the receipt (Transaction
   Status) and credits the top-up when M-Pesa confirms a completed payment of the amount asked, to our business, from
   the player's number. A claim M-Pesa does not confirm is `unverified` with the reason; the sweep asks again every
   10 minutes while M-Pesa has not answered. Without the initiator the claim waits for you.
3. **The M-Pesa statement.** Back office → Payments → *Import an M-Pesa statement*: upload Safaricom's CSV export
   (organisation portal → Completed transactions → Export). Every paid row is matched: `credited` (known receipt),
   `claimed` (the receipt a player gave), `matched` (one prompt with the same amount, number and time: 2 h before
   to 20 min after the prompt), `ambiguous` (pick one), `unmatched`. Credited prompts in the window that the
   statement does not show are listed as *missing from statement*: either the file is partial or a credit is wrong.
   Nothing is credited by the upload; confirm the list and each credit stands alone. The import is kept
   (`payments.statement_imports`: file hash, counts, report, outcomes) and audited (`payment.statement.imported`).
   Matching also keeps what the file says (`payments.statement_files` and `payments.statement_rows`: the span and
   each receipt's time, amounts and status, no names or numbers), even if nothing is confirmed. With
   `STATEMENT_CHECK_DAYS` set, the `statement.*` alerts then hold each Nairobi day against it (ADR 0065): import every
   day's statement by noon the next day.
4. **You, one top-up at a time**, from the top-up's page in the back office (`GET /v1/staff/topups/{id}` shows the
   callback, the claim and M-Pesa's answer, orphan callbacks, the jobs, the audit trail, the player's standing):
   - *Ask M-Pesa again* (`recheck`): sends an orphan or late callback's receipt to M-Pesa for confirmation
     (`verifying`); otherwise reports the status query:
     `paid_without_receipt` means the receipt is still needed; a failure code is recorded.
   - *Credit from a receipt* (`resolve`): with the receipt and the amount on the statement, and a note.
   - *Not on the statement* (`dismiss`): the top-up fails as `not_on_statement`; a claimed receipt is rejected with
     your note. It can still be credited later if it does turn up.

From the command line:

```sh
go run ./cmd/lotteryctl payments resolve -payment <payment id> -receipt <M-Pesa receipt> -amount <KES on the statement> -operator <your back-office email>
```

Credits exactly like a confirmed callback (excise booked to the operator, debt recovered, phone proved). Refused if the
payment holds money already or is still being settled, if the receipt is not 10 letters and digits, or if the receipt
already credited another payment. A receipt credits one payment, ever.

## Reverse a top-up M-Pesa took back

```sh
go run ./cmd/lotteryctl payments reverse -receipt <M-Pesa receipt> -reason "<why>" -operator <your back-office email>
```

Takes back what the player received (ADR 0007): from the wallet as far as it goes, the rest as debt. Refused unless
the payment is `credited`; a payment can be reversed once.

## Paybill (C2B) payments

Paybill payments are verified with Daraja's Transaction Status API before anything is credited (ADR 0008). Each one
ends `credited`, in **suspense**, or `unverified`. The reason is in `payments.c2b_confirmations.outcome_reason` and,
for suspense, `payments.c2b_unmatched.reason`: `unknown_account` (the account number is no proved phone),
`kyc_required`, `account_suspended`, `restricted` (time-out or self-exclusion), `over_deposit_limit`, `bad_amount`,
`amount_mismatch`, `payer_mismatch`, `conflicting_confirmations` (two confirmations disagreed: possible forgery).

### Register the paybill URLs (once per shortcode)

From the back office (preferred): **System → Money → Paybill addresses → Re-register paybill URLs** (admins; 6 an hour).
The API registers `PUBLIC_BASE_URL/hooks/c2b/<secret>/validate|confirm` with its own Daraja credentials, shows Daraja's
answer and records it in the audit log; the secret is shown as `…`. Against production Daraja it asks for the shortcode
to be typed back first. `GET /v1/staff/paybill` and `POST /v1/staff/paybill/register` are the API calls.

From a shell, the command needs the api's Daraja variables, the three C2B variables, `DARAJA_CALLBACK_TOKEN` and `PUBLIC_BASE_URL` (copy them
from the Render dashboard into your shell; never commit them):

```sh
go run ./cmd/lotteryctl payments c2b-register
```

The sandbox accepts repeated registrations. In production a shortcode registers once; changing URLs needs Safaricom.
A successful registration answers `ResponseCode "00000000"` (not `"0"`); the sandbox paybill is 600992, the Party A
on the app's Test Credentials page. As of 2026-10-24 the sandbox accepted registrations, simulations and status
requests but did not call the hooks back; if confirmations never arrive, check the hooks from outside first (a `{}`
POST to `/hooks/c2b/<secret>/validate` must answer `C2B00016`) before suspecting the app.

### Credit a suspense item to the right player

After identifying the payer (for example they call support and prove the account is theirs):

```sh
go run ./cmd/lotteryctl payments suspense-credit -receipt <M-Pesa receipt> -user <user id> -operator <your back-office email>
```

Refused for players who may not receive it (KYC, suspended, time-out or self-exclusion, deposit limit): refund those.
It credits like any deposit (excise booked to the operator, debt recovered) and never proves a phone.

### Refund a suspense item

Send the money back from the M-Pesa org portal (or a B2C payment), then record it with that transaction's reference:

```sh
go run ./cmd/lotteryctl payments suspense-refund -receipt <M-Pesa receipt> -refund-ref <refund reference> -operator <your back-office email>
```

Self-excluded and timed-out players' payments must be refunded, not credited.

### Check an unverified paybill payment again

```sh
go run ./cmd/lotteryctl payments c2b-recheck -receipt <M-Pesa receipt> -operator <your back-office email>
```

The worker asks Daraja again within a minute or two.

### Sandbox end-to-end

```sh
go run ./cmd/lotteryctl payments c2b-simulate -amount 10 -msisdn 254708374149 -account <test player's proved phone>
```

The sandbox only pays from its test number; the account number decides who is credited.

## Requests to Daraja: the shared limiter (ADR 0054)

Every request any instance sends to Daraja (OAuth, STK Push, STK query, C2B, Transaction Status, B2C) first asks the
shared limiter in Valkey:

- **Rate limits** per operation and for Daraja as a whole (token buckets). Defaults: global 5/s (burst 10), OAuth
  0.5/s (2), STK Push 2/s (5), STK query 1/s (3), C2B 1/s (2), Transaction Status 1/s (3), B2C 1/s (3). These are this
  platform's choices: Safaricom publishes no quotas. Change them with `DARAJA_LIMITS`, such as
  `global=5/10,stk_query=1/3`.
- **A hold after throttling**: when Daraja answers 429 every operation on every instance holds back for its
  `Retry-After`, or `DARAJA_THROTTLE_COOLDOWN` [5s].
- **At most `DARAJA_MAX_IN_FLIGHT` [8] requests in flight**, each under a 45-second lease (a crashed instance's slot
  frees itself).
- **A circuit breaker per operation**: `DARAJA_BREAKER` [5/1m/30s]: after 5 outages (5xx, timeouts, unreachable)
  within a minute the operation is held back for 30 seconds, then one probe request at a time goes out until one
  succeeds. A refusal or a "still processing" answer is not an outage.
- **Valkey unreachable: nothing goes out.** Requests are refused as *not sent*; top-ups wait and settle at their
  deadlines (unconfirmed, never paid or failed because of it); a payout whose request was held back is checked with
  Transaction Status like any unknown outcome and may end in *manual*, never sent twice; `daraja.limiter_unavailable`
  pages.

The System page shows the limiter: *Clear*, *Holding back N s after a 429*, *circuit open* per operation, or
*Unreachable*; and *Top-ups not being checked* when pending top-ups' checks are late (the worker is not running).
Operator commands (`lotteryctl`) do not go through the limiter.

### When Daraja is down (incident: `500.002.1001`, 429s)

1. `daraja.unavailable` (warn; page once top-ups settle unconfirmed because of it), `daraja.throttled` or
   `daraja.circuit_open` fire. Nothing needs restarting: verify jobs back off, stop at each top-up's deadline and
   complete; the limiter holds requests back and probes until Daraja answers.
2. Check Safaricom's status (the sandbox has long outages). Tell players top-ups are slow; they should not pay twice.
3. Afterwards, resolve the `unconfirmed` top-ups (Top-ups → status *Unconfirmed*; the Verification banner marks those
   left by the outage) from the M-Pesa statement, or wait for players' receipts and late callbacks.
4. Do not raise CPU or memory for this: requests are limited on purpose.

## Payment settings

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `DARAJA_CONSUMER_KEY`, `DARAJA_CONSUMER_SECRET`, `DARAJA_SHORTCODE`, `DARAJA_PASSKEY` | for top-ups | — | the Daraja app (secrets: Render dashboard only) |
| `DARAJA_CALLBACK_TOKEN` | with the above | generated by Render | ≥ 24 random characters; its SHA-256 is the hooks' secret path segment |
| `PUBLIC_BASE_URL` (or `RENDER_EXTERNAL_URL`) | with the above | — | the API's public https origin, for callbacks |
| `DARAJA_BASE_URL` | no | the sandbox | `https://api.safaricom.co.ke` only with `DARAJA_ALLOW_PRODUCTION=true` |
| `DARAJA_SANDBOX_SETTLE` | no | off | sandbox only: settle from callbacks, never the status query; refused with production |
| `TOP_UP_MIN_KES`, `TOP_UP_COOLDOWN` | no | 10 (render: 50), 2m | smallest top-up; least time between one player's prompts |
| `STK_QUERY_BACKOFF`, `STK_QUERY_MAX` | no | `30s/4m`, 8 | status query backoff (base/max) and the most per payment |
| `DARAJA_LIMITS`, `DARAJA_MAX_IN_FLIGHT`, `DARAJA_THROTTLE_COOLDOWN`, `DARAJA_BREAKER` | no | see above | the shared limiter |
| `VALKEY_ADDR` | yes (API) | — | rate limits, the Daraja limiter, challenges |

A malformed value stops the API at start with the variable named. The start-up log line `payments configured` says
which Daraja (`daraja_environment`), how top-ups settle (`stk_settlement`), whether workers run in this process and the
limiter's settings; it never contains a credential.

## Deploying and rolling back ADR 0054

- Migration 00071 adds nullable columns (and `verify_attempts` default 0) and an index; it runs on start
  (`MIGRATE_ON_START`) and rewrites no rows except setting `push_attempted_at` on existing STK top-ups. Safe while the
  old version still serves.
- After the deploy, the log shows `payments configured … stk_settlement=callback` (sandbox). Pending top-ups started
  before the deploy settle by the new rules at their deadlines.
- Rollback: redeploy the previous commit; the new columns are ignored by it. To also remove them, run the migration's
  down step (`lotteryctl migrate down` once) only after the old version is serving; it deletes no payment.

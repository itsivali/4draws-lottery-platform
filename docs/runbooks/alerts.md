# Runbook: alerts

Every 5 minutes the worker's `alerts.watch` runs the checks below. Each condition becomes **one** alert in
`audit.alerts` however often it fires. New alerts go to every configured channel (below): Telegram, a webhook
(Slack, Discord, Teams, Google Chat or generic JSON) and email. Pages are sent again every hour until someone
acknowledges them; warnings are sent once. A warning that waits past its page threshold **escalates**: it becomes a
page, is sent again, and its details record `escalated_at` (ADR 0025). When an alert's condition clears, it is
resolved and the resolution is sent too. Without any channel, alerts are logged (`ERROR alert`) and kept in the
database; the back office's Alerts page shows them either way.

## Channels (ADR 0056)

| Channel | Set on Render | Notes |
|---|---|---|
| Telegram | `ALERT_TELEGRAM_BOT_TOKEN` (secret), `ALERT_TELEGRAM_CHAT_ID` | pages ring, everything else arrives silently; a button opens the alert in the back office |
| Webhook | `ALERT_WEBHOOK_URL` (secret); optional `ALERT_WEBHOOK_FORMAT` (`auto`, `slack`, `discord`, `teams`, `googlechat`, `generic`), `ALERT_WEBHOOK_SECRET` | the format is chosen from the URL's host; generic payloads are signed when a secret is set |
| Email | `ALERT_EMAILS` and the SMTP settings | plain text with a link |

Any, all or none (then alerts are only logged, and kept on the Alerts page). A timeout, 429 or 5xx is retried within
seconds; anything still undelivered is sent again at the next watch. **After changing a channel, open System →
Operations → *Send a test alert*** (admins; or `lotteryctl alerts test -operator EMAIL`): each channel says whether it
delivered, and why not.

### Setting up Telegram
1. In Telegram, talk to **@BotFather**: `/newbot`, give it a name (such as *4draws alerts*); it answers with the bot
   token (`123456789:AA…`). Keep it secret.
2. Create a group for the on-call people (or use an existing one) and add the bot to it. Send any message in the group.
3. Find the group's chat id: open `https://api.telegram.org/bot<token>/getUpdates` in a browser and read
   `"chat":{"id":-100…}` (group ids are negative). For a public channel, `@channelname` works too (make the bot an
   admin of the channel).
4. On Render → `lottery-api` → Environment: set `ALERT_TELEGRAM_BOT_TOKEN` and `ALERT_TELEGRAM_CHAT_ID`, save (the
   service redeploys), then send a test from the System page. "chat not found" means the id is wrong or the bot is not
   in the group; "Unauthorized" means the token is wrong.

### Verifying a generic webhook's signature
`X-4draws-Signature` is `sha256=` and the hex HMAC-SHA256, keyed with `ALERT_WEBHOOK_SECRET`, of
`<X-4draws-Timestamp>.<raw body>`. Reject a signature that does not match, or a timestamp more than five minutes old.

## The back office's Alerts counter
Indigo once every open alert has been acknowledged; a soft amber tint while a warning waits for someone; a soft red
tint while a page, or an alert that freezes payouts, is unacknowledged.

## Every kind of alert

Thresholds are environment variables (Go durations such as `30m`, `4h`, `168h`); the defaults are in brackets.

| Alert | Severity | Raised when | Clears | What to do |
|---|---|---|---|---|
| `topup.unconfirmed` | warn → page | a top-up M-Pesa may have taken is `unconfirmed` for `TOPUP_UNCONFIRMED_WARN_AFTER` [30m] / `TOPUP_UNCONFIRMED_PAGE_AFTER` [4h] after the player started it | when an operator credits or fails it | Back office → Top-ups (the link opens it): find the receipt on the M-Pesa statement, credit it from the receipt or fail it ([payments](payments-operations.md)) |
| `topup.overdue_pending` | page | a top-up is still `initiated`/`stk_sent`/`callback_received` `TOPUP_PENDING_GRACE` [10m] past its 15-minute expiry | when it settles | The verify job did not run: check the background jobs on the System page; the top-up settles itself once the worker is back |
| `topup.receipt_claim` | warn → page | a receipt a player gave for an uncredited top-up (ADR 0024) that M-Pesa did not confirm (warn; page after `TOPUP_UNCONFIRMED_PAGE_AFTER`), or has not answered about after 15 min (warn) | when the top-up is credited or the claim rejected | Open the top-up: look for the receipt on the M-Pesa statement, then credit from it or close it as not on the statement |
| `topup.prompts_unanswered` | page | 3 or more M-Pesa prompts Safaricom accepted in the hour before the last 5 minutes, and M-Pesa answered none | at the first answer (or when the hour has no such prompts) | Players are not getting prompts. Check Safaricom's Daraja status; in the sandbox this is a known outage (2026-12-07: pushes accepted, no prompts, no callbacks, status query throttled). Tell players; nothing is credited without M-Pesa's answer |
| `topup.orphan_callbacks` | warn | STK callbacks of the last 24 h matched no top-up (one alert per checkout id) | 24 h after the last such callback | A push lost before it was saved, or a forgery: compare with the statement; nothing was credited |
| `paybill.suspense_open` | warn → page | paybill money is in suspense for `SUSPENSE_WARN_AFTER` [1h] / `SUSPENSE_PAGE_AFTER` [24h] | when credited or refunded | Back office → Payments → suspense: credit the right player or refund it |
| `paybill.unverified` | warn | a paybill confirmation is `unverified` (Daraja could not confirm it) | when rechecked or settled | Recheck it; or settle it from the statement |
| `payout.awaiting_approval` | warn → page | a payout is `held` or `manual` for `PAYOUT_APPROVAL_WARN_AFTER` [2h] / `PAYOUT_APPROVAL_PAGE_AFTER` [24h] | when decided | Back office → Payouts: approve or reject a held withdrawal; settle a manual one from the statement ([payouts](payouts.md)) |
| `payout.failed` | page | a payout failed in the last 24 h | 24 h after the failure | The money is back in the wallet or the pool: tell the player; retry a prize once the cause is fixed |
| `statement.missing` | warn → page | the platform credited M-Pesa money on a Nairobi day of the last `STATEMENT_CHECK_DAYS` [0 = off] that no uploaded statement covers, 12 h after the day ended (page after 60 h) | when a statement covering the day is imported | Export the day from the M-Pesa organisation portal and import it (Back office → Payments → *Import an M-Pesa statement*); ADR 0065 |
| `statement.credit_not_on_statement` | page | on a covered day, a credit whose receipt no statement shows (once a statement reaches 2 h past the credit) | when a statement with the receipt is imported | A partial export, or a credit M-Pesa never paid: find the receipt in the portal; if it is not there, reverse the credit ([payments](payments-operations.md)) |
| `statement.paid_not_credited` | page | on a covered day, money paid in on the statement whose receipt the platform does not know (no credit, no player's claim, not in suspense) | when the receipt is credited, claimed or in suspense | A player paid and got nothing: credit the top-up from the statement import, or refund it |
| `prize.unpaid` | warn → page | a prize of an approved draw that no payout is paying (never sent because the winner cannot be paid now, or its payout failed), `PRIZE_UNPAID_WARN_AFTER` [72h] / `PRIZE_UNPAID_PAGE_AFTER` [240h] after the draw was approved | when a payout is paying it | LN 112's Third Schedule makes a prize paid after 14 days late (GCA-19). Resolve why the winner cannot be paid (Players: account status, identity, a hold), or pay a failed prize again from Payouts |
| `b2c.float_low` | warn | the ledger's B2C float is below `B2C_FLOAT_FLOOR_KES` [0 = off] | when topped up | Top the float up with Safaricom before payouts stall |
| `jobs.failing` | page / warn | a River job kind had a job **discarded** in the last 24 h (page), or one still retrying at attempt ≥ `JOB_RETRY_WARN_ATTEMPTS` [5] (warn); one alert per job kind | when the jobs are retried, done or cleaned up | System page: read the last error; a discarded job did not do its work and may need re-queuing by engineering |
| `daraja.throttled` | warn | ≥ `DARAJA_THROTTLE_COUNT` [5] throttled STK requests in the last `DARAJA_THROTTLE_WINDOW` [15m]: job errors saying "throttled", status queries that recorded `throttled`, and pushes failed as `push_throttled` | when the window is quiet | Top-ups confirm late until it eases (the limiter holds every operation back after a 429); if it persists, ask Safaricom about the rate limit |
| `daraja.unavailable` | warn → page | ≥ `DARAJA_THROTTLE_COUNT` [5] STK status queries in the last `DARAJA_THROTTLE_WINDOW` [15m] that found Daraja unavailable (5xx such as `500.002.1001`, timeouts) plus top-ups settled `unconfirmed` because of it; pages once any such top-up settled | when the window is quiet | Safaricom is down: nothing to restart (jobs stop at each deadline). Tell players; afterwards resolve the unconfirmed top-ups from the statement ([payments](payments-operations.md#when-daraja-is-down-incident-5000021001-429s)) |
| `daraja.circuit_open` | warn | the shared limiter holds an operation (subject) back after repeated outages (ADR 0054) | when a probe request succeeds | Same as above; requests to that operation resume on their own |
| `daraja.limiter_unavailable` | page | the shared Daraja limiter (Valkey) cannot be read: no request goes to M-Pesa | when Valkey answers | Restore Valkey (Render → lottery-valkey). Nothing is lost: top-ups wait and settle at their deadlines; held-back payouts are checked with M-Pesa and may need a decision in *manual* |
| `kyc.queue_stale` | warn → page | the oldest identity submission awaiting a decision is `KYC_QUEUE_WARN_AFTER` [24h] / `KYC_QUEUE_PAGE_AFTER` [72h] old | when the queue is younger | Back office → Identity review ([kyc-review](kyc-review.md)) |
| `closure.waiting` | warn | an account closure request is open for `CLOSURE_WAIT_WARN_AFTER` [168h] | when carried out | Back office → Closures: refund what is left and close it |
| `licence.expiring` | warn | a licence or registration in the compliance register, active or being renewed, expires within 60 days (ADR 0049) | when it is renewed (a later expiry date) or recorded otherwise | Start the renewal with the issuer; record the new dates on *Compliance register → Licences* |
| `licence.expired` | page | such a licence is past its expiry date | when the register records a renewal, or its status as expired | Operating under an expired licence is an offence: renew it now, or record it as expired and stop what it covers (operating mode) |
| `compliance.review_overdue` | warn | a requirement's review date has passed (externally approved and not-applicable ones need none) | when the review date is moved on or cleared | The requirement's owner reviews it, records what changed and sets the next review date |
| `complaint.unacknowledged` | warn | a complaint nobody acknowledged within 48 hours of it being lodged (ADR 0050) | when it is acknowledged, replied to or answered | *Complaints*: open it, acknowledge it (the player is told when to expect the answer) and take it |
| `complaint.late` | page | a complaint not answered within 14 days | when it is resolved or referred to the regulator | The player is owed a written answer: resolve it with the outcome and reasons, or record why it is taking longer in a reply |
| `draw.overdue` | page | a draw's next step is late (`lotteryctl draws overdue`; see [draws](draws.md)) | when the draw moves on | Sign, approve or void it |
| `numbering.sales_refused` | page | the numbering policy is four different numbers and the draws a ticket enters now are not all physical, while money may move: **every purchase is refused** (ADR 0062) | when every current draw is physical (the alert says when), or the policy changes | *Live draw → Four-draw physical readiness* shows why. Wait for the date it names, or (sandbox only) set the policy to mixed. Sales stop; publication and payouts go on |
| `numbering.inconsistent` | page | an entry counter is behind the numbers it handed out, a physical period has a participation without a number, or a database guard of the numbers is missing | when readiness is consistent again | **Stop ticket sales** (System → pause tickets) and **hold publication**. Do not edit counters or tickets: keep the database as it is and open an incident ([incidents](incidents.md)) |
| `physical.manifest_mismatch` | page | an official's recomputation of a physical draw's manifest did not match its recorded hash | when the draw moves on (cancelled and re-run) | Do not print, authorise or publish; **hold payouts**. Keep the manifest file and the check. Open an incident; usually cancel and re-run ([physical draws](physical-draws.md), Entries) |
| `physical.batch_discrepancy` | warn | the two-official count of a print batch disagreed with the manifest (missing, damaged, extra or duplicate slips) | when a recount reconciles or the batch is revoked | Recount, or revoke and reprint with witnessed destruction ([physical draws](physical-draws.md), Slips). The batch cannot be approved until then |
| `physical.exception_open` | page | a draw exception holds a physical draw, including one the platform raised for a number drawn twice | when a different official resolves it | Keep the slip and the recording; a different official resolves it with the outcome the rules give ([physical draws](physical-draws.md), Exceptions). Publication waits |
| `physical.selection_unconfirmed` | warn after 10 min → page after 1 h | a recorded slip still awaits a second official's confirmation or rejection | when it is confirmed or rejected | A different draw official confirms or rejects it in the draw room |
| `reconciliation.failed` | page, **freezes payouts** | the latest payments, game, draws or payouts reconciliation found mismatches | only when a person acknowledges it | See below |
| `reconciliation.missing` | page | a daily reconciliation has not run for 26 hours (or ever) | at its next run | The worker is probably down: check the background jobs |
| `kra.remittance_due` | warn | withheld tax unremitted for `KRA_REMIT_WARN_AFTER` [72h] (placeholder) | when remitted | Prepare the batch and remit it ([tax](tax.md)) |
| `kra.remittance_overdue` | page | withheld tax unremitted for `KRA_REMIT_DUE_AFTER` [120h] (placeholder) | when remitted | Remit it now |
| `operations.stopped` | page | staff stopped money operations (ADR 0027; [operating mode](operating-mode.md)) | when an admin resumes | Read the reason; fix the cause; an admin resumes on the System page |
| `operations.live_request` | warn | a request to operate live waits for a second admin (one alert per request) | when approved, or after 7 days | A different admin checks the licence evidence and approves, or lets it expire |
| `alerts.check_failed` | page | a check could not run (it then clears nothing it owns) | when the check runs again | Read the error: usually the database or a missing table |

Ages in a summary count from when the thing started waiting (a top-up from when the player paid, a payout from when
it became held or manual). Phone numbers in alerts are masked (`254705***005`); the back office shows them.

## The Alerts page

Back office → Alerts lists every alert, newest first, filtered by state (Open: not resolved, acknowledged or not;
Acknowledged; Resolved; All), kind (with the open count of each) and severity. **Open** shows what the check found,
what to do and where (a link to the page that handles it), who acknowledged or resolved it and when, and the
history (raised, escalated, acknowledged with the note, resolved). Pages and payout freezes also show as a banner on
every page of the back office.

```sh
go run ./cmd/lotteryctl alerts list [-kind topup.unconfirmed] [-state open|acknowledged|resolved|all]   # -all is -state all
go run ./cmd/lotteryctl alerts ack -alert <id> -note "what was found and done" -operator <your back-office email>
go run ./cmd/lotteryctl alerts watch          # run the checks and send what is due now
```

## Payout freeze

A failed reconciliation means the books do not balance, so no money leaves until a person has looked. While a
`reconciliation.failed` alert is open, **no B2C payout is sent**: payouts wait in `pending`, never sent, and go out
automatically once the freeze is closed. Withdrawals can still be requested. Each failed run is its own alert, and a
later clean run does not close it. Only a person closes it:

```sh
go run ./cmd/lotteryctl alerts list              # open alerts
go run ./cmd/lotteryctl draws reconcile          # or payments / game / payouts reconcile: what is wrong
go run ./cmd/lotteryctl alerts ack -alert <id> -note "what was found and done" -operator <alice's back-office email>
```

Acknowledging is audited with the note. For other pages it only stops the reminders; they stay open until their
condition clears (an escalated alert that was acknowledged as a warning is sent once more as a page, but not reminded).

## Channels

- **Webhook** (`ALERT_WEBHOOK_URL`, a secret): each event as JSON `{event, text, alert}`; `event` is `raised`,
  `escalated`, `reminder` or `resolved`.
- **Email** (`ALERT_EMAILS`, comma-separated addresses, not secret): subject `[4draws] PAGE kind: summary`
  (`ESCALATED`, `REMINDER` or `RESOLVED` in front when it is not the first notice), a plain-text body with the
  details and the link `BACKOFFICE_URL/alerts?alert=<id>`. Sent through `SMTP_HOST` like the other staff email; with
  no SMTP the email is only logged.
- A channel that fails is logged and does not stop the others; an event is sent again at the next watch only when no
  channel took it. The System page names the channels in use.

## Heartbeat (dead man's switch)

If the worker stops, nothing above runs. Set `ALERT_HEARTBEAT_URL` to a ping URL of a monitor such as healthchecks.io
(period 5 minutes, grace 15). The watch requests it after every run in which all checks ran and every alert was sent,
and the monitor pages when the pings stop.

## Setting it up (owner)

1. Create the channel (for example a Slack channel with an incoming webhook) and set `ALERT_WEBHOOK_URL` on Render,
   and/or set `ALERT_EMAILS` to the on-call addresses (SMTP is already configured).
2. Create a healthchecks.io check, point its own notifications at a phone (SMS or call), and set `ALERT_HEARTBEAT_URL`.
3. Decide who is on call for pages, and who may acknowledge a payout freeze (finance and engineering together).
4. Once the B2C float is funded, set `B2C_FLOAT_FLOOR_KES` to a day's payouts so the float is topped up in time.
5. With production Daraja (the paybill comes after the licence), set `STATEMENT_CHECK_DAYS=7` and import each day's
   M-Pesa statement by noon the next day. It stays off in the sandbox, which has no statements.

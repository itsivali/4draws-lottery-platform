# 0064. Daily play-time (session) limits

Status: accepted, with the owner's decision of 2026-12-17
Date: 2026-12-17

## Context
LN 112 regulation 84 lists, among the tools a player must have, "loss, session and spend limits" (register row
GCA-08). Deposit, spending and loss limits (ADR 0045, 0046), reality-check reminders, time-outs and self-exclusion
exist. A reminder is not a limit: it tells the player how long they have played but stops nothing. The regulation does
not define a session. The app's own idea of a session (from when it was opened) cannot be enforced by the server and
resets when the app restarts.

Owner's decision (2026-12-17): measure **daily active time** on the server.

## Decision
- **What counts.** The server counts, for each player and Nairobi day, the distinct minutes in which the player made a
  signed-in request (`rg.active_days`, migration 00078). The API's `activeTime` middleware calls `rg.Service.Touch` on
  every signed-in request, and it writes at most once a minute. Gaps are not counted. Signing out and in again does not
  reset the count. Several API instances agree, because the database ignores a minute it has already counted.
- **The limit.** A `session` limit in `rg.limits`: daily only, 15 to 1440 minutes (the amount column holds minutes).
  The rules are those of every limit: a first or lower limit applies at once; a higher one after the 24-hour
  cooling-off; changes are audited (`rg.limit.set`). A limit cannot be removed, only raised.
- **What stops.** Once the day's active minutes reach the limit, `rg.AssertWithinSession` refuses a **ticket purchase**
  (in the purchase's transaction, through `tickets.SpendLimitsFrom`; an M-Pesa ticket order settles `session_limit`
  and the money stays in the wallet) and the **start of a top-up** (STK). The API answers `403 session-limit`.
  Paybill money a player sends arrives as before: it is not play. Withdrawals, reading the account and changing
  limits are never stopped. The day resets at midnight Nairobi.
- **Where it shows.** The app's *Play safely* screen has "Daily play time": today's minutes, the limit, any pending
  raise and the choices 30 min, 1, 2, 4 or 8 hours (`GET /v1/rg/limits` → `session`). The back office's player view
  lists play-time limits beside the money limits.

## Consequences
- The minutes are a measure of use, not of attention: an app left open and polling counts. Counsel should confirm
  that this reading of "session limit" satisfies reg 84 (`docs/compliance/gap-report.md`).
- A failed write of a minute is logged and the request goes on: an outage can undercount, but never stops a player
  who is within their limit. The limit itself is checked in the transaction of every purchase and top-up.
- Tests: `internal/rg/session_integration_test.go` (counting, limits, cooling-off, the Nairobi day);
  `internal/api/session_limit_integration_test.go` (over HTTP: purchase and top-up refused, the next day allowed);
  the app's flow test for the play-time card.

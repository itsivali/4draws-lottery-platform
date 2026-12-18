# 0066. In-app notices to players: raffle numbers, draws about to start, results

Status: accepted, with the owner's decisions of 2026-12-18
Date: 2026-12-18

## Context
Once a player buys a ticket, the raffle numbers are on the ticket in the app, but nothing tells the player about
them or about the draws they are in. Winners are emailed (ADR 0042); nobody else hears anything. The owner asked
(2026-12-18) that a player be notified when a ticket is issued, so they can check the raffle numbers and wait for them
to be called.

Owner's decisions (2026-12-18): **in-app notices** (not email, SMS or push); at **purchase**, on **draw day** and
when **results** are out; **all on by default, each kind can be switched off** by the player; **no draw-day notice
during a time-out** (or a self-exclusion).

## Decision
- **Where they live.** `notices.notices` (migration 00080): one notice per player, kind and subject (the purchase,
  or the draw), with a title, a plain-text body and data for links. The worker writes them; the player reads them
  and marks them read; nothing else changes them (a trigger refuses it), and they are never deleted.
- **When they are written.** A worker job (`notices.produce`, every minute) looks at the last 24 hours, so nothing
  before the feature (or a deploy) is announced:
  - `tickets`: each purchase, with each ticket's number and its raffle number in each of the four draws, or that the
    number is given when the draw's entries close (a digital draw).
  - `draw_day`: a **physical** draw once its room and drum are prepared and witnessed by a second official (the
    draw has no fixed start time; this is when it is about to start), a **digital** draw when its entries close (it
    is drawn from the 09:00 drand round). With the player's raffle numbers in that draw.
  - `results`: once two officials approved the draw: the winning numbers and the player's, and whether any won.
    Winners are still emailed (ADR 0042) and paid as before.
- **Who gets them.** Every holder whose account is not closed and who has not switched the kind off
  (`notices.preferences`; no row means on). **No `draw_day` notice during a time-out or self-exclusion**: the tickets
  are still the player's and the result is still sent, but a reminder to watch a draw is not for them at that time.
- **What they say.** Facts about tickets already bought. They never invite the player to buy more.
- **The API** (player tokens): `GET /v1/notices` (newest first, with the unread count), `POST /v1/notices/read`
  (some or all), `GET`/`PUT /v1/notices/preferences`.
- **The app** shows them behind a bell with the unread count, and the three switches under settings (separate change).

## Consequences
- No phone pop-up: a player sees a notice when they open the app. Push needs a Firebase account and app keys from the
  owner; it can later send the same notices.
- A big draw writes one notice per holder; the job writes at most 500 per kind a minute and carries on next minute.
- The draw-day notice of a physical draw depends on officials recording the preparation in the back office.
- The time-out and self-exclusion rule for `draw_day` was confirmed by the owner (2026-12-18: a player on a time-out
  is not told a draw is about to start). Counsel may widen it (for example to every kind).
- Tests: `internal/draws/notices_integration_test.go` (digital and physical draws, preferences, the time-out rule,
  reading), `internal/api/notices_integration_test.go` (over HTTP).

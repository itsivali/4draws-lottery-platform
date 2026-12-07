# 0046. Loss limits and reality checks

Status: accepted
Date: 2026-12-07

## Context
Players can limit what they deposit and what they spend on tickets (ADR 0045). The brief's responsible-gambling
controls also ask for loss limits and for reality checks: telling a player, while they play, how long they have been
at it and what it has cost them.

## Decision
- A **loss limit** is a third kind of limit (`rg.limits.kind = 'loss'`), with the same periods, Africa/Nairobi windows
  and rules as the others: lowering applies at once, raising waits out the cooling-off (24 hours).
- What a player has **lost** in a window is what they spent on paid tickets bought in it less the prizes they won in
  it, never below zero. A prize counts once its draw is approved (or paid), dated by the draw's result. A player who
  is ahead has lost nothing, and a win never raises the limit itself.
- A purchase is refused if its price, added to what was already lost, could go over the limit. The purchase checks
  spending limits first, then loss limits, in its own transaction. A refusal is `403 loss-limit` and says how much
  more may be spent. The tickets module supplies what was spent. The draws module supplies what was won
  (`draws.WonSince`), passed in by the app's wiring, so tickets never reads the draws tables.
- A **reality check** is a reminder in the app. While a signed-in player has the app open, it stops them every
  interval to show how long they have played since the session began, what they spent on tickets and what they won.
  The player can then keep playing or go to Play safely. The dialog must be answered; it cannot be swiped away.
- The interval is the player's choice of 15, 30, 60 or 120 minutes, and **60 by default**. The player may also turn
  it **off** (owner, 2026-12-07); it is stored as 0 minutes. Changing it or turning it off applies at once (a reminder
  does not limit play, so there is no cooling-off) and is audited, so staff can see who turned it off and when.
- A session starts when the player signs in or comes back after 15 minutes or more away. Shorter time in the
  background counts toward the session. The app keeps the session start. The server answers the figures for any start
  within the last 24 hours (`GET /v1/rg/reality-check?since=`).
- Staff see loss limits and the reminder interval on the player's page in the back office.

## Consequences
- Older app builds keep working. They do not show loss limits or reminders, but the server still enforces a loss
  limit set from a newer build.
- The reminder is on by default, hourly; a player who turns it off can turn it back on at any interval. A regulator
  that requires reminders which cannot be turned off would need the off choice removed (`rg.RealityCheckChoices`).

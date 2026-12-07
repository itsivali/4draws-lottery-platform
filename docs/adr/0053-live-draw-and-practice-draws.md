# 0053. The live draw, practice draws and drawing early in sandbox

Status: accepted
Date: 2026-12-07

## Context
The owner wants to run each draw as a ceremony in front of two officials: close it, reveal the winning tickets on
screen, approve the results. Draws already close themselves a few minutes after their period ends, two officials sign
them, the winners are picked by the server from the company's committed seed and a public drand round (ADR 0043), and
two officials approve. What was missing was a place to run those steps live and to see the reveal. While testing in
sandbox, the owner also wants to try the draw without waiting for a period to end.

An admin choosing the winning ticket was considered and refused: a winner chosen by staff breaks the fairness players
and the regulator rely on and the public verification of every draw.

## Decision
- **Live draw** (*Raffle → Live draw*, any staff member, every mode). For the daily, weekly, monthly and quarterly
  draw: the tickets entering now; and the ceremony's four steps. **Close** a draw whose period has ended (before the
  scheduler does; refused before the cut-off). **Sign** (two different officials, each from their own back office).
  **Reveal**: once the drand round is out the server picks the winners and the screen reveals them, last prize first
  (refused until the round is published; when it runs changes nothing, as the winners follow from the seed and the
  round). **Approve** (two different officials). Close and reveal are audited (`draws.closed`, `draws.revealed`).
- **Practice draw** (admins, sandbox mode only). The real picking algorithm over every ticket in the draw, with a fresh
  random key in place of the seed and the round. Nothing is paid or kept but the audit entry (`raffle.practice`, with
  the key and the winning tickets).
- **Draw now** (admins, sandbox mode only). The daily draw tickets are entering closes now, with a drand round ten
  minutes away; then sign, reveal and approve as for any draw. Tickets bought afterwards enter the next day's daily
  draw (still exactly four draws). Audited (`draws.drawn_early`). In live mode draws close only when their period ends.

## Consequences
- The winners of a real draw are fixed by the certificate before the screen shows them; the reveal is a playback.
- An early draw not signed within ten minutes is voided and re-run by the scheduler, as any draw not signed in time.

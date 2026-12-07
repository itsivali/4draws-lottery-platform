# Tickets — page rules (overrides MASTER.md where stated)

The screens where players buy and keep their tickets (ADR 0043): *Tickets* (buy), *My tickets* and a ticket's detail.
Everything else follows MASTER.md (v5).

## The server decides, the screen shows
- The price, how many a purchase may hold and how many are left today come from `GET /v1/tickets/config`; the screen
  never assumes KES 50 or 10. A purchase is one request with an idempotency key; a lost answer is asked again with the
  same key, never bought twice.
- Ticket numbers are issued by the server. The screen shows them only once they are issued; nothing on the client
  generates a number or picks a winner.
- A refusal says why in the server's words (a limit with what is left, the day's cap, a low balance, operations
  stopped) and offers the one action that helps: *Top up*, *Verify my ID* or *See my limits*.

## Buying
- The four jackpots sit above the purchase as plain figures: each draw's name, its jackpot and when it closes.
  No countdown animation and no urgency copy.
- **How many** is a stepper (one more, one fewer) between 1 and the server's limit. Each tap counts from the current
  value, so fast taps are not lost. The count is a live region, so a screen reader hears the new number and the total.
- The button carries the count and the total ("Buy 3 tickets · KES 150"); a confirmation sheet repeats both before
  anything is charged.

## The ticket stub (`widgets/ticket_stub.dart`)
- A ticket looks like a printed raffle stub: the number large in the body face with even-width figures, read character
  by character by screen readers; below a perforation, the price, when it was bought and its four draws with their state.
- Only the number is large. No metal, no glow, no 3D: the coin beside the balance stays the only object with depth.

## After a draw
- A ticket's draws show *Waiting*, *Drawn* and, when it won, the prize in plain figures. A win is told once, in words
  ("This ticket won KES 4,034 in the daily draw of 24 October"); no confetti.

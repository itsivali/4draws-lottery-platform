# 0057. Buying tickets with M-Pesa in one step

Status: accepted
Date: 2026-12-11

## Context
A ticket is paid from the wallet (ADR 0043). A player with an empty wallet had to top up on the Wallet screen, wait
for M-Pesa, come back to Tickets and buy. On 2026-12-11 the owner paid KES 50 by M-Pesa from the Tickets screen's
"Top up" link, opened My tickets and found nothing: paying had only topped up the wallet. Players expect paying KES
50 to give them a numbered ticket, as the owner described it: the ticket is reflected in the wallet, recorded in My
tickets with its number and time of purchase, and entered in the day's, week's, month's and quarter's draws.

## Decision
- `POST /v1/tickets/mpesa {quantity}` (Idempotency-Key required) buys in one step when the wallet is short. It checks
  first that the tickets could be bought now (operating mode, account, responsible-gambling restrictions and limits,
  debt, the daily cap, tickets on sale), so nobody is asked to pay for tickets they would be refused. Then it starts an
  ordinary M-Pesa prompt for what the wallet is short, at least the smallest top-up. A wallet that already holds the
  price is answered `409 balance-enough`: those tickets are bought with `POST /v1/tickets`.
- The order (`tickets.mpesa_orders`, migration 00072) is recorded in the top-up's own transaction
  (`payments.Attach`). It settles once: `waiting` → `bought` or `not_bought` (with a reason), never back.
- An unproved phone number does not block the order: the approved prompt proves it before the tickets are bought.
- When the top-up is credited, by whatever path (callback, status query, a late callback, a receipt the player gave,
  an operator from the statement), the credit's transaction runs `tickets.Service.Credited` (`payments.CreditHook`).
  The deposit is posted first; then the tickets are bought from the wallet in a savepoint, under the usual player lock
  and every usual check, with the usual journals and an audit record naming the payment. The wallet therefore shows
  the deposit and the ticket purchase, and the tickets carry their numbers, purchase time and four draws.
- If the tickets cannot be bought at that moment (a limit reached meanwhile, a time-out, a draw closing, the payment
  confirmed more than 30 minutes after the order), the savepoint is undone alone: the credit stands, the money stays
  in the wallet, and the order is `not_bought` with its reason. A payment is never refused or delayed because of its
  tickets.
- The top-up the player reads (`GET /v1/payments/{id}`, the list, the live stream) carries `ticket_order`, with the
  tickets once bought. The app follows it exactly as it follows a top-up (ADR 0055) and shows the ticket numbers the
  moment the payment settles.

## Consequences
- One tap and an M-Pesa PIN give a player a numbered ticket, even with an empty wallet or an unproved number.
- A player who reaches a limit between paying and M-Pesa confirming keeps their money in the wallet and is told why.
- Paybill (C2B) payments never buy tickets: they carry no order.
- The 30-minute window means a payment credited hours later by an operator tops up the wallet only; the player is not
  entered in draws they did not choose when they paid.
- Credit and purchase take locks in opposite order to a purchase from the wallet. A player buying from the wallet at
  the very moment their M-Pesa order settles may hit a deadlock; PostgreSQL aborts one side. A purchase aborted this way
  is a `not_bought` order with its money in the wallet, and a credit aborted this way is retried by its job.

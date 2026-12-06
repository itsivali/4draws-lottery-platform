# 0043. Numbered tickets and four progressive jackpot pools

Status: accepted
Date: 2026-12-04
Supersedes: 0017

## Context
Players bought a "play": a spin of a provably fair wheel, up to four a day, whose day of play earned "chances" in the
daily draw and in personal weekly, monthly and quarterly draws (ADR 0017). Each draw's prize pool was a share of its
period's stakes, moved out of `STAKES_REVENUE` when two officials approved the result. The owner (2026-12-04) replaces
this with a raffle: a player buys numbered tickets at KES 50; every ticket is entered in that day's, week's, month's
and quarter's draw; four jackpots grow from each ticket's contribution and from money the company adds; each draw pays
out 80% of its jackpot to three winners and the company takes 20%.

## Decision

**Tickets.** A purchase (`POST /v1/tickets`, `Idempotency-Key` required) buys 1 to `max_per_purchase` tickets in one
transaction, or none. It runs the same gates as a play did (operating mode, account, identity, responsible gambling,
debt, geo, device trust), checks the wallet covers the total and the per-day cap, then for each ticket:
- draws a **ticket number** from `crypto/rand`: 12 characters of Crockford base32 (60 bits), shown as
  `XXXX-XXXX-XXXX`. It is unique (constraint), never derived from the row id, and drawn again on a collision.
- inserts the ticket (`tickets.tickets`, `kind = 'raffle'`) with its purchase, price and configuration version;
- inserts one **participation** row per draw type (`tickets.ticket_draws`: the ticket, the type, the period);
- posts `ticket_purchase` (wallet → `TICKET_SALES_CLEARING`) and `ticket_allocation` (clearing → the four
  `PRIZE_POOL_*` accounts and `TICKET_REVENUE`) — two balanced journals keyed on the ticket.
A retry with the same key returns the same tickets and charges nothing. Ticket numbers, owner, price and purchase never
change (trigger); only `paid → refunded` is allowed, through a staff refund while all four of its draws are still open.

**Configuration is versioned data, never edited.** `tickets.ticket_configs`: price, the KES split (daily, weekly,
monthly, quarterly, operator) whose sum the database requires to equal the price, purchase and daily caps, effective
from an instant that may not be in the past. A ticket records the version it was sold under, so a new version never
changes an issued ticket. `draws.pool_rules`: per draw type, the payout share and the company share of the pool (basis
points, sum at most 10,000), the rank weights, effective from an instant. Version 1 (the middle ground the owner chose
on 2026-12-06 until a final split is decided, with the owner's 80/20): price 50 = daily 14 + weekly 11 + monthly 8 +
quarterly 7 + operator 10; every draw type pays out 8,000 bp to winners with weights 75/50/25 and gives 2,000 bp to the
company. Over time that returns 64% of the price to players (32 of 50) and leaves the company 36% (10 a ticket and 20%
of the 40 that goes to the jackpots), before running costs.

**The split calculator saves a whole split at once.** The back office's Jackpots → Split calculator shows what a split
adds up to (return to players, company take, jackpot and prize sizes at a given number of tickets a day, prizes after
withholding, rounded exactly as the server rounds) and lets an admin save it. `POST /v1/staff/config/split` writes the
ticket configuration and all four pool rules in one transaction, from the same instant (now unless a later one is
given): either all take effect or none do. New tickets use the split at once; each draw uses the pool rule in force
when its entries close, so the draws open at the time follow the new rule. The calculator's assumptions (tickets a day,
costs, tax) change nothing and are kept only in the audit record of the save.

**Periods are shared calendar periods in Africa/Nairobi** (ADR 0017 superseded): the day; the week Monday 00:00 to
Sunday 24:00; the calendar month; the calendar quarter. A ticket belongs to the periods containing the Nairobi instant
of its purchase. A period's **cut-off** is 00:00 the day after it ends. The purchase locks the open draw row of each of
its periods (`FOR SHARE`) and refuses when one is not open, so no ticket enters a frozen list.

**Draws (model `progressive`, entry algorithm v2).** At 00:05 after the cut-off (never before it) the draw freezes:
- the entry list is the period's participation rows whose ticket is still `paid`, ordered by purchase time and ticket
  id; entry *n* is one ticket. `entry_list_hash` = SHA-256 over `entry_no|ticket_number|ticket_id|user_id\n`;
- the **pool base** is the jackpot account's balance at the freeze less what tickets (still paid) and manual funding
  (not reversed) added after the cut-off, by their own recorded times; those belong to the next period. Money another
  draw has already reserved is out of the balance, so a late freeze never counts it twice; the prize fund is ⌊base × payout bp / 10,000⌋, the company share
  ⌊base × company bp / 10,000⌋, and the rest stays in the jackpot;
- `prize_reservation` moves prize fund + company share from `PRIZE_POOL_<type>` to `PRIZE_RESERVED_<type>`;
- the seed commitment and drand round are fixed as before. A draw with no entries is voided and reserves nothing.
Signing, the beacon, the key and `Pick` are unchanged. Amounts per rank are the prize fund split by weight (largest
remainder, ties to the better rank), so they sum exactly to the fund; ranks that round to nothing are dropped. One
prize per player per draw, as before; a player may win in each of the four draws. On the second approval:
`prize_award` moves the awarded prizes to `PRIZES_PAYABLE_<type>` and the company share to `JACKPOT_COMPANY_SHARE`
(revenue); `jackpot_carry_forward` returns any unawarded fund (fewer players than ranks) to the jackpot. Voiding a
frozen or signed draw posts `prize_reservation_release`, and its re-run reserves again.

**Prizes are paid from what is owed.** Prize payouts debit `PRIZES_PAYABLE_<type>`; a failed payout credits it back,
so the obligation stays visible until a payout succeeds. Migration 00062 moves each legacy pool's unpaid prizes into
`PRIZES_PAYABLE_<type>` (`prize_reclass`) so that a progressive draw can never distribute money owed to an earlier
winner; whatever else a legacy pool held stays in it as the jackpot's opening balance.

**What stays.** The wheel's tables, spins, seed chains and legacy draws are kept and readable; legacy draws already
open finish as `stakes_share` draws. `POST /v1/plays` answers 410 Gone.

## Consequences
- The certificate of a progressive draw states the pool base, the shares, the prize fund, the weights and each
  winning ticket number; `tools/verifier draw` recomputes v2 certificates. The public `4draws-fairness` repository must
  follow (owner).
- Each jackpot's balance is a ledger account balance; nothing stores a balance that could be edited.
- Whether this structure, the ticket price and the 80/20 split are permitted for the licence category (LN 112 reg 27
  charity share for public lotteries, GCA-16) is for counsel and the GRA; the numbers are data and change by version.
- RNG certification (GCA-14) is still required; this ADR does not claim it.

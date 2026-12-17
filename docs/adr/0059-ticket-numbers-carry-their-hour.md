# 0059. Ticket numbers that carry the hour they were issued

Status: accepted
Date: 2026-12-11

## Context
A ticket number (`XXXX-XXXX-XXXX`, Crockford base32, ADR 0043) was 60 random bits and said nothing. On 2026-12-11 the
owner asked for numbers that look very random but, like M-Pesa receipt numbers, carry hidden meaning: when the ticket
was issued. Staff and support should be able to read it; players should not notice it.

## Decision
- The shape does not change: 12 characters as `XXXX-XXXX-XXXX`, so the database check, the draws' entry-list hash and
  the published fairness verifier are untouched.
- Seven characters are random (35 bits, from the operating system's secure generator). Four carry the **year, month,
  day and hour** (Nairobi time), each added mod 32 to one of the random characters, so every character of every number
  is uniformly distributed: two tickets bought in the same minute share no visible pattern. The twelfth is a **check
  character**: the sum of the first eleven values with odd weights 1, 3, …, 21, mod 32. Every single mistyped
  character is caught.

  | Position | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 |
  |---|---|---|---|---|---|---|---|---|---|---|---|---|
  | Holds | r0 | year+r0 | r1 | day+r1 | r2 | hour+r2 | month+r3 | r3 | r4 | r5 | r6 | check |

  year is the year less 2026 (good until 2057). The layout is in `internal/tickets/number.go`; it is not published to
  players.
- There are about 34 billion numbers for each hour, so a collision is very rare; one is drawn again, as before.
- The back office reads it: each ticket shows *Number checks out* when its number names the hour it was bought in,
  and searching a full number says when 4draws issued it, or that it is not one of ours (a typo, a ticket from before
  this change, a fake). `GET /v1/staff/ticket-numbers/{number}` does the same for any number.

## Consequences
- Support can tell a genuine number from a mistyped or invented one without a database lookup, and see when it was
  issued.
- Numbers carry 35 random bits instead of 60. They are not secrets: a ticket is shown only to its owner and to staff,
  and winners are chosen from the sealed entry list, not from numbers.
- Tickets issued before this change keep their numbers; the back office shows nothing for them.
- Anyone who learned the layout could read the hour from a number. That reveals no more than the ticket's own purchase
  time, which its owner already sees.

## Addendum (2026-12-16): the raffle ticket players see, and staff checks

The owner asked for every ticket to read as an official raffle ticket. What changed, and what did not:

- **The number is the Raffle Ticket Number.** The same `XXXX-XXXX-XXXX` number, generator, layout, epoch and check
  character as above; no new identifier. It is the ticket's for good: purchase, refund, support, draw history.
- **What it carries: year, month, day and Nairobi hour, nothing finer.** The weekday is not stored: it is worked out
  from the decoded date with Go's calendar (`InspectNumber(...).Issued.Weekday()`), so it can never disagree with the
  date. The hour is enough to tell a genuine number from a typo or an invention without a database lookup; minutes
  and seconds would cost random bits (fewer than 35 left per hour) and add nothing support needs.
- **The exact purchase time is the record's, not the number's.** `purchased_at` on the ticket and its purchase is the
  server's clock at the purchase transaction (wallet: when it commits; M-Pesa: in the transaction that credits the
  confirmed payment, never when the prompt was sent). All tickets of a purchase share it, a replay returns it, a
  refund keeps it. The apps print it in Nairobi time with its weekday ("Wednesday, 16 December 2026 · 3:34 PM EAT").
- **Staff check** (`GET /v1/staff/ticket-numbers/{number}`) now says which check failed (`reason`: format, checksum or
  date; `format_ok`, `checksum_ok`, `date_ok`) and, for a valid number, the `encoded` year, month, day, weekday and
  hour beside `issued_at`. The back office says the number carries the hour only.
- **Older tickets are not flagged.** A number from before this ADR is 60 random bits; about 1 in 120 pass the check
  and name some hour by chance. A ticket bought before `tickets.NumbersCarryTimeSince` (14 December 2026, set late on
  purpose: v1.2.0 was deployed by 13 December) whose number does not name its purchase hour gets no `number_says`, so
  the back office never shows it as a mismatch. Its number is unchanged and works everywhere.
- **Year range.** The year field holds 2026–2057; in 2058 it would wrap to 2026. Before then, extend without touching
  issued numbers: decode the year as the 32-year era closest to the ticket's `purchased_at` (staff checks of a bare
  number would report the year modulo 32 and say so), or move to a new epoch only for numbers issued from 2058 with a
  documented cut-over like the one above.

Players never see the layout; the number is printed as it is.

## Addendum (2026-12-16): called the Unique Ticket Number
The player apps now label the ticket number **Unique Ticket Number** and show it below the ticket's four raffle
numbers (ADR 0060 addendum of the same day): it identifies the ticket for good and is used to look it up or verify
it, never as a draw number. The stored `ticket_number`, its format, checksum, hidden date and hour, generator and
collision handling are unchanged; no number was regenerated.

## Addendum (2026-12-17): the year range
ADR 0063 settles the year range. Issuing a number in a year the format cannot carry (from 2058 in Nairobi) is
refused, so a number never names the wrong year. Before 2057 a version 2 with its own check weights and epoch will
extend the format; issued numbers stay as they are.

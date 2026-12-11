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

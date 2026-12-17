# 0063. Extending the Unique Ticket Number before 2058

Status: accepted (the refusal is in force; the extension is planned)
Date: 2026-12-17

## Context
The Unique Ticket Number (ADR 0059, named so on 2026-12-16) hides the Nairobi year, month, day and hour it was issued
in 12 Crockford base32 characters. Its year field holds `year − 2026` in 5 bits: 2026 to 2057. Before this ADR,
`NewNumberAt` would have issued a number in 2058 that reads as 2026. Nothing would have failed; the decoded time would
simply have been wrong. That is the kind of silent error the platform must not have. Issued numbers are permanent:
they are printed on tickets, held by players and looked up by staff, so the format cannot change for them.

## Decision
1. **Fail closed now.** `tickets.NewNumberAt` refuses an instant whose Nairobi year is outside 2026–2057
   (`ErrNumberYear`, `tickets.LastNumberYear`). The purchase fails whole (no ticket, no money), and the API answers
   `503 tickets-unavailable`. The year is Nairobi's: 31 December 2057 at 21:00 UTC is already 2058.
2. **Before 1 January 2057, ship format version 2.** No issued number changes. Version 2 is distinguishable without
   a lookup:
   - Same shape (`XXXX-XXXX-XXXX`), alphabet and check-character rule. The check character is computed with a
     different odd-weight set (for example the weights offset by 2 per position), so a v2 number never passes the v1
     check and a v1 number never passes the v2 check. `InspectNumber` tries v1 first, then v2, and reports the version.
   - The v2 year field is `year − 2058`, which covers 2058 to 2089. Everything else in the layout stays the same.
   - Staff tools and the `number_says` comparison show the version. A ticket's `purchased_at` stays the authority for
     when it was bought, as now.
3. **Tests carry the boundary.** `TestNewNumberAt_NairobiBoundariesAndTheYearRange` covers the last hour 2057 can
   carry, the refusal of 2058 (in Nairobi time) and the year turning at 21:00 UTC. The v2 work must add the same
   tests for its own range and prove that a v1 and a v2 number cannot be confused.

## Consequences
- Without v2, ticket sales stop at 00:00 Nairobi on 1 January 2058, by design: wrong data is worse than no sale.
  The 2056 release plan must include v2.
- Decoders stay backward compatible: v1 numbers decode exactly as today, forever.

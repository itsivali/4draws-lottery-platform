# The player's raffle ticket

What a player sees about a ticket, where each part comes from, and what is withheld. One component
(`apps/mobile/lib/features/tickets/presentation/widgets/ticket_stub.dart`) draws it everywhere: the wallet purchase
confirmation, the M-Pesa result, the Tickets page, My tickets, and the ticket's page. Several tickets bought at once
add a summary (`purchased_tickets.dart`). The app works nothing out: every number and time below is the server's.

## Two kinds of number

| | Unique Ticket Number | Raffle numbers (four) |
|---|---|---|
| Field | `ticket_number` | `draws[].entry_ref` (and `entry_no`) |
| Example | `119S-E1TE-2CRB` | daily `000184`, weekly `001297`, monthly `000053`, quarterly `001527` |
| Identifies | the ticket, for good: lookup, support, verification | the ticket's entry in one draw |
| Made | at purchase, random Crockford with its hidden date and hour and a checksum (ADR 0059) | physical draw: at payment, sequential per draw and period; drand draw: at its freeze (ADR 0060) |
| Called in a draw | never | yes: only the number of the draw being held |
| On a physical slip | never | yes, exactly as on the ticket and in the manifest |

A ticket's physical raffle numbers all differ (ADR 0060 addendum, "four different raffle numbers"). A drand draw's
number is pending until its entries close; the app shows "Entry number pending · Number assigned when entries close"
and invents nothing. A number is a string: leading zeros are kept everywhere.

## The ticket, in order

| On the ticket | From | Notes |
|---|---|---|
| Header: "4DRAWS RAFFLE TICKET" and its state | `status`, `draws[].draw_status`, `won` | Refunded, Won KES n, In play, Results pending (a draw drawn, its result not yet approved), Completed. |
| **YOUR FOUR RAFFLE NUMBERS** | `draws[]` | One block per draw in draw order, labelled DAILY/WEEKLY/MONTHLY/QUARTERLY RAFFLE, large tabular figures, a copy button, what the number is for (physical: "Printed on a slip and called in the live draw"), and where the ticket stands in that draw. Four across on a wide screen, two by two on a phone, one column when narrow or at large text. |
| UNIQUE TICKET NUMBER | `ticket_number` | Whole, copyable, "not used as a draw number". |
| Purchased (weekday, date, time EAT) | `purchased_at` | The server's record. Wallet: the purchase transaction; M-Pesa: the transaction crediting the confirmed payment (not when the prompt was sent). Shown in Nairobi time, converted with the IANA time zone database (`timezone` package, zone `Africa/Nairobi`, in `lib/core/formatting/dates.dart`), never the device's zone. |
| Ticket price | `price_kes` | The ticket's own price. |
| This ticket contributes to the jackpots | `jackpot_contributions` | Small, on a neutral panel: `{daily_kes, weekly_kes, monthly_kes, quarterly_kes}` from the configuration the ticket was sold under, never the one in force now. |
| Purchase entry counts | `entries` on a purchase / M-Pesa `ticket_order` | Counted from the tickets' participation records. |

In a list (My tickets, the Tickets page) the ticket is compact: header, the four raffle numbers, the Unique Ticket
Number, when it was bought, and "View ticket".

## The pages

- **Tickets:** a compact card "One ticket. Four draws. Four raffle numbers." naming the four draws, when each closes
  and whether the player holds an entry (no money); then a purchase's result (a one-line "Ticket bought" and the
  tickets themselves); the player's latest three tickets; buying; how tickets work. No jackpot balances.
- **Draws:** the jackpots' balances ("Jackpots": the four amounts only), then the draws, their states and when each
  closes.
- **Home:** a "Jackpots" card with the same four amounts and a "Buy tickets · KES 50 each" button to the Tickets page.

**Three jobs, kept apart (2026-12-17):** the Jackpots cards say how much each jackpot is now; the Tickets page says
what a ticket costs (the price from `GET /v1/tickets/config`, on the page and on the buy buttons, Home's included);
How it works says how the jackpots are funded. The amounts show no ticket price, no per-ticket amount and no percentage, so a
player does not read the KES 50 price as an allocation. `per_ticket_kes` is still sent and parsed; the app no longer
shows it. Tests: `test/features/draws/jackpot_amounts_test.dart`, `test/app/jackpots_card_test.dart`.

**Withheld from every player answer:** the operator's and charity's shares, any percentages or pool rules, and the
configuration's id. `GET /v1/tickets/config` sends price and caps only; `GET /v1/jackpots` sends each jackpot's
per-ticket amount only. Tests: `internal/tickets/json_test.go` (serialised structs) and `noSplit` in
`internal/api/tickets_integration_test.go` (every ticket endpoint's actual JSON).

Nothing here changes the split, the ledger, prizes, draw selection or physical slips.

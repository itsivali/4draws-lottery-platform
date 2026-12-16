# The player's raffle ticket

What a player sees about a ticket, where each part comes from, and what is withheld. One component
(`apps/mobile/lib/features/tickets/presentation/widgets/ticket_stub.dart`) draws it everywhere: the wallet purchase
confirmation, the M-Pesa result, My tickets, and the ticket's page. Several tickets bought at once add a summary
(`purchased_tickets.dart`).

| On the ticket | From | Notes |
|---|---|---|
| Raffle Ticket Number | `ticket_number` | Permanent; carries its issue date and Nairobi hour (ADR 0059). Not a draw-entry number. |
| Purchased (weekday, date, time EAT) | `purchased_at` | The server's record. Wallet: the purchase transaction; M-Pesa: the transaction crediting the confirmed payment. Shown in Nairobi time (UTC+3, no daylight saving). |
| Ticket price | `price_kes` | The ticket's own price. |
| Jackpot contributions | `jackpot_contributions` | `{daily_kes, weekly_kes, monthly_kes, quarterly_kes}` from the configuration the ticket was sold under (joined in the ticket query, so no extra lookups), never the one in force now. |
| 4 draw entries | `draws[]` | One participation per draw type; `entry_ref` when given, else "Entry no. pending" while the draw is open. |
| Purchase entry counts | `entries` on a purchase / M-Pesa `ticket_order` | Counted from the tickets' participation records. |

**Withheld from every player answer:** the operator's and charity's shares, any percentages or pool rules, and the
configuration's id. `GET /v1/tickets/config` sends price and caps only; `GET /v1/jackpots` sends each jackpot's
per-ticket amount only. Tests: `internal/tickets/json_test.go` (serialised structs) and `noSplit` in
`internal/api/tickets_integration_test.go` (every ticket endpoint's actual JSON).

Nothing here changes the split, the ledger, prizes, draw selection or physical slips (ADR 0060 addendum).

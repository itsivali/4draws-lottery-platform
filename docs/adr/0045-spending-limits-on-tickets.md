# 0045. Spending limits on tickets

Status: accepted
Date: 2026-12-07

## Context
Players could limit what they deposit (daily, weekly, monthly) but not what they spend. With tickets (ADR 0043) a
player can deposit within their limits and still spend more on tickets than they meant to, for example by spending a
balance built up from prizes. The brief's responsible-gambling controls ask for spending limits, and the purchase had a
hook for them (`tickets.WithSpendLimits`) with nothing behind it.

## Decision
- A **spending limit** is a second kind of limit beside the deposit limit (`rg.limits.kind`: `deposit` or `spend`),
  with the same periods and the same rules: Africa/Nairobi calendar windows (the day, the week from Monday, the
  calendar month), lowering applies at once, raising applies after the cooling-off (24 hours), and a new request voids
  a pending raise of the same kind and period. Each period is checked separately; the tightest decides.
- What counts is the price of the player's **paid tickets bought in the window**. A refunded ticket no longer counts, so
  a refund gives the room back. Prizes and deposits do not change it.
- The check runs in the purchase's own transaction, after the operating mode, restriction, debt and daily-cap checks
  and before the wallet is debited. The responsible-gambling module holds the limits; the tickets module supplies what
  was spent (`tickets.SpentSince`), as the payments module does for deposits, so neither reads the other's tables.
- A purchase over the limit is refused whole with `403 spend-limit`, saying which period and how much may still be
  spent; nothing is charged or issued.
- The API keeps its shape: `GET /v1/rg/limits` adds `spend_limits` beside `limits` (deposit), and `PUT /v1/rg/limits`
  takes an optional `kind` (default `deposit`). The player sets both in the app (Account, Play safely); staff see both
  on the player's page in the back office.

## Consequences
- Older app builds keep working: they read and set deposit limits only.
- Loss limits (spending less prizes won) and reality checks are separate decisions, still to come.

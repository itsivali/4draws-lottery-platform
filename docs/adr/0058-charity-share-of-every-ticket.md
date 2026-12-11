# 0058. A charity share of every ticket

Status: accepted
Date: 2026-12-11

## Context
A public lottery owes 30–45% of its gross proceeds to charity (Legal Notice 112, regulation 27; register GCA-16). The
split in force since 2026-12-06 (the "middle ground", ADR 0043) gave nothing to charity: of each KES 50 ticket,
KES 40 went to the four jackpots and 10 to the company. On 2026-12-11 the owner asked for a charity share, with the
company getting most of the money from ticket sales and a percentage after the draws.

## Decision
- The ticket split gains a **charity part** (`tickets.ticket_configs.charity_kes`, migration 00073). The database
  still requires every shilling of the price to be allocated exactly once (jackpots + operator + charity = price).
- Each ticket's allocation journal credits **`CHARITY_PAYABLE`**, a liability: the money is owed to charity from the
  moment the ticket is sold. A refund takes back exactly what the allocation gave, charity included. The tickets
  reconciliation checks the charity part like the others.
- The charity share is taken from **ticket sales** (the owner's choice, the safe reading of "gross proceeds"), not
  from what the company keeps after prizes.
- **Version 2** of the split (owner, 2026-12-11, "company-heavy"), from the moment the migration runs:

  | Of KES 50 | KES |
  |---|---|
  | Charity | 15 (30%) |
  | Company | 24 |
  | Daily / weekly / monthly / quarterly jackpots | 5 / 3 / 2 / 1 |

  Each draw pays **75%** of its jackpot to its winners (weights 75/50/25) and **25%** to the company. Over time, of
  each KES 50: company 26.75 (53.5%), charity 15 (30%), players 8.25 (16.5%).
- The back office shows the charity share in the split calculator (with a warning below 30%), in the configuration
  versions, and in Finance (*To charity*, and the CSV's `charity_kes`).
- Tax code is unchanged (owner, 2026-12-04): gross gaming revenue is still ticket sales less prizes.

## Consequences
- Tickets sold before the migration keep version 1 and give charity nothing; each draw uses the pool rule in force when
  its entries close, so draws open at the time pay out 75% of what they hold.
- Jackpots grow far more slowly (KES 11 a ticket instead of 40): at 100 tickets a day the daily prize fund is
  KES 375 instead of 1,120.
- Paying the charity share over is not automated: who receives it, how often and what is reported are for the owner
  and counsel (gap report, GCA-16).

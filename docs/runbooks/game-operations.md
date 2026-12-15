# Runbook: tickets and jackpots

The game is a ticket raffle (ADR 0043). The spinning wheel it replaced is gone (migration 00062); its runbook is in
the git history.

## The rules as they stand

- A ticket costs **KES 50**: at most 10 in one purchase and 50 a day for a player (Nairobi days). Each ticket has a
  number (`XXXX-XXXX-XXXX`) and enters **four draws**: the day's, the week's (from Monday), the calendar month's and
  the calendar quarter's (Nairobi time).
- A ticket number looks random but carries, hidden, the hour it was issued and a check character (ADR 0059). To check
  a number a player gives, search it in full on *Tickets*: the back office says when 4draws issued it, or that it is
  not one of ours (a typo, a ticket from before 11 December 2026, or a fake). Each ticket also shows *Number checks
  out* when its number names the hour it was bought in.
- Each ticket's price is split between the four jackpots, the operator and charity. The split in force (version 2,
  owner 2026-12-11, ADR 0058) is: KES 5 daily, 3 weekly, 2 monthly, 1 quarterly, **24 operator** and **15 charity**.
  Each draw pays **75%** of its jackpot to its winners (weights 75/50/25 for first, second and third) and **25%** to
  the company; any shillings left over stay in the jackpot. Over time, of each KES 50: company 26.75 (53.5%), charity
  15 (30%), players 8.25 (16.5%).
- The charity share accumulates in `CHARITY_PAYABLE` (Finance → *To charity*, and the trial balance). Paying it over
  to the charities is not automated yet: record each payment as a journal once the owner and counsel settle who
  receives it and how often.
- A ticket uses the split in force when it was bought, and a draw uses the prize rule in force at its cut-off. Changes
  apply from the moment they are saved and never reach back.
- Players' own limits apply to every purchase: spending and loss limits (ADR 0045, 0046), time-outs and
  self-exclusion. Purchases stop while operations are stopped (ADR 0027).

## Changing the split (admins)

*Jackpots → Split calculator* starts from what is in force. Try figures (the calculator shows what a player gets back
over time, the company's share, and each jackpot and its prizes at an assumed number of tickets a day), then **Save
and apply** with a reason. The ticket split and the four prize rules are saved together, in one change, and audited
(`config.split`). The calculator refuses what the server would refuse: shares worth more than the ticket, more than 100%
of a jackpot paid out, prize weights outside 1–1,000,000.

## Manual jackpot funding (ADR 0044)

A **jackpot manager** (a role granted on its own on the *Staff* page; no other role implies it) adds money to a
jackpot on *Jackpots → Funding*: the jackpot, the amount and a note. There is nothing to verify, upload or approve: the
entry moves the money in the ledger at once and is audited. An entry made by mistake is **reversed**, never edited,
by a jackpot manager with a reason. Funding received after a draw's cut-off goes to the next draw.

## Refunding a ticket (admins)

*Tickets* → search by number → **Refund** with a reason. Only a ticket whose draws have not yet frozen can be refunded:
it leaves all four draws, the player's wallet gets the price back, the jackpots and the operator give back their
shares, and the refund gives back room under the player's spending and loss limits. A frozen ticket is in a draw and
stays there.

## Daily reconciliation

Runs in the worker once a day (River job `tickets.reconcile`, also on start), from the back office (*Tickets →
Reconcile*), and on demand:

```sh
go run ./cmd/lotteryctl tickets reconcile      # needs DATABASE_URL only; exits 1 on a mismatch
```

Every run is stored in `tickets.reconciliation_runs`. A mismatch never happens in normal operation: each one is a bug
or tampering. Tell the owner at once and investigate before anything else.

| Mismatch | Meaning |
|---|---|
| `tickets_without_journals` | a paid ticket lacks its purchase or its allocation journal |
| `allocation_mismatch` | a ticket's allocation does not match the split of the configuration it was bought under |
| `refund_mismatch` | a ticket is refunded without a refund journal, or the other way round |
| `tickets_without_four_draws` | a ticket is not in exactly its four draws |
| `purchase_quantity_mismatch` | a purchase's quantity differs from the tickets it issued |
| `clearing_not_empty` | `TICKET_SALES_CLEARING` holds money: something was bought and never allocated |

The draws have their own reconciliation (`lotteryctl draws reconcile`, `docs/runbooks/draws.md`).

## Checking a ticket for a player

*Tickets* → search by the number the player reads out → the ticket shows its purchase, price, status and its four
draws with their state. A player sees the same in the app (*Tickets → My tickets*), and every conducted draw's
certificate can be checked by anyone (`docs/runbooks/draws.md`, *Public verification*).

## Fairness of the picks

Each draw's winners are picked from its entry list by a published algorithm, using the company's seed (committed
before the cut-off) and a drand beacon round after it. The nightly job runs a ten-million-pick chi-square test of the
picking (`go test -tags distribution ./internal/draws`); a failure there is a bug to fix before the next draw.

## Test money in sandbox mode (admins, ADR 0052)

While the platform runs in sandbox mode and Safaricom's sandbox sends no prompts, an admin can put test money in a
wallet: *Players* → open the player → **Test credit**, with an amount and a reason. The wallet shows it as "Test credit
(not real money)"; the books take it from `SANDBOX_TEST_CREDITS`; it is in the activity log. The button is hidden, and
the server refuses, in any other mode, and for good once the platform has ever gone live.
## The live draw (ADR 0053)

*Raffle → Live draw*, choose daily, weekly, monthly or quarterly. With two officials present, each signed in to their
own back office:

1. **Close the draw** once its period has ended (it also closes by itself a few minutes after the cut-off).
2. **Sign**: each official signs before the drand round shown on the page.
3. **Reveal the winners** once the round is out: the server picks them, the screen reveals them one by one.
4. **Approve**: each official approves; the prizes become owed to the winners.

In sandbox mode admins also have **Practice draw** (picks winners from the tickets, pays nothing) and **Draw now** for
the daily draw (closes it early; sign within ten minutes; later tickets enter tomorrow's daily draw).

The steps above are for **drand** draws. A draw type an admin has set to **physical** (ADR 0060) shows its own panel
instead: manifest, print batches, drum preparation, authorisation, the full-screen draw room where a presenter's
slips are recorded and confirmed by two draw officials, and approval. Follow [physical-draws.md](physical-draws.md).
The practice draw is not offered for physical draws: rehearse them with paper in sandbox.

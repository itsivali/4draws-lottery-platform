# 0062. The four-draw numbering policy and readiness

Status: accepted (engineering); the policy setting is the owner's to switch
Date: 2026-12-17

## Context
Since v1.7.0 (`tickets.PlanEntryNos`) a ticket's numbers in its **physical** draws are taken at payment from each
period's counter, locked in draw-type order, and a number the same ticket already holds is skipped for good. That
gives four different numbers only when all four draws the ticket enters are physical. A digital (drand) draw numbers
its entries at its freeze, 1..n, so a ticket in a mix of physical and digital draws can hold the same number twice,
and the app could only say "pending" for the digital ones.

A draw's method is fixed when it opens (`draws.draws.selection_method`, guarded by `draws.check_transition`); a method
rule (`draws.method_rules`) only applies to draws opened afterwards. When the owner set every type to physical on
2026-12-16 (evening), that day's daily draw and the open weekly, monthly and quarterly draws stayed digital. Nothing on
the server refused a mixed ticket or said when the guarantee would start, and the back office showed the rules, not the
draws. The database did not stop one ticket holding the same number twice, nor a number its counter never handed out.

## Decision

### A numbering policy, enforced at purchase
`draws.numbering_rules` (migration 00077) is an append-only, versioned setting, ordered by insertion (`seq`, not a
timestamp), with two values:

- `four_distinct`: a ticket is sold only when the four draws it would enter **as persisted** are all physical. The
  purchase (`tickets.buyTx`) checks this after it has taken each period's shared lock and opened or read its draw, and
  before it writes anything or moves money; otherwise it fails with `tickets.ErrNotFourPhysical` (HTTP 503,
  `four-draw-physical-not-ready`). An M-Pesa ticket order is refused the same way before the prompt is sent
  (`draws.AssertFourPhysical` in `eligible`), and a paid order that the purchase refuses leaves the money in the wallet
  (`not_on_sale`, ADR 0057).
- `mixed_sandbox`: the sandbox may also sell tickets entering digital draws. They are never described as holding four
  different numbers.

The policy in force is `four_distinct` when nothing is set, when the setting is unknown, and **always in live mode**
(`compliance` mode `live`), whatever is set. Setting `mixed_sandbox` is refused outside the sandbox
(`ErrPolicyLive`). Only an admin sets the policy, with a reason; each change is audited (`draws.numbering_set`).

Migration 00077 records the platform's state when it is applied as one `mixed_sandbox` row (created by
`migration:00077`). This keeps a deployed sandbox selling through the transition. An admin switches to
`four_distinct` from the back office.

### No time-of-check/time-of-use gap
- A purchase reads the policy under a shared advisory lock (`draws.numbering`). A policy change takes it exclusively.
- A purchase holds each period's shared lock (`draws.period`) from opening or reading the draw to its commit. The freeze
  takes it exclusively. The method of an open draw cannot change at all (database trigger). A method rule changes
  only draws opened later, and the draw a purchase enters is opened in the purchase's own transaction (or before it).
- Counters are locked `FOR UPDATE` in the fixed draw-type order (unchanged), so there is no lock-order inversion.
All of these are database locks, so they hold across API instances and workers.

### The database holds the guarantee
- `tickets.purchases.numbering_policy` records what each purchase was sold under. It is `four_distinct` exactly when all
  four of its participations were physical, and NULL for purchases before 00077.
- The trigger `ticket_draws_entry_no` (BEFORE INSERT on `tickets.ticket_draws`) refuses three things: a participation
  of a `four_distinct` purchase without a number; a number above its period's counter (one the counter never handed out,
  or no counter at all); and a number the same ticket already holds in another draw.
- The existing unique index `(draw_type, period_start, entry_no)` keeps numbers unique within a period.
Rows written before 00077 are not re-checked or changed: no ticket is renumbered.

### Readiness reads the persisted draws
`draws.Service.Readiness` (GET `/v1/staff/physical/readiness`, staff, draw officials and auditors) reads one
repeatable-read snapshot. For each draw type it finds the period a ticket bought now enters (after an early daily draw,
the next day's) and reports:

- the draw's reference, persisted method and status;
- whether numbers are taken at purchase or at freeze;
- its counter against the numbers given (`inconsistent` when the counter is below the highest number given, or a
  physical period has participations without one);
- the method rule and the next period.

It also checks that the database guards exist. Its states are `ready`, `not_ready`, `transition`, `blocked` and
`inconsistent`. Each blocker carries an action that resolves it. `eligible_from` is the instant the last digital
current draw is replaced, when every rule is physical. Period boundaries come from `draws.Period`, `DailyPeriodFrom` and
`Cutoff` (Nairobi), never from fixed dates. A period whose draw is not yet opened is reported as such, not as physical.

The back office's Live draw page shows the check as the "Four-draw physical readiness" panel. Before an admin changes a
method, the dialog says which current draw keeps its method and which period first takes the new one, that sold tickets
keep their numbers, and what the change does to sales under the policy.

## Consequences
- With `four_distinct` and a digital draw still open, **every purchase is refused** until that draw's period ends. After
  the owner's 2026-12-16 change (all four types physical), the checked transition is: daily physical from 17 December,
  weekly from 21 December, monthly and quarterly from 1 January 2027 00:00 Nairobi. `mixed_sandbox` keeps the sandbox
  selling until then.
- The mobile app no longer says "four different numbers" unconditionally. It already shows "Entry number pending" for a
  digital participation and never invents a number.
- `draws.method_rules` is still ordered by `created_at`. That is safe in production, where the service clock is the
  database clock, but not with a test clock. Moving it to a sequence is a possible follow-up.

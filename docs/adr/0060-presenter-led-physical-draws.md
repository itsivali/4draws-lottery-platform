# 0060. Presenter-led physical draws

Status: accepted, with the owner's decisions of 2026-12-15 (below); production stays on drand until an admin switches a draw type
Date: 2026-12-15

## Context
On 2026-12-15 the owner asked for winners to be chosen by a presenter who draws numbered paper slips from a drum,
one slip per eligible entry, with the platform managing everything around it: entry numbers, freezing, the slip PDF,
printing controls, preparation, two-official recording, exceptions, certificates and publication. The platform must
never pick, suggest or change a winner of such a draw.

What existed (ADR 0043, 0053): each paid ticket joins its period's daily, weekly, monthly and quarterly draw
(`tickets.ticket_draws`, by period, no number). At the freeze (00:05 after the period) the paid tickets were numbered
1..n in purchase order into `draws.draw_entries` (`UNIQUE (draw_id, entry_no)`, append-only), hashed, the jackpot
figures fixed and reserved, a company seed committed and a drand round fixed. Two officials signed, the server picked
the winners from the seed and the round (one prize per player per draw, owner 2026-10-24), two officials approved.
`draws.check_transition` refuses any other status change. The Raffle page ran these steps and played the reveal.
Roles were admin, staff and jackpot manager (ADR 0019, 0044).

## Decision

### The method is a property of the draw
- `draws.draws.selection_method` is `drand` or `physical`, copied when the draw opens from `draws.method_rules`
  (append-only; per draw type; latest row wins; an admin sets it with a reason, audited `draws.method_set`). The
  trigger refuses any change of method afterwards; a re-run keeps it. Every existing draw is `drand` and verifies as
  before; with no rule set, new draws are `drand`.
- The drand steps refuse a physical draw (`ErrMethod`: sign, void, conduct, approve, the practice draw) and the
  physical steps refuse a drand draw. The scheduler never voids a physical draw for want of a round (it has none) and
  never conducts it. Constraints: a physical draw has no seed, commitment, round, beacon or revealed seed.

### Entry numbers belong to participations and are given at payment
- For a physical draw, each paid ticket's participation (`tickets.ticket_draws.entry_no`) takes its number in the
  purchase transaction, from `draws.entry_counters` (an upsert on `(draw_type, period_start)` whose row lock orders
  concurrent purchases; it only counts up). Numbers are unique per period (index), so per draw and per re-run; a
  failed or rolled-back purchase takes none; a refunded ticket keeps its number unused (a gap); nothing is ever
  renumbered. A purchase retried with its idempotency key returns the original tickets and takes no number. M-Pesa
  one-step purchases (ADR 0057) go through the same code.
- The permanent ticket number (ADR 0059) is unchanged. A ticket has a different entry number in each draw.
- Shown zero-padded to the draw's width: 6 digits, wider only if a draw passes 999,999 entries (up to 8,
  99,999,999); never truncated. The width is fixed in the manifest at the freeze.
- Drand draws keep numbering at the freeze (1..n), exactly as before.

### The frozen manifest
- The freeze (unchanged timing and locks) copies the numbers into `draws.draw_entries`, reserves the jackpot figures
  as for any draw, and records `draws.manifests`: format `pm1`, count, first and last numbers, width, SHA-256, frozen
  time, generator. `entry_list_hash` holds the same hash. Canonical form (`draws.WriteManifest`): a header line
  `pm1|draw|type|start|end|reference|width=w|count=n`, then per entry in number order
  `number|participation id|ticket number|ticket id|player id|paid at (UTC, µs)|eligible`.
- An official recomputes it from the stored entries before anything is printed (`draws.manifest_checks`); a mismatch
  blocks printing and authorisation. The manifest file is downloadable by draw officials and auditors (audited); it
  names player ids, so it is never public.

### Slips and print batches
- `internal/draws/slips` writes the PDF itself (PDF 1.4, standard Helvetica, nothing embedded or compressed): A4, 8,
  10 or 12 slips a page, dashed cut lines around each slip only, unused cells greyed and crossed, a cover page with
  the batch's facts and handling rules, each page headed (outside the slips) with the draw, batch, manifest and page.
  A slip carries "4DRAWS - OFFICIAL PHYSICAL RAFFLE", "ENTRY NUMBER", the number and the draw reference: no ticket
  number, phone number, name or payment reference. Sandbox batches say so on every slip.
- The PDF is deterministic: the same batch always gives the same bytes. It is not stored. Its SHA-256 is recorded
  when it is generated, after the PDF has been read back (`slips.Check`) and found to hold every manifest entry once,
  in order; each download writes it again and refuses to serve it unless the hash matches.
- `draws.print_batches` (one in use per draw, by index) moves generated → downloaded → printed → reconciled (counted
  = expected, nothing missing, damaged or extra) or discrepancy (needs a note; a recount may settle it) → active
  (approved by an official other than the counter). A printed batch is never downloaded again: a reprint is a new
  batch. Replacement: one official asks for revocation, a second confirms (only before authorisation), then the
  paper's destruction is recorded by one and witnessed by another. Every step and download is a
  `draws.print_batch_events` row and an audit entry.
- The platform records declarations; it cannot see paper. Nothing in the UI or the certificate claims otherwise.

### Preparation, authorisation, the ceremony
- `draws.physical_sessions`: an official records the location, the drum and the slips placed in it (must equal the
  active batch's count); a second witnesses it. The checklist (manifest frozen and verified, batch generated,
  reconciled and approved, no other batch of the period undestroyed, drum prepared and witnessed) must be complete
  before two different officials authorise the draw: the existing `sign` step, its attestation also committing to the
  batch, its PDF hash and the session. The second makes the draw `signed`.
- The session goes live; it can be paused (reason) and resumed. Raising an exception puts it on hold.
- `draws.physical_selections`: one official records the number announced (digits only, exactly the width; an
  `Idempotency-Key` returns the original on retry). The server checks, in one transaction under the draw's row lock:
  the draw is physical, signed, live; the number is an entry of its frozen manifest (indexed lookup on
  `(draw_id, entry_no)`), not drawn before; no other selection is pending. Invalid numbers are refused, audited
  (`draws.selection_refused`), and reveal nobody. The selection wins the next open prize, or is **set aside** if its
  player already holds a prize in this draw (the existing one-prize-per-player rule; no new policy). A different
  official re-enters the number to confirm it (mismatches are audited) or rejects it with a reason (a typo). Database:
  one pending selection per draw, an entry once, a rank once, confirmer ≠ recorder, inserts only while live, confirmed
  and rejected rows immutable, entries only of their own draw (composite foreign key).
- Exceptions (`draws.draw_exceptions`: illegible, damaged, no matching entry, other draw, already selected,
  ineligible, duplicate slip, tampered, misprinted, other) hold the session. A different official resolves each:
  selection accepted, selection invalidated, procedure repeated, draw held, or draw cancelled (the draw is voided,
  its reservation released, and it is re-run: same entry numbers, new manifest, new batch). Evidence is a reference
  to where it is kept (camera time code, sealed envelope): the owner decided against uploads (ADR 0044) and nothing
  here changes that. Which outcome fits a case is the draw rules' decision (runbook), not code's.
- Before the ceremony, two officials can cancel a draw (each with a reason; the second voids and re-runs it).

### Completion, certification, publication
- When every prize is confirmed (or every player holds one), Complete writes the results (`draws.draw_results`, so
  payouts, win notices, loss limits and reconciliation work unchanged) and a `physical/v1` certificate, hashed, and
  the draw becomes `conducted`. Two different officials approve (the existing `approve` step and ledger postings):
  `approved` is certified and published. Until then the public API withholds a physical draw's results and
  certificate, players' tickets show "results being approved", and nobody is notified.
- The certificate names the manifest (hash, count, range), the batch (reference, PDF hash, slips counted, who
  counted and approved, batches replaced), the session (location, drum, who prepared and witnessed), the
  authorisations, the pool figures, every selection in order (winners, set-asides, rejections, with who recorded and
  confirmed), the prizes (entry and ticket numbers, never players), the exceptions (kind and outcome) and a statement
  of what it proves and what it cannot.
- Verification: `draws.VerifyPhysical` (back office, auditors) and `tools/verifier` (independent: it does not import
  the server's code) check the records agree: the manifest recomputes; the batch is that manifest's and its PDF
  hashes as recorded and holds exactly the manifest; selections are entries of the manifest, each once, ranks once,
  each confirmed by a second official; set-asides belonged to players already holding a prize (with the manifest);
  two officials authorised and approved; the certificate is what the records give. The daily reconciliation runs the
  same checks. None of this can prove how the paper was handled.

### Lifecycle mapping
The specification's conceptual states map onto the existing statuses plus the physical tables, so there is still one
state machine for draws:

| Specification | Implementation |
|---|---|
| DRAFT, SALES_OPEN | `open` |
| SALES_CLOSED, ENTRIES_FROZEN | `frozen` (at the cut-off, as every draw) + `draws.manifests` |
| MANIFEST_VERIFIED | `draws.manifest_checks` |
| PRINT_BATCH_GENERATED / CONFIRMED | `draws.print_batches` status |
| PHYSICAL_PREPARATION | `draws.physical_sessions` preparing → ready |
| PHYSICAL_DRAW_AUTHORIZED | `signed` (two `sign` sign-offs) |
| DRAW_IN_PROGRESS, ON_HOLD | session `live`, `paused`, `on_hold` |
| SELECTIONS_PENDING_APPROVAL | `conducted` |
| RESULTS_APPROVED, CERTIFIED, PUBLISHED | `approved` (one step: two approvals publish the certified result) |
| CANCELLED, VOIDED | `voided` and a re-run |

### Roles
- `draw_official` runs physical draws; `auditor` reads their records (state, register, manifest download,
  verification) and changes nothing. Both are granted on their own, like the jackpot manager; admin implies neither,
  and nobody changes their own roles. This brings back two of the roles ADR 0019 removed, for this work only: the
  specification asks for least privilege on draw operations. Staff keep reading draws (players masked; the player
  behind a winner is shown to draw officials only). Two-person rules compare people.
- Admins choose each draw type's method. Draw officials and auditors also read the Raffle board (players masked) and
  the draw list.

### Back office and apps
- Raffle page: the method per draw type, and for a physical draw its panel (checklist, manifest, batches,
  preparation, register, results, evidence). `/raffle/room/:id`: the full-screen draw room. `/raffle/display/:id`:
  the public screen (confirmed numbers only).
- Player apps: each participation's `entry_ref` and `selection_method`; physical results only once approved; copy
  that describes both methods.

## Owner decisions (2026-12-15)
After an end-to-end rehearsal on the local stack and on the live sandbox, the owner confirmed:
- **Roles**: `draw_official` and `auditor` as designed, each granted on its own, never implied by admin.
- **One prize per player per draw** stays: a slip of a player who already holds a prize in the draw is **set aside**,
  confirmed by two officials like any slip, kept as evidence, and the presenter draws again for the same prize.
- **Approval is publication**: the second official's approval certifies the result and publishes it in one step; there
  is no separate publication step.
- **Evidence is kept as references** (camera time codes, sealed envelope numbers, where the paper is stored), never
  uploaded to the platform (as ADR 0044 decided for funding evidence).
- **Exception outcomes**: as in docs/runbooks/physical-draws.md, "Exceptions", now the approved draw rules. Where the
  licence requires it, they are submitted to the regulator before the first physical draw.

## Consequences
- A physical draw's fairness rests on the witnessed procedure (docs/runbooks/physical-draws.md): printing once,
  counting, folding, mixing, drawing in view, keeping slips as evidence. The platform records and cross-checks; it
  does not observe. This is stated on the certificate and in the verifier's output.
- Drand draws, their certificates, the public verifier's drand path and the 4draws-fairness repository are
  unchanged. The fairness repository should gain the physical certificate format (tools/verifier/physical.go) when
  the first physical draw is published.
- Capacity: 99,999,999 entries per draw by the database; 200,000 slips per batch by `slips.MaxSlips` (the PDF is
  written in memory to be checked before it is offered: about 30 MB at that size).
- The selection method rule takes effect for draws opened after it; a draw open when it changes finishes with its
  own method. Switch at a period boundary (after a freeze, before the next ticket).

## Rollout
Not switched on in production by this change. Before an admin sets any draw type to physical: run a full sandbox
ceremony (docs/runbooks/physical-draws.md, "Rehearsal"), grant `draw_official` to at least two people (and
`auditor` to whoever runs the public screen), have the draw rules and the exception outcomes approved by the owner
and, where required, the regulator (the owner approved them on 2026-12-15), and prepare the venue, drum, printer and
evidence storage. Rehearsed end to end on 2026-12-15, locally and on the live sandbox (scripts/rehearse-physical-draw.py).

## Addendum (2026-12-16): the player's ticket and the slip stay apart
The player's ticket (ADR 0059 addendum) now shows its **Raffle Ticket Number**, when it was bought, what it gave each
jackpot, and its four **draw entries**, each with its draw-entry number once given ("Entry no. pending" while a
digital draw's entries are still open; none is invented). Three things stay distinct:
- the **Raffle Ticket Number**: the ticket's own identity; never drawn, never printed on a slip;
- the **draw-entry number**: the ticket's number in one draw (a physical draw's taken at payment, a digital draw's at
  its freeze): this is what a presenter draws and calls;
- the **physical slip**: printed per eligible entry of one physical draw, anonymous as before: no name, phone number,
  payment reference or raffle ticket number.
Nothing in slip printing, manifests, counting, approvals, entry numbering or selection changed.

## Addendum (2026-12-16, later): four different raffle numbers on every ticket
The owner asked that a ticket's four raffle numbers (its draw-entry numbers, now called **raffle numbers** in the
apps) all differ, so that a player can never confuse the number of one draw with another's, while each draw keeps
its own sequence.

**Allocation (`tickets.PlanEntryNos`, in the purchase transaction).** For each physical period of the purchase, in the
fixed order daily, weekly, monthly, quarterly, the purchase makes sure the period's `draws.entry_counters` row exists
(`OpenEntryCounter`) and locks it (`LockEntryCounter`, `SELECT … FOR UPDATE`): concurrent purchases of a period wait
there exactly as they waited on the old upsert, and always in the same order, so they cannot deadlock. Then, ticket by
ticket and draw by draw in that order, a ticket takes its draw's next number; if that number is already one of the
same ticket's earlier numbers it is **skipped** and the next taken. Each counter is then moved once
(`AllocateEntryNos`) to its period's highest number, and the purchase checks that it landed where planned.
- **Scope is unchanged:** a number is unique within its draw type and period (the unique index on
  `ticket_draws (draw_type, period_start, entry_no)` is untouched), so per draw and per re-run. There is no global
  counter: a draw's sequence depends only on its own sales, and on the same tickets' other numbers when they collide.
- **A skipped number is never used.** The counter moves past it, so no later ticket (of this purchase or any other)
  can take it; it is a gap in the draw's sequence, like a refunded ticket's number. Manifests, slips, print batches
  and verifiers already work on the numbers actually held (first, last, count), not on 1..n, so nothing there changed.
  Example: the first ticket ever bought with all four draws physical gets daily 000001, weekly 000002 (weekly 1
  skipped), monthly 000003, quarterly 000004; the next ticket in those periods gets 000002, 000003, 000004, 000005.
  Skips are rare after that: the daily counter restarts every day and the others keep climbing.
- **Unchanged:** a failed or rolled-back purchase takes no number (counter moves and participation rows roll back
  together); an idempotent replay or a repeated M-Pesa credit returns the original tickets and numbers and takes none;
  a refund leaves its numbers unused; nothing is ever renumbered; append-only entries, manifests, hashes, slips,
  reconciliation, two-official controls and selection are as before.
- **Drand draws are outside the guarantee.** A drand draw still numbers its entries 1..n at its freeze (that list is
  what the drand verifier hashes), so a drand number may equal one of the same ticket's physical numbers or another
  drand draw's number. The guarantee is complete when all four draw types are physical. Switching is an admin action
  per draw type and takes effect only for draws that open afterwards (the method is fixed when a draw opens); it is
  an operational step, not part of this change.

**What the presenter calls.** In a draw of one type, only that draw's raffle number: it is the number printed on the
slip, held in the frozen manifest and shown on the player's ticket under that draw's name. The Unique Ticket Number
(ADR 0059), the player, the phone number and the payment reference never appear on a slip.

**Player apps (2026-12-16).** One ticket component (`ticket_stub.dart`) leads with the four raffle numbers, each
under its draw's name (pending, never invented, while a drand draw's entries are open), then the Unique Ticket
Number, the purchase time and price, and, small, the jackpot contributions. The Tickets page no longer shows the
jackpots' balances (they are on the Draws page) or a large confirmation panel. See docs/architecture/player-ticket.md.

Tests: `internal/tickets/entries_test.go` (the plan, including counters that would collide, exhaustion and 20,000
random cases), `internal/tickets/four_numbers_integration_test.go` (rollback, replay, refund, repeated M-Pesa credit,
concurrent buyers), `internal/draws/four_numbers_integration_test.go` (daily and weekly manifests and slips carry
exactly the numbers the tickets show, and no ticket number).

## Addendum (2026-12-17): a number already drawn holds the draw by itself
When the recording official enters a number that has already been drawn in this draw, `Record` still refuses it
(`ErrAlreadyDrawn`, audited as `draws.selection_refused`). It now also raises an `already_selected` exception in the
recording official's name, so the session goes on hold. Nothing more can be recorded until a different official
resolves the exception; the session then waits paused for *Resume*. A second slip with a drawn number means the drum
did not hold the approved batch, or a slip went back in, and the platform no longer relies on the officials noticing.
Release acceptance AT-22 (`docs/release/acceptance-matrix.md`).

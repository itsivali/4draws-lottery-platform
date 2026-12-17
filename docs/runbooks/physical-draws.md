# Runbook: physical draws

Presenter-led draws from printed slips (ADR 0060). **The platform decides who is eligible. The physical draw decides
who wins. The back office verifies and records what happened.** Nobody, and no code, picks, suggests or changes a
winner.

Everything below happens in the back office under **Raffle → Live draw**, on the draw's type tab. Steps marked
**(2)** need two different draw officials: one does it, the other confirms from their own back office.

## People and roles

| Who | Back-office role | Does |
|---|---|---|
| Draw officials (at least two, ideally three) | `draw_official` | Every step below. Never implied by admin; an admin grants it (Staff → Change role). |
| Presenter | none needed | Draws and reads out the slips. Does not touch the back office during the draw. |
| Auditor / public screen | `auditor` | Reads the draw, downloads the manifest, verifies records. Use an auditor account on the venue's display screen. |
| Admin | `admin` | Chooses each draw type's method (drand or physical). Cannot run a draw without `draw_official`. |

## Before the first physical draw (once)
1. Grant `draw_official` to the officials and `auditor` to the display account (Staff page).
2. The draw rules, including how each exception is resolved (below), were approved by the owner on 2026-12-15
   (ADR 0060). Where the licence requires it, submit them to the regulator before the first physical draw. The
   player-facing rules are in the Terms (clause 8).
3. Prepare: an A4 printer under the officials' control, a guillotine or scissors, a transparent lockable drum (or a
   bag) big enough to mix the largest draw's slips, tamper-evident envelopes and seals, a camera recording the
   room, a shredder, and a locked place to keep evidence.
4. Rehearse in sandbox (below).
5. An admin sets the draw type to **physical** (Raffle → "New … draws" → Change), with a reason. It applies to draws
   that **open** afterwards: switch after a freeze, before the next period's first ticket. A draw already open
   finishes with its own method.
   For every ticket to carry four *different* raffle numbers, set all four draw types to physical; each takes effect
   at its own next period (daily the next day, weekly the next Monday, monthly the 1st, quarterly the next quarter).
   Until then a drand draw's number is given at its freeze and may equal one of the ticket's physical numbers.
6. Read the **Four-draw physical readiness** panel at the top of *Live draw* (ADR 0062). It reads the draws as they are
   stored, not the rules. Each card shows the draw a ticket bought now enters, its persisted method, whether its numbers
   are taken at purchase or at freeze, and its counter. **Ready** means every ticket sold now gets four different
   numbers. **Transition** shows the date from which this holds. **Inconsistent** means stop selling, keep the database
   as it is and open an incident (`docs/runbooks/incidents.md`): never "fix" a number by hand. A method change shows,
   before it is saved, which current draw keeps its method and which period first takes the new one.
7. Once the panel says **Ready**, an admin sets the **numbering policy** to *Four different numbers* (`four_distinct`),
   with a reason. From then on a purchase whose four draws are not all physical is refused before any money moves
   (`four-draw-physical-not-ready`). *Mixed* (`mixed_sandbox`) exists only for sandbox practice: live mode refuses it
   and always applies `four_distinct`. Tickets already sold are never renumbered; a mixed ticket stays mixed and its
   digital numbers appear at their freeze.

## The procedure

### Entries
1. **Sales close** at midnight Nairobi after the period's last day. Tickets paid from then on enter the next period.
2. **Entries freeze** a few minutes later (the worker, or *Close the draw* on the Raffle page's drand view is not
   used for physical draws: the freeze is automatic). Each paid ticket keeps the entry number (the player's
   "raffle number" for this draw) it was given at payment; refunded tickets leave gaps, and so do numbers skipped so
   that one ticket's raffle numbers all differ (ADR 0060 addendum 2026-12-16): a gap is never an error. The manifest's SHA-256 is recorded.
3. **Verify the manifest**: *Preparation → Official manifest → Recompute and verify*. The server rebuilds it from the
   stored entries and compares. If it reports **DID NOT MATCH**, stop: do not print; call the engineers (incident).
   Optionally *Download* the manifest file and keep it with the draw's evidence (it names player ids: keep it private).

### Slips
4. **Generate the slip PDF**: *Print batches → Generate the slip PDF*, 8, 10 or 12 a page (8 gives the largest
   numbers). The server checks the PDF holds every entry once before offering it.
5. **Download it once** and **print it once**, single-sided, A4, at 100% (no "fit to page"), on the officials'
   printer. Do not save copies elsewhere. Then *Record printing* with the number of slips that came out.
   After this the PDF cannot be downloaded again: a reprint is a replacement batch (step 8).
6. **Cut** along the dashed lines only. Grey cells marked UNUSED are not slips.
7. **Count (2)**: two officials count the slips against the entry register (*Entry register* tab, or the manifest
   download): exactly the expected number, each number once, none damaged. *Record the count*. If it does not
   reconcile, say why in the note; a recount may settle it.
8. **Damaged, missing, misprinted or extra slips** are never fixed by hand (no handwritten slips, no single reprints):
   *Revoke* the batch (2), generate a replacement, print and count it again. Put every slip of the revoked batch,
   and offcuts, in an envelope; destroy them (shred) before a second official; *Record destruction*, then the second
   official *Witnesses the destruction*. The draw cannot be authorised while any batch of the period is not destroyed.
9. **Approve the batch (2)**: an official who did not count it approves it. It is now the only batch allowed in the drum.

### The drum
10. **Prepare the drum** on camera: show it empty; fold every slip the same way (in half, then in half again, number
    inside); place them all in the drum; seal or lock it; mix thoroughly. *Record preparation*: location, the drum's
    identifier, the number of slips (it must equal the batch's), and a note (seal numbers, camera, observers).
11. **Witness (2)**: a second official confirms they saw it: *Witness the preparation*.
12. **Authorise (2)**: when the checklist is complete, each of two officials *Authorises* from their own back office.
    The authorisation commits to the manifest, the batch and its PDF hash.

### The ceremony
13. Open **the draw room** (*Open the draw room*), full screen, on the officials' laptop. Open **the public display**
    (*Public display*) on the venue screen, signed in as the auditor account. *Start the draw*.
14. For each prize, in order (first prize first):
    - The presenter mixes, draws **one** slip in view of the camera, unfolds it, shows it to the camera and reads the
      number aloud, digit by digit, leading zeros included ("zero zero one two four seven").
    - **Official A** types it in *Number announced for prize N* and submits. The server checks it against the frozen
      manifest. If it is refused (not an entry of this draw, already drawn), the screen says so: go to Exceptions.
    - **Official B** reads the slip themselves and types the number in *Confirm the number on the slip*. It must
      match. If A mistyped, B *Rejects this record* ("A typed 001274; slip says 001247") and A records it again.
    - The confirmed number appears on the public display. The presenter puts the slip in the evidence envelope.
    - If the screen says **set aside** (the slip's player already holds a prize in this draw: one prize per player
      per draw), B confirms it the same way; the slip goes in the envelope and the presenter draws again for the
      same prize.
15. **Pause** (with a reason) for anything that interrupts the ceremony; *Resume* to go on. Nothing can be recorded
    or confirmed while paused.
16. When every prize is confirmed, *Complete the draw*. The results and the certificate are written; nothing is
    public yet.

### Afterwards
17. **Approve (2)**: two officials review the results (*Results* tab) and *Approve results*. The prizes become owed to
    the winners, the company takes its share, the results and the certificate are published, and winners are
    notified (ADR 0042). Payouts follow the usual controls (docs/runbooks/payouts.md): approval never pays anyone.
18. **Verify**: an official or auditor runs *Verify records*. Every check must pass. Anyone can verify the published
    certificate: `go run ./tools/verifier draw -certificate cert.json -hash <hash> [-manifest manifest.txt] [-pdf batch.pdf]`.
19. **Seal the evidence**: the drawn slips (and set-aside slips), the remaining slips (in their own envelope, still
    folded), the recording, the manifest file and the PDF hash. Label with the draw reference. Keep for at least the
    licence's retention period (assume 7 years until counsel says otherwise).
20. Destroy the remaining slips only when the retention period ends, before two witnesses.

## Exceptions
Raise one in the draw room (*Raise an exception*) for anything that is not a clean draw of a valid slip. The draw is
held at once: **keep the slip, do not draw another**. Record what happened, who was present and where the evidence is
kept. A different official resolves it with one of:

| Case | Resolution (draw rules approved by the owner, 2026-12-15) |
|---|---|
| Illegible or damaged number, no matching entry, slip of another draw, misprinted | *Selection invalidated* (if a record was made) or *Repeat the selection*: the slip goes in the evidence envelope; draw again for the same prize. |
| A number already drawn, or two slips with the same number | The platform raises this one itself when the recording official enters a number already drawn (*already selected*, since 2026-12-17): the draw is held and nothing more can be recorded. *Hold the draw*, inspect the remaining slips on camera; if a duplicate is confirmed, *Cancel the draw*: the batch was not what was approved. If the drawn slip was simply put back in the drum, *Repeat the selection* and then *Resume*. |
| Slip appears tampered with, drum seal broken, a slip seen leaving the drum | *Hold the draw*, investigate; usually *Cancel the draw*. |
| A typo by the recording official | Not an exception: the second official rejects the record. |
| The pending record was in fact right | *Selection accepted*; it still needs its confirmation. |

After *Cancel the draw* the draw is voided and re-run as a new draw of the same period: the same entry numbers, a new
manifest and reference (…-R1), a new batch to print. The old batch must be revoked and destroyed (step 8) before the
re-run can be authorised. Once no exception is open, *Lift the hold* (paused), then *Resume*.

Before the ceremony starts, a draw can be cancelled by two officials (*Cancel the draw* on the Preparation tab).

## When the ceremony cannot go ahead: the digital fallback (ADR 0061)
Every physical draw frozen from v1.8 seals a company seed and fixes a drand round 24 hours after its freeze (shown as
"until" on the *Digital fallback* card of the draw's panel). Before that moment, and only while the draw is still
**closed** (not authorised, so no slip drawn):
1. One draw official presses *Fall back to the digital pick* and gives the reason (venue lost, officials or equipment
   unavailable).
2. A second, different draw official confirms it, with their reason. The draw is now signed; it cannot be drawn from
   the drum, cancelled or fall back again.
3. At the round the server draws it from the manifest (or press *Reveal the winning tickets* on the Live draw page once
   the round is out), exactly as a digital draw: the same raffle numbers, the seed sealed at the freeze.
4. Two officials approve it on the Live draw page; only then are its results public.
5. Revoke and destroy any printed slips (Print batches) as usual.
If nobody falls it back before the round, it stays a physical draw and waits for its ceremony. A draw frozen before
v1.8 has no sealed seed and cannot fall back: cancel and re-run it instead (*Cancel the draw*).

## Rehearsal (sandbox)
The full four-draw procedure, the venue checklist and the sign-off records are in `docs/release/four-draw-rehearsal.md`.
In short: on the sandbox deployment, with practice money: set the daily method to physical, buy a few tickets from test
accounts, use *Draw now (sandbox)* or wait for the cut-off, and run every step above with real paper (slips and the
display say **SANDBOX PRACTICE - NOT VALID**). Include one exception, one rejected typo and one set-aside slip.
Sandbox draws never move real money and never appear in production.

## Disputes and incidents
- A player who says a number was misread: the recording, the drawn slip in its envelope, the selection's recorded and
  confirming officials and times (*Results → Slips drawn*, *Evidence*), and the certificate settle it. A published
  result is never edited; a proven error is a complaint (docs/runbooks/incidents.md) and a decision by the owner with
  the regulator.
- *Verify records* or the daily reconciliation reports a mismatch (`physical_records` in the reconciliation): stop
  approving and paying the draw, keep all evidence, open an incident.
- A download refused with "batch-integrity": the PDF no longer matches what was recorded: do not print; incident.

## Reference
- Statuses: `open` (sales) → `frozen` (manifest) → `signed` (authorised) → `conducted` (drawn, awaiting approval) →
  `approved` (published) → `paid`; `voided` with a re-run. Session: preparing → ready → live ⇄ paused, on hold →
  completed.
- API: `/v1/staff/physical/...` (api/openapi.yaml). Audit actions: `draws.method_set`, `draws.manifest_*`,
  `draws.batch_*`, `draws.session_*`, `draws.physical_authorised`, `draws.selection_*`, `draws.exception_*`,
  `draws.physical_completed`, `draws.physical_approved`, `draws.physical_cancel*`.
- Design: docs/adr/0060-presenter-led-physical-draws.md.

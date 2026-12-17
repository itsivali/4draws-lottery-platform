# Four-draw rehearsals: sandbox, then venue

The automated acceptance run (`make acceptance`, `docs/release/acceptance-matrix.md`) proves the software and its
records. It cannot prove that people, paper, a printer and a drum work. Two rehearsals do that. They are separate
milestones, and each is recorded only when it has actually happened.

1. **Sandbox rehearsal**: the real back office and app on the sandbox deployment, test accounts, practice money,
   real paper. Everything printed says **SANDBOX PRACTICE - NOT VALID**.
2. **Venue rehearsal**: the appointed officials, the real printer, paper, drum, seals and camera, at the venue.

Neither is a real draw. Neither is ever presented as one.

---

## Part 1. Sandbox rehearsal procedure

**Who:** two draw officials (A records, B confirms), an auditor (watches, verifies at the end), an admin (method and
policy), a presenter, and two or three test players on phones (the app) or browsers (the web app).

**Before the day.** At least one full period ahead, an admin sets all four draw types to **physical**:
*Live draw → New … draws → Change*, with a reason. Then wait until the **Four-draw physical readiness** panel says
**Ready**: every current draw is persisted as physical, not just the rules. Then set the numbering policy to
**Four different numbers** (`four_distinct`). Sales are refused while the panel is not Ready under that policy; the
`numbering.sales_refused` alert says so.

**The cycle.** Daily closes first; Weekly on Monday; Monthly and Quarterly together on the first day of a quarter. In
the sandbox, *Draw now (sandbox)* closes the daily draw early; the others wait for their period ends.

| # | Step | Who | Check and record |
|---|---|---|---|
| 1 | Confirm the four draws are physical and persisted | admin | readiness **Ready**; screenshot with its timestamp |
| 2 | Test players buy several tickets each (wallet and M-Pesa sandbox) | players | each ticket shows four different raffle numbers and "Four different raffle numbers, all given when you bought the ticket" |
| 3 | Record every ticket's Unique Ticket Number and four numbers | auditor | a table, kept with the evidence |
| 4 | Daily freezes; officials open *Preparation* | A | the manifest's entry count equals the tickets sold |
| 5 | *Recompute and verify* the manifest | A | **verified**; download the manifest file; note its SHA-256 |
| 6 | Generate the slip PDF, print it, count it | A, B | slip count equals the manifest; the slips match the auditor's table for this draw; no ticket number or name on any slip |
| 7 | Introduce one counting mistake on purpose, then recount | A, B | the batch shows a discrepancy and cannot be approved until the recount reconciles (`physical.batch_discrepancy` alert raised, then cleared) |
| 8 | Approve the batch; prepare and seal the drum; witness | B, A | approval and witness by different officials |
| 9 | Two authorisations; start the session | A, B | the second authorisation is refused if the same official tries twice |
| 10 | Presenter draws slips; A records, B confirms each | all | each confirmed number is on the manifest |
| 11 | Exercise: a typo rejected by B; a number not on the manifest; a slip of a player who already won (set aside) | A, B | each handled as the runbook says |
| 12 | Exercise: announce a number already drawn | A | the draw is **held** by an automatic exception; B resolves it; *Resume* |
| 13 | Complete; two officials approve the results | A, B | the results become public only now |
| 14 | Verify | auditor | *Verify records* all green; `go run ./tools/verifier draw -certificate … -hash … -manifest … -pdf …` says ok; the public 4draws-fairness verifier says the same |
| 15 | Prizes paid (sandbox B2C) and reconciled | admin, auditor | the winners see the prize on the ticket; the draw becomes *paid*; the next reconciliations pass |
| 16 | Repeat 4–15 for Weekly, Monthly and Quarterly | all | the same records for each |
| 17 | Separately: a fallback rehearsal on one frozen draw | A, B | two officials fall it back with reasons before the round; it is drawn digitally from the same manifest; the verifier checks it with `-manifest` |
| 18 | Revoke and destroy the printed batches of a cancelled or fallen-back draw | A, B | revocation and witnessed destruction recorded |
| 19 | Seal the evidence package | auditor | the list below |

**Evidence package (per draw):**
- the readiness screenshot;
- the auditor's ticket table;
- the manifest file and its hash;
- the PDF hash;
- the count sheets;
- the drum seal numbers;
- the session record;
- the certificate and its hash;
- the verifier output;
- the reconciliation runs;
- the camera recording reference.

Keep them under the draw reference (for example `DLY-20270104`).

### Sandbox rehearsal record

Fill this in only after the rehearsal has happened.

| Field | Value |
|---|---|
| Date(s) | |
| Release | |
| Officials (A, B), auditor, admin, presenter | |
| Draw references (Daily, Weekly, Monthly, Quarterly) | |
| Tickets sold / players | |
| Manifest hashes | |
| Certificate hashes | |
| Exceptions exercised | |
| Fallback rehearsed on | |
| Problems found, and the issue or PR for each | |
| Result | **pending** |

---

## Part 2. Venue rehearsal

The first venue rehearsal uses the people and equipment of a real draw. It is pending until the owner confirms it took
place and the record below is filled in.

**Checklist (all must be ready before the day):**

| Item | Requirement | Ready |
|---|---|---|
| Officials | two people, each with their own back-office account, roles `staff` and `draw_official`, two-step sign-in, separately authorised | ☐ |
| Auditor | an account with role `auditor`; present or watching the stream | ☐ |
| Presenter | briefed on the procedure: draw one slip, read it aloud digit by digit, show it to the camera | ☐ |
| Printer | under the officials' control; test-printed; settings recorded (A4, 100%, no scaling) | ☐ |
| Paper and slips | tested paper; slip size and folding agreed; a guillotine or scissors | ☐ |
| Drum | transparent, lockable, big enough for the largest draw's slips (or an approved bag) | ☐ |
| Tamper-evident envelopes and seals | numbered; numbers recorded at preparation | ☐ |
| Camera | records the preparation table, the drum and every slip drawn; recording kept | ☐ |
| Evidence store | locked; access list | ☐ |
| Counting | two officials count independently; a count sheet each | ☐ |
| Discrepancy handling | the runbook's Exceptions table at hand; who decides a cancellation | ☐ |
| Backup equipment | a second printer or printed spare batch procedure; spare seals; a second camera | ☐ |
| Incident escalation | who to call; the operating-mode stop; `docs/runbooks/incidents.md` | ☐ |
| Network | the back office reachable at the venue (mobile data backup) | ☐ |

**On the day:** follow `docs/runbooks/physical-draws.md` from *The procedure* to *Afterwards* for at least one draw type,
including one exception, one rejected typo and the verification.

### Venue rehearsal sign-off

Fill this in only after the rehearsal has happened.

| Field | Value |
|---|---|
| Date and venue | |
| Release | |
| Official A (name, role) | |
| Official B (name, role) | |
| Auditor | |
| Presenter | |
| Draw reference(s) rehearsed | |
| Printer, paper and slip settings | |
| Seal numbers | |
| Recording reference | |
| Certificate hash(es) and verifier result | |
| Discrepancies and how they were resolved | |
| Changes needed before the first real draw | |
| Signed off by (owner) and date | **pending** |

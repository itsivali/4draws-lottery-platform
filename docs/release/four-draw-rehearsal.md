# Four-draw rehearsals: sandbox, then venue

The automated acceptance run (`make acceptance`, `docs/release/acceptance-matrix.md`) proves the software and its
records. It cannot prove that people, paper, a printer and a drum work. Two rehearsals do that. They are separate
milestones, and each is recorded only when it has actually happened.

1. **Sandbox rehearsal**: the real back office and app on the sandbox deployment, test accounts, practice money,
   real paper. Everything printed says **SANDBOX PRACTICE - NOT VALID**.
2. **Venue rehearsal**: the appointed officials, the real printer, paper, drum, seals and camera, at the venue.

Neither is a real draw. Neither is ever presented as one.

## Software rehearsal of the four-draw cycle (2026-12-17, v1.12.1)

This is **not** the sandbox rehearsal of part 1 (people, paper, the live sandbox) and **not** a venue rehearsal. It is
the platform's own code taking all four draws through one cycle against a real PostgreSQL, on a test clock, so that the
Monthly and Quarterly draws can close the same day:

`make acceptance ACCEPTANCE_EVIDENCE=acceptance-evidence/2026-12-17-v1.12.1`

The results:
- 9 tickets for 4 players, each with four different numbers.
- Every step of part 1's procedure that software can perform, including:
  - the refusals (a number not in the draw, a confirmation by the recording official or of another number, a
    duplicate print, a number drawn twice holding the draw, second signatures by the same official);
  - publication by two officials;
  - prizes paid through the M-Pesa B2C mock;
  - reconciliation.
- Each published certificate, manifest and slip PDF was then checked by the **public** verifier, built from
  `itsivali/4draws-fairness` main: all four ok.

| Draw | Period | Entries | Manifest SHA-256 | Slip PDF SHA-256 | Certificate SHA-256 | Winning numbers | Prizes | Refusals checked |
|---|---|---|---|---|---|---|---|---|
| DLY-20261214 | 2026-12-14 – 2026-12-14 | 9 | `b3f4c21c4761d3b7…` | `b337e32ec53ef453…` | `ec1188c11651b39c…` | 000001, 000004, 000005 | 3 paid | 9 |
| WKY-20261214 | 2026-12-14 – 2026-12-20 | 9 | `5f30cb6b41c2ecbe…` | `03d82344762cace2…` | `891222e234260873…` | 000002, 000005, 000006 | 3 paid | 9 |
| MTH-202612 | 2026-12-01 – 2026-12-31 | 9 | `a84af7477e040007…` | `07c7453eec4b7b6f…` | `5118cc9a238436d9…` | 000003, 000006, 000007 | 3 paid | 9 |
| QTR-2026Q4 | 2026-10-01 – 2026-12-31 | 9 | `256be89131be86fa…` | `370ffc0c3199fe82…` | `d7d0d8c91cd61c7b…` | 000004, 000007, 000008 | 3 paid | 9 |

`summary.json` SHA-256: `adee330e4eaeec23d13ddbe0d769d87a8ef27d987532260f9328fdd73d2d240e`. The evidence folder (certificates, manifests,
PDFs, both verifiers' output) is kept by the operator. It is not committed: the manifests name test player ids.

Result: **passed** (software). The live sandbox and venue rehearsals below are still to do.

**The live sandbox (2026-12-17, 19:36 EAT).** On the owner's instruction an administrator set the numbering policy to
**four different numbers** (audited, `draws.numbering_set`). The readiness panel then read *Transition in progress*:
all four draws a ticket enters were still digital, because the 17 December daily draw had opened before the rule
change. Sandbox ticket sales are therefore refused until 00:00 Nairobi on 1 January 2027, and no physical draw can
have entries before then.

**Later on 2026-12-17** the owner had the policy set back to `mixed_sandbox` for testing, so sandbox sales are open
again (digital draws included, no four-number promise). **The live rehearsal (part 1) has no date: it runs on the
owner's go-ahead.** On the day chosen:
1. An admin sets the numbering policy to `four_distinct` and checks the readiness panel says **Ready** (see *Before
   the day* below; all four draw types are already set to physical).
2. Buy tickets.
3. Close that day's physical daily draw with *Draw now (sandbox)* and run it with two signed-in officials.
4. Weekly closes the next Monday, Monthly on the first of the next month, Quarterly on the first day of the next quarter.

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

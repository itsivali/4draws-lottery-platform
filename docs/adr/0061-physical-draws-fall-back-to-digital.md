# 0061. A physical draw can fall back to the digital pick

Status: accepted, with the owner's decisions of 2026-12-16 (below)
Date: 2026-12-16

## Context
Since ADR 0060 a draw type is either digital (the server picks the winners from a sealed company seed and a public
drand round, ADR 0043) or physical (a presenter draws printed slips in front of two officials). On 2026-12-16 the owner
switched all four draw types to physical and asked to keep the digital draw as a fallback for a live draw. A physical
draw had no seed and no round, so if its ceremony could not happen (no venue, officials or equipment) it could only
wait or be cancelled and re-run, holding its jackpot reservation and leaving its players without a result.

Owner's decisions (2026-12-16):
- The fallback is **triggered by two officials**: one asks, a second confirms, each with a reason. It is never automatic.
- It must be decided **within 24 hours of the freeze**: the fallback's drand round is 24 hours after it.

## Decision

### The fallback is committed at the freeze
`freezePhysical` now also draws a 32-byte company seed, stores it encrypted (`seed_enc`), publishes its SHA-256
(`seed_commit`) and fixes `beacon_round` = the first quicknet round at or after the freeze + `FallbackWindow` (24 h),
exactly as a digital draw's freeze does (`sealSeed`, shared). Nobody, the officials included, knows the seed or the
round's randomness when the fallback is decided. A physical draw frozen before this change has none of the three and can
never fall back (`ErrNoFallback`); the constraint `draws_physical_seed` (migration 00076) requires all three or none.

### Two officials decide, only before anything is drawn
`draws.Fallback` (`POST /v1/staff/physical/draws/{id}/fallback`, role `draw_official` only, never implied by admin):
- each call records a `fallback` sign-off (new step in `draw_signoffs`, unique per official) whose attestation commits
  to the draw's fixed facts and the official's reason, and an audit record (`draws.fallback_requested`/`_confirmed`);
- allowed only while the draw is **frozen**: before it is authorised, so before its session can go live and before any
  slip is drawn (`ErrState` afterwards), and only **before the round** (`ErrTooLate`);
- the second different official's call sets `fallback_at` and `fallback_reason` (the confirming official's) and moves the
  draw to `signed`: the two decisions stand for the two signatures. The transition trigger allows `fallback_at` to be
  set only then, once, and never changed; `seed_commit` can no longer change once a draw is frozen.

Whichever completes first wins: if the draw is authorised while a fallback is only asked, the fallback can no longer be
confirmed; once it fell back, every physical step (`lockPhysical`) refuses with `ErrFellBack`, including cancellation,
print batches, preparation and authorisation. Printed slips of a fallen-back draw are still revoked and destroyed
under the ADR 0060 procedure.

### It is then drawn exactly as a digital draw
- The scheduler conducts a fallen-back draw when its round is out (`drawnDigitally`); "Reveal" on the Live draw page
  does the same on demand.
- `certify` picks from the draw's entries **in entry-number order**, with `entry_list_hash` = the frozen manifest's
  SHA-256 (format pm1, ADR 0060), the same `Key` and `Pick` as ADR 0043, one prize per player. A manifest's numbers
  have gaps (refunds, numbers skipped so one ticket's four differ), so each certified prize carries its picked
  `position` and the `entry_no` at that position, the raffle number on the ticket and slip. The certificate has a
  `fallback` record (when, why, manifest format) and `FallbackAlgorithm`.
- It is approved by two officials with the digital step (`POST /v1/staff/draws/{id}/approve`; any staff role, as for a
  digital draw); `ApprovePhysical` refuses it. As for any physical draw, its results and certificate are public only
  once approved.
- `VerifyPhysical` states `FallbackStatement` and checks: the manifest recomputes; two different officials decided;
  before the round; the certificate's entry list is the manifest; no slip was ever recorded. Reconciliation checks it
  like a digital draw (seed against commitment, beacon, figures, winners recomputed and mapped to entry numbers).
- `tools/verifier` recognises the `fallback` record: it replays the picks by position and, given the manifest file
  (`-manifest`), checks its hash and that each prize names the entry at its position (golden fixture
  `internal/draws/testdata/fallback_certificate.json` with `fallback_manifest.txt`).

### What players and staff see
- Draw JSON: `fallback_at`, `fallback_reason`, and for a frozen physical draw `fallback_by` (the last moment). A
  physical draw now also shows a `seed_commit` and `drand_round_at`: they are the fallback's, unused unless it falls back.
- Ticket participations: `fell_back`. The app says "To be drawn digitally" / "Drawn digitally instead: the live draw
  could not go ahead"; the raffle numbers are unchanged.
- Back office: the physical draw's panel has a "Digital fallback" card (deadline, who asked, ask/confirm with a
  reason); a fallen-back draw is finished on the Live draw page with the digital steps (reveal, approve).

## Consequences
- A live draw can always be completed within a day of its freeze without anyone choosing or seeing the winners.
- Two officials, not the platform, decide that a draw is not drawn live; nothing falls back by itself. If nobody acts
  before the round, the draw stays physical and waits for its ceremony as before.
- The 4draws-fairness repository's verifier needs the same change before the first fallback is published.
- Migration 00076 is reversible only while no physical draw carries a seed.

Tests: `internal/draws/fallback_integration_test.go` (the whole path, refusals, timing, authorisation, digital
draws), `golden_fallback_test.go`, `tools/verifier` fallback tests, API role test (`TestPhysicalAPI_OnlyDrawOfficials…`).

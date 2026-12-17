# Release acceptance matrix: four-draw physical raffle

The minimum release-acceptance scenarios (AT-01 to AT-36) and the automated test that proves each one. Every test
named here runs in CI. Integration tests need Docker; `docs/testing.md` has the commands. The full cycle is
`make acceptance` (`TestAcceptance_FourDrawPhysicalCycle`), which writes an evidence package.

Status:
- **automated**: a test asserts exactly this.
- **partial**: a test covers part of it; the gap is named.
- **differs**: the platform behaves differently from the scenario's wording, for a reason given.
- **manual**: it needs a person or a document review.

Updated 2026-12-17. Paths are under `internal/` unless they start with `tools/` or `apps/`.

| ID | Scenario | Status | Proof |
|---|---|---|---|
| AT-01 | Four physical draws: four distinct numbers on every ticket | automated | `tickets/four_numbers_integration_test.go` TestFourNumbers_EveryTicketHoldsFourDifferentNumbersOneInEachDraw; `draws/acceptance_integration_test.go` |
| AT-02 | All physical, multiple tickets: sequential per-draw allocation, no duplicates | automated | same; `tickets/entries_test.go` TestPlanEntryNos_Properties |
| AT-03 | Mixed physical and digital: no false four-distinct guarantee | automated | `tickets/numbering_integration_test.go` (digital participation has no number before its freeze; purchase records `mixed_sandbox`); `draws/numbering_integration_test.go` (readiness `guaranteed: false`); `apps/backoffice/src/readiness.test.tsx` |
| AT-04 | Live-mode mixed draw attempt: purchase rejected | automated | TestNumberingPolicy_LiveIsAlwaysFourDistinct (live is always four_distinct and refuses mixed_sandbox) together with TestReadiness_ReadsThePersistedDrawsThroughTheCutover and TestNumbering_FourDistinctRefusesMixedSalesAndKeepsWhatWasSold (four_distinct refuses a mixed purchase, no money taken) |
| AT-05 | Method changed after a period opened: existing draw unchanged | automated | `draws/physical_integration_test.go` TestPhysical_MethodIsFixedWhenTheDrawOpens; TestReadiness_ReadsThePersistedDrawsThroughTheCutover |
| AT-06 | Daily closure: manifest and PDF match tickets | automated | TestPhysical_EachDrawsSlipsCarryThatDrawsNumbersFromTheTickets; TestAcceptance_FourDrawPhysicalCycle |
| AT-07 | Weekly closure | automated | same |
| AT-08 | Monthly closure | automated | same |
| AT-09 | Quarterly closure | automated | same |
| AT-10 | Calendar rollover: correct new periods | automated | `draws/draws_test.go` TestPeriod_CalendarBoundariesFromUTC (day end, Sunday→Monday, month end, Dec→Jan, Q4→Q1, leap February, UTC→Nairobi); TestDraw_PeriodsAreSharedCalendarPeriodsInNairobi; the acceptance run crosses Sunday→Monday and the year end |
| AT-11 | Concurrent purchases: no duplicate allocation | automated | TestFourNumbers_ConcurrentPurchasesNeverShareANumber; TestPhysical_EntryNumbersUnderConcurrentPurchasesAndRefunds; TestBuy_ConcurrentRetriesOfOnePurchaseChargeOnce |
| AT-12 | Failed purchase: counters and money roll back | automated | TestFourNumbers_EveryTicketHoldsFourDifferentNumbersOneInEachDraw (a purchase failing after the counters moved leaves them as they were); TestNumbering_FourDistinctRefusesMixedSalesAndKeepsWhatWasSold (balance unchanged) |
| AT-13 | Repeated idempotent purchase: original numbers returned | automated | TestBuy_IssuesNumberedTicketsAndAReplayChargesNothing; TestNumbering_FourDistinctRefusesMixedSalesAndKeepsWhatWasSold (replay after a policy change) |
| AT-14 | Repeated M-Pesa callback: no extra purchases | automated | TestFourNumbers_ARepeatedMpesaCreditBuysOnceAndKeepsItsNumbers; TestC2B_DuplicateConfirmationsCreditOnce; TestAPI_STKCallbackRefusesWhatCannotBeTrustedAndAcknowledgesReplays |
| AT-15 | Refunded ticket: numbers never reused | automated | TestPhysical_EntryNumbersUnderConcurrentPurchasesAndRefunds; TestDraw_ARefundedTicketIsNotEnteredAndFrozenTicketsCannotBeRefunded |
| AT-16 | Manifest modified: verification fails | automated | TestPhysical_TamperedRecordsAreDetected; the acceptance run (the public verifier gives MISMATCH on a changed manifest) |
| AT-17 | PDF modified: batch integrity fails | automated | TestPhysical_TamperedRecordsAreDetected; the acceptance run (MISMATCH on one changed byte) |
| AT-18 | Duplicate printed slip: printing or authorisation blocked | automated | the acceptance run: a duplicate slip found at the two-official count is a discrepancy (a note is required) and the batch cannot be approved until a recount reconciles; a second active batch is refused (ErrBatchInUse); replacements need revocation and witnessed destruction (TestPhysical_ReplacementBatchNeedsRevocationAndWitnessedDestruction); a drum count other than the manifest's blocks authorisation (ErrSlipCount). Spotting the duplicate on paper is the officials' count |
| AT-19 | Unauthorised official: rejected | automated | `api/staff_physical_integration_test.go` TestPhysicalAPI_OnlyDrawOfficialsRunTheDrawAndNobodyIsImplied |
| AT-20 | Same official dual approval: rejected | automated | the acceptance run (batch approval, authorisation, publication, confirmation); TestPhysical_ConcurrentOfficialsCannotDoubleRecordOrConfirm |
| AT-21 | Invalid physical selection: rejected | automated | the acceptance run (number not in the draw, confirmation of a different number) |
| AT-22 | Duplicate physical selection: draw held, exception raised | automated | since 2026-12-17 a number already drawn is refused **and** raises an `already_selected` exception that holds the session; nothing can be recorded until a different official resolves it (the acceptance run, for each draw type; TestPhysical_FullCeremonyFromPaymentToPublishedResult) |
| AT-23 | Physical exception: independent resolution enforced | automated | TestPhysical_ExceptionOutcomesAndHolds |
| AT-24 | Physical fallback: same entries and manifest | automated | TestFallback_TwoOfficialsHaveAPhysicalDrawDrawnDigitally; `tools/verifier` TestDraw_VerifiesAFallenBackPhysicalDrawWithItsManifest (real drand rounds) |
| AT-25 | Fallback after deadline: rejected | automated | TestFallback_OnlyBeforeTheRoundAndBeforeAuthorisation |
| AT-26 | Fallback after physical authorisation: rejected | automated | same |
| AT-27 | Two-official publication | automated | the acceptance run; TestPhysical_FullCeremonyFromPaymentToPublishedResult |
| AT-28 | Certificate verification | automated | the acceptance run (`VerifyPhysical` OK and published, for each draw type) |
| AT-29 | Public verifier agrees | automated | the acceptance run runs `tools/verifier` on each published certificate, manifest and PDF. The public `4draws-fairness` verifier carries the same code and fixtures (4draws-fairness #2, 2026-12-17); `scripts/check-fairness-verifier.sh` compares them nightly and fails on any difference |
| AT-30 | Financial reconciliation | automated | the acceptance run pays every prize through M-Pesa B2C (Daraja's mock) after approval. No payout exists before approval, and a second payout run pays nothing. What is owed to the winners comes to 0, each draw becomes `paid`, and the draws and payout reconciliations both pass. Tax withholding and failed or retried payouts have their own tests in `payouts` (TestPrizes_*) |
| AT-31 | A player cannot read another player's ticket | automated | TestAPI_PlayersCannotSeeOrChangeEachOthersData; TestAPI_TicketsAreThePlayersOwnAndTheWheelIsGone |
| AT-32 | Slip privacy: no PII or ticket number | automated | the acceptance run and TestPhysical_EachDrawsSlips… (no ticket number, no phone number on any slip; certificates name no phone number) |
| AT-33 | Counter exhaustion: safe failure | automated | TestNumbering_AnExhaustedPeriodRefusesThePurchaseWhole (no ticket, money or counter moved in any period; the last number still sells; `503 entry-numbers-exhausted`, not a server error); TestPlanEntryNos_Exhausted |
| AT-34 | Historical tickets remain readable | automated | TestNumbering_FourDistinctRefusesMixedSalesAndKeepsWhatWasSold (mixed tickets read back unchanged); TestDecodeNumber_ReadsWhenANumberWasIssued; migration 00077 does not touch existing rows |
| AT-35 | Readiness API reads persisted draws | automated | TestReadiness_ReadsThePersistedDrawsThroughTheCutover; TestPhysicalAPI_ReadinessAndTheNumberingPolicy |
| AT-36 | Documentation agrees with implementation | manual, reviewed 2026-12-17 | `docs/STATUS.md`, `docs/release/readiness.md` (readiness by track), `docs/release/implementation-roadmap.md`, `docs/compliance/gap-report.md`, `docs/runbooks/physical-draws.md`, this matrix |

## Gaps

None in the software matrix as of 2026-12-17. What remains is outside it:
- Rehearsals are not software tests. A recorded sandbox rehearsal of all four draws, then a venue rehearsal with the
  appointed officials and equipment, are separate milestones (`docs/runbooks/physical-draws.md`,
  `docs/release/readiness.md`).
- External: licence, production Daraja, Kenya hosting, RNG and draw-procedure certification, counsel's review.

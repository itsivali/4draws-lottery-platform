# Compliance gap report (2026-12-07, physical draws updated 2026-12-17)

Where the platform stands against the requirements in the compliance register (back office *Compliance register*,
seeded from `docs/compliance/requirements-matrix.md`). **Not legal advice:** every row needs counsel before it drives
a decision, as the matrix says. The register is the live state; this report is a summary at the end of the ticket
raffle programme.

## Built since the register was researched: update its rows

The controls exist; an admin should record them in the register (status, owner, evidence), since the register is the
operator's record and was not changed by code:

| Requirement | Control | Evidence |
|---|---|---|
| GCA-08 player tools | deposit, spending (ADR 0045) and loss limits, reality checks (ADR 0046), daily play-time limits counted from server-side activity (ADR 0064), time-outs, self-exclusion | `internal/rg` tests; app *Play safely*. Counsel: does daily active time satisfy reg 84's "session limit"? |
| GCA-13 tamper-evident audit log | HMAC chain, verified daily (ADR 0048) | `internal/audit/chain_integration_test.go`; *Activity log → Tamper check* |
| GCA-21 complaints records | complaints with deadlines and outcomes (ADR 0050) | `internal/complaints` tests; back office *Complaints* |
| GCA-11 regulator access (part) | the regulator boundary and its reports (ADR 0051) | `internal/regulator` tests; *Regulator reports* |
| Staff security (no row) | two-step sign-in for every staff session (ADR 0047) | `staff_twostep_integration_test.go` |

## Physical draws (since 2026-12-15)

| Requirement | Control | Evidence |
|---|---|---|
| GCA-14 draw integrity (physical) | presenter-led draws, two-official controls, hashed manifests and slip PDFs, physical certificates verified by the public verifier; a duplicate selection holds the draw | ADR 0060–0062; `make acceptance`; `docs/release/acceptance-matrix.md` |
| GCA-14 RNG (fallback) | a physical draw that cannot go ahead is drawn from a sealed seed and drand, publicly verifiable | ADR 0061; 4draws-fairness PROTOCOL.md 3.6 |

RNG and draw-procedure certification by an accredited laboratory, and the regulator's view of the physical draw
rules, remain external.

## Blocked on the regulator or a third party

| Requirement | What is missing | Ready on our side |
|---|---|---|
| GCA-01, GCA-03 licence | the licence itself | `live` mode needs a licence reference and two admins (ADR 0027) |
| GCA-07 national self-exclusion register | the register's interface | `regulator.ExclusionRegister` is the plug (ADR 0051) |
| GCA-11 central monitoring | the Authority's interface | `regulator.Reporter` sends the collected reports once implemented |
| GCA-14 RNG certification | an accredited lab | the draw protocol, public verifier and nightly distribution test |
| GCA-18 payment provider approval | the GRA's approval of M-Pesa; a production paybill or till | production Daraja is a configuration change (`docs/runbooks/payments-operations.md`) |

## Decisions for the owner and counsel

- **GCA-16 charity share:** a public lottery owes 30–45% of gross proceeds to charity (LN 112 reg 27). Since 2026-12-11
  (ADR 0058, migration 00073) every ticket sets aside **KES 15 of 50 (30%)** for charity in `CHARITY_PAYABLE`, taken
  from ticket sales (the owner's reading of "gross proceeds"). Still for counsel: whether that reading is right, which
  charities receive it, how often it is paid over, and what the regulator wants reported.
- **GCA-02, GCA-03, GCA-15 licence category** and whether a licensed provider must supply the lottery system.
- **GCA-05 electronic identity verification:** whether staff review of the ID counts as "electronically verifiable",
  or a registry vendor is needed (the KYC registry adapter exists, off).
- **GCA-10 minimum stake** (a KES 20 figure is reported; the ticket price is data).
- **GCA-17, GCA-23 banking and ownership:** a lottery account at a CBK-licensed bank, separation of player funds,
  30% Kenyan shareholding.
- **AML-R1, AML-R2:** whether the operator is a POCAMLA reporting institution, and if so FRC registration, an MLRO
  and STR deadlines. *These two rows are not in the register*: their IDs (`AML-R1`) do not fit its ID pattern. Add them
  as `AML-01` and `AML-02` when deciding.
- **TAX-01 lottery excise:** out of scope by the owner's instruction (`docs/compliance/out-of-scope-tax.md`).
- **Deadlines and defaults set as placeholders:** complaints (48 hours to acknowledge, 14 days to answer),
  reality-check reminders (hourly by default, can be turned off).

## Engineering gaps that remain

| Gap | Requirement | Note |
|---|---|---|
| Player data hosted in Kenya | GCA-12 | production runs on Render, Oregon; a move to Kenyan hosting is planned (S12) |
| A data protection impact assessment | DPA-02 | the data inventory (`docs/security/privacy-data-inventory.md`) is its starting point |
| Payout timings against the Third Schedule | GCA-19 | the manual-approval threshold (KES 100,000) is stricter; since 2026-12-18 a prize nobody is paying warns after 3 days and pages after 10 (`prize.unpaid`), before the 14-day late payment. Counsel: confirm when the 14 days start (draw, approval or claim) |
| Rotating `AUTH_KEY` | ADR 0048 | needs a re-seal of the audit chain from a checked head; not automated |
| ODPC registration | DPA-01 | the owner's to do |
| Store submissions | GP-01–GP-04, AS-01–AS-04 | Android is shelved until a paybill exists; the store checklists are in `docs/mobile/` |

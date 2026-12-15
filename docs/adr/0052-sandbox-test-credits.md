# 0052. Test credits in sandbox mode

Status: accepted
Date: 2026-12-07

## Context
The platform runs in sandbox mode against Safaricom's Daraja sandbox (shortcode 174379). From 3 December 2026 the
sandbox accepted every STK push and delivered no prompt and no callback, to the owner's numbers and to Safaricom's own
test number alike. Without money in a wallet nothing past the top-up can be tested: tickets, limits, draws, prizes.

## Decision
- An **admin** can credit a player's wallet with **test money** from the player's sheet in the back office: an amount
  from KES 1 to KES 100,000 and a reason.
- It is allowed only while the platform runs in **sandbox mode**, as configured and in effect. The service checks the
  mode in the same transaction; the database refuses any test credit once a live mode change has ever been recorded.
- The money comes from its own expense account, `SANDBOX_TEST_CREDITS`, so it never mixes with M-Pesa's clearing
  account and shows on the trial balance. The wallet records it as `test_credit` ("Test credit (not real money)" in
  the app and back office); the reason is the journal's description; it is audited as `wallet.test_credit`.
- Tickets bought with test money are ordinary tickets: they enter the four draws and fund the jackpots like any other.

## Consequences
- Before going live, test players' balances and tickets must be dealt with as the readiness checklist says; the
  database stops new test credits from the first live change, but does not remove old ones.
- Test credits do not count as deposits: deposit limits and excise do not apply to them.

## Amendment (2026-12-15): confirming a test account's phone
A new account cannot buy tickets from its wallet until its phone is proved by a credited M-Pesa top-up, which the
sandbox has not delivered since 3 December 2026; test money alone did not make a new test account usable. An **admin**
may therefore confirm a test account's phone from the player's sheet (*Confirm phone (sandbox)*), with a reason, under
the same rule as test credits: sandbox mode, as configured and in effect. Each confirmation is kept in
`identity.sandbox_phone_confirmations` and audited as `identity.phone_confirmed_sandbox`; the database refuses one once
the platform has ever operated live. Before going live, the accounts listed there are test accounts to close.


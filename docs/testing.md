# Testing

What each suite covers, how to run it, and what CI runs on every pull request. `make ci` runs what CI runs for Go.

## Go

| Suite | Run | What it covers |
|---|---|---|
| Unit | `make test` | pure logic: the split and prize maths, rounding, TOTP against the RFC vectors, the regulator's reasons, config parsing, OpenAPI/router agreement |
| Integration | `make test-int` (Docker) | every module against a real Postgres and Valkey (testcontainers). Each test gets a freshly migrated database and runs as the application's own role (`app_api` or `app_worker`), so the grants are tested too; tampering tests reset to the owner with triggers off to prove the checks catch it |
| Property | `go test -tags integration -run 'Property\|Rapid' ./...` | `rapid` property tests on money paths (ledger balance, wallet = sum of transactions, splits that always add up; random sequences of purchases, refunds, funding, time passing and draws signed or left to be voided, with the draw and ticket reconciliations clean after each: `internal/draws/property_integration_test.go`; random withdrawals, approvals, rejections, every B2C fault and reversals into debt, where M-Pesa never pays a payout twice and a paid one is never refunded: `internal/payouts/property_integration_test.go`) |
| Schema | in the integration run (`internal/platform/db`) | append-only tables refuse updates, deletes and truncation even for the database owner; every table's grants and ownership; migrations run up, down and up again |
| Coverage gate | `scripts/check-coverage.sh` after the integration run with `-coverpkg=./...` | 85% on the money-path packages (tickets, draws, wallet, ledger, payments, payouts); 70% overall |
| Lint | `golangci-lint run ./...` | includes `forbidigo` (no `fmt.Sprintf` that could build SQL), `gosec`, `gofmt` |
| Generated code | `make gen && make gen-check` | sqlc and oapi-codegen output is committed and current |

Four draws, physical numbering and readiness (ADR 0060–0062). Each command needs Docker:

| What | Run |
|---|---|
| Allocation (properties, gaps, exhaustion) | `go test ./internal/tickets -run PlanEntryNos` |
| Four different numbers per ticket, concurrency, repeated M-Pesa credits, rollback | `go test -tags integration ./internal/tickets -run 'FourNumbers\|Numbering'` |
| Database guards (a number never handed out, the same number twice on a ticket, a four_distinct ticket without one) | `go test -tags integration ./internal/tickets -run TestNumbering_TheDatabaseHoldsTheGuarantee` |
| Daily, Weekly, Monthly and Quarterly manifests and slip PDFs against the tickets (no ticket number or phone number on a slip) | `go test -tags integration ./internal/draws -run TestPhysical_EachDrawsSlips` |
| Readiness through the December→January cutover; the policy in live mode | `go test -tags integration ./internal/draws -run 'Readiness\|NumberingPolicy'` |
| Who may read readiness or set the policy; a refused purchase over HTTP | `go test -tags integration ./internal/api -run TestPhysicalAPI` |
| Back-office readiness panel | `cd apps/backoffice && npx vitest run src/readiness.test.tsx` |

**Four-draw physical acceptance** (`make acceptance`, Docker). One full cycle of all four draws in sandbox practice
(`TestAcceptance_FourDrawPhysicalCycle`):
- The numbering policy is four_distinct and readiness says ready.
- Four players buy nine tickets; every ticket holds four different numbers in the right periods.
- At each Nairobi period end (Daily 14 Dec 2026; Weekly 14–20 Dec, crossing Sunday to Monday; Monthly December and
  Quarterly Q4 2026, freezing as the year turns), the run checks:
  - the frozen manifest and the slip PDF against the tickets, and that no ticket or phone number is on a slip;
  - the two-official count, batch approval, drum preparation and authorisation;
  - selections that must be refused: a number not in the draw, a confirmation by the official who recorded the slip
    or of a different number, a number already drawn, a second signature by the same official;
  - recording and confirming every prize slip, then two-official approval;
  - the platform's own verification, and the public verifier (`tools/verifier`, run as a separate program) on the
    published certificate, manifest and PDF; a changed byte in the PDF or the manifest gives `MISMATCH`;
  - each prize shown on the winner's ticket, and reconciliation of the draws with the ledger.

It writes `acceptance-evidence/` (set `ACCEPTANCE_EVIDENCE` to choose another folder): each draw's certificate,
manifest, slip PDF and verifier output, and `summary.json` with references, hashes, winning numbers and the refusals
checked. CI runs the same test in the integration job. The run proves the software and its records; it is not a
sandbox or venue rehearsal with people and paper (`docs/runbooks/physical-draws.md`).

Nightly (`.github/workflows/nightly.yml`): the ten-million-pick distribution test of the draw picking (`-tags
distribution`), mutation testing (gremlins) on the money-path packages, long property runs and `govulncheck`.

## Back office (`apps/backoffice`)

```sh
npm test && npm run lint && npm run typecheck
```

Vitest with Testing Library. Pages are rendered with a fake server (`src/test/render.tsx`) and driven as a member of
each role; `src/app.test.tsx` holds the list of sections every role sees (add a new page there).

## Player app (`apps/mobile`)

```sh
flutter test                     # unit, widget, app-flow and golden tests
flutter test --update-goldens    # after an intended visual change
flutter test integration_test    # on a device or emulator
```

App-flow tests (`test/app/app_flows_test.dart`) run the real app against `test/support/fake_backend.dart`, which
speaks the API's JSON: buying tickets, limits and reminders, top-ups (including a failed one with its reason),
complaints, account screens. Goldens pin the main screens at phone and tablet sizes, light and dark, and at 200% text.
`flutter analyze` is strict (no infos allowed in CI).

## End to end

```sh
make e2e    # scripts/e2e.sh against the compose stack
```

One journey through the real services: sign-up, identity review by staff, a top-up through the M-Pesa mock, ticket
purchases, a spending limit and a loss limit refusing a purchase, the reality check's figures, a withdrawal, operating
mode stop and resume by two roles, staff password sign-in with two-step, and the audit chain verifying over
everything the journey wrote. Staff sessions come from `scripts/seed-staff.sh`, which passes two-step sign-in with
keys it keeps locally.

## API contract

```sh
make openapi-lint
```

`api/openapi.yaml` is linted with Redocly. Descriptions with commas in a YAML flow mapping (`{ description: a, b }`)
must be quoted, or the comma starts a new key.

## Security (CI `security` job)

`govulncheck`, `osv-scanner` over `go.mod`, the back office's lockfile and the app's `pubspec.lock`, and `gitleaks`
over **every commit of the pull request**: a key-shaped literal in any commit fails, even if a later commit removes it.
Build test keys at runtime; allow a known public test value in `.gitleaks.toml` with a comment. Check before pushing:

```sh
mise exec -- gitleaks detect --no-banner --redact --log-opts="--no-merges --first-parent origin/main..HEAD"
```

## Other CI checks

`skipped-tests` refuses skipped tests and any workflow, deploy or compose file that would switch the service to real
money (ADR 0027). `mobile.yml` builds the Android app (and iOS on a Mac runner when enabled). CodeQL scans Go and
TypeScript.

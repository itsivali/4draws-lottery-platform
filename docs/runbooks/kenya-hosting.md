# Runbook: moving player data to Kenyan hosting

LN 112 regulation 42 and the Data Protection Act require player data to be held in Kenya (register GCA-12). The
platform runs on Render in **Oregon, United States** (`render.yaml`). This runbook prepares the move. It names no
provider because none is chosen yet. Choosing one is the owner's decision; the candidates discussed so far are
Safaricom Business cloud VMs (Nairobi or Kisumu), Angani and Lineserve. **On hold (owner, 2026-12-18):** no provider
is available yet, so the platform stays on Render; this runbook is kept for when one is.

**Nothing here is done by engineering alone.** Copying real player data, changing DNS or changing live
infrastructure needs the owner's word and the provider's details. Until then the platform stays where it is, in
sandbox mode.

## 1. What holds or can expose personal data

Every item below must be in Kenya, or must be shown to carry no personal data.

| Service | Personal data | Where now | In Kenya after the move |
|---|---|---|---|
| PostgreSQL (`lottery-db`) | everything: accounts, phone numbers, identity, wallets, tickets, payments, payouts, audit log | Render, Oregon | **must move** |
| Valkey (`lottery-cache`) | rate-limit counters keyed by phone number and IP, short-lived sign-in challenges, the shared M-Pesa (Daraja) limiter | Render, Oregon | **must move** (or run beside the API) |
| API and in-process workers (`lottery-api`) | handles everything in memory; writes nothing to disk | Render, Oregon | **must move** |
| Database backups | full copies | `db-rotate` workflow artifacts (encrypted, AES-256, kept 14 days, GitHub, US) and Render's own backups | **must move**: encrypted backups to Kenyan object storage; GitHub artifacts no longer used for production data |
| Application logs | request paths, user ids, masked phone numbers (alerts mask them: `254705***005`); no passwords, tokens or identity documents | Render's log stream (US) | move with the API, or ship to a Kenyan log store |
| Traces and metrics (`OTEL_EXPORTER_OTLP_ENDPOINT`, `/metrics`) | span attributes carry ids, not names or phone numbers | not exported (no endpoint set); Prometheus scraped locally | keep unset, or point at a collector in Kenya |
| Alerts (Telegram, email) | draw references, ids, masked phone numbers; never names, balances, tokens or documents | Telegram and the SMTP provider | no change needed: check the wording rule stays (no personal data) |
| Physical-draw evidence | the manifest file names player ids; slips carry only entry numbers | paper and files kept by the officials (ADR 0060: evidence as references) | keep in Kenya, in the locked evidence store |
| Data copies and resets (email) | the player's own data, sent to the player | SMTP provider | provider's location to record in the data inventory |
| Container images (`ghcr.io/…/api`, `worker`, `lotteryctl`) | none | GitHub Container Registry | no change |
| Source, CI | none (tests use generated data) | GitHub | no change |

`docs/security/privacy-data-inventory.md` lists the recipients; update its *Where* column when the move is done.

## 2. What the platform already gives the move

- **Reproducible build.** Signed images for every release (`images` workflow, cosign), with the same Dockerfile used
  locally (`docker-compose.yml`) and on Render.
- **Migrations on start.** The API applies goose migrations under an advisory lock on start
  (`render.yaml`). A new host needs only the database URL.
- **Configuration from the environment.** Every secret and setting is an environment variable
  (`docs/runbooks/secrets-and-keys.md`; `render.yaml` lists them, secrets as `sync: false`). Nothing is stored in
  the repository.
- **Health.** `GET /healthz` and `GET /readyz` for the load balancer, `GET /v1/health` for its dependencies.
- **Trusted proxy.** The client IP comes from a configured header only (`docs/runbooks/trusted-proxy.md`); set it for
  the new load balancer.
- **Backup and verified restore.** The `db-rotate` workflow's backup step dumps, restores into a scratch database,
  compares every table's row count and encrypts the dump. Run the same steps against the new host.
- **Operating mode.** `disabled` stops every money movement in one step (`docs/runbooks/operating-mode.md`): the
  cutover window uses it.
- **Reconciliations.** The daily payments, tickets, draws and payouts reconciliations, and the audit chain check,
  prove the copied data is whole.

## 3. Decisions for the owner before the move

| Decision | Proposal (engineering) | Status |
|---|---|---|
| Provider and data centre | a Kenyan provider with a named Kenyan data centre, in writing | **open** |
| Recovery point objective (RPO) | at most 15 minutes of data lost (continuous WAL archiving), 24 hours at worst (daily dump) | open |
| Recovery time objective (RTO) | 4 hours to restore service on the same provider | open |
| Backup retention | 35 daily, 12 monthly, encrypted, in Kenya; key in the password manager | open |
| Second site | a second Kenyan location for backups (not the same building) | open |
| Who holds access | two people with provider console access, two-step sign-in, each audited | open |

## 4. Target shape (any provider)

- Two VMs or a managed container service in one Kenyan region, behind the provider's TLS load balancer (or Cloudflare
  in front, with origin certificates). One runs the API image, one the worker image (or both in one, as on Render).
- Managed PostgreSQL 16+ in the same region, or PostgreSQL on its own VM with: encrypted disk, WAL archiving to
  Kenyan object storage, daily `pg_dump` encrypted with `DB_BACKUP_PASSPHRASE`, and a private network only.
- Valkey on a private network, password set, not reachable from the internet.
- Firewall: only 443 (and 80 for the redirect) open to the internet; the database and Valkey are private. Daraja's
  callback IPs reach the API through the load balancer (`docs/runbooks/payments-operations.md`).
- Secrets entered in the provider's secret store or an `.env` readable only by the service user; never in images.

## 5. Rehearse, then move

1. **Rehearse on the new host with sandbox data.** Deploy the current release's images. Restore a fresh encrypted
   dump of the sandbox database. Check that the migration level matches and that every table's row count is
   identical. Run the daily reconciliations, the audit chain check and `make e2e` against it. Fix what fails.
2. **Restore drill.** Delete the rehearsal database and restore it from the new backup system, timing it against the
   RTO. Record the time and the row-count comparison.
3. **Cutover (owner's word, a quiet hour):**
   1. Announce the window. Set operating mode to **disabled** (*System status → Operating mode → Stop now*): no
      money moves.
   2. Stop the Render API (suspend). Take the final dump; verify it as in step 1.
   3. Restore into the Kenyan database. Start the API and worker there with the same secrets (`AUTH_KEY`,
      `DATA_KEYS`, `IDENTITY_KEY`, audit keys) or the audit chain and stored identities will not verify.
   4. Check: `/healthz`, `/v1/health`, sign in as staff, the audit chain check, the reconciliations, a test player
      signs in.
   5. Point `api.4draws.co.ke` (and the web hosts if they move) at the new load balancer; update Daraja's callback
      URLs only if the host name changes (it does not).
   6. An admin resumes the operating mode.
   7. Keep the Render database **read-only and suspended** for the agreed period, then delete it and its backups,
      and record the deletion (the evidence of residency).
4. **Rollback.** Before step 3.5, rolling back is: resume the Render API and operating mode. After it, point DNS back
   and resume Render, but only if no money moved on the new host. Otherwise a reconciliation of both databases
   comes first.

## 6. Evidence that closes GCA-12

- The provider's contract or order naming the Kenyan data centre.
- The restore drill record (time, row counts).
- The cutover record: date, operators, final dump hash, row counts before and after, the reconciliations' runs.
- The deletion record of the Render database and backups.
- The updated data inventory (`docs/security/privacy-data-inventory.md`) and DPIA.

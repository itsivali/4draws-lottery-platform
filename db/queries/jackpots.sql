-- name: InsertFunding :one
INSERT INTO ledger.jackpot_fundings (id, pool, funding_type, amount_kes, source, reference, funded_on, description, recorded_by,
                                     recorded_by_name, idempotency_key, journal_id, created_at)
VALUES (sqlc.arg(id), sqlc.arg(pool), sqlc.arg(funding_type), sqlc.arg(amount_kes), sqlc.arg(source), sqlc.narg(reference),
        sqlc.arg(funded_on), sqlc.narg(description), sqlc.arg(recorded_by), sqlc.arg(recorded_by_name), sqlc.arg(idempotency_key),
        sqlc.arg(journal_id), sqlc.arg(created_at))
RETURNING id;

-- name: FundingByKey :one
SELECT id FROM ledger.jackpot_fundings WHERE recorded_by = $1 AND idempotency_key = $2;

-- name: GetFunding :one
SELECT f.id, f.pool, f.funding_type, f.amount_kes, f.source, f.reference, f.funded_on, f.description, f.entry_method,
       f.recorded_by, f.recorded_by_name, f.journal_id, f.created_at,
       r.id AS reversal_id, r.reason AS reversal_reason, r.recorded_by_name AS reversed_by_name, r.created_at AS reversed_at,
       r.journal_id AS reversal_journal_id
FROM ledger.jackpot_fundings f LEFT JOIN ledger.jackpot_funding_reversals r ON r.funding_id = f.id
WHERE f.id = $1;

-- name: ListFundings :many
-- newest first; before (a funding id) continues a page
SELECT f.id FROM ledger.jackpot_fundings f
WHERE (sqlc.narg(pool)::text IS NULL OR f.pool = sqlc.narg(pool)::text)
  AND (sqlc.narg(before)::uuid IS NULL
       OR (f.created_at, f.id) < (SELECT b.created_at, b.id FROM ledger.jackpot_fundings b WHERE b.id = sqlc.narg(before)::uuid))
ORDER BY f.created_at DESC, f.id DESC
LIMIT sqlc.arg(max_rows);

-- name: LiveOpeningFunding :one
-- whether the pool already has an opening funding that was not reversed
SELECT EXISTS (SELECT 1 FROM ledger.jackpot_fundings f
               WHERE f.pool = $1 AND f.funding_type = 'opening'
                 AND NOT EXISTS (SELECT 1 FROM ledger.jackpot_funding_reversals r WHERE r.funding_id = f.id));

-- name: InsertReversal :one
INSERT INTO ledger.jackpot_funding_reversals (funding_id, reason, recorded_by, recorded_by_name, journal_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING id;

-- name: Balance :one
SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)::bigint
FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = $1;

-- name: PoolMovements :many
-- everything that moved on the jackpot accounts, by account, journal kind and direction
SELECT a.code, j.kind, e.direction::text AS direction, coalesce(sum(e.amount_kes), 0)::bigint AS amount_kes, count(*)::bigint AS n
FROM ledger.ledger_entries e
JOIN ledger.ledger_accounts a ON a.id = e.account_id
JOIN ledger.ledger_journals j ON j.id = e.journal_id
WHERE a.code LIKE 'PRIZE\_POOL\_%' OR a.code LIKE 'PRIZE\_RESERVED\_%' OR a.code LIKE 'PRIZES\_PAYABLE\_%'
GROUP BY a.code, j.kind, e.direction;

-- name: PoolHistory :many
-- one jackpot's movements on its three accounts, newest first, with what each refers to; before (an entry id) continues
SELECT e.id AS entry_id, e.direction::text AS direction, e.amount_kes, a.code AS account, j.id AS journal_id, j.kind,
       j.reference_type, j.reference_id, j.description, j.created_at,
       coalesce(f.recorded_by_name, fr.recorded_by_name, '')::text AS recorded_by,
       coalesce(t.ticket_number, '')::text AS ticket_number,
       coalesce(d.period_start::text, '')::text AS draw_period_start,
       coalesce(f.source, fo.source, '')::text AS funding_source,
       coalesce(f.reference, fo.reference, '')::text AS funding_reference
FROM ledger.ledger_entries e
JOIN ledger.ledger_accounts a ON a.id = e.account_id
JOIN ledger.ledger_journals j ON j.id = e.journal_id
LEFT JOIN ledger.jackpot_fundings f ON f.journal_id = j.id
LEFT JOIN ledger.jackpot_funding_reversals fr ON fr.journal_id = j.id
LEFT JOIN ledger.jackpot_fundings fo ON fo.id = fr.funding_id
LEFT JOIN tickets.tickets t ON j.reference_type = 'ticket' AND t.id = j.reference_id
LEFT JOIN draws.draws d ON j.reference_type = 'draw' AND d.id = j.reference_id
WHERE a.code IN (sqlc.arg(pool_code)::text, sqlc.arg(reserved_code)::text, sqlc.arg(payable_code)::text)
  AND (sqlc.narg(kind)::text IS NULL OR j.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(before)::uuid IS NULL
       OR (j.created_at, e.id) < (SELECT bj.created_at, be.id FROM ledger.ledger_entries be
                                  JOIN ledger.ledger_journals bj ON bj.id = be.journal_id WHERE be.id = sqlc.narg(before)::uuid))
ORDER BY j.created_at DESC, e.id DESC
LIMIT sqlc.arg(max_rows);

-- name: Journal :one
SELECT j.id, j.kind, j.reference_type, j.reference_id, j.description, j.created_at FROM ledger.ledger_journals j WHERE j.id = $1;

-- name: JournalEntries :many
SELECT e.id, a.code, a.name, a.type, e.direction::text AS direction, e.amount_kes, e.user_id
FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id
WHERE e.journal_id = $1 ORDER BY e.direction DESC, a.code;

-- name: NextDraws :many
-- the live draw of each type's current period, if any
SELECT DISTINCT ON (d.draw_type) d.id, d.draw_type, d.period_start, d.period_end, d.status
FROM draws.draws d
WHERE d.status <> 'voided' AND d.period_start <= sqlc.arg(today)::date AND d.period_end >= sqlc.arg(today)::date
ORDER BY d.draw_type, d.created_at DESC;

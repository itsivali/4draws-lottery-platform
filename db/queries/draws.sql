-- name: EnsureOpenDraw :exec
-- the current period's draw, so the schedule can be shown; nothing when a live draw for the period exists
INSERT INTO draws.draws (draw_type, period_start, period_end, created_at, updated_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end), sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (draw_type, period_start) WHERE status <> 'voided' DO NOTHING;

-- name: InsertRerun :one
INSERT INTO draws.draws (draw_type, period_start, period_end, rerun_of, created_at, updated_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end), sqlc.arg(rerun_of), sqlc.arg(at), sqlc.arg(at))
RETURNING id;

-- name: DrawsInStatus :many
SELECT id FROM draws.draws WHERE status = $1 ORDER BY period_end, array_position(ARRAY['daily','weekly','monthly','quarterly'], draw_type);

-- name: GetDraw :one
SELECT * FROM draws.draws WHERE id = $1;

-- name: LockDraw :one
SELECT * FROM draws.draws WHERE id = $1 FOR UPDATE;

-- name: LiveDraw :one
-- the live (not voided) draw of a period
SELECT * FROM draws.draws WHERE draw_type = $1 AND period_start = $2 AND status <> 'voided';

-- name: ListDraws :many
-- Newest period first, the latest draw first within it (ids are uuid v7, so ordered by creation); before (a draw id)
-- continues a page from the draw after it.
SELECT id FROM draws.draws
WHERE (sqlc.narg(draw_type)::text IS NULL OR draw_type = sqlc.narg(draw_type)::text)
  AND (sqlc.narg(before)::uuid IS NULL
       OR (period_end, id) < (SELECT b.period_end, b.id FROM draws.draws b WHERE b.id = sqlc.narg(before)::uuid))
ORDER BY period_end DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: PeriodTickets :many
-- the tickets entered in a period, still paid, in entry order (purchase time, then ticket id)
SELECT t.id AS ticket_id, t.ticket_number, t.user_id
FROM tickets.ticket_draws p JOIN tickets.tickets t ON t.id = p.ticket_id
WHERE p.draw_type = sqlc.arg(draw_type) AND p.period_start = sqlc.arg(period_start) AND t.status = 'paid'
ORDER BY t.created_at, t.id;

-- name: PeriodTicketCount :one
SELECT count(*)::int FROM tickets.ticket_draws p JOIN tickets.tickets t ON t.id = p.ticket_id
WHERE p.draw_type = $1 AND p.period_start = $2 AND t.status = 'paid';

-- name: InsertEntries :copyfrom
INSERT INTO draws.draw_entries (draw_id, entry_no, user_id, ticket_id) VALUES ($1, $2, $3, $4);

-- name: Entries :many
SELECT e.id, e.entry_no, e.user_id, e.ticket_id, t.ticket_number
FROM draws.draw_entries e JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE e.draw_id = $1 ORDER BY e.entry_no;

-- name: Freeze :exec
UPDATE draws.draws
   SET status = 'frozen', entry_list_hash = sqlc.arg(entry_list_hash), seed_commit = sqlc.arg(seed_commit),
       seed_enc = sqlc.arg(seed_enc), beacon_round = sqlc.arg(beacon_round), frozen_at = sqlc.arg(at), updated_at = sqlc.arg(at),
       pool_rule_id = sqlc.arg(pool_rule_id), pool_base_kes = sqlc.arg(pool_base_kes), prize_fund_kes = sqlc.arg(prize_fund_kes),
       company_share_kes = sqlc.arg(company_share_kes)
 WHERE id = sqlc.arg(id) AND status = 'open';

-- name: SetStatus :exec
UPDATE draws.draws SET status = sqlc.arg(status), updated_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: VoidDraw :exec
UPDATE draws.draws SET status = 'voided', voided_reason = sqlc.arg(reason), updated_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: Conduct :exec
UPDATE draws.draws
   SET status = 'conducted', revealed_seed = sqlc.arg(revealed_seed), beacon_value = sqlc.arg(beacon_value),
       certificate_json = sqlc.arg(certificate_json), certificate_hash = sqlc.arg(certificate_hash), updated_at = sqlc.arg(at)
 WHERE id = sqlc.arg(id) AND status = 'signed';

-- name: InsertSignoff :exec
INSERT INTO draws.draw_signoffs (draw_id, step, organisation, official, signature, signed_at)
VALUES ($1, $2, 'company', $3, $4, $5);

-- name: SignoffCount :one
SELECT count(DISTINCT official)::int FROM draws.draw_signoffs WHERE draw_id = $1 AND step = $2;

-- name: Signoffs :many
SELECT step, organisation, official, signature, signed_at FROM draws.draw_signoffs WHERE draw_id = $1 ORDER BY signed_at;

-- name: PoolRuleAt :one
-- the pool rule version in force for a draw type at an instant
SELECT * FROM draws.pool_rules WHERE draw_type = sqlc.arg(draw_type) AND effective_from <= sqlc.arg(at)::timestamptz
ORDER BY effective_from DESC LIMIT 1;

-- name: PoolRuleByID :one
SELECT * FROM draws.pool_rules WHERE id = $1;

-- name: ListPoolRules :many
SELECT * FROM draws.pool_rules ORDER BY array_position(ARRAY['daily','weekly','monthly','quarterly'], draw_type), version DESC;

-- name: InsertPoolRule :one
INSERT INTO draws.pool_rules (draw_type, version, payout_bps, company_bps, weights, effective_from, reason, created_by, created_at)
SELECT sqlc.arg(draw_type)::text, coalesce(max(version), 0) + 1, sqlc.arg(payout_bps)::int, sqlc.arg(company_bps)::int,
       sqlc.arg(weights)::int[], sqlc.arg(effective_from)::timestamptz, sqlc.arg(reason)::text, sqlc.arg(created_by)::text,
       sqlc.arg(created_at)::timestamptz
FROM draws.pool_rules WHERE draw_type = sqlc.arg(draw_type)::text
RETURNING *;

-- name: AccountBalance :one
-- credit-normal balance of an account
SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)::bigint
FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id
WHERE a.code = sqlc.arg(code);

-- name: CreditsSince :one
-- what tickets still paid and funding not reversed added to a jackpot from an instant on (after a period's cut-off):
-- a draw's base leaves it out, so it stays for the next period
SELECT (coalesce((SELECT sum(CASE sqlc.arg(draw_type)::text WHEN 'daily' THEN c.daily_kes WHEN 'weekly' THEN c.weekly_kes
                                    WHEN 'monthly' THEN c.monthly_kes ELSE c.quarterly_kes END)
                  FROM tickets.tickets t JOIN tickets.ticket_configs c ON c.id = t.config_id
                  WHERE t.status = 'paid' AND t.created_at >= sqlc.arg(since)::timestamptz), 0)
      + coalesce((SELECT sum(f.amount_kes) FROM ledger.jackpot_fundings f
                  WHERE f.pool = sqlc.arg(draw_type)::text AND f.created_at >= sqlc.arg(since)::timestamptz
                    AND NOT EXISTS (SELECT 1 FROM ledger.jackpot_funding_reversals r WHERE r.funding_id = f.id)), 0))::bigint;

-- name: InsertResult :exec
INSERT INTO draws.draw_results (draw_id, entry_id, prize_rank, amount_kes, created_at) VALUES ($1, $2, $3, $4, $5);

-- name: Results :many
SELECT r.id, r.prize_rank, r.amount_kes, e.entry_no, e.user_id, e.id AS entry_id, e.ticket_id, t.ticket_number
FROM draws.draw_results r JOIN draws.draw_entries e ON e.id = r.entry_id JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE r.draw_id = $1 ORDER BY r.prize_rank;

-- name: EntryCount :one
SELECT count(*)::int FROM draws.draw_entries WHERE draw_id = $1;

-- name: EntriesOf :many
-- one player's entries in a draw
SELECT e.id, e.entry_no, e.ticket_id, t.ticket_number
FROM draws.draw_entries e JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE e.draw_id = sqlc.arg(draw_id) AND e.user_id = sqlc.arg(user_id) ORDER BY e.entry_no;

-- name: DrawsToReconcile :many
-- every draw whose entries were fixed, voided ones included (a voided draw must have released what it reserved)
SELECT id FROM draws.draws WHERE frozen_at IS NOT NULL ORDER BY period_end, draw_type, id;

-- name: DrawJournals :many
-- the jackpot journals of each draw, by kind: how many, what they debited, what became payable or the company's
SELECT j.reference_id::text AS draw_id, j.kind, count(DISTINCT j.id)::int AS journals,
       coalesce(sum(e.amount_kes) FILTER (WHERE e.direction = 'D'), 0)::bigint AS amount_kes,
       coalesce(sum(e.amount_kes) FILTER (WHERE e.direction = 'C' AND a.code LIKE 'PRIZES\_PAYABLE\_%'), 0)::bigint AS payable_kes,
       coalesce(sum(e.amount_kes) FILTER (WHERE e.direction = 'C' AND a.code = 'JACKPOT_COMPANY_SHARE'), 0)::bigint AS company_kes
FROM ledger.ledger_journals j
JOIN ledger.ledger_entries e ON e.journal_id = j.id
JOIN ledger.ledger_accounts a ON a.id = e.account_id
WHERE j.reference_type = 'draw'
GROUP BY j.reference_id, j.kind;

-- name: InsertReconciliationRun :exec
INSERT INTO draws.reconciliation_runs (ran_at, ok, report) VALUES ($1, $2, $3);

-- name: ApprovedDrawsFullyPaid :many
-- approved draws every prize of which has a confirmed payout (or that awarded none)
SELECT d.id FROM draws.draws d
WHERE d.status = 'approved'
  AND NOT EXISTS (SELECT 1 FROM draws.draw_results r WHERE r.draw_id = d.id
                  AND NOT EXISTS (SELECT 1 FROM payouts.payouts p WHERE p.draw_result_id = r.id AND p.status = 'succeeded'));

-- name: PrizesOutByType :many
-- what left each jackpot's payable account for prize payouts that have not failed
SELECT d.draw_type, coalesce(sum(p.gross_kes), 0)::bigint AS gross_kes
FROM payouts.payouts p JOIN draws.draw_results r ON r.id = p.draw_result_id JOIN draws.draws d ON d.id = r.draw_id
WHERE p.status <> 'failed' GROUP BY d.draw_type;

-- name: AwardedByType :many
-- prizes awarded by approved draws, per type
SELECT d.draw_type, coalesce(sum(r.amount_kes), 0)::bigint AS awarded_kes
FROM draws.draw_results r JOIN draws.draws d ON d.id = r.draw_id
WHERE d.status IN ('approved','paid') GROUP BY d.draw_type;

-- name: WonSince :one
-- what a player has won in prizes since an instant: results of approved (or paid) draws made at or after it. A loss
-- limit's window and a reality check.
SELECT coalesce(sum(r.amount_kes), 0)::bigint FROM draws.draw_results r
JOIN draws.draw_entries e ON e.id = r.entry_id
JOIN draws.draws d ON d.id = r.draw_id
WHERE e.user_id = sqlc.arg(user_id) AND d.status IN ('approved', 'paid') AND r.created_at >= sqlc.arg(since)::timestamptz;

-- name: UnreportedDraws :many
-- approved (or paid) draws with no draw_result report yet
SELECT d.id, d.draw_type, d.period_start::text AS period_start, d.period_end::text AS period_end, d.status,
       coalesce(d.certificate_hash, '')::text AS certificate_hash, coalesce(d.certificate_json::text, 'null')::text AS certificate
FROM draws.draws d
WHERE d.status IN ('approved','paid')
  AND NOT EXISTS (SELECT 1 FROM regulator.outbox o WHERE o.kind = 'draw_result' AND o.subject = d.id::text)
ORDER BY d.period_end, d.draw_type
LIMIT 100;

-- name: DayFigures :one
-- what happened on the platform between two instants (a Nairobi day): the daily return
SELECT
  (SELECT count(*) FROM tickets.tickets t WHERE t.created_at >= sqlc.arg(since) AND t.created_at < sqlc.arg(until))::bigint AS tickets_sold,
  (SELECT coalesce(sum(t.price_kes), 0) FROM tickets.tickets t WHERE t.created_at >= sqlc.arg(since) AND t.created_at < sqlc.arg(until))::bigint AS tickets_sold_kes,
  (SELECT count(*) FROM tickets.tickets t WHERE t.refunded_at >= sqlc.arg(since) AND t.refunded_at < sqlc.arg(until))::bigint AS tickets_refunded,
  (SELECT coalesce(sum(t.price_kes), 0) FROM tickets.tickets t WHERE t.refunded_at >= sqlc.arg(since) AND t.refunded_at < sqlc.arg(until))::bigint AS tickets_refunded_kes,
  (SELECT count(*) FROM payments.payments p WHERE p.status = 'credited' AND p.updated_at >= sqlc.arg(since) AND p.updated_at < sqlc.arg(until))::bigint AS top_ups,
  (SELECT coalesce(sum(p.amount_confirmed_kes), 0) FROM payments.payments p WHERE p.status = 'credited' AND p.updated_at >= sqlc.arg(since) AND p.updated_at < sqlc.arg(until))::bigint AS top_ups_kes,
  (SELECT count(*) FROM payouts.payouts o WHERE o.kind = 'withdrawal' AND o.status = 'succeeded' AND o.updated_at >= sqlc.arg(since) AND o.updated_at < sqlc.arg(until))::bigint AS withdrawals,
  (SELECT coalesce(sum(o.gross_kes), 0) FROM payouts.payouts o WHERE o.kind = 'withdrawal' AND o.status = 'succeeded' AND o.updated_at >= sqlc.arg(since) AND o.updated_at < sqlc.arg(until))::bigint AS withdrawals_kes,
  (SELECT count(*) FROM payouts.payouts o WHERE o.kind = 'prize' AND o.status = 'succeeded' AND o.updated_at >= sqlc.arg(since) AND o.updated_at < sqlc.arg(until))::bigint AS prizes_paid,
  (SELECT coalesce(sum(o.gross_kes), 0) FROM payouts.payouts o WHERE o.kind = 'prize' AND o.status = 'succeeded' AND o.updated_at >= sqlc.arg(since) AND o.updated_at < sqlc.arg(until))::bigint AS prizes_paid_kes,
  (SELECT count(*) FROM identity.users u WHERE u.created_at >= sqlc.arg(since) AND u.created_at < sqlc.arg(until))::bigint AS new_players,
  (SELECT count(*) FROM rg.restrictions r WHERE r.kind = 'self_exclusion' AND r.starts_at >= sqlc.arg(since) AND r.starts_at < sqlc.arg(until))::bigint AS self_exclusions,
  (SELECT count(*) FROM rg.restrictions r WHERE r.kind = 'timeout' AND r.starts_at >= sqlc.arg(since) AND r.starts_at < sqlc.arg(until))::bigint AS time_outs,
  (SELECT count(*) FROM complaints.complaints c WHERE c.created_at >= sqlc.arg(since) AND c.created_at < sqlc.arg(until))::bigint AS complaints_lodged,
  (SELECT count(*) FROM complaints.complaints c WHERE c.resolved_at >= sqlc.arg(since) AND c.resolved_at < sqlc.arg(until))::bigint AS complaints_answered;

-- name: LatestSubject :one
-- the latest subject of a kind of report ('' when none): where the daily reports continue from
SELECT coalesce(max(subject), '')::text FROM regulator.outbox WHERE kind = $1;

-- name: DayChainCheck :one
-- the last clean check of the audit chain on a day: its head is the day's anchor
SELECT ran_at, report::text AS report FROM audit.audit_chain_checks
WHERE ok AND ran_at >= sqlc.arg(since) AND ran_at < sqlc.arg(until) ORDER BY ran_at DESC, id DESC LIMIT 1;

-- name: UnreportedReferrals :many
-- complaints referred to the regulator with no report yet
SELECT c.id, c.reference, c.category, c.subject, c.created_at, c.resolved_at, c.outcome FROM complaints.complaints c
WHERE c.status = 'escalated'
  AND NOT EXISTS (SELECT 1 FROM regulator.outbox o WHERE o.kind = 'complaint_referral' AND o.subject = c.id::text)
ORDER BY c.resolved_at LIMIT 100;

-- name: InsertReport :execrows
INSERT INTO regulator.outbox (kind, subject, payload, sha256, created_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (kind, subject) DO NOTHING;

-- name: ListReports :many
SELECT * FROM regulator.outbox
WHERE (sqlc.arg(submitted)::boolean AND submitted_at IS NOT NULL) OR (NOT sqlc.arg(submitted)::boolean AND submitted_at IS NULL)
ORDER BY created_at DESC, id DESC LIMIT 500;

-- name: GetReport :one
SELECT * FROM regulator.outbox WHERE id = $1;

-- name: MarkSubmitted :execrows
UPDATE regulator.outbox SET submitted_at = sqlc.arg(at), submitted_by = sqlc.arg(by), receipt = sqlc.arg(receipt)
WHERE id = sqlc.arg(id) AND submitted_at IS NULL;

-- name: RecordAttempt :exec
UPDATE regulator.outbox SET attempts = attempts + 1, last_error = sqlc.arg(last_error) WHERE id = sqlc.arg(id);

-- name: WaitingReports :many
SELECT * FROM regulator.outbox WHERE submitted_at IS NULL ORDER BY created_at LIMIT 100;

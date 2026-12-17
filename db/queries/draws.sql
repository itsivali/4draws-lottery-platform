-- name: EnsureOpenDraw :exec
-- the current period's draw, so the schedule can be shown; nothing when a live draw for the period exists. It takes
-- the selection method in force for its type (ADR 0060), which never changes afterwards.
INSERT INTO draws.draws (draw_type, period_start, period_end, selection_method, created_at, updated_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end),
        coalesce((SELECT m.method FROM draws.method_rules m WHERE m.draw_type = sqlc.arg(draw_type)
                  ORDER BY m.created_at DESC, m.id DESC LIMIT 1), 'drand'),
        sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (draw_type, period_start) WHERE status <> 'voided' DO NOTHING;

-- name: InsertRerun :one
-- a re-run keeps the voided draw's selection method
INSERT INTO draws.draws (draw_type, period_start, period_end, rerun_of, selection_method, created_at, updated_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end), sqlc.arg(rerun_of), sqlc.arg(selection_method),
        sqlc.arg(at), sqlc.arg(at))
RETURNING id;

-- name: RerunIndex :one
-- how many draws of the same period came before this one (0 for the first): a re-run's reference ends -R<n>
SELECT count(*)::int FROM draws.draws x, draws.draws d
WHERE d.id = sqlc.arg(id) AND x.draw_type = d.draw_type AND x.period_start = d.period_start AND x.id < d.id;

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

-- ---------------------------------------------------------------------------------------------------------------
-- Physical draws (ADR 0060)

-- name: PeriodTicketsPhysical :many
-- the tickets entered in a period, still paid, with the draw-entry numbers they were given at payment, in number order
SELECT t.id AS ticket_id, t.ticket_number, t.user_id, p.entry_no, t.created_at
FROM tickets.ticket_draws p JOIN tickets.tickets t ON t.id = p.ticket_id
WHERE p.draw_type = sqlc.arg(draw_type) AND p.period_start = sqlc.arg(period_start) AND t.status = 'paid'
ORDER BY p.entry_no NULLS FIRST, t.id;

-- name: FreezePhysical :exec
-- the sealed seed, its commitment and the drand round are the digital fallback's (ADR 0061): unused unless two
-- officials fall back before the round
UPDATE draws.draws
   SET status = 'frozen', entry_list_hash = sqlc.arg(entry_list_hash), frozen_at = sqlc.arg(at), updated_at = sqlc.arg(at),
       pool_rule_id = sqlc.arg(pool_rule_id), pool_base_kes = sqlc.arg(pool_base_kes), prize_fund_kes = sqlc.arg(prize_fund_kes),
       company_share_kes = sqlc.arg(company_share_kes), seed_commit = sqlc.arg(seed_commit), seed_enc = sqlc.arg(seed_enc),
       beacon_round = sqlc.arg(beacon_round)
 WHERE id = sqlc.arg(id) AND status = 'open' AND selection_method = 'physical';

-- name: SetFallback :exec
-- two officials have fallen back to the digital pick: the draw is signed, to be drawn from its round (ADR 0061)
UPDATE draws.draws
   SET status = 'signed', fallback_at = sqlc.arg(at), fallback_reason = sqlc.arg(reason), updated_at = sqlc.arg(at)
 WHERE id = sqlc.arg(id) AND status = 'frozen' AND selection_method = 'physical' AND fallback_at IS NULL
   AND seed_commit IS NOT NULL;

-- name: ManifestEntries :many
-- a frozen draw's entries with what the manifest hashes, in entry order
SELECT e.id, e.entry_no, e.user_id, e.ticket_id, t.ticket_number, t.created_at
FROM draws.draw_entries e JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE e.draw_id = $1 ORDER BY e.entry_no;

-- name: InsertManifest :one
INSERT INTO draws.manifests (draw_id, format, entry_count, first_no, last_no, number_width, hash_alg, manifest_hash, generator, frozen_at)
VALUES (sqlc.arg(draw_id), sqlc.arg(format), sqlc.arg(entry_count), sqlc.arg(first_no), sqlc.arg(last_no), sqlc.arg(number_width),
        'sha256', sqlc.arg(manifest_hash), sqlc.arg(generator), sqlc.arg(frozen_at))
RETURNING *;

-- name: ManifestOf :one
SELECT * FROM draws.manifests WHERE draw_id = $1;

-- name: InsertManifestCheck :exec
INSERT INTO draws.manifest_checks (manifest_id, checked_by, ok, computed_hash, entry_count, checked_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ManifestChecks :many
SELECT * FROM draws.manifest_checks WHERE manifest_id = $1 ORDER BY checked_at, id;

-- name: EntryByNo :one
-- one entry of a draw by its number: the indexed lookup a selection makes (draw_entries_draw_no_key)
SELECT e.id, e.entry_no, e.user_id, e.ticket_id, t.ticket_number
FROM draws.draw_entries e JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE e.draw_id = sqlc.arg(draw_id) AND e.entry_no = sqlc.arg(entry_no);

-- name: PlayerCount :one
SELECT count(DISTINCT user_id)::int FROM draws.draw_entries WHERE draw_id = $1;

-- name: InsertPrintBatch :one
INSERT INTO draws.print_batches (draw_id, manifest_id, manifest_hash, version, reference, slip_count, first_no, last_no,
  slips_per_page, sandbox, pdf_sha256, pdf_bytes, pdf_pages, filename, generated_by, generated_at)
VALUES (sqlc.arg(draw_id), sqlc.arg(manifest_id), sqlc.arg(manifest_hash), sqlc.arg(version), sqlc.arg(reference), sqlc.arg(slip_count),
  sqlc.arg(first_no), sqlc.arg(last_no), sqlc.arg(slips_per_page), sqlc.arg(sandbox), sqlc.arg(pdf_sha256), sqlc.arg(pdf_bytes),
  sqlc.arg(pdf_pages), sqlc.arg(filename), sqlc.arg(generated_by), sqlc.arg(generated_at))
RETURNING *;

-- name: NextBatchVersion :one
SELECT coalesce(max(version), 0)::int + 1 FROM draws.print_batches WHERE draw_id = $1;

-- name: PrintBatch :one
SELECT * FROM draws.print_batches WHERE id = $1;

-- name: LockPrintBatch :one
SELECT * FROM draws.print_batches WHERE id = $1 FOR UPDATE;

-- name: PrintBatches :many
SELECT * FROM draws.print_batches WHERE draw_id = $1 ORDER BY version;

-- name: PeriodBatchesUnsettled :one
-- batches of any draw of this draw's period, other than this draw's active one, whose paper is not yet destroyed
SELECT count(*)::int FROM draws.print_batches b JOIN draws.draws x ON x.id = b.draw_id, draws.draws d
WHERE d.id = sqlc.arg(draw_id) AND x.draw_type = d.draw_type AND x.period_start = d.period_start
  AND b.status <> 'destroyed' AND NOT (b.draw_id = d.id AND b.status = 'active');

-- name: ActiveBatch :one
SELECT * FROM draws.print_batches WHERE draw_id = $1 AND status = 'active';

-- name: SetBatchDownloaded :exec
UPDATE draws.print_batches SET status = 'downloaded', first_downloaded_at = sqlc.arg(at) WHERE id = sqlc.arg(id) AND status = 'generated';

-- name: SetBatchPrinted :exec
UPDATE draws.print_batches SET status = 'printed', printed_by = sqlc.arg(by), printed_at = sqlc.arg(at), printed_count = sqlc.arg(printed_count)
WHERE id = sqlc.arg(id);

-- name: SetBatchCount :exec
UPDATE draws.print_batches SET status = sqlc.arg(status), counted_by = sqlc.arg(by), counted_at = sqlc.arg(at), counted = sqlc.arg(counted),
  missing = sqlc.arg(missing), damaged = sqlc.arg(damaged), extra = sqlc.arg(extra), count_note = sqlc.narg(note)
WHERE id = sqlc.arg(id);

-- name: SetBatchApproved :exec
UPDATE draws.print_batches SET status = 'active', approved_by = sqlc.arg(by), approved_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: SetBatchRevokeRequested :exec
UPDATE draws.print_batches SET revoke_requested_by = sqlc.arg(by), revoke_requested_at = sqlc.arg(at), revoke_reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id);

-- name: SetBatchRevoked :exec
UPDATE draws.print_batches SET status = 'revoked', revoked_by = sqlc.arg(by), revoked_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: SetBatchDestruction :exec
UPDATE draws.print_batches SET destruction_by = sqlc.arg(by), destruction_at = sqlc.arg(at), destruction_note = sqlc.arg(note)
WHERE id = sqlc.arg(id);

-- name: SetBatchDestroyed :exec
UPDATE draws.print_batches SET status = 'destroyed', destruction_witness = sqlc.arg(by), destroyed_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: InsertBatchEvent :exec
INSERT INTO draws.print_batch_events (batch_id, action, actor, details, at) VALUES ($1, $2, $3, $4, $5);

-- name: BatchEvents :many
SELECT * FROM draws.print_batch_events WHERE batch_id = $1 ORDER BY at, id;

-- name: InsertSession :one
INSERT INTO draws.physical_sessions (draw_id, batch_id, location, drum_ref, slips_in_drum, prep_note, prepared_by, prepared_at, updated_at)
VALUES (sqlc.arg(draw_id), sqlc.arg(batch_id), sqlc.arg(location), sqlc.arg(drum_ref), sqlc.arg(slips_in_drum), sqlc.narg(prep_note),
        sqlc.arg(prepared_by), sqlc.arg(at), sqlc.arg(at))
RETURNING *;

-- name: SessionOf :one
-- a draw's session (the one not cancelled)
SELECT * FROM draws.physical_sessions WHERE draw_id = $1 AND status <> 'cancelled';

-- name: LockSessionOf :one
SELECT * FROM draws.physical_sessions WHERE draw_id = $1 AND status <> 'cancelled' FOR UPDATE;

-- name: SessionByID :one
SELECT * FROM draws.physical_sessions WHERE id = $1;

-- name: SetSessionWitnessed :exec
UPDATE draws.physical_sessions SET status = 'ready', witnessed_by = sqlc.arg(by), witnessed_at = sqlc.arg(at), updated_at = sqlc.arg(at)
WHERE id = sqlc.arg(id);

-- name: SetSessionStatus :exec
UPDATE draws.physical_sessions SET status = sqlc.arg(status), updated_at = sqlc.arg(at),
  started_at = CASE WHEN sqlc.arg(status)::text = 'live' AND started_at IS NULL THEN sqlc.arg(at) ELSE started_at END,
  completed_at = CASE WHEN sqlc.arg(status)::text = 'completed' THEN sqlc.arg(at) ELSE completed_at END
WHERE id = sqlc.arg(id);

-- name: InsertSessionEvent :exec
INSERT INTO draws.physical_session_events (session_id, action, actor, reason, at) VALUES ($1, $2, $3, $4, $5);

-- name: SessionEvents :many
SELECT * FROM draws.physical_session_events WHERE session_id = $1 ORDER BY at, id;

-- name: SelectionByKey :one
SELECT * FROM draws.physical_selections WHERE draw_id = sqlc.arg(draw_id) AND idempotency_key = sqlc.arg(idempotency_key);

-- name: LockSelection :one
SELECT * FROM draws.physical_selections WHERE id = $1 FOR UPDATE;

-- name: Selections :many
SELECT s.*, e.user_id, t.ticket_number FROM draws.physical_selections s
JOIN draws.draw_entries e ON e.id = s.entry_id JOIN tickets.tickets t ON t.id = e.ticket_id
WHERE s.draw_id = $1 ORDER BY s.seq;

-- name: NextSelectionSeq :one
SELECT coalesce(max(seq), 0)::int + 1 FROM draws.physical_selections WHERE draw_id = $1;

-- name: EntrySelected :one
-- whether an entry is already drawn in this draw (a selection that was not rejected)
SELECT EXISTS (SELECT 1 FROM draws.physical_selections WHERE draw_id = sqlc.arg(draw_id) AND entry_id = sqlc.arg(entry_id) AND status <> 'rejected');

-- name: PlayerHasWon :one
-- whether a player already holds a prize in this draw (a winning selection that was not rejected)
SELECT EXISTS (SELECT 1 FROM draws.physical_selections s JOIN draws.draw_entries e ON e.id = s.entry_id
               WHERE s.draw_id = sqlc.arg(draw_id) AND e.user_id = sqlc.arg(user_id) AND s.outcome = 'winner' AND s.status <> 'rejected');

-- name: InsertSelection :one
INSERT INTO draws.physical_selections (draw_id, session_id, seq, entry_id, entry_no, outcome, prize_rank, amount_kes,
  recorded_by, recorded_at, idempotency_key)
VALUES (sqlc.arg(draw_id), sqlc.arg(session_id), sqlc.arg(seq), sqlc.arg(entry_id), sqlc.arg(entry_no), sqlc.arg(outcome),
  sqlc.narg(prize_rank), sqlc.narg(amount_kes), sqlc.arg(recorded_by), sqlc.arg(recorded_at), sqlc.arg(idempotency_key))
RETURNING *;

-- name: ConfirmSelection :exec
UPDATE draws.physical_selections SET status = 'confirmed', confirmed_by = sqlc.arg(by), confirmed_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND status = 'pending';

-- name: RejectSelection :exec
UPDATE draws.physical_selections SET status = 'rejected', rejected_by = sqlc.arg(by), rejected_at = sqlc.arg(at), reject_reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id) AND status = 'pending';

-- name: InsertException :one
INSERT INTO draws.draw_exceptions (draw_id, session_id, selection_id, kind, announced_no, description, witnesses, evidence, reported_by, reported_at)
VALUES (sqlc.arg(draw_id), sqlc.arg(session_id), sqlc.narg(selection_id), sqlc.arg(kind), sqlc.narg(announced_no), sqlc.arg(description),
  sqlc.arg(witnesses), sqlc.narg(evidence), sqlc.arg(reported_by), sqlc.arg(reported_at))
RETURNING *;

-- name: LockException :one
SELECT * FROM draws.draw_exceptions WHERE id = $1 FOR UPDATE;

-- name: ResolveException :exec
UPDATE draws.draw_exceptions SET status = 'resolved', resolution = sqlc.arg(resolution), resolution_note = sqlc.arg(note),
  resolved_by = sqlc.arg(by), resolved_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND status = 'open';

-- name: Exceptions :many
SELECT * FROM draws.draw_exceptions WHERE draw_id = $1 ORDER BY reported_at, id;

-- name: OpenExceptionCount :one
SELECT count(*)::int FROM draws.draw_exceptions WHERE session_id = $1 AND status = 'open';

-- name: CompletePhysical :exec
UPDATE draws.draws
   SET status = 'conducted', certificate_json = sqlc.arg(certificate_json), certificate_hash = sqlc.arg(certificate_hash), updated_at = sqlc.arg(at)
 WHERE id = sqlc.arg(id) AND status = 'signed' AND selection_method = 'physical';

-- name: InsertMethodRule :one
INSERT INTO draws.method_rules (draw_type, method, reason, created_by, created_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(method), sqlc.arg(reason), sqlc.arg(created_by), sqlc.arg(created_at))
RETURNING *;

-- name: MethodRules :many
SELECT * FROM draws.method_rules ORDER BY created_at DESC, id DESC;

-- name: InsertNumberingRule :one
INSERT INTO draws.numbering_rules (policy, reason, created_by, created_at)
VALUES (sqlc.arg(policy), sqlc.arg(reason), sqlc.arg(created_by), sqlc.arg(created_at))
RETURNING *;

-- name: NumberingRules :many
SELECT * FROM draws.numbering_rules ORDER BY seq DESC;

-- name: LatestNumberingRule :one
SELECT * FROM draws.numbering_rules ORDER BY seq DESC LIMIT 1;

-- name: ReadinessCounter :one
-- a period's entry counter next to what its tickets actually hold: the counter must be at or past every number given
SELECT coalesce((SELECT c.last_no FROM draws.entry_counters c WHERE c.draw_type = sqlc.arg(draw_type) AND c.period_start = sqlc.arg(period_start)), -1)::int AS last_no,
       coalesce((SELECT max(d.entry_no) FROM tickets.ticket_draws d WHERE d.draw_type = sqlc.arg(draw_type) AND d.period_start = sqlc.arg(period_start)), 0)::int AS max_given,
       (SELECT count(*) FROM tickets.ticket_draws d WHERE d.draw_type = sqlc.arg(draw_type) AND d.period_start = sqlc.arg(period_start))::int AS participations,
       (SELECT count(*) FROM tickets.ticket_draws d WHERE d.draw_type = sqlc.arg(draw_type) AND d.period_start = sqlc.arg(period_start) AND d.entry_no IS NULL)::int AS unnumbered;

-- name: RegisterOpen :many
-- the entry register of an open physical draw: its period's paid tickets and their numbers; q matches an entry
-- number or a ticket number; after continues after an entry number
SELECT p.entry_no::int AS entry_no, t.ticket_number, t.id AS ticket_id, t.user_id, coalesce(u.msisdn, '')::text AS msisdn,
       t.created_at, t.status
FROM tickets.ticket_draws p JOIN tickets.tickets t ON t.id = p.ticket_id JOIN identity.users u ON u.id = t.user_id
WHERE p.draw_type = sqlc.arg(draw_type) AND p.period_start = sqlc.arg(period_start) AND p.entry_no IS NOT NULL
  AND (sqlc.narg(entry_no)::int IS NULL OR p.entry_no = sqlc.narg(entry_no)::int)
  AND (sqlc.narg(ticket_number)::text IS NULL OR t.ticket_number = sqlc.narg(ticket_number)::text)
  AND (sqlc.narg(status)::text IS NULL OR t.status = sqlc.narg(status)::text)
  AND p.entry_no > sqlc.arg(after)::int
ORDER BY p.entry_no LIMIT sqlc.arg(max_rows);

-- name: RegisterFrozen :many
-- the entry register of a frozen draw: its manifest's entries (all eligible at the freeze)
SELECT e.entry_no, t.ticket_number, t.id AS ticket_id, e.user_id, coalesce(u.msisdn, '')::text AS msisdn, t.created_at, t.status
FROM draws.draw_entries e JOIN tickets.tickets t ON t.id = e.ticket_id JOIN identity.users u ON u.id = e.user_id
WHERE e.draw_id = sqlc.arg(draw_id)
  AND (sqlc.narg(entry_no)::int IS NULL OR e.entry_no = sqlc.narg(entry_no)::int)
  AND (sqlc.narg(ticket_number)::text IS NULL OR t.ticket_number = sqlc.narg(ticket_number)::text)
  AND e.entry_no > sqlc.arg(after)::int
ORDER BY e.entry_no LIMIT sqlc.arg(max_rows);

-- name: MethodInForce :one
-- the selection method a draw of this type takes when it opens now (ADR 0060): the latest rule, or drand
SELECT coalesce((SELECT m.method FROM draws.method_rules m WHERE m.draw_type = $1 ORDER BY m.created_at DESC, m.id DESC LIMIT 1), 'drand')::text;

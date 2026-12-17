-- name: ConfigAt :one
-- the ticket configuration version in force at an instant
SELECT * FROM tickets.ticket_configs WHERE effective_from <= sqlc.arg(at)::timestamptz
ORDER BY effective_from DESC LIMIT 1;

-- name: ConfigByID :one
SELECT * FROM tickets.ticket_configs WHERE id = $1;

-- name: ListConfigs :many
SELECT * FROM tickets.ticket_configs ORDER BY version DESC;

-- name: InsertConfig :one
INSERT INTO tickets.ticket_configs (version, price_kes, daily_kes, weekly_kes, monthly_kes, quarterly_kes, operator_kes,
                                    charity_kes, max_per_purchase, max_per_day, effective_from, reason, created_by, created_at)
SELECT coalesce(max(version), 0) + 1, sqlc.arg(price_kes), sqlc.arg(daily_kes), sqlc.arg(weekly_kes), sqlc.arg(monthly_kes),
       sqlc.arg(quarterly_kes), sqlc.arg(operator_kes), sqlc.arg(charity_kes), sqlc.arg(max_per_purchase), sqlc.arg(max_per_day),
       sqlc.arg(effective_from), sqlc.arg(reason), sqlc.arg(created_by), sqlc.arg(created_at)
FROM tickets.ticket_configs
RETURNING *;

-- name: PurchaseByKey :one
SELECT * FROM tickets.purchases WHERE user_id = $1 AND idempotency_key = $2;

-- name: InsertPurchase :one
INSERT INTO tickets.purchases (user_id, idempotency_key, quantity, unit_price_kes, total_kes, config_id, created_at, numbering_policy)
VALUES ($1, $2, $3, $4, $5, $6, $7, sqlc.arg(numbering_policy)::text) RETURNING id;

-- name: InsertRaffleTicket :one
-- nothing (no row) when the number is already taken: the caller draws another
INSERT INTO tickets.tickets (ticket_number, user_id, purchase_id, config_id, price_kes, purchase_date, created_at)
VALUES (sqlc.arg(ticket_number), sqlc.arg(user_id), sqlc.arg(purchase_id), sqlc.arg(config_id), sqlc.arg(price_kes),
        sqlc.arg(purchase_date), sqlc.arg(created_at))
ON CONFLICT (ticket_number) DO NOTHING
RETURNING id;

-- name: InsertTicketDraw :exec
-- entry_no is the draw-entry number of a physical draw (ADR 0060), NULL for a drand draw (numbered at its freeze)
INSERT INTO tickets.ticket_draws (ticket_id, draw_type, period_start, period_end, entry_no)
VALUES (sqlc.arg(ticket_id), sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end), sqlc.narg(entry_no));

-- name: OpenEntryCounter :exec
-- makes sure a period's counter exists (at 0, nothing handed out) so that LockEntryCounter can lock it
INSERT INTO draws.entry_counters (draw_type, period_start, last_no)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), 0)
ON CONFLICT (draw_type, period_start) DO NOTHING;

-- name: LockEntryCounter :one
-- a period's last number handed out, its row locked until the purchase commits or rolls back: concurrent purchases
-- of the same period wait here, in the fixed order of the draw types
SELECT last_no FROM draws.entry_counters
WHERE draw_type = sqlc.arg(draw_type) AND period_start = sqlc.arg(period_start)
FOR UPDATE;

-- name: AllocateEntryNos :one
-- takes n draw-entry numbers of a period atomically (the counter's row lock orders concurrent purchases): the
-- numbers are last_no - n + 1 .. last_no, never handed out again; a number in that range that no participation takes
-- (skipped so that one ticket's numbers all differ, tickets.PlanEntryNos) stays unused for good
INSERT INTO draws.entry_counters AS c (draw_type, period_start, last_no)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(n)::int)
ON CONFLICT (draw_type, period_start) DO UPDATE SET last_no = c.last_no + EXCLUDED.last_no
RETURNING last_no;

-- name: TicketsBoughtOn :one
SELECT count(*)::int FROM tickets.tickets WHERE user_id = $1 AND purchase_date = $2 AND status = 'paid';

-- name: EnsureOpenDraw :exec
-- the draw takes the selection method in force for its type (ADR 0060); it never changes afterwards
INSERT INTO draws.draws (draw_type, period_start, period_end, selection_method, created_at, updated_at)
VALUES (sqlc.arg(draw_type), sqlc.arg(period_start), sqlc.arg(period_end),
        coalesce((SELECT m.method FROM draws.method_rules m WHERE m.draw_type = sqlc.arg(draw_type)
                  ORDER BY m.created_at DESC, m.id DESC LIMIT 1), 'drand'),
        sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (draw_type, period_start) WHERE status <> 'voided' DO NOTHING;

-- name: LiveDrawStatus :one
SELECT id, status, period_end, frozen_at, selection_method FROM draws.draws WHERE draw_type = $1 AND period_start = $2 AND status <> 'voided';

-- name: TicketRow :one
SELECT t.id, t.user_id, t.ticket_number, t.purchase_id, t.price_kes, t.status, t.created_at, t.purchase_date,
       c.version AS config_version, t.config_id, t.refunded_at, t.refunded_by, t.refund_reason,
       -- what this ticket gave each jackpot: its own configuration's, never the one in force now
       c.daily_kes, c.weekly_kes, c.monthly_kes, c.quarterly_kes,
       -- the numbering policy the purchase was sold under (ADR 0062); empty before migration 00077
       coalesce(p.numbering_policy, '')::text AS numbering_policy
FROM tickets.tickets t JOIN tickets.ticket_configs c ON c.id = t.config_id JOIN tickets.purchases p ON p.id = t.purchase_id
WHERE t.id::text = sqlc.arg(key)::text OR t.ticket_number = sqlc.arg(key)::text;

-- name: LockTicket :one
SELECT id FROM tickets.tickets WHERE id = $1 FOR UPDATE;

-- name: PurchaseTickets :many
SELECT t.id FROM tickets.tickets t WHERE t.purchase_id = $1 ORDER BY t.created_at, t.id;

-- name: ListUserTickets :many
-- newest first; before (a ticket id) continues a page
SELECT t.id FROM tickets.tickets t
WHERE t.user_id = sqlc.arg(user_id)
  AND (sqlc.narg(before)::uuid IS NULL
       OR (t.created_at, t.id) < (SELECT b.created_at, b.id FROM tickets.tickets b WHERE b.id = sqlc.narg(before)::uuid))
ORDER BY t.created_at DESC, t.id DESC
LIMIT sqlc.arg(max_rows);

-- name: SearchTickets :many
-- staff search: by number (prefix), by player, newest first
SELECT t.id FROM tickets.tickets t
WHERE (sqlc.narg(user_id)::uuid IS NULL OR t.user_id = sqlc.narg(user_id)::uuid)
  AND (sqlc.narg(number)::text IS NULL OR t.ticket_number LIKE sqlc.narg(number)::text || '%')
  AND (sqlc.narg(status)::text IS NULL OR t.status = sqlc.narg(status)::text)
  AND (sqlc.narg(before)::uuid IS NULL
       OR (t.created_at, t.id) < (SELECT b.created_at, b.id FROM tickets.tickets b WHERE b.id = sqlc.narg(before)::uuid))
ORDER BY t.created_at DESC, t.id DESC
LIMIT sqlc.arg(max_rows);

-- name: SetRefunded :exec
UPDATE tickets.tickets SET status = 'refunded', refunded_at = sqlc.arg(at), refunded_by = sqlc.arg(by), refund_reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id) AND status = 'paid';

-- name: TicketParticipation :many
-- a ticket's four draws: the live (or, if every one was voided, the latest) draw of each period, its entry number
-- there (a physical draw's from payment, a drand draw's from its freeze) and its prize. A physical draw's prizes show
-- only once two officials have approved them (ADR 0060); fell_back says it was drawn digitally instead (ADR 0061).
SELECT p.draw_type, p.period_start, p.period_end,
       coalesce(d.id::text, '')::text AS draw_id, coalesce(d.status, 'scheduled')::text AS draw_status,
       coalesce(d.selection_method, 'drand')::text AS selection_method, (d.fallback_at IS NOT NULL)::bool AS fell_back,
       coalesce(e.entry_no, p.entry_no, 0)::int AS entry_no, coalesce(m.number_width, 0)::int AS number_width,
       coalesce(r.prize_rank, 0)::int AS prize_rank, coalesce(r.amount_kes, 0)::bigint AS prize_kes
FROM tickets.ticket_draws p
LEFT JOIN LATERAL (SELECT x.id, x.status, x.selection_method, x.fallback_at FROM draws.draws x
                   WHERE x.draw_type = p.draw_type AND x.period_start = p.period_start
                   ORDER BY (x.status = 'voided'), x.created_at DESC LIMIT 1) d ON true
LEFT JOIN draws.draw_entries e ON e.draw_id = d.id AND e.ticket_id = p.ticket_id
LEFT JOIN draws.manifests m ON m.draw_id = d.id
LEFT JOIN draws.draw_results r ON r.entry_id = e.id AND (d.selection_method = 'drand' OR d.status IN ('approved','paid'))
WHERE p.ticket_id = $1
ORDER BY array_position(ARRAY['daily','weekly','monthly','quarterly'], p.draw_type);

-- Reconciliation. Each mismatch query returns the ids that break an invariant; each must return nothing.

-- name: RaffleTicketsWithoutJournals :many
-- every raffle ticket has exactly its purchase and allocation journals
SELECT t.id FROM tickets.tickets t
WHERE (SELECT count(*) FROM ledger.ledger_journals j WHERE j.reference_type = 'ticket' AND j.reference_id = t.id
         AND j.kind IN ('ticket_purchase','ticket_allocation')) <> 2
ORDER BY t.id;

-- name: RaffleAllocationMismatch :many
-- what each ticket's allocation credited to each account is what its configuration version says
SELECT t.id FROM tickets.tickets t
JOIN tickets.ticket_configs c ON c.id = t.config_id
JOIN ledger.ledger_journals j ON j.kind = 'ticket_allocation' AND j.reference_type = 'ticket' AND j.reference_id = t.id
JOIN ledger.ledger_entries e ON e.journal_id = j.id
JOIN ledger.ledger_accounts a ON a.id = e.account_id
GROUP BY t.id, t.price_kes, c.daily_kes, c.weekly_kes, c.monthly_kes, c.quarterly_kes, c.operator_kes, c.charity_kes
HAVING coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'TICKET_SALES_CLEARING' AND e.direction = 'D'), 0) <> t.price_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'PRIZE_POOL_DAILY' AND e.direction = 'C'), 0) <> c.daily_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'PRIZE_POOL_WEEKLY' AND e.direction = 'C'), 0) <> c.weekly_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'PRIZE_POOL_MONTHLY' AND e.direction = 'C'), 0) <> c.monthly_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'PRIZE_POOL_QUARTERLY' AND e.direction = 'C'), 0) <> c.quarterly_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'TICKET_REVENUE' AND e.direction = 'C'), 0) <> c.operator_kes
    OR coalesce(sum(e.amount_kes) FILTER (WHERE a.code = 'CHARITY_PAYABLE' AND e.direction = 'C'), 0) <> c.charity_kes
ORDER BY t.id;

-- name: RefundedWithoutRefundJournal :many
SELECT t.id FROM tickets.tickets t
WHERE (t.status = 'refunded') <> EXISTS (SELECT 1 FROM ledger.ledger_journals j
      WHERE j.kind = 'ticket_refund' AND j.reference_type = 'ticket' AND j.reference_id = t.id)
ORDER BY t.id;

-- name: TicketsWithoutFourDraws :many
SELECT t.id FROM tickets.tickets t
WHERE (SELECT count(*) FROM tickets.ticket_draws p WHERE p.ticket_id = t.id) <> 4
ORDER BY t.id;

-- name: PurchaseQuantityMismatch :many
SELECT p.id FROM tickets.purchases p
WHERE p.quantity <> (SELECT count(*) FROM tickets.tickets t WHERE t.purchase_id = p.id)
ORDER BY p.id;

-- name: ClearingBalance :one
-- TICKET_SALES_CLEARING is emptied by each allocation in the same transaction, so it is always zero
SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)::bigint
FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = 'TICKET_SALES_CLEARING';

-- name: RaffleTotals :one
SELECT count(*) FILTER (WHERE status = 'paid')::bigint AS paid, count(*) FILTER (WHERE status = 'refunded')::bigint AS refunded,
       coalesce(sum(price_kes) FILTER (WHERE status = 'paid'), 0)::bigint AS paid_kes
FROM tickets.tickets;

-- name: InsertReconciliationRun :exec
INSERT INTO tickets.reconciliation_runs (ran_at, ok, report) VALUES ($1, $2, $3);

-- name: SpentSince :one
-- what a player has spent on tickets since an instant (refunded tickets do not count): a spending limit's window
SELECT coalesce(sum(price_kes), 0)::bigint FROM tickets.tickets
WHERE user_id = sqlc.arg(user_id) AND status = 'paid' AND created_at >= sqlc.arg(since)::timestamptz;

-- name: InsertMpesaOrder :exec
-- the tickets an M-Pesa top-up pays for (ADR 0057), recorded in the top-up's own transaction
INSERT INTO tickets.mpesa_orders (payment_id, user_id, quantity, unit_price_kes, created_at)
VALUES (sqlc.arg(payment_id), sqlc.arg(user_id), sqlc.arg(quantity), sqlc.arg(unit_price_kes), sqlc.arg(created_at));

-- name: LockWaitingMpesaOrder :one
SELECT * FROM tickets.mpesa_orders WHERE payment_id = $1 AND status = 'waiting' FOR UPDATE;

-- name: SettleMpesaOrder :exec
UPDATE tickets.mpesa_orders SET status = sqlc.arg(status), reason = sqlc.narg(reason), purchase_id = sqlc.narg(purchase_id),
       settled_at = sqlc.arg(at)::timestamptz
WHERE payment_id = sqlc.arg(payment_id) AND status = 'waiting';

-- name: MpesaOrders :many
-- a player's M-Pesa ticket orders for the given top-ups
SELECT * FROM tickets.mpesa_orders WHERE user_id = sqlc.arg(user_id) AND payment_id = ANY(sqlc.arg(payment_ids)::uuid[]);

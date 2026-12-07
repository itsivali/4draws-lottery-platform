-- name: InsertAuditEvent :exec
INSERT INTO audit.audit_log (actor_type, actor_id, action, entity_type, entity_id, details)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ChainHead :one
-- the last link, or seq 0 when nothing is sealed yet
SELECT coalesce(max(seq), 0)::bigint AS seq,
       coalesce((SELECT c.mac FROM audit.audit_chain c ORDER BY c.seq DESC LIMIT 1), ''::bytea)::bytea AS mac,
       (SELECT c.sealed_at FROM audit.audit_chain c ORDER BY c.seq DESC LIMIT 1)::timestamptz AS sealed_at
FROM audit.audit_chain;

-- name: UnsealedAudit :many
-- audit rows not yet in the chain, oldest first; only rows from after since are looked at (the last seal less a
-- margin for transactions that committed late)
SELECT l.id, l.at, l.actor_type, l.actor_id, l.action, l.entity_type, l.entity_id, l.details::text AS details
FROM audit.audit_log l
WHERE l.at >= sqlc.arg(since)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM audit.audit_chain c WHERE c.audit_id = l.id)
ORDER BY l.id
LIMIT sqlc.arg(max_rows);

-- name: InsertChainLink :exec
INSERT INTO audit.audit_chain (seq, audit_id, mac, sealed_at) VALUES ($1, $2, $3, $4);

-- name: ChainPage :many
-- links after a seq with the rows they seal (a row missing from the log comes back with a null id)
SELECT c.seq, c.audit_id, c.mac, l.id AS row_id, l.at, l.actor_type, l.actor_id, l.action, l.entity_type, l.entity_id,
       coalesce(l.details::text, '')::text AS details
FROM audit.audit_chain c LEFT JOIN audit.audit_log l ON l.id = c.audit_id
WHERE c.seq > sqlc.arg(after)
ORDER BY c.seq
LIMIT sqlc.arg(max_rows);

-- name: UnsealedBefore :many
-- audit rows older than before that no link seals: written after the log was sealed past them, or slipped in
SELECT l.id FROM audit.audit_log l
WHERE l.at < sqlc.arg(before)::timestamptz AND NOT EXISTS (SELECT 1 FROM audit.audit_chain c WHERE c.audit_id = l.id)
ORDER BY l.id LIMIT 100;

-- name: InsertChainCheck :exec
INSERT INTO audit.audit_chain_checks (ran_at, ok, report) VALUES ($1, $2, $3);

-- name: LatestChainCheck :one
SELECT ran_at, ok, report FROM audit.audit_chain_checks ORDER BY ran_at DESC, id DESC LIMIT 1;

-- name: CancelPendingLimits :exec
UPDATE rg.limits SET cancelled_at = sqlc.arg(at)
WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND period = sqlc.arg(period) AND effective_from > sqlc.arg(at)
  AND cancelled_at IS NULL;

-- name: UpsertLimit :exec
INSERT INTO rg.limits (user_id, kind, period, amount_kes, effective_from, requested_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, kind, period, effective_from) DO UPDATE
   SET amount_kes = EXCLUDED.amount_kes, requested_at = EXCLUDED.requested_at, cancelled_at = NULL;

-- name: ListLimits :many
SELECT period, amount_kes, effective_from FROM rg.limits
WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND cancelled_at IS NULL ORDER BY period, effective_from;

-- name: InsertRestriction :exec
INSERT INTO rg.restrictions (user_id, kind, starts_at, ends_at) VALUES ($1, $2, $3, $4);

-- name: ActiveRestrictions :many
SELECT kind, starts_at, ends_at FROM rg.restrictions
WHERE user_id = $1 AND starts_at <= $2 AND (ends_at IS NULL OR ends_at > $2);

-- name: RealityCheckInterval :one
SELECT interval_minutes FROM rg.reality_checks WHERE user_id = $1;

-- name: UpsertRealityCheck :exec
INSERT INTO rg.reality_checks (user_id, interval_minutes, updated_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET interval_minutes = EXCLUDED.interval_minutes, updated_at = EXCLUDED.updated_at;

-- name: TouchActiveMinute :exec
-- counts a minute of activity once: a request in a minute already counted changes nothing
INSERT INTO rg.active_days (user_id, day, minutes, last_minute) VALUES (sqlc.arg(user_id), sqlc.arg(day), 1, sqlc.arg(minute))
ON CONFLICT (user_id, day) DO UPDATE SET minutes = LEAST(rg.active_days.minutes + 1, 1440), last_minute = EXCLUDED.last_minute
WHERE rg.active_days.last_minute < EXCLUDED.last_minute;

-- name: ActiveMinutes :one
SELECT coalesce((SELECT minutes FROM rg.active_days WHERE user_id = sqlc.arg(user_id) AND day = sqlc.arg(day)), 0)::int;

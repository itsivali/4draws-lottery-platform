-- name: NextReference :one
SELECT nextval('complaints.reference_seq')::bigint;

-- name: InsertComplaint :one
INSERT INTO complaints.complaints (reference, user_id, contact, channel, category, subject, description, related, status,
  acknowledge_by, answer_by, created_by, created_at, updated_at)
VALUES (sqlc.arg(reference), sqlc.narg(user_id), sqlc.arg(contact), sqlc.arg(channel), sqlc.arg(category), sqlc.arg(subject),
  sqlc.arg(description), sqlc.arg(related), 'open', sqlc.arg(acknowledge_by), sqlc.arg(answer_by), sqlc.arg(created_by), sqlc.arg(at), sqlc.arg(at))
RETURNING id;

-- name: GetComplaint :one
SELECT * FROM complaints.complaints WHERE id = $1;

-- name: LockComplaint :one
SELECT * FROM complaints.complaints WHERE id = $1 FOR UPDATE;

-- name: SetComplaintState :exec
UPDATE complaints.complaints
   SET status = sqlc.arg(status), assigned_to = sqlc.narg(assigned_to), acknowledged_at = sqlc.narg(acknowledged_at),
       resolved_at = sqlc.narg(resolved_at), outcome = sqlc.arg(outcome), upheld = sqlc.narg(upheld), updated_at = sqlc.arg(at)
 WHERE id = sqlc.arg(id);

-- name: InsertComplaintEvent :exec
INSERT INTO complaints.events (complaint_id, kind, body, to_player, actor, at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: ComplaintEvents :many
SELECT id, kind, body, to_player, actor, at FROM complaints.events WHERE complaint_id = $1 ORDER BY id;

-- name: PlayerComplaints :many
SELECT * FROM complaints.complaints WHERE user_id = $1 ORDER BY created_at DESC LIMIT 50;

-- name: ListComplaints :many
-- the queue: open ones (by the soonest deadline) or the closed ones (newest first)
SELECT * FROM complaints.complaints
WHERE (sqlc.arg(closed)::boolean AND status IN ('resolved','escalated'))
   OR (NOT sqlc.arg(closed)::boolean AND status NOT IN ('resolved','escalated'))
ORDER BY CASE WHEN sqlc.arg(closed)::boolean THEN NULL ELSE answer_by END, created_at DESC
LIMIT 500;

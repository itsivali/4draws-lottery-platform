-- name: LatestModeChange :one
SELECT c.id, c.mode, c.reason, c.changed_by, c.created_at, r.licence_reference
  FROM compliance.mode_changes c
  LEFT JOIN compliance.live_requests r ON r.id = c.live_request_id
 ORDER BY c.created_at DESC, c.id DESC
 LIMIT 1;

-- name: ModeHistory :many
SELECT c.id, c.mode, c.reason, c.changed_by, c.created_at, r.licence_reference
  FROM compliance.mode_changes c
  LEFT JOIN compliance.live_requests r ON r.id = c.live_request_id
 ORDER BY c.created_at DESC, c.id DESC
 LIMIT sqlc.arg(lim);

-- name: InsertModeChange :one
INSERT INTO compliance.mode_changes (mode, live_request_id, reason, changed_by, created_at)
VALUES (sqlc.arg(mode), sqlc.narg(live_request_id), sqlc.arg(reason), sqlc.arg(changed_by), sqlc.arg(at))
RETURNING id;

-- name: InsertLiveRequest :one
INSERT INTO compliance.live_requests (licence_reference, approval_reference, evidence_sha256, evidence_location, reason, requested_by, created_at)
VALUES (sqlc.arg(licence_reference), sqlc.arg(approval_reference), sqlc.arg(evidence_sha256), sqlc.arg(evidence_location),
        sqlc.arg(reason), sqlc.arg(requested_by), sqlc.arg(at))
RETURNING id;

-- name: GetLiveRequest :one
SELECT r.id, r.licence_reference, r.approval_reference, r.evidence_sha256, r.evidence_location, r.reason, r.requested_by,
       r.created_at, a.approved_by, a.created_at AS approved_at
  FROM compliance.live_requests r
  LEFT JOIN compliance.live_approvals a ON a.request_id = r.id
 WHERE r.id = sqlc.arg(id);

-- name: OpenLiveRequests :many
SELECT r.id, r.licence_reference, r.approval_reference, r.evidence_sha256, r.evidence_location, r.reason, r.requested_by, r.created_at
  FROM compliance.live_requests r
 WHERE NOT EXISTS (SELECT 1 FROM compliance.live_approvals a WHERE a.request_id = r.id)
   AND r.created_at > sqlc.arg(since)
 ORDER BY r.created_at DESC;

-- name: InsertLiveApproval :exec
INSERT INTO compliance.live_approvals (request_id, approved_by, created_at) VALUES (sqlc.arg(request_id), sqlc.arg(approved_by), sqlc.arg(at));

-- name: InsertGeoSignal :exec
INSERT INTO compliance.geo_signals (user_id, action, country, refused, observed_at)
VALUES (sqlc.narg(user_id), sqlc.arg(action), sqlc.narg(country), sqlc.arg(refused), sqlc.arg(at));

-- name: GeoSignals :many
-- An account's geo signals, newest first.
SELECT action, country, refused, observed_at FROM compliance.geo_signals
WHERE user_id = sqlc.arg(user_id) ORDER BY id DESC LIMIT sqlc.arg(max_rows);

-- name: LatestAreaSwitches :many
SELECT DISTINCT ON (area) id, area, paused, reason, changed_by, created_at
FROM compliance.area_switches
ORDER BY area, created_at DESC, id DESC;

-- name: InsertAreaSwitch :one
INSERT INTO compliance.area_switches (area, paused, reason, changed_by, created_at)
VALUES (@area, @paused, @reason, @changed_by, @at)
RETURNING id;

-- name: AreaPaused :one
SELECT paused FROM compliance.area_switches WHERE area = @area ORDER BY created_at DESC, id DESC LIMIT 1;

-- The compliance register (ADR 0049).

-- name: ListRequirements :many
SELECT r.id, r.area, r.requirement, r.source, r.basis, r.kind, r.control, r.status, r.owner, r.review_due, r.notes,
       r.updated_at, r.updated_by,
       (SELECT count(*) FROM compliance.requirement_evidence e WHERE e.requirement_id = r.id)::int AS evidence
FROM compliance.requirements r
ORDER BY array_position(ARRAY['Gambling law','Data protection','AML','Store policy'], r.area), r.area, r.id;

-- name: LockRequirement :one
SELECT id, area, requirement, source, basis, kind, control, status, owner, review_due, notes, updated_at, updated_by
FROM compliance.requirements WHERE id = $1 FOR UPDATE;

-- name: UpdateRequirement :exec
UPDATE compliance.requirements
   SET status = sqlc.arg(status), owner = sqlc.arg(owner), review_due = sqlc.narg(review_due), notes = sqlc.arg(notes),
       control = sqlc.arg(control), updated_at = sqlc.arg(at), updated_by = sqlc.arg(by)
 WHERE id = sqlc.arg(id);

-- name: InsertRequirementChange :exec
INSERT INTO compliance.requirement_changes (requirement_id, changes, reason, changed_by, at) VALUES ($1, $2, $3, $4, $5);

-- name: RequirementChanges :many
SELECT id, changes, reason, changed_by, at FROM compliance.requirement_changes WHERE requirement_id = $1 ORDER BY id DESC LIMIT 100;

-- name: InsertEvidence :one
INSERT INTO compliance.requirement_evidence (requirement_id, title, location, sha256, added_by, added_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING id;

-- name: RequirementEvidence :many
SELECT id, title, location, sha256, added_by, added_at FROM compliance.requirement_evidence
WHERE requirement_id = $1 ORDER BY added_at DESC, id DESC;

-- name: ListLicences :many
SELECT id, name, issuer, reference, status, issued_on, expires_on, document_location, document_sha256, notes, created_at,
       updated_at, updated_by
FROM compliance.licences ORDER BY expires_on NULLS LAST, name;

-- name: LockLicence :one
SELECT id, name, issuer, reference, status, issued_on, expires_on, document_location, document_sha256, notes, created_at,
       updated_at, updated_by
FROM compliance.licences WHERE id = $1 FOR UPDATE;

-- name: InsertLicence :one
INSERT INTO compliance.licences (name, issuer, reference, status, issued_on, expires_on, document_location, document_sha256,
  notes, created_at, updated_at, updated_by)
VALUES (sqlc.arg(name), sqlc.arg(issuer), sqlc.arg(reference), sqlc.arg(status), sqlc.narg(issued_on), sqlc.narg(expires_on),
  sqlc.arg(document_location), sqlc.narg(document_sha256), sqlc.arg(notes), sqlc.arg(at), sqlc.arg(at), sqlc.arg(by))
RETURNING id;

-- name: UpdateLicence :exec
UPDATE compliance.licences
   SET name = sqlc.arg(name), issuer = sqlc.arg(issuer), reference = sqlc.arg(reference), status = sqlc.arg(status),
       issued_on = sqlc.narg(issued_on), expires_on = sqlc.narg(expires_on), document_location = sqlc.arg(document_location),
       document_sha256 = sqlc.narg(document_sha256), notes = sqlc.arg(notes), updated_at = sqlc.arg(at), updated_by = sqlc.arg(by)
 WHERE id = sqlc.arg(id);

-- name: InsertLicenceChange :exec
INSERT INTO compliance.licence_changes (licence_id, changes, reason, changed_by, at) VALUES ($1, $2, $3, $4, $5);

-- name: LicenceChanges :many
SELECT id, changes, reason, changed_by, at FROM compliance.licence_changes WHERE licence_id = $1 ORDER BY id DESC LIMIT 100;

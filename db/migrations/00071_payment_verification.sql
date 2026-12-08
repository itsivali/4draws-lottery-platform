-- +goose Up
-- STK top-up verification you can follow and that cannot run away (ADR 0054). Each top-up records when its prompt was
-- attempted and accepted, when Safaricom called back, how many status queries were made, what the last one found,
-- when the next is due, and who holds the right to make it (a short lease, so two workers or a worker and an operator
-- never query one payment at once). The columns are new and nullable (or default 0), so adding them rewrites nothing.
ALTER TABLE payments.payments
  ADD COLUMN push_attempted_at    timestamptz,
  ADD COLUMN stk_sent_at          timestamptz,
  ADD COLUMN callback_received_at timestamptz,
  ADD COLUMN verify_attempts      integer NOT NULL DEFAULT 0,
  ADD COLUMN last_verify_at       timestamptz,
  ADD COLUMN last_verify_result   text,
  ADD COLUMN next_verify_at       timestamptz,
  ADD COLUMN verify_lease_until   timestamptz,
  ADD COLUMN settled_at           timestamptz;

-- An existing STK top-up may have had its prompt sent: a push attempted under the old code left no marker, and without
-- one a top-up with no checkout id would be failed as "never sent". Only a top-up still initiated within the last
-- minute is left unmarked: its push job is most likely still queued, and must be free to send the one prompt.
UPDATE payments.payments SET push_attempted_at = created_at
 WHERE channel = 'stk' AND push_attempted_at IS NULL
   AND (status <> 'initiated' OR checkout_request_id IS NOT NULL OR created_at < now() - interval '1 minute');

-- Status transitions are already guarded by payments.check_transition (migration 00046, ADR 0028).

-- the verify sweep and the back office look for pending top-ups by when they are next due
CREATE INDEX payments_next_verify_idx ON payments.payments (next_verify_at) WHERE status IN ('initiated','stk_sent','callback_received');

-- +goose Down
DROP INDEX IF EXISTS payments.payments_next_verify_idx;
ALTER TABLE payments.payments
  DROP COLUMN settled_at,
  DROP COLUMN verify_lease_until,
  DROP COLUMN next_verify_at,
  DROP COLUMN last_verify_result,
  DROP COLUMN last_verify_at,
  DROP COLUMN verify_attempts,
  DROP COLUMN callback_received_at,
  DROP COLUMN stk_sent_at,
  DROP COLUMN push_attempted_at;

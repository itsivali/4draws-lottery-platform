-- +goose Up
-- Spending limits on tickets beside deposit limits (responsible gambling, Phase 6). Same periods (daily, weekly,
-- monthly on Africa/Nairobi calendar windows) and the same rule: lowering applies at once, raising waits out the
-- cooling-off. Existing rows are deposit limits.
ALTER TABLE rg.limits ADD COLUMN kind text NOT NULL DEFAULT 'deposit' CHECK (kind IN ('deposit', 'spend'));
ALTER TABLE rg.limits DROP CONSTRAINT limits_user_period_from_key;
ALTER TABLE rg.limits ADD CONSTRAINT limits_user_kind_period_from_key UNIQUE (user_id, kind, period, effective_from);

-- what a player has spent on tickets since an instant: the spending limit's window (tickets.SpentSince)
CREATE INDEX tickets_user_paid_created_idx ON tickets.tickets (user_id, created_at) WHERE status = 'paid';

-- +goose Down
DROP INDEX IF EXISTS tickets.tickets_user_paid_created_idx;
DELETE FROM rg.limits WHERE kind = 'spend';
ALTER TABLE rg.limits DROP CONSTRAINT limits_user_kind_period_from_key;
ALTER TABLE rg.limits ADD CONSTRAINT limits_user_period_from_key UNIQUE (user_id, period, effective_from);
ALTER TABLE rg.limits DROP COLUMN kind;

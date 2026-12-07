-- +goose Up
-- Loss limits beside deposit and spending limits (responsible gambling, Phase 6): what a player spends on tickets less
-- the prizes they win, on the same periods and with the same cooling-off on raises.
ALTER TABLE rg.limits DROP CONSTRAINT limits_kind_check;
ALTER TABLE rg.limits ADD CONSTRAINT limits_kind_check CHECK (kind IN ('deposit', 'spend', 'loss'));

-- Reality checks: how often the app stops a player to show how long they have played and what they spent and won.
-- A player without a row gets the default (60 minutes); the reminder can be spaced out but not turned off.
CREATE TABLE rg.reality_checks (
  user_id           uuid PRIMARY KEY REFERENCES identity.users (id),
  interval_minutes  integer NOT NULL CHECK (interval_minutes IN (15, 30, 60, 120)),
  updated_at        timestamptz NOT NULL
);

-- the prizes a player has won since an instant: a loss limit's window and a reality check (draws.WonSince)
CREATE INDEX draw_entries_user_idx ON draws.draw_entries (user_id);

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT, UPDATE ON rg.reality_checks TO app_api, app_worker;
  GRANT SELECT ON rg.reality_checks TO app_readonly;
  ALTER TABLE rg.reality_checks OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS draws.draw_entries_user_idx;
DROP TABLE IF EXISTS rg.reality_checks;
DELETE FROM rg.limits WHERE kind = 'loss';
ALTER TABLE rg.limits DROP CONSTRAINT limits_kind_check;
ALTER TABLE rg.limits ADD CONSTRAINT limits_kind_check CHECK (kind IN ('deposit', 'spend'));

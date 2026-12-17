-- +goose Up
-- Session (play-time) limits (ADR 0064; LN 112 reg 84, GCA-08). A player chooses how many minutes a Nairobi day they
-- may be active; once the day's active minutes reach it, buying tickets and starting top-ups are refused until
-- midnight. A lower limit applies at once, a higher one after the cooling-off, like every limit. The minutes are the
-- limit's amount (rg.limits.amount_kes holds minutes for kind 'session').
ALTER TABLE rg.limits DROP CONSTRAINT limits_kind_check;
ALTER TABLE rg.limits ADD CONSTRAINT limits_kind_check CHECK (kind IN ('deposit', 'spend', 'loss', 'session'));
ALTER TABLE rg.limits ADD CONSTRAINT limits_session_daily CHECK (kind <> 'session' OR (period = 'daily' AND amount_kes BETWEEN 15 AND 1440));

-- Active time: one row per player and Nairobi day, counting the distinct minutes in which the player made a signed-in
-- request. Signing out and in again does not reset it; gaps are not counted.
CREATE TABLE rg.active_days (
  user_id      uuid NOT NULL REFERENCES identity.users (id),
  day          date NOT NULL,
  minutes      integer NOT NULL CHECK (minutes BETWEEN 0 AND 1440),
  last_minute  timestamptz NOT NULL,
  PRIMARY KEY (user_id, day)
);

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT, UPDATE ON rg.active_days TO app_api, app_worker;
  GRANT SELECT ON rg.active_days TO app_readonly;
  ALTER TABLE rg.active_days OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE rg.active_days;
DELETE FROM rg.limits WHERE kind = 'session';
ALTER TABLE rg.limits DROP CONSTRAINT limits_session_daily;
ALTER TABLE rg.limits DROP CONSTRAINT limits_kind_check;
ALTER TABLE rg.limits ADD CONSTRAINT limits_kind_check CHECK (kind IN ('deposit', 'spend', 'loss'));

-- +goose Up
-- Sandbox phone confirmation (ADR 0052, amended 2026-12-15): a player's phone is proved by their first credited M-Pesa
-- top-up, which Safaricom's sandbox has not delivered since 3 December 2026; without it a new test account cannot buy
-- tickets from its wallet. While the platform runs in sandbox mode an admin may confirm a test account's phone, with a
-- reason. Each confirmation is kept here; none is accepted once the platform has ever operated live.
CREATE TABLE identity.sandbox_phone_confirmations (
  id            uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  user_id       uuid NOT NULL REFERENCES identity.users (id),
  msisdn        text NOT NULL,
  reason        text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  confirmed_by  text NOT NULL,
  confirmed_at  timestamptz NOT NULL
);
CREATE INDEX sandbox_phone_confirmations_user_idx ON identity.sandbox_phone_confirmations (user_id);
CREATE TRIGGER sandbox_phone_confirmations_append_only BEFORE UPDATE OR DELETE ON identity.sandbox_phone_confirmations
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- +goose StatementBegin
CREATE FUNCTION identity.no_sandbox_phone_after_live() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM compliance.mode_changes WHERE mode = 'live') THEN
    RAISE EXCEPTION 'identity: no sandbox phone confirmations once the platform has operated live' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER sandbox_phone_confirmations_not_after_live BEFORE INSERT ON identity.sandbox_phone_confirmations
  FOR EACH ROW EXECUTE FUNCTION identity.no_sandbox_phone_after_live();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON identity.sandbox_phone_confirmations TO app_api, app_worker;
  GRANT SELECT ON identity.sandbox_phone_confirmations TO app_readonly;
  ALTER TABLE identity.sandbox_phone_confirmations OWNER TO app_migrator;
  ALTER FUNCTION identity.no_sandbox_phone_after_live() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS identity.sandbox_phone_confirmations;
DROP FUNCTION IF EXISTS identity.no_sandbox_phone_after_live();

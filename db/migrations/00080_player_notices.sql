-- +goose Up
-- In-app notices to players (ADR 0066): the raffle numbers of tickets just bought, a draw about to start with the
-- player's numbers in it, and a draw's result. One notice per player, kind and subject (a purchase or a draw), written
-- by the worker; the player reads them in the app and can switch each kind off. A notice is never changed except to
-- record that it was read.
CREATE SCHEMA IF NOT EXISTS notices;

CREATE TABLE notices.notices (
  id          uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  user_id     uuid NOT NULL REFERENCES identity.users (id),
  kind        text NOT NULL CHECK (kind IN ('tickets','draw_day','results')),
  subject_id  uuid NOT NULL, -- the purchase (tickets) or the draw (draw_day, results)
  title       text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
  body        text NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
  data        jsonb NOT NULL DEFAULT '{}',
  created_at  timestamptz NOT NULL,
  read_at     timestamptz,
  CONSTRAINT notices_once UNIQUE (user_id, kind, subject_id)
);
CREATE INDEX notices_user_idx ON notices.notices (user_id, created_at DESC, id DESC);
CREATE INDEX notices_unread_idx ON notices.notices (user_id) WHERE read_at IS NULL;

-- a kind a player switched off (no row: on)
CREATE TABLE notices.preferences (
  user_id     uuid NOT NULL REFERENCES identity.users (id),
  kind        text NOT NULL CHECK (kind IN ('tickets','draw_day','results')),
  enabled     boolean NOT NULL,
  updated_at  timestamptz NOT NULL,
  PRIMARY KEY (user_id, kind)
);

-- +goose StatementBegin
CREATE FUNCTION notices.guard_notice() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'notice %: notices are never deleted', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF (NEW.id, NEW.user_id, NEW.kind, NEW.subject_id, NEW.title, NEW.body, NEW.data, NEW.created_at)
     IS DISTINCT FROM (OLD.id, OLD.user_id, OLD.kind, OLD.subject_id, OLD.title, OLD.body, OLD.data, OLD.created_at)
     OR (OLD.read_at IS NOT NULL AND NEW.read_at IS DISTINCT FROM OLD.read_at) THEN
    RAISE EXCEPTION 'notice %: only an unread notice can be marked read', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER notices_guard BEFORE UPDATE OR DELETE ON notices.notices FOR EACH ROW EXECUTE FUNCTION notices.guard_notice();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT USAGE ON SCHEMA notices TO app_api, app_worker, app_readonly;
  GRANT SELECT, INSERT, UPDATE ON notices.notices TO app_api, app_worker;
  GRANT SELECT, INSERT, UPDATE ON notices.preferences TO app_api, app_worker;
  GRANT SELECT ON notices.notices, notices.preferences TO app_readonly;
  ALTER SCHEMA notices OWNER TO app_migrator;
  ALTER TABLE notices.notices OWNER TO app_migrator;
  ALTER TABLE notices.preferences OWNER TO app_migrator;
  ALTER FUNCTION notices.guard_notice() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA IF EXISTS notices CASCADE;

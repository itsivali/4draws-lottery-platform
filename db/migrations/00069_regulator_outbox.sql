-- +goose Up
-- The regulator boundary (ADR 0051). The Gambling Regulatory Authority has published no interface yet. What it will
-- need is collected here as reports (draw results, a daily return, the audit chain's head, complaints referred to it),
-- each once, with the SHA-256 of what was collected. An adapter sends them once an interface exists; until then staff
-- download a report and record its manual submission. A report's contents never change; only its submission is
-- recorded on it.
CREATE SCHEMA IF NOT EXISTS regulator;

CREATE TABLE regulator.outbox (
  id            uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  kind          text NOT NULL CHECK (kind IN ('draw_result','daily_return','audit_anchor','complaint_referral')),
  subject       text NOT NULL CHECK (length(btrim(subject)) BETWEEN 1 AND 100),
  payload       json NOT NULL, -- json, not jsonb: kept byte for byte, so it matches its SHA-256
  sha256        text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
  created_at    timestamptz NOT NULL,
  submitted_at  timestamptz,
  submitted_by  text,
  receipt       text NOT NULL DEFAULT '' CHECK (length(receipt) <= 200),
  attempts      integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  last_error    text NOT NULL DEFAULT '' CHECK (length(last_error) <= 1000),
  CONSTRAINT outbox_kind_subject_key UNIQUE (kind, subject),
  CONSTRAINT outbox_submitted_whole CHECK ((submitted_at IS NULL) = (submitted_by IS NULL))
);
CREATE INDEX outbox_waiting_idx ON regulator.outbox (created_at) WHERE submitted_at IS NULL;

-- +goose StatementBegin
CREATE FUNCTION regulator.keep_report() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'regulator.outbox: a report is never deleted' USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.kind <> OLD.kind OR NEW.subject <> OLD.subject OR NEW.payload::text <> OLD.payload::text OR NEW.sha256 <> OLD.sha256
     OR NEW.created_at <> OLD.created_at THEN
    RAISE EXCEPTION 'regulator.outbox: a report''s contents never change' USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.submitted_at IS NOT NULL AND (NEW.submitted_at IS DISTINCT FROM OLD.submitted_at OR NEW.receipt <> OLD.receipt) THEN
    RAISE EXCEPTION 'regulator.outbox: a submitted report stays submitted' USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER outbox_keep_report BEFORE UPDATE OR DELETE ON regulator.outbox
  FOR EACH ROW EXECUTE FUNCTION regulator.keep_report();
CREATE TRIGGER outbox_no_truncate BEFORE TRUNCATE ON regulator.outbox
  FOR EACH STATEMENT EXECUTE FUNCTION platform.forbid_mutation();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT USAGE ON SCHEMA regulator TO app_api, app_worker, app_readonly;
  GRANT SELECT, INSERT, UPDATE ON regulator.outbox TO app_api, app_worker;
  GRANT SELECT ON regulator.outbox TO app_readonly;
  ALTER SCHEMA regulator OWNER TO app_migrator;
  ALTER TABLE regulator.outbox OWNER TO app_migrator;
  ALTER FUNCTION regulator.keep_report() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA IF EXISTS regulator CASCADE;

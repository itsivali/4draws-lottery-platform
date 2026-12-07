-- +goose Up
-- Complaints and disputes (ADR 0050): what a player complains about, from the app or logged by staff from an email or a
-- call; who handles it, the written answer and the outcome, with deadlines to acknowledge and to answer. A complaint
-- changes in place (its status); every step of it is kept, append-only, and the player sees the replies meant for them.
CREATE SCHEMA IF NOT EXISTS complaints;

CREATE SEQUENCE complaints.reference_seq;

CREATE TABLE complaints.complaints (
  id               uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  reference        text NOT NULL UNIQUE,
  user_id          uuid REFERENCES identity.users (id),
  contact          text NOT NULL DEFAULT '' CHECK (length(contact) <= 200),
  channel          text NOT NULL CHECK (channel IN ('app','email','phone','other')),
  category         text NOT NULL CHECK (category IN ('payment','ticket','draw','prize','withdrawal','account','responsible_gambling','other')),
  subject          text NOT NULL CHECK (length(btrim(subject)) BETWEEN 1 AND 200),
  description      text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 4000),
  related          text NOT NULL DEFAULT '' CHECK (length(related) <= 200),
  status           text NOT NULL CHECK (status IN ('open','acknowledged','awaiting_player','resolved','escalated')),
  assigned_to      text CHECK (assigned_to LIKE 'staff:%'),
  acknowledge_by   timestamptz NOT NULL,
  answer_by        timestamptz NOT NULL,
  acknowledged_at  timestamptz,
  resolved_at      timestamptz,
  outcome          text NOT NULL DEFAULT '' CHECK (length(outcome) <= 4000),
  upheld           boolean,
  created_by       text NOT NULL,
  created_at       timestamptz NOT NULL,
  updated_at       timestamptz NOT NULL,
  CONSTRAINT complaints_resolved_has_outcome CHECK (status NOT IN ('resolved','escalated') OR (resolved_at IS NOT NULL AND btrim(outcome) <> '')),
  CONSTRAINT complaints_someone_to_answer CHECK (user_id IS NOT NULL OR btrim(contact) <> '')
);
CREATE INDEX complaints_user_idx ON complaints.complaints (user_id, created_at DESC);
CREATE INDEX complaints_open_idx ON complaints.complaints (status, answer_by) WHERE status NOT IN ('resolved','escalated');
CREATE TRIGGER complaints_no_delete BEFORE DELETE ON complaints.complaints
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- Every step: lodged, acknowledged, assigned, a note (staff only), a reply (the player sees it), a message from the
-- player, resolved, escalated, reopened.
CREATE TABLE complaints.events (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  complaint_id  uuid NOT NULL REFERENCES complaints.complaints (id),
  kind          text NOT NULL CHECK (kind IN ('lodged','acknowledged','assigned','note','reply','player_message','resolved','escalated','reopened')),
  body          text NOT NULL DEFAULT '' CHECK (length(body) <= 4000),
  to_player     boolean NOT NULL,
  actor         text NOT NULL,
  at            timestamptz NOT NULL
);
CREATE INDEX complaint_events_complaint_idx ON complaints.events (complaint_id, id);
CREATE TRIGGER complaint_events_append_only BEFORE UPDATE OR DELETE ON complaints.events
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT USAGE ON SCHEMA complaints TO app_api, app_worker, app_readonly;
  GRANT SELECT, INSERT, UPDATE ON complaints.complaints TO app_api, app_worker;
  GRANT SELECT, INSERT ON complaints.events TO app_api, app_worker;
  GRANT USAGE ON SEQUENCE complaints.reference_seq TO app_api, app_worker;
  GRANT SELECT ON complaints.complaints, complaints.events TO app_readonly;
  ALTER SCHEMA complaints OWNER TO app_migrator;
  ALTER TABLE complaints.complaints OWNER TO app_migrator;
  ALTER TABLE complaints.events OWNER TO app_migrator;
  ALTER SEQUENCE complaints.reference_seq OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA IF EXISTS complaints CASCADE;

-- +goose Up
-- A tamper-evident audit log (ADR 0048). Rows of audit.audit_log are sealed, in the order a sealing job finds them,
-- into a chain: each link is an HMAC (keyed from the deployment's AUTH_KEY) of the row and the link before it. A row
-- changed, removed or slipped in breaks every link after it, and without the key nobody can forge the chain again.
-- The chain is append-only, as the log is.
CREATE TABLE audit.audit_chain (
  seq        bigint PRIMARY KEY CHECK (seq >= 1),
  audit_id   bigint NOT NULL REFERENCES audit.audit_log (id),
  mac        bytea NOT NULL CHECK (length(mac) = 32),
  sealed_at  timestamptz NOT NULL,
  CONSTRAINT audit_chain_audit_id_key UNIQUE (audit_id)
);
CREATE TRIGGER audit_chain_append_only BEFORE UPDATE OR DELETE ON audit.audit_chain
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER audit_chain_no_truncate BEFORE TRUNCATE ON audit.audit_chain
  FOR EACH STATEMENT EXECUTE FUNCTION platform.forbid_mutation();

-- Every verification of the chain, its result and what it found (kept, like reconciliation runs).
CREATE TABLE audit.audit_chain_checks (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  ran_at     timestamptz NOT NULL,
  ok         boolean NOT NULL,
  report     jsonb NOT NULL
);
CREATE INDEX audit_chain_checks_ran_idx ON audit.audit_chain_checks (ran_at DESC);
CREATE TRIGGER audit_chain_checks_append_only BEFORE UPDATE OR DELETE ON audit.audit_chain_checks
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON audit.audit_chain, audit.audit_chain_checks TO app_api, app_worker;
  GRANT SELECT ON audit.audit_chain, audit.audit_chain_checks TO app_readonly;
  ALTER TABLE audit.audit_chain OWNER TO app_migrator;
  ALTER TABLE audit.audit_chain_checks OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS audit.audit_chain_checks, audit.audit_chain;

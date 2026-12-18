-- +goose Up
-- Statement coverage (ADR 0065). Every M-Pesa statement an operator uploads is kept as what M-Pesa says: the file's
-- span and, per receipt, when it completed and how much moved. It is written by the platform from the parsed file
-- (not from what the back office sends back), the first time a receipt is seen, and never changed. It carries no
-- names or phone numbers. A daily alert check compares it with the credits the platform booked.
CREATE TABLE payments.statement_files (
  sha256         text PRIMARY KEY CHECK (sha256 ~ '^[0-9a-f]{64}$'),
  first_seen_at  timestamptz NOT NULL,
  rows_total     integer NOT NULL CHECK (rows_total > 0),
  from_at        timestamptz NOT NULL, -- the first and last completion times on the file
  to_at          timestamptz NOT NULL,
  CONSTRAINT statement_files_span CHECK (from_at <= to_at)
);
CREATE INDEX statement_files_to_idx ON payments.statement_files (to_at);

CREATE TABLE payments.statement_rows (
  receipt        text PRIMARY KEY CHECK (receipt ~ '^[A-Z0-9]{10}$'),
  completed_at   timestamptz NOT NULL,
  paid_in_kes    bigint NOT NULL CHECK (paid_in_kes >= 0),
  withdrawn_kes  bigint NOT NULL CHECK (withdrawn_kes >= 0),
  status         text NOT NULL, -- as printed ("Completed"); empty when the file has no status column
  first_sha256   text NOT NULL REFERENCES payments.statement_files (sha256)
);
CREATE INDEX statement_rows_completed_idx ON payments.statement_rows (completed_at);

CREATE TRIGGER statement_files_append_only BEFORE UPDATE OR DELETE ON payments.statement_files
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER statement_rows_append_only BEFORE UPDATE OR DELETE ON payments.statement_rows
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON payments.statement_files, payments.statement_rows TO app_api, app_worker;
  GRANT SELECT ON payments.statement_files, payments.statement_rows TO app_readonly;
  ALTER TABLE payments.statement_files OWNER TO app_migrator;
  ALTER TABLE payments.statement_rows OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE payments.statement_rows;
DROP TABLE payments.statement_files;

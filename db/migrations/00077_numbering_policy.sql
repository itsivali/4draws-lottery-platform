-- +goose Up
-- The four-draw numbering policy (ADR 0062). A ticket is in four draws; when all four are physical, it holds four
-- different draw-entry numbers, all taken at payment. A purchase records the policy it was sold under, and the
-- database holds the guarantee itself: under 'four_distinct' every one of the ticket's four participations carries a
-- number, the four differ, and every number given at payment is one its period's counter has handed out.

-- 1. The policy setting: versioned and append-only like the method rules; the latest row is in force. 'mixed_sandbox'
-- lets a sandbox sell tickets whose draws are not all physical (numbers taken at freeze for the digital ones); the
-- service ignores it in live mode, where only 'four_distinct' exists.
CREATE TABLE draws.numbering_rules (
  id          uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  seq         bigint GENERATED ALWAYS AS IDENTITY UNIQUE, -- the order settings were made in: the highest is in force
  policy      text NOT NULL CHECK (policy IN ('four_distinct','mixed_sandbox')),
  reason      text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  created_by  text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER numbering_rules_append_only BEFORE UPDATE OR DELETE ON draws.numbering_rules
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- The platform ran mixed until now (v1.8.0: the current weekly, monthly and quarterly draws opened as drand). This
-- row records that, so a deployed sandbox keeps selling until an administrator switches to four_distinct; a platform
-- without it (or in live mode) is four_distinct.
INSERT INTO draws.numbering_rules (policy, reason, created_by)
VALUES ('mixed_sandbox', 'v1.8.0 state at migration 00077: draws opened before every type was physical; sandbox only', 'migration:00077');

-- 2. The policy each purchase was sold under. NULL: sold before this migration (the ticket keeps what it was given).
ALTER TABLE tickets.purchases
  ADD COLUMN numbering_policy text CHECK (numbering_policy IN ('four_distinct','mixed_sandbox'));

-- 3. What the database holds for every participation written from now on (history is not re-checked).
-- +goose StatementBegin
CREATE FUNCTION tickets.check_entry_no() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  pol text;
  last integer;
BEGIN
  SELECT p.numbering_policy INTO pol
  FROM tickets.tickets t JOIN tickets.purchases p ON p.id = t.purchase_id WHERE t.id = NEW.ticket_id;
  IF pol = 'four_distinct' AND NEW.entry_no IS NULL THEN
    RAISE EXCEPTION 'ticket %: a four_distinct ticket takes its % number at payment', NEW.ticket_id, NEW.draw_type
      USING ERRCODE = 'check_violation';
  END IF;
  IF NEW.entry_no IS NULL THEN
    RETURN NEW;
  END IF;
  SELECT c.last_no INTO last FROM draws.entry_counters c
  WHERE c.draw_type = NEW.draw_type AND c.period_start = NEW.period_start;
  IF last IS NULL OR NEW.entry_no > last THEN
    RAISE EXCEPTION 'ticket %: % number % was not handed out by its period''s counter (last %)',
      NEW.ticket_id, NEW.draw_type, NEW.entry_no, last USING ERRCODE = 'check_violation';
  END IF;
  IF EXISTS (SELECT 1 FROM tickets.ticket_draws d WHERE d.ticket_id = NEW.ticket_id AND d.entry_no = NEW.entry_no) THEN
    RAISE EXCEPTION 'ticket %: number % is already one of its numbers', NEW.ticket_id, NEW.entry_no
      USING ERRCODE = 'unique_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER ticket_draws_entry_no BEFORE INSERT ON tickets.ticket_draws
  FOR EACH ROW EXECUTE FUNCTION tickets.check_entry_no();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON draws.numbering_rules TO app_api, app_worker;
  GRANT SELECT ON draws.numbering_rules TO app_readonly;
  ALTER TABLE draws.numbering_rules OWNER TO app_migrator;
  ALTER FUNCTION tickets.check_entry_no() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER ticket_draws_entry_no ON tickets.ticket_draws;
DROP FUNCTION tickets.check_entry_no();
ALTER TABLE tickets.purchases DROP COLUMN numbering_policy;
DROP TABLE draws.numbering_rules;

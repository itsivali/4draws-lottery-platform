-- +goose Up
-- Numbered tickets and four progressive jackpot pools (ADR 0043, supersedes ADR 0017) and manual jackpot funding
-- (ADR 0044).
--
-- Owner, 2026-12-04: nothing of the spinning wheel stays in the platform, and its play data is wiped for a fresh start
-- on the new design: the wheel's tables, its tickets, every draw held so far with its entries, results, sign-offs and
-- prize payouts, and the ledger and wallet lines of plays and prizes. Each removed journal was balanced on its own, so
-- the books still balance; every wallet is recomputed from the transactions that remain. Deposits, withdrawals,
-- accounts, KYC, responsible gambling and the audit log are untouched. The service had only ever run in sandbox mode.

-- ---------------------------------------------------------------------------------------------------------------
-- 1. Wipe the play data. Append-only guards are lifted for this migration only and restored at once.

-- Withheld tax on a prize that was already remitted to KRA cannot be taken back here: stop and reconcile by hand.
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM audit.kra_outbox o JOIN audit.kra_batches b ON b.id = o.batch_id
             WHERE o.payload->>'kind' = 'prize' AND b.prn IS NOT NULL) THEN
    RAISE EXCEPTION 'withholding on wheel prizes was remitted to KRA: reconcile those batches before migration 00062';
  END IF;
END $$;
-- +goose StatementEnd

ALTER TABLE audit.kra_outbox DISABLE TRIGGER USER;
ALTER TABLE audit.kra_batches DISABLE TRIGGER USER;
-- an unremitted batch holding a prize's withholding is dissolved; its other lines return to the queue
UPDATE audit.kra_outbox SET batch_id = NULL, exported_at = NULL
WHERE batch_id IN (SELECT o.batch_id FROM audit.kra_outbox o WHERE o.payload->>'kind' = 'prize' AND o.batch_id IS NOT NULL);
DELETE FROM audit.kra_batches b WHERE b.prn IS NULL AND NOT EXISTS (SELECT 1 FROM audit.kra_outbox o WHERE o.batch_id = b.id);
DELETE FROM audit.kra_outbox WHERE payload->>'kind' = 'prize';
ALTER TABLE audit.kra_outbox ENABLE TRIGGER USER;
ALTER TABLE audit.kra_batches ENABLE TRIGGER USER;

ALTER TABLE payouts.approvals DISABLE TRIGGER USER;
ALTER TABLE payouts.b2c_callbacks DISABLE TRIGGER USER;
ALTER TABLE payouts.receipt_checks DISABLE TRIGGER USER;
ALTER TABLE payouts.settlement_proposals DISABLE TRIGGER USER;
ALTER TABLE payouts.payouts DISABLE TRIGGER USER;
DELETE FROM payouts.approvals WHERE payout_id IN (SELECT id FROM payouts.payouts WHERE kind = 'prize');
DELETE FROM payouts.b2c_callbacks WHERE payout_id IN (SELECT id FROM payouts.payouts WHERE kind = 'prize');
DELETE FROM payouts.receipt_checks WHERE payout_id IN (SELECT id FROM payouts.payouts WHERE kind = 'prize');
DELETE FROM payouts.settlement_proposals WHERE payout_id IN (SELECT id FROM payouts.payouts WHERE kind = 'prize');
DELETE FROM payouts.payouts WHERE kind = 'prize';
ALTER TABLE payouts.approvals ENABLE TRIGGER USER;
ALTER TABLE payouts.b2c_callbacks ENABLE TRIGGER USER;
ALTER TABLE payouts.receipt_checks ENABLE TRIGGER USER;
ALTER TABLE payouts.settlement_proposals ENABLE TRIGGER USER;
ALTER TABLE payouts.payouts ENABLE TRIGGER USER;

ALTER TABLE draws.prize_notices DISABLE TRIGGER USER;
ALTER TABLE draws.draw_results DISABLE TRIGGER USER;
ALTER TABLE draws.draw_signoffs DISABLE TRIGGER USER;
ALTER TABLE draws.draw_entries DISABLE TRIGGER USER;
ALTER TABLE draws.reconciliation_runs DISABLE TRIGGER USER;
ALTER TABLE draws.draws DISABLE TRIGGER USER;
DELETE FROM draws.prize_notices;
DELETE FROM draws.draw_results;
DELETE FROM draws.draw_signoffs;
DELETE FROM draws.draw_entries;
DELETE FROM draws.reconciliation_runs;
DELETE FROM draws.draws;
ALTER TABLE draws.prize_notices ENABLE TRIGGER USER;
ALTER TABLE draws.draw_results ENABLE TRIGGER USER;
ALTER TABLE draws.draw_signoffs ENABLE TRIGGER USER;
ALTER TABLE draws.draw_entries ENABLE TRIGGER USER;
ALTER TABLE draws.reconciliation_runs ENABLE TRIGGER USER;
ALTER TABLE draws.draws ENABLE TRIGGER USER;

-- the ledger lines of plays and prizes, and the wallet lines that recorded them
CREATE TEMPORARY TABLE wiped_journals ON COMMIT DROP AS
SELECT id FROM ledger.ledger_journals
WHERE kind IN ('stake','stake_refund','prize_pool_funding','prize_payout','prize_payout_failed');
ALTER TABLE wallet.wallet_transactions DISABLE TRIGGER USER;
ALTER TABLE ledger.ledger_entries DISABLE TRIGGER USER;
ALTER TABLE ledger.ledger_journals DISABLE TRIGGER USER;
ALTER TABLE wallet.wallets DISABLE TRIGGER USER;
DELETE FROM wallet.wallet_transactions WHERE journal_id IN (SELECT id FROM wiped_journals);
DELETE FROM ledger.ledger_entries WHERE journal_id IN (SELECT id FROM wiped_journals);
DELETE FROM ledger.ledger_journals WHERE id IN (SELECT id FROM wiped_journals);
UPDATE wallet.wallets w
   SET balance_kes = coalesce((SELECT sum(t.amount_kes) FROM wallet.wallet_transactions t WHERE t.user_id = w.user_id), 0),
       updated_at = now();
ALTER TABLE wallet.wallet_transactions ENABLE TRIGGER USER;
ALTER TABLE ledger.ledger_entries ENABLE TRIGGER USER;
ALTER TABLE ledger.ledger_journals ENABLE TRIGGER USER;
ALTER TABLE wallet.wallets ENABLE TRIGGER USER;

-- the wheel itself
DROP SCHEMA game CASCADE;
DROP TABLE tickets.player_days, tickets.player_starts, draws.prize_structures;
ALTER TABLE draws.draw_entries DROP CONSTRAINT draw_entries_ticket_id_fkey;
DROP TABLE tickets.tickets;

-- ---------------------------------------------------------------------------------------------------------------
-- 2. Chart of accounts
INSERT INTO ledger.ledger_accounts (code, name, type) VALUES
  ('TICKET_SALES_CLEARING',    'Ticket proceeds awaiting allocation',                 'liability'),
  ('TICKET_REVENUE',           'Operator share of ticket proceeds',                   'revenue'),
  ('JACKPOT_COMPANY_SHARE',    'Company share of drawn jackpots',                     'revenue'),
  ('JACKPOT_FUNDING',          'Company jackpot funding (manually recorded)',         'expense'),
  ('PRIZE_RESERVED_DAILY',     'Jackpot reserved for a frozen draw - daily',          'liability'),
  ('PRIZE_RESERVED_WEEKLY',    'Jackpot reserved for a frozen draw - weekly',         'liability'),
  ('PRIZE_RESERVED_MONTHLY',   'Jackpot reserved for a frozen draw - monthly',        'liability'),
  ('PRIZE_RESERVED_QUARTERLY', 'Jackpot reserved for a frozen draw - quarterly',      'liability'),
  ('PRIZES_PAYABLE_DAILY',     'Prizes awarded, not yet paid - daily',                'liability'),
  ('PRIZES_PAYABLE_WEEKLY',    'Prizes awarded, not yet paid - weekly',               'liability'),
  ('PRIZES_PAYABLE_MONTHLY',   'Prizes awarded, not yet paid - monthly',              'liability'),
  ('PRIZES_PAYABLE_QUARTERLY', 'Prizes awarded, not yet paid - quarterly',            'liability');
UPDATE ledger.ledger_accounts SET name = 'Jackpot available - ' || lower(substr(code, 12)) WHERE code LIKE 'PRIZE\_POOL\_%';
UPDATE ledger.ledger_accounts SET name = 'Stakes revenue (retired with the wheel)' WHERE code = 'STAKES_REVENUE';

ALTER TABLE wallet.wallet_transactions DROP CONSTRAINT wallet_transactions_kind_check;
ALTER TABLE wallet.wallet_transactions ADD CONSTRAINT wallet_transactions_kind_check
  CHECK (kind IN ('deposit','deposit_excise','withdrawal','prize','refund','adjustment','reversal','debt_recovery',
                  'ticket','ticket_refund'));

-- ---------------------------------------------------------------------------------------------------------------
-- 3. Ticket configuration: price and split, versioned; a version takes effect at an instant and is never edited.
CREATE TABLE tickets.ticket_configs (
  id                uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  version           integer NOT NULL CHECK (version >= 1),
  price_kes         bigint NOT NULL CHECK (price_kes > 0),
  daily_kes         bigint NOT NULL CHECK (daily_kes >= 0),
  weekly_kes        bigint NOT NULL CHECK (weekly_kes >= 0),
  monthly_kes       bigint NOT NULL CHECK (monthly_kes >= 0),
  quarterly_kes     bigint NOT NULL CHECK (quarterly_kes >= 0),
  operator_kes      bigint NOT NULL CHECK (operator_kes >= 0),
  max_per_purchase  smallint NOT NULL CHECK (max_per_purchase BETWEEN 1 AND 100),
  max_per_day       smallint NOT NULL CHECK (max_per_day BETWEEN 1 AND 1000),
  effective_from    timestamptz NOT NULL,
  reason            text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  created_by        text NOT NULL,
  created_at        timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ticket_configs_version_key UNIQUE (version),
  CONSTRAINT ticket_configs_effective_key UNIQUE (effective_from),
  -- every shilling of the price is allocated exactly once
  CONSTRAINT ticket_configs_split_is_price
    CHECK (daily_kes + weekly_kes + monthly_kes + quarterly_kes + operator_kes = price_kes),
  CONSTRAINT ticket_configs_cap_order CHECK (max_per_purchase <= max_per_day)
);
-- Version 1. The price is the owner's (KES 50); the split is a PLACEHOLDER until the owner confirms it (2026-12-04).
INSERT INTO tickets.ticket_configs (version, price_kes, daily_kes, weekly_kes, monthly_kes, quarterly_kes, operator_kes,
                                    max_per_purchase, max_per_day, effective_from, reason, created_by)
VALUES (1, 50, 14, 11, 8, 7, 10, 10, 50, '2026-01-01 00:00+03',
        'Version 1: KES 50 a ticket (owner 2026-12-04); the middle-ground split (owner 2026-12-06) until the final one is chosen in the split calculator', 'migration:00062');

-- Pool rules: what each draw pays out of its jackpot, what the company takes, the rank weights. Versioned.
CREATE TABLE draws.pool_rules (
  id              uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_type       text NOT NULL CHECK (draw_type IN ('daily','weekly','monthly','quarterly')),
  version         integer NOT NULL CHECK (version >= 1),
  payout_bps      integer NOT NULL CHECK (payout_bps BETWEEN 0 AND 10000),
  company_bps     integer NOT NULL CHECK (company_bps BETWEEN 0 AND 10000),
  weights         integer[] NOT NULL CHECK (cardinality(weights) BETWEEN 1 AND 20 AND 0 < ALL (weights)),
  effective_from  timestamptz NOT NULL,
  reason          text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  created_by      text NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pool_rules_type_version_key UNIQUE (draw_type, version),
  CONSTRAINT pool_rules_type_effective_key UNIQUE (draw_type, effective_from),
  -- what is neither paid out nor the company's stays in the jackpot (carried forward)
  CONSTRAINT pool_rules_shares CHECK (payout_bps + company_bps <= 10000)
);
-- Owner 2026-12-04: each draw pays out 80% of its jackpot and the company takes 20%. Weights 75/50/25 (daily from the
-- brief; weekly, monthly and quarterly use the same until the owner sets theirs).
INSERT INTO draws.pool_rules (draw_type, version, payout_bps, company_bps, weights, effective_from, reason, created_by)
SELECT t, 1, 8000, 2000, ARRAY[75,50,25], '2026-01-01 00:00+03',
       'Version 1: 80% to winners, 20% to the company (owner 2026-12-04); weights 75/50/25', 'migration:00062'
FROM unnest(ARRAY['daily','weekly','monthly','quarterly']) AS t;

-- A version may only take effect from now on: issued tickets and frozen draws keep the version they had.
-- +goose StatementBegin
CREATE FUNCTION platform.forbid_backdated_version() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.effective_from < now() THEN
    RAISE EXCEPTION '%: a new version cannot take effect in the past (%)', TG_TABLE_NAME, NEW.effective_from
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER ticket_configs_forward_only BEFORE INSERT ON tickets.ticket_configs
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_backdated_version();
CREATE TRIGGER pool_rules_forward_only BEFORE INSERT ON draws.pool_rules
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_backdated_version();
CREATE TRIGGER ticket_configs_append_only BEFORE UPDATE OR DELETE ON tickets.ticket_configs
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER pool_rules_append_only BEFORE UPDATE OR DELETE ON draws.pool_rules
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- ---------------------------------------------------------------------------------------------------------------
-- 4. Purchases and tickets
CREATE TABLE tickets.purchases (
  id               uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  user_id          uuid NOT NULL REFERENCES identity.users (id),
  idempotency_key  text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
  quantity         smallint NOT NULL CHECK (quantity BETWEEN 1 AND 100),
  unit_price_kes   bigint NOT NULL CHECK (unit_price_kes > 0),
  total_kes        bigint NOT NULL,
  config_id        uuid NOT NULL REFERENCES tickets.ticket_configs (id),
  created_at       timestamptz NOT NULL,
  CONSTRAINT purchases_user_key UNIQUE (user_id, idempotency_key),
  CONSTRAINT purchases_total CHECK (total_kes = quantity * unit_price_kes)
);
CREATE INDEX purchases_user_idx ON tickets.purchases (user_id, created_at DESC);
CREATE TRIGGER purchases_append_only BEFORE UPDATE OR DELETE ON tickets.purchases
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

CREATE TABLE tickets.tickets (
  id              uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  -- the public number: 60 random bits in Crockford base32, never derived from id
  ticket_number   text NOT NULL CHECK (ticket_number ~ '^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$'),
  user_id         uuid NOT NULL REFERENCES identity.users (id),
  purchase_id     uuid NOT NULL REFERENCES tickets.purchases (id),
  config_id       uuid NOT NULL REFERENCES tickets.ticket_configs (id),
  price_kes       bigint NOT NULL CHECK (price_kes > 0),
  purchase_date   date NOT NULL,          -- the Nairobi date of the purchase
  status          text NOT NULL DEFAULT 'paid' CHECK (status IN ('paid','refunded')),
  created_at      timestamptz NOT NULL,
  refunded_at     timestamptz,
  refunded_by     text,
  refund_reason   text CHECK (length(refund_reason) BETWEEN 1 AND 500),
  CONSTRAINT tickets_number_key UNIQUE (ticket_number),
  CONSTRAINT tickets_refund_recorded
    CHECK ((status = 'refunded') = (refunded_at IS NOT NULL AND refunded_by IS NOT NULL AND refund_reason IS NOT NULL))
);
CREATE INDEX tickets_user_created_idx ON tickets.tickets (user_id, created_at DESC, id DESC);
CREATE INDEX tickets_user_day_idx ON tickets.tickets (user_id, purchase_date);
CREATE INDEX tickets_purchase_idx ON tickets.tickets (purchase_id);
CREATE INDEX tickets_created_idx ON tickets.tickets (created_at DESC, id DESC);

-- A ticket never changes once issued, except paid -> refunded with who, when and why.
-- +goose StatementBegin
CREATE FUNCTION tickets.guard_ticket() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.id, NEW.ticket_number, NEW.user_id, NEW.purchase_id, NEW.config_id, NEW.price_kes, NEW.purchase_date, NEW.created_at)
     IS DISTINCT FROM
     (OLD.id, OLD.ticket_number, OLD.user_id, OLD.purchase_id, OLD.config_id, OLD.price_kes, OLD.purchase_date, OLD.created_at) THEN
    RAISE EXCEPTION 'ticket %: an issued ticket cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.status = 'refunded' AND (NEW.status, NEW.refunded_at, NEW.refunded_by, NEW.refund_reason)
       IS DISTINCT FROM (OLD.status, OLD.refunded_at, OLD.refunded_by, OLD.refund_reason) THEN
    RAISE EXCEPTION 'ticket %: a refund cannot be changed', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER tickets_guard BEFORE UPDATE ON tickets.tickets FOR EACH ROW EXECUTE FUNCTION tickets.guard_ticket();
CREATE TRIGGER tickets_no_delete BEFORE DELETE ON tickets.tickets FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER tickets_no_truncate BEFORE TRUNCATE ON tickets.tickets FOR EACH STATEMENT EXECUTE FUNCTION platform.forbid_mutation();

-- A ticket's participation: one row per draw type, the period it belongs to. Written at purchase, never changed.
CREATE TABLE tickets.ticket_draws (
  ticket_id     uuid NOT NULL REFERENCES tickets.tickets (id),
  draw_type     text NOT NULL CHECK (draw_type IN ('daily','weekly','monthly','quarterly')),
  period_start  date NOT NULL,
  period_end    date NOT NULL,
  PRIMARY KEY (ticket_id, draw_type),
  CONSTRAINT ticket_draws_period_order CHECK (period_end >= period_start)
);
CREATE INDEX ticket_draws_period_idx ON tickets.ticket_draws (draw_type, period_start);
CREATE TRIGGER ticket_draws_append_only BEFORE UPDATE OR DELETE ON tickets.ticket_draws
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- The ticket reconciliation's runs. Append-only.
CREATE TABLE tickets.reconciliation_runs (
  id      uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  ran_at  timestamptz NOT NULL DEFAULT now(),
  ok      boolean NOT NULL,
  report  jsonb NOT NULL
);
CREATE TRIGGER tickets_reconciliation_runs_append_only BEFORE UPDATE OR DELETE ON tickets.reconciliation_runs
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- ---------------------------------------------------------------------------------------------------------------
-- 5. Draws on the ticket design: one entry per ticket; shared calendar periods (ADR 0017 superseded); pool figures
-- fixed at the freeze.
DROP INDEX draws.draws_one_live_per_period;
ALTER TABLE draws.draws DROP CONSTRAINT draws_daily_is_calendar, DROP COLUMN basis;
ALTER TABLE draws.draws
  ADD COLUMN pool_rule_id      uuid REFERENCES draws.pool_rules (id),
  ADD COLUMN pool_base_kes     bigint CHECK (pool_base_kes >= 0),
  ADD COLUMN prize_fund_kes    bigint CHECK (prize_fund_kes >= 0),
  ADD COLUMN company_share_kes bigint CHECK (company_share_kes >= 0),
  ADD CONSTRAINT draws_frozen_has_pool CHECK (frozen_at IS NULL
    OR (pool_rule_id IS NOT NULL AND pool_base_kes IS NOT NULL AND prize_fund_kes IS NOT NULL AND company_share_kes IS NOT NULL)),
  ADD CONSTRAINT draws_pool_split CHECK (prize_fund_kes + company_share_kes <= pool_base_kes);
CREATE UNIQUE INDEX draws_one_live_per_period ON draws.draws (draw_type, period_start) WHERE status <> 'voided';

ALTER TABLE draws.draw_entries DROP COLUMN play_date;
ALTER TABLE draws.draw_entries
  ADD CONSTRAINT draw_entries_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets.tickets (id),
  ADD CONSTRAINT draw_entries_draw_ticket_key UNIQUE (draw_id, ticket_id);

-- Fixed facts of a draw never change once it leaves 'open' (now including the pool figures).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION draws.check_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.draw_type, NEW.period_start, NEW.period_end) IS DISTINCT FROM (OLD.draw_type, OLD.period_start, OLD.period_end) THEN
    RAISE EXCEPTION 'draw %: its type and period cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.status <> 'open' AND ((NEW.pool_rule_id, NEW.pool_base_kes, NEW.prize_fund_kes, NEW.company_share_kes)
       IS DISTINCT FROM (OLD.pool_rule_id, OLD.pool_base_kes, OLD.prize_fund_kes, OLD.company_share_kes)
     OR NEW.entry_list_hash IS DISTINCT FROM OLD.entry_list_hash OR NEW.beacon_round IS DISTINCT FROM OLD.beacon_round) THEN
    RAISE EXCEPTION 'draw %: a fixed draw cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.status = OLD.status THEN
    IF OLD.status <> 'open' AND (NEW.revealed_seed IS DISTINCT FROM OLD.revealed_seed
        OR NEW.certificate_hash IS DISTINCT FROM OLD.certificate_hash
        OR NEW.certificate_json::text IS DISTINCT FROM OLD.certificate_json::text) THEN
      RAISE EXCEPTION 'draw %: a fixed draw cannot change', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) NOT IN (('open','frozen'), ('frozen','signed'), ('signed','conducted'),
      ('conducted','approved'), ('approved','paid'), ('open','voided'), ('frozen','voided'), ('signed','voided')) THEN
    RAISE EXCEPTION 'draw %: % -> % is not allowed', OLD.id, OLD.status, NEW.status USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------------------------------------------
-- 6. Manual jackpot funding (ADR 0044): recorded, not verified; reversed, never edited.
CREATE TABLE ledger.jackpot_fundings (
  id                uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  pool              text NOT NULL CHECK (pool IN ('daily','weekly','monthly','quarterly')),
  funding_type      text NOT NULL CHECK (funding_type IN ('opening','additional')),
  amount_kes        bigint NOT NULL CHECK (amount_kes > 0 AND amount_kes <= 1000000000000),
  source            text NOT NULL CHECK (source IN ('mpesa','bank','other')),
  reference         text CHECK (length(reference) BETWEEN 1 AND 100),
  funded_on         date NOT NULL,
  description       text CHECK (length(description) BETWEEN 1 AND 500),
  entry_method      text NOT NULL DEFAULT 'manual' CHECK (entry_method = 'manual'),
  recorded_by       text NOT NULL,
  recorded_by_name  text NOT NULL,
  idempotency_key   text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
  journal_id        uuid NOT NULL REFERENCES ledger.ledger_journals (id),
  created_at        timestamptz NOT NULL,
  CONSTRAINT jackpot_fundings_key UNIQUE (recorded_by, idempotency_key),
  CONSTRAINT jackpot_fundings_journal_key UNIQUE (journal_id)
);
CREATE INDEX jackpot_fundings_pool_idx ON ledger.jackpot_fundings (pool, created_at DESC);
CREATE TRIGGER jackpot_fundings_append_only BEFORE UPDATE OR DELETE ON ledger.jackpot_fundings
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

CREATE TABLE ledger.jackpot_funding_reversals (
  id                uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  funding_id        uuid NOT NULL REFERENCES ledger.jackpot_fundings (id),
  reason            text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  recorded_by       text NOT NULL,
  recorded_by_name  text NOT NULL,
  journal_id        uuid NOT NULL REFERENCES ledger.ledger_journals (id),
  created_at        timestamptz NOT NULL,
  CONSTRAINT jackpot_funding_reversals_once UNIQUE (funding_id),
  CONSTRAINT jackpot_funding_reversals_journal_key UNIQUE (journal_id)
);
CREATE TRIGGER jackpot_funding_reversals_append_only BEFORE UPDATE OR DELETE ON ledger.jackpot_funding_reversals
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- The money area a switch can pause (ADR 0036) is ticket sales now, no longer plays.
ALTER TABLE compliance.area_switches DROP CONSTRAINT area_switches_area_check;
ALTER TABLE compliance.area_switches DISABLE TRIGGER USER;
UPDATE compliance.area_switches SET area = 'tickets' WHERE area = 'plays';
ALTER TABLE compliance.area_switches ENABLE TRIGGER USER;
ALTER TABLE compliance.area_switches ADD CONSTRAINT area_switches_area_check
  CHECK (area IN ('top-ups','tickets','withdrawals','payouts'));

-- The country signal of a purchase (ADR 0031) is recorded as 'ticket'.
ALTER TABLE compliance.geo_signals DROP CONSTRAINT geo_signals_action_check;
ALTER TABLE compliance.geo_signals DISABLE TRIGGER USER;
UPDATE compliance.geo_signals SET action = 'ticket' WHERE action = 'play';
ALTER TABLE compliance.geo_signals ENABLE TRIGGER USER;
ALTER TABLE compliance.geo_signals ADD CONSTRAINT geo_signals_action_check CHECK (action IN ('signup','topup','ticket','withdrawal'));

-- ---------------------------------------------------------------------------------------------------------------
-- 7. Staff: the jackpot manager records funding (ADR 0044). Admins do not hold it implicitly.
ALTER TABLE staff.members DROP CONSTRAINT IF EXISTS members_roles_check;
ALTER TABLE staff.members ADD CONSTRAINT members_roles_check CHECK (roles <@ ARRAY['admin','staff','jackpot_manager']::text[]);

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON tickets.ticket_configs, draws.pool_rules, tickets.purchases, tickets.ticket_draws,
    ledger.jackpot_fundings, ledger.jackpot_funding_reversals, tickets.reconciliation_runs TO app_api, app_worker;
  GRANT SELECT, INSERT, UPDATE ON tickets.tickets TO app_api, app_worker;
  GRANT SELECT ON tickets.ticket_configs, draws.pool_rules, tickets.purchases, tickets.ticket_draws, tickets.tickets,
    ledger.jackpot_fundings, ledger.jackpot_funding_reversals, tickets.reconciliation_runs TO app_readonly;
  ALTER TABLE tickets.ticket_configs OWNER TO app_migrator;
  ALTER TABLE draws.pool_rules OWNER TO app_migrator;
  ALTER TABLE tickets.purchases OWNER TO app_migrator;
  ALTER TABLE tickets.tickets OWNER TO app_migrator;
  ALTER TABLE tickets.ticket_draws OWNER TO app_migrator;
  ALTER TABLE tickets.reconciliation_runs OWNER TO app_migrator;
  ALTER TABLE ledger.jackpot_fundings OWNER TO app_migrator;
  ALTER TABLE ledger.jackpot_funding_reversals OWNER TO app_migrator;
  ALTER FUNCTION platform.forbid_backdated_version() OWNER TO app_migrator;
  ALTER FUNCTION tickets.guard_ticket() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
-- For local resets and the migration tests only: the wiped data is not restored, only the earlier structure (empty).
ALTER TABLE compliance.area_switches DROP CONSTRAINT area_switches_area_check;
ALTER TABLE compliance.area_switches DISABLE TRIGGER USER;
UPDATE compliance.area_switches SET area = 'plays' WHERE area = 'tickets';
ALTER TABLE compliance.area_switches ENABLE TRIGGER USER;
ALTER TABLE compliance.area_switches ADD CONSTRAINT area_switches_area_check
  CHECK (area IN ('top-ups','plays','withdrawals','payouts'));
ALTER TABLE compliance.geo_signals DROP CONSTRAINT geo_signals_action_check;
ALTER TABLE compliance.geo_signals DISABLE TRIGGER USER;
UPDATE compliance.geo_signals SET action = 'play' WHERE action = 'ticket';
ALTER TABLE compliance.geo_signals ENABLE TRIGGER USER;
ALTER TABLE compliance.geo_signals ADD CONSTRAINT geo_signals_action_check CHECK (action IN ('signup','topup','play','withdrawal'));
ALTER TABLE staff.members DROP CONSTRAINT members_roles_check;
UPDATE staff.members SET roles = array_remove(roles, 'jackpot_manager');
ALTER TABLE staff.members ADD CONSTRAINT members_roles_check CHECK (roles <@ ARRAY['admin','staff']::text[]);
DROP TABLE ledger.jackpot_funding_reversals, ledger.jackpot_fundings;
ALTER TABLE draws.draws DISABLE TRIGGER USER;
ALTER TABLE draws.draw_entries DISABLE TRIGGER USER;
ALTER TABLE draws.draw_results DISABLE TRIGGER USER;
ALTER TABLE draws.draw_signoffs DISABLE TRIGGER USER;
ALTER TABLE draws.prize_notices DISABLE TRIGGER USER;
DELETE FROM draws.prize_notices; DELETE FROM draws.draw_results; DELETE FROM draws.draw_signoffs;
DELETE FROM draws.draw_entries; DELETE FROM draws.draws;
ALTER TABLE draws.draws ENABLE TRIGGER USER;
ALTER TABLE draws.draw_entries ENABLE TRIGGER USER;
ALTER TABLE draws.draw_results ENABLE TRIGGER USER;
ALTER TABLE draws.draw_signoffs ENABLE TRIGGER USER;
ALTER TABLE draws.prize_notices ENABLE TRIGGER USER;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION draws.check_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    IF OLD.status <> 'open' AND (NEW.entry_list_hash IS DISTINCT FROM OLD.entry_list_hash
        OR NEW.beacon_round IS DISTINCT FROM OLD.beacon_round OR NEW.revealed_seed IS DISTINCT FROM OLD.revealed_seed
        OR NEW.certificate_hash IS DISTINCT FROM OLD.certificate_hash
        OR NEW.certificate_json::text IS DISTINCT FROM OLD.certificate_json::text) THEN
      RAISE EXCEPTION 'draw %: a fixed draw cannot change', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) NOT IN (('open','frozen'), ('frozen','signed'), ('signed','conducted'),
      ('conducted','approved'), ('approved','paid'), ('open','voided'), ('frozen','voided'), ('signed','voided')) THEN
    RAISE EXCEPTION 'draw %: % -> % is not allowed', OLD.id, OLD.status, NEW.status USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
ALTER TABLE draws.draw_entries DROP CONSTRAINT draw_entries_draw_ticket_key, DROP CONSTRAINT draw_entries_ticket_id_fkey;
ALTER TABLE draws.draw_entries ADD COLUMN play_date date NOT NULL;
DROP INDEX draws.draws_one_live_per_period;
ALTER TABLE draws.draws DROP CONSTRAINT draws_pool_split, DROP CONSTRAINT draws_frozen_has_pool,
  DROP COLUMN company_share_kes, DROP COLUMN prize_fund_kes, DROP COLUMN pool_base_kes, DROP COLUMN pool_rule_id;
ALTER TABLE draws.draws ADD COLUMN basis text NOT NULL DEFAULT 'calendar' CHECK (basis IN ('calendar','personal')),
  ADD CONSTRAINT draws_daily_is_calendar CHECK (basis = 'calendar' OR draw_type <> 'daily');
CREATE UNIQUE INDEX draws_one_live_per_period ON draws.draws (draw_type, basis, period_start) WHERE status <> 'voided';
DROP TABLE tickets.reconciliation_runs, tickets.ticket_draws;
DROP TABLE tickets.tickets;
DROP FUNCTION tickets.guard_ticket();
DROP TABLE tickets.purchases, draws.pool_rules, tickets.ticket_configs;
DROP FUNCTION platform.forbid_backdated_version();
ALTER TABLE wallet.wallet_transactions DROP CONSTRAINT wallet_transactions_kind_check;
ALTER TABLE wallet.wallet_transactions ADD CONSTRAINT wallet_transactions_kind_check
  CHECK (kind IN ('deposit','deposit_excise','stake','withdrawal','prize','refund','adjustment','reversal','debt_recovery'));
UPDATE ledger.ledger_accounts SET name = 'Stakes revenue' WHERE code = 'STAKES_REVENUE';
UPDATE ledger.ledger_accounts SET name = 'Prize pool liability - ' || lower(substr(code, 12)) WHERE code LIKE 'PRIZE\_POOL\_%';
DELETE FROM ledger.ledger_accounts WHERE code IN ('TICKET_SALES_CLEARING','TICKET_REVENUE','JACKPOT_COMPANY_SHARE',
  'JACKPOT_FUNDING','PRIZE_RESERVED_DAILY','PRIZE_RESERVED_WEEKLY','PRIZE_RESERVED_MONTHLY','PRIZE_RESERVED_QUARTERLY',
  'PRIZES_PAYABLE_DAILY','PRIZES_PAYABLE_WEEKLY','PRIZES_PAYABLE_MONTHLY','PRIZES_PAYABLE_QUARTERLY');
-- the wheel's structure as it was at migration 00061 (empty)
CREATE TABLE draws.prize_structures (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    draw_type text NOT NULL,
    effective_from date NOT NULL,
    kind text NOT NULL,
    rounding text DEFAULT 'half_up'::text NOT NULL,
    prizes jsonb NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    pool_share numeric(6,5),
    CONSTRAINT prize_structures_draw_type_check CHECK ((draw_type = ANY (ARRAY['daily'::text, 'weekly'::text, 'monthly'::text, 'quarterly'::text]))),
    CONSTRAINT prize_structures_kind_check CHECK ((kind = ANY (ARRAY['fixed'::text, 'pool_share'::text]))),
    CONSTRAINT prize_structures_pool_share_check CHECK (((pool_share > (0)::numeric) AND (pool_share <= (1)::numeric))),
    CONSTRAINT prize_structures_pool_share_needs_share CHECK (((kind <> 'pool_share'::text) OR (pool_share IS NOT NULL))),
    CONSTRAINT prize_structures_prizes_array CHECK (((jsonb_typeof(prizes) = 'array'::text) AND (jsonb_array_length(prizes) > 0))),
    CONSTRAINT prize_structures_rounding_check CHECK ((rounding = ANY (ARRAY['half_up'::text, 'down'::text, 'up'::text])))
);
CREATE TABLE tickets.player_days (
    user_id uuid NOT NULL,
    play_date date NOT NULL,
    paid_plays smallint DEFAULT 0 NOT NULL,
    lucky boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT player_days_paid_plays_check CHECK (((paid_plays >= 0) AND (paid_plays <= 4)))
);
CREATE TABLE tickets.player_starts (
    user_id uuid NOT NULL,
    first_play_date date NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE tickets.tickets (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    user_id uuid NOT NULL,
    play_date date NOT NULL,
    seq smallint NOT NULL,
    price_kes bigint NOT NULL,
    status text DEFAULT 'paid'::text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tickets_price_kes_check CHECK ((price_kes > 0)),
    CONSTRAINT tickets_seq_range CHECK (((seq >= 1) AND (seq <= 4))),
    CONSTRAINT tickets_status_check CHECK ((status = ANY (ARRAY['paid'::text, 'refunded'::text])))
);
ALTER TABLE ONLY draws.prize_structures
    ADD CONSTRAINT prize_structures_pkey PRIMARY KEY (id);
ALTER TABLE ONLY draws.prize_structures
    ADD CONSTRAINT prize_structures_type_from_key UNIQUE (draw_type, effective_from);
ALTER TABLE ONLY tickets.player_days
    ADD CONSTRAINT player_days_pkey PRIMARY KEY (user_id, play_date);
ALTER TABLE ONLY tickets.player_starts
    ADD CONSTRAINT player_starts_pkey PRIMARY KEY (user_id);
ALTER TABLE ONLY tickets.tickets
    ADD CONSTRAINT tickets_pkey PRIMARY KEY (id);
ALTER TABLE ONLY tickets.tickets
    ADD CONSTRAINT tickets_user_day_seq_key UNIQUE (user_id, play_date, seq);
ALTER TABLE ONLY tickets.tickets
    ADD CONSTRAINT tickets_user_idempotency_key UNIQUE (user_id, idempotency_key);
CREATE INDEX player_starts_first_play_idx ON tickets.player_starts USING btree (first_play_date);
CREATE INDEX tickets_play_date_idx ON tickets.tickets USING btree (play_date);
CREATE TRIGGER player_starts_append_only BEFORE DELETE OR UPDATE ON tickets.player_starts FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER player_starts_no_truncate BEFORE TRUNCATE ON tickets.player_starts FOR EACH STATEMENT EXECUTE FUNCTION platform.forbid_mutation();
ALTER TABLE ONLY tickets.player_days
    ADD CONSTRAINT player_days_user_id_fkey FOREIGN KEY (user_id) REFERENCES identity.users(id);
ALTER TABLE ONLY tickets.player_starts
    ADD CONSTRAINT player_starts_user_id_fkey FOREIGN KEY (user_id) REFERENCES identity.users(id);
ALTER TABLE ONLY tickets.tickets
    ADD CONSTRAINT tickets_player_day_fk FOREIGN KEY (user_id) REFERENCES identity.users(id);

CREATE SCHEMA game;
CREATE TABLE game.chance_tiers (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    effective_from date NOT NULL,
    plays smallint NOT NULL,
    chances smallint NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT chance_tiers_chances_check CHECK ((chances > 0)),
    CONSTRAINT chance_tiers_plays_check CHECK (((plays >= 1) AND (plays <= 4)))
);
CREATE TABLE game.odds_config (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    slot_count smallint NOT NULL,
    lucky_slots smallint NOT NULL,
    effective_from date NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    price_kes bigint NOT NULL,
    CONSTRAINT odds_config_lucky_lt_slots CHECK ((lucky_slots < slot_count)),
    CONSTRAINT odds_config_lucky_slots_check CHECK ((lucky_slots >= 1)),
    CONSTRAINT odds_config_price_kes_check CHECK ((price_kes > 0)),
    CONSTRAINT odds_config_slot_count_check CHECK ((slot_count >= 2))
);
CREATE TABLE game.reconciliation_runs (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    ran_at timestamp with time zone DEFAULT now() NOT NULL,
    ok boolean NOT NULL,
    report jsonb NOT NULL
);
CREATE TABLE game.seed_chains (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    user_id uuid NOT NULL,
    seed_enc bytea NOT NULL,
    commitment text NOT NULL,
    client_seed text NOT NULL,
    next_nonce bigint DEFAULT 0 NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    revealed_at timestamp with time zone,
    revealed_seed text,
    CONSTRAINT seed_chains_commitment_check CHECK ((commitment ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT seed_chains_next_nonce_check CHECK ((next_nonce >= 0)),
    CONSTRAINT seed_chains_revealed_seed_check CHECK ((revealed_seed ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT seed_chains_revealed_seed_when_rotated CHECK (((status = 'rotated'::text) = (revealed_seed IS NOT NULL))),
    CONSTRAINT seed_chains_revealed_when_rotated CHECK (((status = 'rotated'::text) = (revealed_at IS NOT NULL))),
    CONSTRAINT seed_chains_status_check CHECK ((status = ANY (ARRAY['active'::text, 'rotated'::text])))
);
CREATE TABLE game.spins (
    id uuid DEFAULT platform.uuid_v7() NOT NULL,
    ticket_id uuid NOT NULL,
    chain_id uuid NOT NULL,
    client_seed text NOT NULL,
    nonce bigint NOT NULL,
    slot smallint NOT NULL,
    lucky boolean NOT NULL,
    odds_config_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT spins_nonce_check CHECK ((nonce >= 0)),
    CONSTRAINT spins_slot_check CHECK ((slot >= 0))
);
ALTER TABLE ONLY game.chance_tiers
    ADD CONSTRAINT chance_tiers_from_plays_key UNIQUE (effective_from, plays);
ALTER TABLE ONLY game.chance_tiers
    ADD CONSTRAINT chance_tiers_pkey PRIMARY KEY (id);
ALTER TABLE ONLY game.odds_config
    ADD CONSTRAINT odds_config_effective_from_key UNIQUE (effective_from);
ALTER TABLE ONLY game.odds_config
    ADD CONSTRAINT odds_config_pkey PRIMARY KEY (id);
ALTER TABLE ONLY game.reconciliation_runs
    ADD CONSTRAINT reconciliation_runs_pkey PRIMARY KEY (id);
ALTER TABLE ONLY game.seed_chains
    ADD CONSTRAINT seed_chains_pkey PRIMARY KEY (id);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_chain_nonce_key UNIQUE (chain_id, nonce);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_pkey PRIMARY KEY (id);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_ticket_key UNIQUE (ticket_id);
CREATE UNIQUE INDEX seed_chains_one_active_per_user ON game.seed_chains USING btree (user_id) WHERE (status = 'active'::text);
CREATE TRIGGER game_reconciliation_runs_append_only BEFORE DELETE OR UPDATE ON game.reconciliation_runs FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER spins_append_only BEFORE DELETE OR UPDATE ON game.spins FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();
CREATE TRIGGER spins_no_truncate BEFORE TRUNCATE ON game.spins FOR EACH STATEMENT EXECUTE FUNCTION platform.forbid_mutation();
ALTER TABLE ONLY game.seed_chains
    ADD CONSTRAINT seed_chains_user_id_fkey FOREIGN KEY (user_id) REFERENCES identity.users(id);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_chain_id_fkey FOREIGN KEY (chain_id) REFERENCES game.seed_chains(id);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_odds_config_id_fkey FOREIGN KEY (odds_config_id) REFERENCES game.odds_config(id);
ALTER TABLE ONLY game.spins
    ADD CONSTRAINT spins_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets.tickets(id);

ALTER TABLE draws.draw_entries ADD CONSTRAINT draw_entries_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets.tickets (id);

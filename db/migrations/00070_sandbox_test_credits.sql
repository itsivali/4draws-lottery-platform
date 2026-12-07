-- +goose Up
-- Test credits (ADR 0052): while the platform runs in sandbox mode, an admin can credit a player's wallet with test
-- money so tickets can be bought when Safaricom's sandbox delivers no prompts (as from 3 December 2026). The money
-- comes from its own expense account, so it is visible on the trial balance and never mixed with M-Pesa's.
INSERT INTO ledger.ledger_accounts (code, name, type) VALUES
  ('SANDBOX_TEST_CREDITS', 'Test money credited to wallets in sandbox mode (never real money)', 'expense')
ON CONFLICT (code) DO NOTHING; -- kept by the down migration with the credits it holds

ALTER TABLE wallet.wallet_transactions DROP CONSTRAINT wallet_transactions_kind_check;
ALTER TABLE wallet.wallet_transactions ADD CONSTRAINT wallet_transactions_kind_check
  CHECK (kind IN ('deposit','deposit_excise','withdrawal','prize','refund','adjustment','reversal','debt_recovery',
                  'ticket','ticket_refund','test_credit'));

-- A test credit is refused once the platform has ever gone live: from then on every shilling in a wallet must be real.
-- +goose StatementBegin
CREATE FUNCTION wallet.no_test_credit_after_live() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.kind = 'test_credit' AND EXISTS (SELECT 1 FROM compliance.mode_changes WHERE mode = 'live') THEN
    RAISE EXCEPTION 'wallet: no test credits once the platform has operated live' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER wallet_transactions_no_test_credit_after_live BEFORE INSERT ON wallet.wallet_transactions
  FOR EACH ROW EXECUTE FUNCTION wallet.no_test_credit_after_live();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  ALTER FUNCTION wallet.no_test_credit_after_live() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS wallet_transactions_no_test_credit_after_live ON wallet.wallet_transactions;
DROP FUNCTION IF EXISTS wallet.no_test_credit_after_live();
-- test credits stay in the books; their kind is kept allowed so the history still validates

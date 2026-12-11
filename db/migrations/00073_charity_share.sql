-- +goose Up
-- A charity share of every ticket (ADR 0058). A public lottery owes 30–45% of its gross proceeds to charity
-- (LN 112 reg 27, register GCA-16). The owner chose on 2026-12-11 to set it aside from ticket sales as they are made:
-- each ticket's allocation credits CHARITY_PAYABLE, a liability owed to charity until it is paid over.
INSERT INTO ledger.ledger_accounts (code, name, type) VALUES
  ('CHARITY_PAYABLE', 'Charity share of ticket proceeds, owed to charity (LN 112 reg 27)', 'liability')
ON CONFLICT (code) DO NOTHING;

-- The split gains a charity part; every shilling of the price is still allocated exactly once. Existing versions give
-- charity nothing (they were sold without one).
ALTER TABLE tickets.ticket_configs ADD COLUMN charity_kes bigint NOT NULL DEFAULT 0 CHECK (charity_kes >= 0);
ALTER TABLE tickets.ticket_configs DROP CONSTRAINT ticket_configs_split_is_price;
ALTER TABLE tickets.ticket_configs ADD CONSTRAINT ticket_configs_split_is_price
  CHECK (daily_kes + weekly_kes + monthly_kes + quarterly_kes + operator_kes + charity_kes = price_kes);

-- Version 2, the owner's split of 2026-12-11 ("company-heavy"), from the moment this migration runs: of KES 50,
-- charity 15 (30%), company 24, jackpots 11 (daily 5, weekly 3, monthly 2, quarterly 1). Each draw pays 75% of its
-- jackpot to its winners (75/50/25) and 25% to the company. Over time: company 26.75 (53.5%), charity 15 (30%),
-- players 8.25 (16.5%). Tickets already sold keep version 1; each draw uses the pool rule in force when its entries
-- close, so draws still open when this runs pay out 75%.
INSERT INTO tickets.ticket_configs (version, price_kes, daily_kes, weekly_kes, monthly_kes, quarterly_kes, operator_kes,
                                    charity_kes, max_per_purchase, max_per_day, effective_from, reason, created_by)
SELECT coalesce(max(version), 0) + 1, 50, 5, 3, 2, 1, 24, 15, 10, 50, now(),
       'Charity share (LN 112 reg 27): KES 15 of 50 to charity, 24 to the company, 11 to the jackpots (owner 2026-12-11)',
       'migration:00073'
FROM tickets.ticket_configs;

INSERT INTO draws.pool_rules (draw_type, version, payout_bps, company_bps, weights, effective_from, reason, created_by)
SELECT t, (SELECT coalesce(max(version), 0) + 1 FROM draws.pool_rules r WHERE r.draw_type = t), 7500, 2500, ARRAY[75,50,25], now(),
       'Owner 2026-12-11: 75% of each jackpot to its winners (75/50/25), 25% to the company', 'migration:00073'
FROM unnest(ARRAY['daily','weekly','monthly','quarterly']) AS t;

-- +goose Down
-- For local resets and the migration tests only.
ALTER TABLE tickets.ticket_configs DISABLE TRIGGER USER;
ALTER TABLE draws.pool_rules DISABLE TRIGGER USER;
DELETE FROM draws.pool_rules WHERE created_by = 'migration:00073';
DELETE FROM tickets.ticket_configs WHERE charity_kes > 0 OR created_by = 'migration:00073';
ALTER TABLE draws.pool_rules ENABLE TRIGGER USER;
ALTER TABLE tickets.ticket_configs ENABLE TRIGGER USER;
ALTER TABLE tickets.ticket_configs DROP CONSTRAINT ticket_configs_split_is_price;
ALTER TABLE tickets.ticket_configs ADD CONSTRAINT ticket_configs_split_is_price
  CHECK (daily_kes + weekly_kes + monthly_kes + quarterly_kes + operator_kes = price_kes);
ALTER TABLE tickets.ticket_configs DROP COLUMN charity_kes;
DELETE FROM ledger.ledger_accounts a WHERE code = 'CHARITY_PAYABLE'
  AND NOT EXISTS (SELECT 1 FROM ledger.ledger_entries e WHERE e.account_id = a.id);

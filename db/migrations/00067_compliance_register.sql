-- +goose Up
-- The compliance register (ADR 0049): the requirements the platform must meet (seeded from
-- docs/compliance/requirements-matrix.md, researched 2026-11-07, statuses brought up to 2026-12-07), what proves each
-- one, and the licences and registrations the operator holds. Requirements and licences change in place; every change
-- is kept, append-only, with who made it and why, and audited.
CREATE TABLE compliance.requirements (
  id           text PRIMARY KEY CHECK (id ~ '^[A-Z]{2,5}-[0-9]{2,3}$'),
  area         text NOT NULL CHECK (length(btrim(area)) BETWEEN 1 AND 80),
  requirement  text NOT NULL CHECK (length(btrim(requirement)) BETWEEN 1 AND 2000),
  source       text NOT NULL DEFAULT '' CHECK (length(source) <= 500),
  basis        text NOT NULL DEFAULT '' CHECK (length(basis) <= 20),
  kind         text NOT NULL DEFAULT '' CHECK (length(kind) <= 20),
  control      text NOT NULL DEFAULT '' CHECK (length(control) <= 2000),
  status       text NOT NULL CHECK (status IN ('gap','planned','partial','implemented','technically_verified',
                 'awaiting_external_evidence','externally_approved','blocked','counsel','owner','review','not_applicable')),
  owner        text NOT NULL DEFAULT '' CHECK (length(owner) <= 120),
  review_due   date,
  notes        text NOT NULL DEFAULT '' CHECK (length(notes) <= 4000),
  updated_at   timestamptz NOT NULL,
  updated_by   text NOT NULL
);

CREATE TABLE compliance.requirement_changes (
  id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  requirement_id  text NOT NULL REFERENCES compliance.requirements (id),
  changes         jsonb NOT NULL,
  reason          text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
  changed_by      text NOT NULL CHECK (changed_by LIKE 'staff:%'),
  at              timestamptz NOT NULL
);
CREATE INDEX requirement_changes_req_idx ON compliance.requirement_changes (requirement_id, id DESC);
CREATE TRIGGER requirement_changes_append_only BEFORE UPDATE OR DELETE ON compliance.requirement_changes
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- What proves a requirement: a document, a test, a regulator's letter. The file stays where the operator keeps it;
-- its location and, for a file, its SHA-256 are recorded.
CREATE TABLE compliance.requirement_evidence (
  id              uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  requirement_id  text NOT NULL REFERENCES compliance.requirements (id),
  title           text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 200),
  location        text NOT NULL CHECK (length(btrim(location)) BETWEEN 1 AND 500),
  sha256          text CHECK (sha256 ~ '^[0-9a-f]{64}$'),
  added_by        text NOT NULL CHECK (added_by LIKE 'staff:%'),
  added_at        timestamptz NOT NULL
);
CREATE INDEX requirement_evidence_req_idx ON compliance.requirement_evidence (requirement_id, added_at DESC);
CREATE TRIGGER requirement_evidence_append_only BEFORE UPDATE OR DELETE ON compliance.requirement_evidence
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- Licences, permits and registrations (the GRA licence, the ODPC registration, the paybill, ...).
CREATE TABLE compliance.licences (
  id                 uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  name               text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 200),
  issuer             text NOT NULL CHECK (length(btrim(issuer)) BETWEEN 1 AND 200),
  reference          text NOT NULL DEFAULT '' CHECK (length(reference) <= 200),
  status             text NOT NULL CHECK (status IN ('not_applied','applied','active','renewal_due','expired','revoked')),
  issued_on          date,
  expires_on         date,
  document_location  text NOT NULL DEFAULT '' CHECK (length(document_location) <= 500),
  document_sha256    text CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
  notes              text NOT NULL DEFAULT '' CHECK (length(notes) <= 4000),
  created_at         timestamptz NOT NULL,
  updated_at         timestamptz NOT NULL,
  updated_by         text NOT NULL,
  CONSTRAINT licences_expires_after_issue CHECK (expires_on IS NULL OR issued_on IS NULL OR expires_on > issued_on)
);

CREATE TABLE compliance.licence_changes (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  licence_id  uuid NOT NULL REFERENCES compliance.licences (id),
  changes     jsonb NOT NULL,
  reason      text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
  changed_by  text NOT NULL CHECK (changed_by LIKE 'staff:%'),
  at          timestamptz NOT NULL
);
CREATE INDEX licence_changes_licence_idx ON compliance.licence_changes (licence_id, id DESC);
CREATE TRIGGER licence_changes_append_only BEFORE UPDATE OR DELETE ON compliance.licence_changes
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

INSERT INTO compliance.requirements (id, area, requirement, source, basis, kind, control, status, updated_at, updated_by) VALUES
  ('GCA-01', 'Gambling law', 'Running, hosting or providing payment services for an unlicensed gambling platform is an offence', 'LN 112 reg 102', 'P', 'M', 'Operating mode: live needs licence evidence (S1)', 'planned', now(), 'migration'),
  ('GCA-02', 'Gambling law', 'The Act (assented 7 Aug 2025; commencement 20 or 26 Aug 2025, disputed) creates the Gambling Regulatory Authority, which replaces BCLB', 'Act No. 14 of 2025; CM Advocates', 'P-s / S', 'M', '', 'counsel', now(), 'migration'),
  ('GCA-03', 'Gambling law', 'Licence categories: public lottery (online among them, LN 111 reg 10); online gambling, lottery included (reg 11); platform provider (reg 15). LN 111 is partly stayed by the High Court', 'LN 111 via CM Advocates, iGaming Business', 'S', 'L', '', 'counsel', now(), 'migration'),
  ('GCA-04', 'Gambling law', 'No under-18s may play; age checked before entry is accepted', 'LN 112 regs 91(1)(a), 92', 'P', 'M', 'ID-01 (S3)', 'planned', now(), 'migration'),
  ('GCA-05', 'Gambling law', 'Identity, location and age verified against reliable, independent, electronically verifiable sources before account activation and before any deposit; every winner verified before payout', 'LN 112 reg 82', 'P', 'M', 'live: verified ID before top-up and play (S3); manual review may not count as "electronically verifiable" → registry vendor', 'planned', now(), 'migration'),
  ('GCA-06', 'Gambling law', 'POCAMLA KYC for every punter; no anonymous play; no virtual assets', 'LN 112 regs 83, 95(2)', 'P', 'M', 'KYC; M-Pesa only', 'partial', now(), 'migration'),
  ('GCA-07', 'Gambling law', 'National self-exclusion register run by the GRA. Integrate within 6 months, block automatically, check daily; refund deposits within 7 days of exclusion; report attempts', 'LN 112 regs 68–75', 'P', 'M', 'Adapter once the register''s interface exists', 'blocked', now(), 'migration'),
  ('GCA-08', 'Gambling law', 'In-app player tools: deposit limits (daily/weekly/monthly); loss, session and spend limits; reality checks; self-exclusion of at least 24 h', 'LN 112 reg 84', 'P', 'M', 'Deposit limits and time-outs exist; loss, session and spend limits and reality checks are missing', 'gap', now(), 'migration'),
  ('GCA-09', 'Gambling law', 'The Authority may cap entries per participant; excess entries are void', 'LN 112 reg 86', 'P', 'L', 'Daily cap of 4 exists (game.go:26)', 'implemented', now(), 'migration'),
  ('GCA-10', 'Gambling law', 'Minimum stake (a KES 20 figure is reported)', 'Nation 2023 (proposal); Afriwise', 'S', 'U', 'Price is versioned data (game.odds_config), so changing it needs no code', 'counsel', now(), 'migration'),
  ('GCA-11', 'Gambling law', 'Secure API access for the Authority; integration with the central monitoring system and national gambling register', 'LN 112 regs 41(e), 44', 'P', 'M', 'Reporting adapter (later); no specification yet', 'blocked', now(), 'migration'),
  ('GCA-12', 'Gambling law', 'Player data encrypted in transit and at rest and stored in Kenya unless the Authority exempts it in writing', 'LN 112 reg 42', 'P', 'M', 'Production runs on Render, Oregon (USA). Owner, 2026-11-07: moving to hosting in Kenya (S12; provider being chosen)', 'planned', now(), 'migration'),
  ('GCA-13', 'Gambling law', 'Encrypted, tamper-evident audit log; geo-blocking', 'LN 112 reg 41', 'P', 'M', 'Append-only audit log exists; geo-blocking is ID-05 (S3)', 'partial', now(), 'migration'),
  ('GCA-14', 'Gambling law', 'RNG certified by the GRA or an approved lab; return-to-player disclosed', 'LN 112 reg 45', 'P', 'M', 'Provably fair design; no certification', 'blocked', now(), 'migration'),
  ('GCA-15', 'Gambling law', 'Lottery systems from a licensed, approved provider', 'LN 112 reg 26(2)(c)', 'P', 'L', '', 'counsel', now(), 'migration'),
  ('GCA-16', 'Gambling law', 'Public lottery: 30–45% of gross proceeds to charity', 'LN 112 reg 27', 'P', 'L', 'Prize shares are data (00021); the economics need modelling', 'counsel', now(), 'migration'),
  ('GCA-17', 'Gambling law', 'Player funds kept separate from operating funds; "saving component" (meaning unclear); lottery account at a CBK-licensed bank', 'LN 112 reg 41(f)–(g), reg 30', 'P', 'M', 'Ledger separates player liability; banking is the owner''s', 'counsel', now(), 'migration'),
  ('GCA-18', 'Gambling law', 'Payment providers (M-Pesa) need GRA approval; PCI-DSS gateway', 'LN 112 regs 30, 85', 'P', 'M', '', 'owner', now(), 'migration'),
  ('GCA-19', 'Gambling law', 'Payouts up to KES 500k automatically to the mobile wallet; KES 500k–5M within 5 working days with ID check; late payment penalties after 14 days', 'LN 112 Third Schedule, reg 101', 'P', 'M', 'Current manual-approval threshold is KES 100k (stricter); check the late-payment timers', 'review', now(), 'migration'),
  ('GCA-20', 'Gambling law', 'Winners'' identities confidential without written consent', 'LN 112 reg 87', 'P', 'M', 'Certificates name no winners (STATUS 2026-10-25)', 'implemented', now(), 'migration'),
  ('GCA-21', 'Gambling law', 'Fraud and suspicious activity reported within 24 h; records of tickets, transactions, accounts and complaints', 'LN 112 regs 88, 90', 'P', 'M', 'AML-01 (S5); complaints log missing', 'gap', now(), 'migration'),
  ('GCA-22', 'Gambling law', 'Advertising: prior GRA approval, classification, RG messages, nothing aimed at minors', 'LN 114 via Afriwise', 'S', 'M', 'No marketing channel today', 'not_applicable', now(), 'migration'),
  ('GCA-23', 'Gambling law', 'At least 30% Kenyan shareholding; customer care in Kenya; funds in a local bank', 'Act via Afriwise', 'S', 'M', '', 'owner', now(), 'migration'),
  ('TAX-01', 'Gambling law', 'Lottery excise 5% of ticket price; betting/gaming excise 5% of deposits; 5% withholding on withdrawals replaces 20% on winnings (applicability to lotteries unclear)', 'Finance Act 2025 via EY', 'S', 'M', 'Tax rules are versioned data; current setup (5% deposit excise, 20% winnings WHT) may be the wrong pair', 'counsel', now(), 'migration'),
  ('DPA-01', 'Data protection', 'Gambling operators must register with the ODPC whatever their size', 'Registration Regs 2021, Third Schedule item 3', 'P', 'M', '', 'owner', now(), 'migration'),
  ('DPA-02', 'Data protection', 'DPIA for high-risk processing; retention no longer than necessary; cross-border transfer conditions', 'DPA 2019 ss.31, 39, 48–50', 'U', 'M', 'Data inventory (S8); retention (ADR 0015)', 'gap', now(), 'migration'),
  ('GP-01', 'Store policy', 'Kenya is "allowed with limitations" for lotteries', 'support.google.com/googleplay/android-developer/answer/12256011', 'P', '', '', 'planned', now(), 'migration'),
  ('GP-02', 'Store policy', 'Gambling application approved before release; licensed operator; geo-block; age gate; free install; no Play Billing; responsible-gambling info in the app and the listing', 'answer/9877032', 'P', 'S8, S10', '', 'planned', now(), 'migration'),
  ('GP-03', 'Store policy', 'Target API 36 for new apps and updates from 31 Aug 2026', 'developer.android.com target-sdk', 'P-s', 'S6', '', 'review', now(), 'migration'),
  ('GP-04', 'Store policy', 'In-app deletion and a web deletion URL; data kept for regulatory reasons disclosed', 'answer/13327111', 'P', 'S8', '', 'planned', now(), 'migration'),
  ('AS-01', 'Store policy', '5.3.4: licensed, geo-restricted, free; 5.3.3: no IAP for credit', 'App Review Guidelines', 'P', 'S10', '', 'planned', now(), 'migration'),
  ('AS-02', 'Store policy', 'Submitted by the legal entity (5.1.1(ix))', 'App Review Guidelines', 'U', '', '', 'owner', now(), 'migration'),
  ('AS-03', 'Store policy', '5.1.1(v): in-app account deletion', 'App Review Guidelines', 'P', 'S8', '', 'partial', now(), 'migration'),
  ('AS-04', 'Store policy', 'Privacy manifest with required-reason APIs', 'developer.apple.com news', 'P-s', 'S7', '', 'planned', now(), 'migration')
;

-- What has changed since the matrix was researched (2026-11-07): the ticket raffle and Phase 6 so far.
UPDATE compliance.requirements SET status = 'partial',
  control = 'Deposit limits, spending limits (ADR 0045), loss limits and reality-check reminders (ADR 0046), time-outs and self-exclusion; session (time) limits are not built yet'
  WHERE id = 'GCA-08';
UPDATE compliance.requirements SET control = 'Tickets: at most 10 a purchase and 50 a day, versioned in the ticket configuration (ADR 0043)'
  WHERE id = 'GCA-09';
UPDATE compliance.requirements SET
  control = 'Tamper-evident audit chain, verified daily (ADR 0048); staff two-step sign-in (ADR 0047); geo checks (internal/compliance/geo.go)'
  WHERE id = 'GCA-13';
UPDATE compliance.requirements SET control = 'Draws: committed company seed and drand beacon, public verifier (internal/draws, tools/verifier); no lab certification yet'
  WHERE id = 'GCA-14';
UPDATE compliance.requirements SET status = 'partial',
  control = 'Transaction monitoring and AML cases (ADR 0033); ticket, transaction and account records kept; the complaints log is still to come'
  WHERE id = 'GCA-21';
UPDATE compliance.requirements SET control = 'A GRA adapter boundary is planned; the regulator has published no interface'
  WHERE id = 'GCA-11';
UPDATE compliance.requirements SET status = 'not_applicable',
  notes = 'Owner: the ticket programme adds no tax functionality; the existing tax code is kept as it is.'
  WHERE id = 'TAX-01';

-- Placeholders for the two the matrix names; the operator records the real status.
INSERT INTO compliance.licences (name, issuer, status, notes, created_at, updated_at, updated_by) VALUES
  ('Licence to operate the lottery (public lottery or online gambling, GCA-01, GCA-03)', 'Gambling Regulatory Authority', 'not_applied',
   'Placeholder from the requirements matrix: record the real status, reference and dates.', now(), now(), 'migration'),
  ('Registration as a data controller and processor (DPA-01)', 'Office of the Data Protection Commissioner', 'not_applied',
   'Placeholder from the requirements matrix: record the real status, reference and dates.', now(), now(), 'migration');

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  -- the back office runs on either role (the staff database URL is optional), as for the AML cases
  GRANT SELECT, INSERT, UPDATE ON compliance.requirements, compliance.licences TO app_api, app_worker;
  GRANT SELECT, INSERT ON compliance.requirement_changes, compliance.requirement_evidence, compliance.licence_changes TO app_api, app_worker;
  GRANT SELECT ON compliance.requirements, compliance.requirement_changes, compliance.requirement_evidence, compliance.licences,
    compliance.licence_changes TO app_readonly;
  ALTER TABLE compliance.requirements OWNER TO app_migrator;
  ALTER TABLE compliance.requirement_changes OWNER TO app_migrator;
  ALTER TABLE compliance.requirement_evidence OWNER TO app_migrator;
  ALTER TABLE compliance.licences OWNER TO app_migrator;
  ALTER TABLE compliance.licence_changes OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS compliance.licence_changes, compliance.licences, compliance.requirement_evidence,
  compliance.requirement_changes, compliance.requirements;

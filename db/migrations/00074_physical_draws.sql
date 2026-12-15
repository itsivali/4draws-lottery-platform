-- +goose Up
-- Presenter-led physical draws (ADR 0060). A draw is drawn either by the server from a sealed seed and a public drand
-- round (ADR 0043, every draw so far) or physically: one printed slip per entry, mixed in a drum, drawn by a presenter
-- and recorded by two officials. The method is fixed when the draw opens and never changes; history stays 'drand'.

-- ---------------------------------------------------------------------------------------------------------------
-- 1. Selection method: a versioned setting per draw type (latest row wins for draws opened from then on), copied onto
-- each draw when it opens.
CREATE TABLE draws.method_rules (
  id          uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_type   text NOT NULL CHECK (draw_type IN ('daily','weekly','monthly','quarterly')),
  method      text NOT NULL CHECK (method IN ('drand','physical')),
  reason      text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  created_by  text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX method_rules_type_idx ON draws.method_rules (draw_type, created_at DESC, id DESC);
CREATE TRIGGER method_rules_append_only BEFORE UPDATE OR DELETE ON draws.method_rules
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

ALTER TABLE draws.draws
  ADD COLUMN selection_method text NOT NULL DEFAULT 'drand' CHECK (selection_method IN ('drand','physical'));

-- What each state must carry, by method: a physical draw has no seed and no drand round, ever.
ALTER TABLE draws.draws
  DROP CONSTRAINT draws_frozen_is_fixed,
  DROP CONSTRAINT draws_conducted_has_proof,
  ADD CONSTRAINT draws_frozen_is_fixed CHECK (status IN ('open','voided')
    OR (entry_list_hash IS NOT NULL AND frozen_at IS NOT NULL
        AND (selection_method = 'physical' OR (seed_commit IS NOT NULL AND beacon_round IS NOT NULL)))),
  ADD CONSTRAINT draws_conducted_has_proof CHECK (status NOT IN ('conducted','approved','paid')
    OR (certificate_json IS NOT NULL AND certificate_hash IS NOT NULL
        AND (selection_method = 'physical' OR (beacon_value IS NOT NULL AND revealed_seed IS NOT NULL)))),
  ADD CONSTRAINT draws_physical_has_no_seed CHECK (selection_method = 'drand'
    OR (seed_enc IS NULL AND seed_commit IS NULL AND beacon_round IS NULL AND beacon_value IS NULL AND revealed_seed IS NULL));

-- The method never changes, in any state (on top of everything 00062 fixes).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION draws.check_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.selection_method IS DISTINCT FROM OLD.selection_method THEN
    RAISE EXCEPTION 'draw %: its selection method cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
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
-- 2. Draw-entry numbers given at payment (physical draws): one per ticket and period, from an atomic counter per
-- period, never reused (a refunded ticket leaves a gap), unique within the period and so within its draw and any re-run.
CREATE TABLE draws.entry_counters (
  draw_type     text NOT NULL CHECK (draw_type IN ('daily','weekly','monthly','quarterly')),
  period_start  date NOT NULL,
  last_no       integer NOT NULL CHECK (last_no BETWEEN 0 AND 99999999),
  PRIMARY KEY (draw_type, period_start)
);
-- +goose StatementBegin
CREATE FUNCTION draws.guard_entry_counter() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' OR NEW.last_no <= OLD.last_no OR (NEW.draw_type, NEW.period_start) IS DISTINCT FROM (OLD.draw_type, OLD.period_start) THEN
    RAISE EXCEPTION 'entry counter %/%: it only counts up', OLD.draw_type, OLD.period_start USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER entry_counters_count_up BEFORE UPDATE OR DELETE ON draws.entry_counters
  FOR EACH ROW EXECUTE FUNCTION draws.guard_entry_counter();

ALTER TABLE tickets.ticket_draws ADD COLUMN entry_no integer CHECK (entry_no BETWEEN 1 AND 99999999);
CREATE UNIQUE INDEX ticket_draws_entry_no_key ON tickets.ticket_draws (draw_type, period_start, entry_no) WHERE entry_no IS NOT NULL;

-- a selection names an entry of its own draw
ALTER TABLE draws.draw_entries ADD CONSTRAINT draw_entries_id_draw_key UNIQUE (id, draw_id);

-- ---------------------------------------------------------------------------------------------------------------
-- 3. The frozen manifest: what the entry list hashed to, in which canonical format. The entries themselves are
-- draws.draw_entries (append-only), so the manifest can always be recomputed and checked.
CREATE TABLE draws.manifests (
  id             uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_id        uuid NOT NULL UNIQUE REFERENCES draws.draws (id),
  format         text NOT NULL CHECK (format = 'pm1'),
  entry_count    integer NOT NULL CHECK (entry_count >= 1),
  first_no       integer NOT NULL CHECK (first_no >= 1),
  last_no        integer NOT NULL,
  number_width   smallint NOT NULL CHECK (number_width BETWEEN 6 AND 8),
  hash_alg       text NOT NULL CHECK (hash_alg = 'sha256'),
  manifest_hash  text NOT NULL CHECK (manifest_hash ~ '^[0-9a-f]{64}$'),
  generator      text NOT NULL,
  frozen_at      timestamptz NOT NULL,
  CONSTRAINT manifests_range CHECK (last_no >= first_no AND last_no - first_no + 1 >= entry_count
    AND length(last_no::text) <= number_width)
);
CREATE TRIGGER manifests_append_only BEFORE UPDATE OR DELETE ON draws.manifests
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- an official recomputing the manifest from the stored entries
CREATE TABLE draws.manifest_checks (
  id             uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  manifest_id    uuid NOT NULL REFERENCES draws.manifests (id),
  checked_by     text NOT NULL,
  ok             boolean NOT NULL,
  computed_hash  text NOT NULL CHECK (computed_hash ~ '^[0-9a-f]{64}$'),
  entry_count    integer NOT NULL,
  checked_at     timestamptz NOT NULL
);
CREATE INDEX manifest_checks_manifest_idx ON draws.manifest_checks (manifest_id, checked_at);
CREATE TRIGGER manifest_checks_append_only BEFORE UPDATE OR DELETE ON draws.manifest_checks
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- ---------------------------------------------------------------------------------------------------------------
-- 4. Print batches: the slip PDF of a manifest (deterministic, so its hash can be checked by regenerating it), then
-- what happened to the paper. One batch per draw at a time; a replacement needs the old one revoked by two officials,
-- and the old paper destroyed before two witnesses.
CREATE TABLE draws.print_batches (
  id                    uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_id               uuid NOT NULL REFERENCES draws.draws (id),
  manifest_id           uuid NOT NULL REFERENCES draws.manifests (id),
  manifest_hash         text NOT NULL CHECK (manifest_hash ~ '^[0-9a-f]{64}$'),
  version               integer NOT NULL CHECK (version >= 1),
  reference             text NOT NULL UNIQUE CHECK (reference ~ '^[A-Z0-9-]{6,60}$'),
  slip_count            integer NOT NULL CHECK (slip_count >= 1),
  first_no              integer NOT NULL,
  last_no               integer NOT NULL,
  slips_per_page        smallint NOT NULL CHECK (slips_per_page IN (8, 10, 12)),
  sandbox               boolean NOT NULL,
  pdf_sha256            text NOT NULL CHECK (pdf_sha256 ~ '^[0-9a-f]{64}$'),
  pdf_bytes             bigint NOT NULL CHECK (pdf_bytes > 0),
  pdf_pages             integer NOT NULL CHECK (pdf_pages >= 2),
  filename              text NOT NULL CHECK (filename ~ '^[A-Za-z0-9._-]{1,120}$'),
  status                text NOT NULL DEFAULT 'generated'
                          CHECK (status IN ('generated','downloaded','printed','discrepancy','reconciled','active','revoked','destroyed')),
  generated_by          text NOT NULL,
  generated_at          timestamptz NOT NULL,
  first_downloaded_at   timestamptz,
  printed_by            text,
  printed_at            timestamptz,
  printed_count         integer CHECK (printed_count >= 0),
  counted_by            text,
  counted_at            timestamptz,
  counted               integer CHECK (counted >= 0),
  missing               integer CHECK (missing >= 0),
  damaged               integer CHECK (damaged >= 0),
  extra                 integer CHECK (extra >= 0),
  count_note            text CHECK (length(count_note) BETWEEN 1 AND 1000),
  approved_by           text,
  approved_at           timestamptz,
  revoke_requested_by   text,
  revoke_requested_at   timestamptz,
  revoke_reason         text CHECK (length(revoke_reason) BETWEEN 1 AND 1000),
  revoked_by            text,
  revoked_at            timestamptz,
  destruction_by        text,
  destruction_at        timestamptz,
  destruction_note      text CHECK (length(destruction_note) BETWEEN 1 AND 1000),
  destruction_witness   text,
  destroyed_at          timestamptz,
  CONSTRAINT print_batches_draw_version_key UNIQUE (draw_id, version),
  CONSTRAINT print_batches_range CHECK (last_no >= first_no),
  CONSTRAINT print_batches_printed CHECK (status IN ('generated','downloaded','revoked','destroyed')
    OR (printed_by IS NOT NULL AND printed_at IS NOT NULL AND printed_count IS NOT NULL)),
  CONSTRAINT print_batches_counted CHECK (status NOT IN ('discrepancy','reconciled','active')
    OR (counted_by IS NOT NULL AND counted_at IS NOT NULL AND counted IS NOT NULL AND missing IS NOT NULL
        AND damaged IS NOT NULL AND extra IS NOT NULL)),
  -- reconciled means every slip is there, once, undamaged
  CONSTRAINT print_batches_reconciled CHECK (status NOT IN ('reconciled','active')
    OR (counted = slip_count AND missing = 0 AND damaged = 0 AND extra = 0)),
  CONSTRAINT print_batches_approved CHECK (status <> 'active'
    OR (approved_by IS NOT NULL AND approved_at IS NOT NULL AND approved_by <> counted_by)),
  CONSTRAINT print_batches_revoked CHECK (status NOT IN ('revoked','destroyed')
    OR (revoke_requested_by IS NOT NULL AND revoke_reason IS NOT NULL AND revoked_by IS NOT NULL AND revoked_at IS NOT NULL
        AND revoked_by <> revoke_requested_by)),
  CONSTRAINT print_batches_destroyed CHECK (status <> 'destroyed'
    OR (destruction_by IS NOT NULL AND destruction_note IS NOT NULL AND destruction_witness IS NOT NULL
        AND destroyed_at IS NOT NULL AND destruction_witness <> destruction_by))
);
-- at most one batch of a draw is in use (not revoked or destroyed)
CREATE UNIQUE INDEX print_batches_one_in_use ON draws.print_batches (draw_id) WHERE status NOT IN ('revoked','destroyed');

-- +goose StatementBegin
CREATE FUNCTION draws.guard_print_batch() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  draw_status text;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'print batch %: batches are never deleted (revoke it)', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT status INTO draw_status FROM draws.draws WHERE id = NEW.draw_id;
  IF TG_OP = 'INSERT' THEN
    IF draw_status <> 'frozen' OR NEW.status <> 'generated' THEN
      RAISE EXCEPTION 'print batch: only a frozen draw gets a new batch' USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.draw_id, NEW.manifest_id, NEW.manifest_hash, NEW.version, NEW.reference, NEW.slip_count, NEW.first_no, NEW.last_no,
      NEW.slips_per_page, NEW.sandbox, NEW.pdf_sha256, NEW.pdf_bytes, NEW.pdf_pages, NEW.filename, NEW.generated_by, NEW.generated_at)
     IS DISTINCT FROM
     (OLD.draw_id, OLD.manifest_id, OLD.manifest_hash, OLD.version, OLD.reference, OLD.slip_count, OLD.first_no, OLD.last_no,
      OLD.slips_per_page, OLD.sandbox, OLD.pdf_sha256, OLD.pdf_bytes, OLD.pdf_pages, OLD.filename, OLD.generated_by, OLD.generated_at)
     OR (OLD.first_downloaded_at IS NOT NULL AND NEW.first_downloaded_at IS DISTINCT FROM OLD.first_downloaded_at)
     OR (OLD.printed_at IS NOT NULL AND (NEW.printed_by, NEW.printed_at, NEW.printed_count) IS DISTINCT FROM (OLD.printed_by, OLD.printed_at, OLD.printed_count))
     OR (OLD.approved_at IS NOT NULL AND (NEW.approved_by, NEW.approved_at) IS DISTINCT FROM (OLD.approved_by, OLD.approved_at))
     OR (OLD.revoke_requested_at IS NOT NULL AND (NEW.revoke_requested_by, NEW.revoke_requested_at, NEW.revoke_reason)
         IS DISTINCT FROM (OLD.revoke_requested_by, OLD.revoke_requested_at, OLD.revoke_reason))
     OR (OLD.revoked_at IS NOT NULL AND (NEW.revoked_by, NEW.revoked_at) IS DISTINCT FROM (OLD.revoked_by, OLD.revoked_at))
     OR (OLD.destruction_at IS NOT NULL AND (NEW.destruction_by, NEW.destruction_at, NEW.destruction_note)
         IS DISTINCT FROM (OLD.destruction_by, OLD.destruction_at, OLD.destruction_note))
     OR OLD.status = 'destroyed' THEN
    RAISE EXCEPTION 'print batch %: a recorded fact cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  -- counts may be recorded again only while they do not reconcile (a recount)
  IF OLD.counted_at IS NOT NULL AND OLD.status NOT IN ('discrepancy')
     AND (NEW.counted_by, NEW.counted_at, NEW.counted, NEW.missing, NEW.damaged, NEW.extra, NEW.count_note)
         IS DISTINCT FROM (OLD.counted_by, OLD.counted_at, OLD.counted, OLD.missing, OLD.damaged, OLD.extra, OLD.count_note) THEN
    RAISE EXCEPTION 'print batch %: the count is settled', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.status <> OLD.status THEN
    IF (OLD.status, NEW.status) NOT IN (('generated','downloaded'), ('downloaded','printed'), ('printed','reconciled'),
        ('printed','discrepancy'), ('discrepancy','reconciled'), ('discrepancy','discrepancy'), ('reconciled','active'),
        ('generated','revoked'), ('downloaded','revoked'), ('printed','revoked'), ('discrepancy','revoked'),
        ('reconciled','revoked'), ('active','revoked'), ('revoked','destroyed')) THEN
      RAISE EXCEPTION 'print batch %: % -> % is not allowed', OLD.id, OLD.status, NEW.status USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.status = 'active' AND draw_status <> 'frozen' THEN
      RAISE EXCEPTION 'print batch %: only a frozen draw takes an active batch', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
    -- once two officials have authorised the draw on its active batch, that batch stays until the draw ends
    IF NEW.status = 'revoked' AND draw_status NOT IN ('frozen','voided') THEN
      RAISE EXCEPTION 'print batch %: the draw is authorised; raise a draw exception instead', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER print_batches_guard BEFORE INSERT OR UPDATE OR DELETE ON draws.print_batches
  FOR EACH ROW EXECUTE FUNCTION draws.guard_print_batch();

-- every download and step of a batch
CREATE TABLE draws.print_batch_events (
  id        uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  batch_id  uuid NOT NULL REFERENCES draws.print_batches (id),
  action    text NOT NULL CHECK (action IN ('generated','downloaded','printed','counted','approved','revoke_requested',
                                            'revoked','destruction_recorded','destroyed')),
  actor     text NOT NULL,
  details   jsonb NOT NULL DEFAULT '{}'::jsonb,
  at        timestamptz NOT NULL
);
CREATE INDEX print_batch_events_batch_idx ON draws.print_batch_events (batch_id, at);
CREATE TRIGGER print_batch_events_append_only BEFORE UPDATE OR DELETE ON draws.print_batch_events
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- ---------------------------------------------------------------------------------------------------------------
-- 5. The physical draw session: the room, the drum and the batch in it, then the ceremony itself.
CREATE TABLE draws.physical_sessions (
  id             uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_id        uuid NOT NULL REFERENCES draws.draws (id),
  batch_id       uuid NOT NULL REFERENCES draws.print_batches (id),
  location       text NOT NULL CHECK (length(location) BETWEEN 1 AND 200),
  drum_ref       text NOT NULL CHECK (length(drum_ref) BETWEEN 1 AND 100),
  slips_in_drum  integer NOT NULL CHECK (slips_in_drum >= 1),
  prep_note      text CHECK (length(prep_note) BETWEEN 1 AND 1000),
  prepared_by    text NOT NULL,
  prepared_at    timestamptz NOT NULL,
  witnessed_by   text,
  witnessed_at   timestamptz,
  status         text NOT NULL DEFAULT 'preparing'
                   CHECK (status IN ('preparing','ready','live','paused','on_hold','completed','cancelled')),
  started_at     timestamptz,
  completed_at   timestamptz,
  updated_at     timestamptz NOT NULL,
  CONSTRAINT physical_sessions_witness CHECK (status IN ('preparing','cancelled')
    OR (witnessed_by IS NOT NULL AND witnessed_at IS NOT NULL AND witnessed_by <> prepared_by)),
  CONSTRAINT physical_sessions_started CHECK (status IN ('preparing','ready','cancelled') OR started_at IS NOT NULL),
  CONSTRAINT physical_sessions_completed CHECK (status <> 'completed' OR completed_at IS NOT NULL)
);
CREATE UNIQUE INDEX physical_sessions_one_per_draw ON draws.physical_sessions (draw_id) WHERE status <> 'cancelled';

-- +goose StatementBegin
CREATE FUNCTION draws.guard_physical_session() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  d record;
  b record;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'physical session %: sessions are never deleted', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT status, selection_method INTO d FROM draws.draws WHERE id = NEW.draw_id;
  IF TG_OP = 'INSERT' THEN
    SELECT status, draw_id INTO b FROM draws.print_batches WHERE id = NEW.batch_id;
    IF d.selection_method <> 'physical' OR d.status <> 'frozen' OR b.status <> 'active' OR b.draw_id <> NEW.draw_id
       OR NEW.status <> 'preparing' THEN
      RAISE EXCEPTION 'physical session: only a frozen physical draw with an active batch is prepared' USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.draw_id, NEW.batch_id, NEW.location, NEW.drum_ref, NEW.slips_in_drum, NEW.prep_note, NEW.prepared_by, NEW.prepared_at)
     IS DISTINCT FROM (OLD.draw_id, OLD.batch_id, OLD.location, OLD.drum_ref, OLD.slips_in_drum, OLD.prep_note, OLD.prepared_by, OLD.prepared_at)
     OR (OLD.witnessed_at IS NOT NULL AND (NEW.witnessed_by, NEW.witnessed_at) IS DISTINCT FROM (OLD.witnessed_by, OLD.witnessed_at))
     OR (OLD.started_at IS NOT NULL AND NEW.started_at IS DISTINCT FROM OLD.started_at)
     OR OLD.status IN ('completed','cancelled') THEN
    RAISE EXCEPTION 'physical session %: a recorded fact cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.status <> OLD.status THEN
    IF (OLD.status, NEW.status) NOT IN (('preparing','ready'), ('ready','live'), ('live','paused'), ('paused','live'),
        ('live','on_hold'), ('paused','on_hold'), ('on_hold','paused'), ('live','completed'),
        ('preparing','cancelled'), ('ready','cancelled'), ('live','cancelled'), ('paused','cancelled'), ('on_hold','cancelled')) THEN
      RAISE EXCEPTION 'physical session %: % -> % is not allowed', OLD.id, OLD.status, NEW.status USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.status = 'live' AND d.status <> 'signed' THEN
      RAISE EXCEPTION 'physical session %: the draw is not authorised by two officials', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.status = 'completed' AND EXISTS (SELECT 1 FROM draws.physical_selections s WHERE s.session_id = OLD.id AND s.status = 'pending') THEN
      RAISE EXCEPTION 'physical session %: a selection awaits confirmation', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
    IF OLD.status = 'on_hold' AND EXISTS (SELECT 1 FROM draws.draw_exceptions x WHERE x.session_id = OLD.id AND x.status = 'open') THEN
      RAISE EXCEPTION 'physical session %: an exception is still open', OLD.id USING ERRCODE = 'restrict_violation';
    END IF;
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TABLE draws.physical_session_events (
  id          uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  session_id  uuid NOT NULL REFERENCES draws.physical_sessions (id),
  action      text NOT NULL CHECK (action IN ('prepared','witnessed','started','paused','resumed','held','released','completed','cancelled')),
  actor       text NOT NULL,
  reason      text CHECK (length(reason) BETWEEN 1 AND 1000),
  at          timestamptz NOT NULL
);
CREATE INDEX physical_session_events_session_idx ON draws.physical_session_events (session_id, at);
CREATE TRIGGER physical_session_events_append_only BEFORE UPDATE OR DELETE ON draws.physical_session_events
  FOR EACH ROW EXECUTE FUNCTION platform.forbid_mutation();

-- ---------------------------------------------------------------------------------------------------------------
-- 6. Selections: each slip drawn. One official records the number the presenter announced; a different official
-- re-enters it to confirm. A slip of a player who already won in this draw is set aside (one prize per player per draw,
-- owner 2026-10-24) and confirmed the same way. Invalid numbers never become rows: they are refused and audited.
CREATE TABLE draws.physical_selections (
  id               uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_id          uuid NOT NULL REFERENCES draws.draws (id),
  session_id       uuid NOT NULL REFERENCES draws.physical_sessions (id),
  seq              integer NOT NULL CHECK (seq >= 1),
  entry_id         uuid NOT NULL,
  entry_no         integer NOT NULL CHECK (entry_no >= 1),
  outcome          text NOT NULL CHECK (outcome IN ('winner','set_aside')),
  prize_rank       integer CHECK (prize_rank >= 1),
  amount_kes       bigint CHECK (amount_kes > 0),
  status           text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','confirmed','rejected')),
  recorded_by      text NOT NULL,
  recorded_at      timestamptz NOT NULL,
  idempotency_key  text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
  confirmed_by     text,
  confirmed_at     timestamptz,
  rejected_by      text,
  rejected_at      timestamptz,
  reject_reason    text CHECK (length(reject_reason) BETWEEN 1 AND 1000),
  CONSTRAINT physical_selections_entry_fk FOREIGN KEY (entry_id, draw_id) REFERENCES draws.draw_entries (id, draw_id),
  CONSTRAINT physical_selections_seq_key UNIQUE (draw_id, seq),
  CONSTRAINT physical_selections_key_key UNIQUE (draw_id, idempotency_key),
  CONSTRAINT physical_selections_prize CHECK ((outcome = 'winner') = (prize_rank IS NOT NULL AND amount_kes IS NOT NULL)),
  CONSTRAINT physical_selections_confirmed CHECK (status <> 'confirmed'
    OR (confirmed_by IS NOT NULL AND confirmed_at IS NOT NULL AND confirmed_by <> recorded_by)),
  CONSTRAINT physical_selections_rejected CHECK (status <> 'rejected'
    OR (rejected_by IS NOT NULL AND rejected_at IS NOT NULL AND reject_reason IS NOT NULL))
);
-- an entry is drawn at most once; a rank is held by one selection; one selection awaits confirmation at a time
CREATE UNIQUE INDEX physical_selections_entry_once ON draws.physical_selections (draw_id, entry_id) WHERE status <> 'rejected';
CREATE UNIQUE INDEX physical_selections_rank_once ON draws.physical_selections (draw_id, prize_rank) WHERE status <> 'rejected' AND prize_rank IS NOT NULL;
CREATE UNIQUE INDEX physical_selections_one_pending ON draws.physical_selections (draw_id) WHERE status = 'pending';

-- +goose StatementBegin
CREATE FUNCTION draws.guard_physical_selection() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  d record;
  s record;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'physical selection %: selections are never deleted', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT status, selection_method INTO d FROM draws.draws WHERE id = NEW.draw_id;
  SELECT status, draw_id INTO s FROM draws.physical_sessions WHERE id = NEW.session_id;
  IF TG_OP = 'INSERT' THEN
    IF d.selection_method <> 'physical' OR d.status <> 'signed' OR s.draw_id <> NEW.draw_id OR s.status <> 'live'
       OR NEW.status <> 'pending' THEN
      RAISE EXCEPTION 'physical selection: the draw is not live' USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF OLD.status <> 'pending' OR NEW.status = 'pending'
     OR (NEW.draw_id, NEW.session_id, NEW.seq, NEW.entry_id, NEW.entry_no, NEW.outcome, NEW.prize_rank, NEW.amount_kes,
         NEW.recorded_by, NEW.recorded_at, NEW.idempotency_key)
        IS DISTINCT FROM (OLD.draw_id, OLD.session_id, OLD.seq, OLD.entry_id, OLD.entry_no, OLD.outcome, OLD.prize_rank, OLD.amount_kes,
         OLD.recorded_by, OLD.recorded_at, OLD.idempotency_key) THEN
    RAISE EXCEPTION 'physical selection %: only a pending selection is confirmed or rejected, once', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.status = 'confirmed' AND (d.status <> 'signed' OR s.status <> 'live') THEN
    RAISE EXCEPTION 'physical selection %: the draw is paused or on hold', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER physical_selections_guard BEFORE INSERT OR UPDATE OR DELETE ON draws.physical_selections
  FOR EACH ROW EXECUTE FUNCTION draws.guard_physical_selection();

-- ---------------------------------------------------------------------------------------------------------------
-- 7. Draw exceptions: anything that is not a clean draw of a valid slip. Raising one holds the session; a different
-- official resolves it with one of the documented outcomes.
CREATE TABLE draws.draw_exceptions (
  id               uuid PRIMARY KEY DEFAULT platform.uuid_v7(),
  draw_id          uuid NOT NULL REFERENCES draws.draws (id),
  session_id       uuid NOT NULL REFERENCES draws.physical_sessions (id),
  selection_id     uuid REFERENCES draws.physical_selections (id),
  kind             text NOT NULL CHECK (kind IN ('illegible','damaged','no_matching_entry','other_draw','already_selected',
                                                  'ineligible','duplicate_slip','tampered','misprinted','other')),
  announced_no     text CHECK (announced_no ~ '^[0-9]{1,12}$'),
  description      text NOT NULL CHECK (length(description) BETWEEN 1 AND 2000),
  witnesses        text NOT NULL CHECK (length(witnesses) BETWEEN 1 AND 500),
  evidence         text CHECK (length(evidence) BETWEEN 1 AND 1000),
  reported_by      text NOT NULL,
  reported_at      timestamptz NOT NULL,
  status           text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved')),
  resolution       text CHECK (resolution IN ('selection_accepted','selection_invalidated','procedure_repeated','draw_held','draw_cancelled')),
  resolution_note  text CHECK (length(resolution_note) BETWEEN 1 AND 2000),
  resolved_by      text,
  resolved_at      timestamptz,
  CONSTRAINT draw_exceptions_resolved CHECK ((status = 'resolved') = (resolution IS NOT NULL AND resolution_note IS NOT NULL
    AND resolved_by IS NOT NULL AND resolved_at IS NOT NULL)),
  CONSTRAINT draw_exceptions_two_people CHECK (resolved_by IS NULL OR resolved_by <> reported_by),
  CONSTRAINT draw_exceptions_selection_outcome CHECK (resolution NOT IN ('selection_accepted','selection_invalidated') OR selection_id IS NOT NULL)
);
CREATE INDEX draw_exceptions_draw_idx ON draws.draw_exceptions (draw_id, reported_at);
-- +goose StatementBegin
CREATE FUNCTION draws.guard_draw_exception() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' OR OLD.status <> 'open' OR NEW.status <> 'resolved'
     OR (NEW.draw_id, NEW.session_id, NEW.selection_id, NEW.kind, NEW.announced_no, NEW.description, NEW.witnesses, NEW.evidence,
         NEW.reported_by, NEW.reported_at)
        IS DISTINCT FROM (OLD.draw_id, OLD.session_id, OLD.selection_id, OLD.kind, OLD.announced_no, OLD.description, OLD.witnesses,
         OLD.evidence, OLD.reported_by, OLD.reported_at) THEN
    RAISE EXCEPTION 'draw exception %: it is resolved once and never changed', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER draw_exceptions_guard BEFORE UPDATE OR DELETE ON draws.draw_exceptions
  FOR EACH ROW EXECUTE FUNCTION draws.guard_draw_exception();

-- the session guard reads selections and exceptions, so it is created after them
CREATE TRIGGER physical_sessions_guard BEFORE INSERT OR UPDATE OR DELETE ON draws.physical_sessions
  FOR EACH ROW EXECUTE FUNCTION draws.guard_physical_session();

-- ---------------------------------------------------------------------------------------------------------------
-- 8. Staff: draw officials run physical draws; auditors read draw evidence and change nothing. Neither is implied by
-- another role, admin included.
ALTER TABLE staff.members DROP CONSTRAINT IF EXISTS members_roles_check;
ALTER TABLE staff.members ADD CONSTRAINT members_roles_check
  CHECK (roles <@ ARRAY['admin','staff','jackpot_manager','draw_official','auditor']::text[]);

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT ON draws.method_rules, draws.manifests, draws.manifest_checks, draws.print_batch_events,
    draws.physical_session_events TO app_api, app_worker;
  GRANT SELECT, INSERT, UPDATE ON draws.entry_counters, draws.print_batches, draws.physical_sessions,
    draws.physical_selections, draws.draw_exceptions TO app_api, app_worker;
  GRANT SELECT ON draws.method_rules, draws.entry_counters, draws.manifests, draws.manifest_checks, draws.print_batches,
    draws.print_batch_events, draws.physical_sessions, draws.physical_session_events, draws.physical_selections,
    draws.draw_exceptions TO app_readonly;
  ALTER TABLE draws.method_rules OWNER TO app_migrator;
  ALTER TABLE draws.entry_counters OWNER TO app_migrator;
  ALTER TABLE draws.manifests OWNER TO app_migrator;
  ALTER TABLE draws.manifest_checks OWNER TO app_migrator;
  ALTER TABLE draws.print_batches OWNER TO app_migrator;
  ALTER TABLE draws.print_batch_events OWNER TO app_migrator;
  ALTER TABLE draws.physical_sessions OWNER TO app_migrator;
  ALTER TABLE draws.physical_session_events OWNER TO app_migrator;
  ALTER TABLE draws.physical_selections OWNER TO app_migrator;
  ALTER TABLE draws.draw_exceptions OWNER TO app_migrator;
  ALTER FUNCTION draws.guard_entry_counter() OWNER TO app_migrator;
  ALTER FUNCTION draws.guard_print_batch() OWNER TO app_migrator;
  ALTER FUNCTION draws.guard_physical_session() OWNER TO app_migrator;
  ALTER FUNCTION draws.guard_physical_selection() OWNER TO app_migrator;
  ALTER FUNCTION draws.guard_draw_exception() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
-- Refuses while any physical draw exists: those records are evidence and are not thrown away by a rollback.
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM draws.draws WHERE selection_method = 'physical') THEN
    RAISE EXCEPTION 'physical draws exist: 00074 cannot be rolled back without losing draw evidence';
  END IF;
END $$;
-- +goose StatementEnd
UPDATE staff.members SET roles = array_remove(array_remove(roles, 'draw_official'), 'auditor');
ALTER TABLE staff.members DROP CONSTRAINT members_roles_check;
ALTER TABLE staff.members ADD CONSTRAINT members_roles_check CHECK (roles <@ ARRAY['admin','staff','jackpot_manager']::text[]);
DROP TRIGGER physical_sessions_guard ON draws.physical_sessions;
DROP TABLE draws.draw_exceptions;
DROP TABLE draws.physical_selections;
DROP TABLE draws.physical_session_events;
DROP TABLE draws.physical_sessions;
DROP TABLE draws.print_batch_events;
DROP TABLE draws.print_batches;
DROP TABLE draws.manifest_checks;
DROP TABLE draws.manifests;
DROP FUNCTION draws.guard_draw_exception();
DROP FUNCTION draws.guard_physical_selection();
DROP FUNCTION draws.guard_physical_session();
DROP FUNCTION draws.guard_print_batch();
ALTER TABLE draws.draw_entries DROP CONSTRAINT draw_entries_id_draw_key;
DROP INDEX tickets.ticket_draws_entry_no_key;
ALTER TABLE tickets.ticket_draws DROP COLUMN entry_no;
DROP TABLE draws.entry_counters;
DROP FUNCTION draws.guard_entry_counter();
ALTER TABLE draws.draws
  DROP CONSTRAINT draws_physical_has_no_seed,
  DROP CONSTRAINT draws_conducted_has_proof,
  DROP CONSTRAINT draws_frozen_is_fixed,
  ADD CONSTRAINT draws_frozen_is_fixed CHECK (status IN ('open','voided')
    OR (entry_list_hash IS NOT NULL AND seed_commit IS NOT NULL AND beacon_round IS NOT NULL AND frozen_at IS NOT NULL)),
  ADD CONSTRAINT draws_conducted_has_proof CHECK (status NOT IN ('conducted','approved','paid')
    OR (beacon_value IS NOT NULL AND revealed_seed IS NOT NULL AND certificate_json IS NOT NULL AND certificate_hash IS NOT NULL));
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
ALTER TABLE draws.draws DROP COLUMN selection_method;
DROP TABLE draws.method_rules;

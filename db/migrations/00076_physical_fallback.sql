-- +goose Up
-- A physical draw's digital fallback (ADR 0061). At its freeze a physical draw now also commits a sealed seed and a
-- drand round 24 hours ahead, exactly as a digital draw does, so that if its ceremony cannot go ahead two officials can
-- have the server pick the winners from the frozen manifest instead. Nobody knows the seed or the round's randomness
-- when they decide. The decision is possible only while the draw is frozen (not authorised, no slip drawn) and before
-- the round; once taken it is permanent and shown everywhere the draw is.

-- 1. The fallback's record on the draw.
ALTER TABLE draws.draws
  ADD COLUMN fallback_at     timestamptz,
  ADD COLUMN fallback_reason text CHECK (fallback_reason IS NULL OR length(fallback_reason) BETWEEN 1 AND 500),
  ADD CONSTRAINT draws_fallback_is_physical CHECK (fallback_at IS NULL OR selection_method = 'physical'),
  ADD CONSTRAINT draws_fallback_has_reason CHECK ((fallback_at IS NULL) = (fallback_reason IS NULL));

-- 2. What each state carries. A physical draw frozen before this change has no seed and can never fall back; one
-- frozen after has its seed sealed (seed_enc), committed (seed_commit) and its round fixed, all three or none. The
-- seed is revealed and the beacon recorded only for a draw that fell back.
ALTER TABLE draws.draws
  DROP CONSTRAINT draws_physical_has_no_seed,
  ADD CONSTRAINT draws_physical_seed CHECK (selection_method = 'drand'
    OR ((seed_enc IS NULL) = (seed_commit IS NULL) AND (seed_commit IS NULL) = (beacon_round IS NULL)
        AND (fallback_at IS NULL OR seed_commit IS NOT NULL)
        AND (fallback_at IS NOT NULL OR (beacon_value IS NULL AND revealed_seed IS NULL)))),
  DROP CONSTRAINT draws_conducted_has_proof,
  ADD CONSTRAINT draws_conducted_has_proof CHECK (status NOT IN ('conducted','approved','paid')
    OR (certificate_json IS NOT NULL AND certificate_hash IS NOT NULL
        AND ((selection_method = 'physical' AND fallback_at IS NULL) OR (beacon_value IS NOT NULL AND revealed_seed IS NOT NULL))));

-- 3. A fallback is two officials' step like any other.
ALTER TABLE draws.draw_signoffs
  DROP CONSTRAINT draw_signoffs_step_check,
  ADD CONSTRAINT draw_signoffs_step_check CHECK (step IN ('sign','approve','void','fallback'));

-- 4. The fallback is set once, only as a frozen draw becomes signed, and never changes or goes away.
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
     OR NEW.entry_list_hash IS DISTINCT FROM OLD.entry_list_hash OR NEW.beacon_round IS DISTINCT FROM OLD.beacon_round
     OR NEW.seed_commit IS DISTINCT FROM OLD.seed_commit) THEN
    RAISE EXCEPTION 'draw %: a fixed draw cannot change', OLD.id USING ERRCODE = 'restrict_violation';
  END IF;
  IF (NEW.fallback_at, NEW.fallback_reason) IS DISTINCT FROM (OLD.fallback_at, OLD.fallback_reason)
     AND NOT (OLD.fallback_at IS NULL AND OLD.status = 'frozen' AND NEW.status = 'signed' AND NEW.seed_commit IS NOT NULL) THEN
    RAISE EXCEPTION 'draw %: a fallback is set once, as a frozen physical draw is signed', OLD.id USING ERRCODE = 'restrict_violation';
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

-- +goose Down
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
ALTER TABLE draws.draw_signoffs
  DROP CONSTRAINT draw_signoffs_step_check,
  ADD CONSTRAINT draw_signoffs_step_check CHECK (step IN ('sign','approve','void'));
ALTER TABLE draws.draws
  DROP CONSTRAINT draws_conducted_has_proof,
  ADD CONSTRAINT draws_conducted_has_proof CHECK (status NOT IN ('conducted','approved','paid')
    OR (certificate_json IS NOT NULL AND certificate_hash IS NOT NULL
        AND (selection_method = 'physical' OR (beacon_value IS NOT NULL AND revealed_seed IS NOT NULL)))),
  DROP CONSTRAINT draws_physical_seed,
  ADD CONSTRAINT draws_physical_has_no_seed CHECK (selection_method = 'drand'
    OR (seed_enc IS NULL AND seed_commit IS NULL AND beacon_round IS NULL AND beacon_value IS NULL AND revealed_seed IS NULL)),
  DROP CONSTRAINT draws_fallback_has_reason,
  DROP CONSTRAINT draws_fallback_is_physical,
  DROP COLUMN fallback_reason,
  DROP COLUMN fallback_at;

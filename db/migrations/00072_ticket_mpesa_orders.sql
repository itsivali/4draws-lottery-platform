-- +goose Up
-- Buying tickets with M-Pesa in one step (ADR 0057). A player whose wallet is short asks for tickets and pays the
-- difference by an M-Pesa prompt. The order records which tickets the top-up is for. When Safaricom confirms the payment,
-- the deposit is credited and, in the same transaction, the tickets are bought from the wallet, so the player sees a top-up
-- line, a ticket line and their ticket numbers together. If the tickets cannot be bought at that moment (a limit, a draw
-- closing, the payment confirmed too late), the money stays in the wallet and the order says why.
CREATE TABLE tickets.mpesa_orders (
  payment_id   uuid PRIMARY KEY REFERENCES payments.payments (id),
  user_id      uuid NOT NULL REFERENCES identity.users (id),
  quantity     smallint NOT NULL CHECK (quantity BETWEEN 1 AND 100),
  unit_price_kes bigint NOT NULL CHECK (unit_price_kes > 0),
  created_at   timestamptz NOT NULL,
  -- waiting: the payment is not credited yet; bought: the tickets were issued; not_bought: the payment was credited
  -- but the tickets could not be bought (reason says why), so the money stayed in the wallet
  status       text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','bought','not_bought')),
  reason       text CHECK (reason IS NULL OR length(reason) BETWEEN 1 AND 64),
  purchase_id  uuid REFERENCES tickets.purchases (id),
  settled_at   timestamptz,
  CONSTRAINT mpesa_orders_outcome CHECK (
    (status = 'waiting' AND purchase_id IS NULL AND reason IS NULL AND settled_at IS NULL) OR
    (status = 'bought' AND purchase_id IS NOT NULL AND reason IS NULL AND settled_at IS NOT NULL) OR
    (status = 'not_bought' AND purchase_id IS NULL AND reason IS NOT NULL AND settled_at IS NOT NULL))
);
CREATE INDEX mpesa_orders_user_idx ON tickets.mpesa_orders (user_id, created_at DESC);

-- An order settles once: waiting -> bought or not_bought, never back, never deleted.
-- +goose StatementBegin
CREATE FUNCTION tickets.guard_mpesa_order() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'tickets: an M-Pesa ticket order is never deleted' USING ERRCODE = 'check_violation';
  END IF;
  IF OLD.status <> 'waiting' OR NEW.payment_id <> OLD.payment_id OR NEW.user_id <> OLD.user_id
     OR NEW.quantity <> OLD.quantity OR NEW.unit_price_kes <> OLD.unit_price_kes OR NEW.created_at <> OLD.created_at THEN
    RAISE EXCEPTION 'tickets: an M-Pesa ticket order settles once' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER mpesa_orders_guard BEFORE UPDATE OR DELETE ON tickets.mpesa_orders
  FOR EACH ROW EXECUTE FUNCTION tickets.guard_mpesa_order();

-- +goose StatementBegin
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('app_migrator','app_api','app_worker','app_readonly')) < 4
     OR NOT pg_has_role(current_user, 'app_migrator', 'SET') THEN
    RAISE WARNING 'application roles unavailable: skipping grants (SINGLE-ROLE MODE)';
    RETURN;
  END IF;
  GRANT SELECT, INSERT, UPDATE ON tickets.mpesa_orders TO app_api, app_worker;
  GRANT SELECT ON tickets.mpesa_orders TO app_readonly;
  ALTER TABLE tickets.mpesa_orders OWNER TO app_migrator;
  ALTER FUNCTION tickets.guard_mpesa_order() OWNER TO app_migrator;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS tickets.mpesa_orders;
DROP FUNCTION IF EXISTS tickets.guard_mpesa_order();

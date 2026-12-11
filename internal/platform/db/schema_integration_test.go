//go:build integration

package db_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/db"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
)

const (
	codeCheckViolation   = "23514"
	codeUniqueViolation  = "23505"
	codeRestrict         = "23001"
	codeInsufficientPriv = "42501"
)

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func sqlState(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func connect(t *testing.T) (context.Context, *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testpg.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	return ctx, conn
}

func mustExec(t *testing.T, ctx context.Context, q execer, sql string, args ...any) {
	t.Helper()
	if _, err := q.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func wantState(t *testing.T, err error, want string) {
	t.Helper()
	if got := sqlState(err); got != want {
		t.Fatalf("SQLSTATE = %q (err %v), want %q", got, err, want)
	}
}

func newUser(t *testing.T, ctx context.Context, c *pgx.Conn, msisdn string) string {
	t.Helper()
	var id string
	if err := c.QueryRow(ctx,
		`INSERT INTO identity.users (msisdn) VALUES ($1) RETURNING id::text`, msisdn).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func accountID(t *testing.T, ctx context.Context, c *pgx.Conn, code string) string {
	t.Helper()
	var id string
	if err := c.QueryRow(ctx, `SELECT id::text FROM ledger.ledger_accounts WHERE code = $1`, code).Scan(&id); err != nil {
		t.Fatalf("account %s: %v", code, err)
	}
	return id
}

func newJournal(t *testing.T, ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ref string) string {
	t.Helper()
	var id string
	if err := q.QueryRow(ctx,
		`INSERT INTO ledger.ledger_journals (kind, reference_type, reference_id) VALUES ('test','test',$1::uuid) RETURNING id::text`,
		ref).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

const randomUUID = "00000000-0000-7000-8000-000000000001"

func TestLedger_UnbalancedJournalIsRejectedAtCommit(t *testing.T) {
	ctx, c := connect(t)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	j := newJournal(t, ctx, tx, randomUUID)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',100)`,
		j, accountID(t, ctx, c, "MPESA_CLEARING"))
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',99)`,
		j, accountID(t, ctx, c, "WALLET_LIABILITY"))
	wantState(t, tx.Commit(ctx), codeCheckViolation)
}

func TestLedger_BalancedJournalCommits(t *testing.T) {
	ctx, c := connect(t)
	tx, _ := c.Begin(ctx)
	j := newJournal(t, ctx, tx, randomUUID)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',100)`,
		j, accountID(t, ctx, c, "MPESA_CLEARING"))
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',100)`,
		j, accountID(t, ctx, c, "WALLET_LIABILITY"))
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("balanced journal rejected: %v", err)
	}
}

func TestLedger_JournalWithoutEntriesIsRejectedAtCommit(t *testing.T) {
	ctx, c := connect(t)
	tx, _ := c.Begin(ctx)
	newJournal(t, ctx, tx, randomUUID)
	wantState(t, tx.Commit(ctx), codeCheckViolation)
}

func postBalanced(t *testing.T, ctx context.Context, c *pgx.Conn, ref string, kes int64) error {
	t.Helper()
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	j := newJournal(t, ctx, tx, ref)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',$3)`, j, accountID(t, ctx, c, "MPESA_CLEARING"), kes)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',$3)`, j, accountID(t, ctx, c, "WALLET_LIABILITY"), kes)
	return tx.Commit(ctx)
}

func TestLedger_PostingTheSameEventTwiceIsRejected(t *testing.T) {
	ctx, c := connect(t)
	if err := postBalanced(t, ctx, c, randomUUID, 10); err != nil {
		t.Fatal(err)
	}
	tx, _ := c.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err := tx.Exec(ctx, `INSERT INTO ledger.ledger_journals (kind, reference_type, reference_id) VALUES ('test','test',$1::uuid)`, randomUUID)
	wantState(t, err, codeUniqueViolation)
}

func TestLedger_EntryAmountMustBePositive(t *testing.T) {
	ctx, c := connect(t)
	tx, _ := c.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	j := newJournal(t, ctx, tx, randomUUID)
	_, err := tx.Exec(ctx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',0)`,
		j, accountID(t, ctx, c, "MPESA_CLEARING"))
	wantState(t, err, codeCheckViolation)
}

func TestAppendOnly_AppRolesCannotUpdateOrDeleteHistory(t *testing.T) {
	ctx, c := connect(t)
	uid := newUser(t, ctx, c, "254712345678")
	mustExec(t, ctx, c, `INSERT INTO audit.audit_log (actor_type, action, entity_type) VALUES ('system','x','y')`)
	tx, _ := c.Begin(ctx)
	j := newJournal(t, ctx, tx, randomUUID)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',5)`, j, accountID(t, ctx, c, "MPESA_CLEARING"))
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',5)`, j, accountID(t, ctx, c, "WALLET_LIABILITY"))
	mustExec(t, ctx, tx, `INSERT INTO wallet.wallets (user_id, balance_kes) VALUES ($1,5)`, uid)
	mustExec(t, ctx, tx, `INSERT INTO wallet.wallet_transactions (user_id, journal_id, kind, amount_kes) VALUES ($1,$2,'deposit',5)`, uid, j)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	stmts := []string{
		`UPDATE ledger.ledger_entries SET amount_kes = amount_kes + 1`,
		`DELETE FROM ledger.ledger_entries`,
		`UPDATE ledger.ledger_journals SET kind = 'x'`,
		`DELETE FROM ledger.ledger_journals`,
		`UPDATE wallet.wallet_transactions SET amount_kes = 9`,
		`DELETE FROM wallet.wallet_transactions`,
		`UPDATE audit.audit_log SET action = 'z'`,
		`DELETE FROM audit.audit_log`,
		`TRUNCATE audit.audit_log`,
	}
	for _, role := range []string{"app_api", "app_worker"} {
		for _, s := range stmts {
			mustExec(t, ctx, c, "SET ROLE "+role)
			_, err := c.Exec(ctx, s)
			mustExec(t, ctx, c, "RESET ROLE")
			if sqlState(err) != codeInsufficientPriv {
				t.Errorf("%s: %s -> %v, want permission denied", role, s, err)
			}
		}
	}
}

func TestAppendOnly_OwnerAndSuperuserAreBlockedByTriggers(t *testing.T) {
	ctx, c := connect(t) // connected as the bootstrap superuser: grants do not apply, triggers still must
	mustExec(t, ctx, c, `INSERT INTO audit.audit_log (actor_type, action, entity_type) VALUES ('system','x','y')`)
	mustExec(t, ctx, c, `INSERT INTO audit.audit_chain (seq, audit_id, mac, sealed_at) SELECT 1, max(id), sha256('x'), now() FROM audit.audit_log`)
	for _, s := range []string{
		`UPDATE audit.audit_log SET action = 'z'`,
		`DELETE FROM audit.audit_log`,
		// with the chain that seals it (ADR 0048): the log alone is refused by the chain's foreign key first
		`TRUNCATE audit.audit_log, audit.audit_chain`,
		`UPDATE audit.audit_chain SET mac = mac`,
		`DELETE FROM audit.audit_chain`,
		`TRUNCATE audit.audit_chain`,
	} {
		_, err := c.Exec(ctx, s)
		if sqlState(err) != codeRestrict {
			t.Errorf("%s -> %v, want restrict_violation", s, err)
		}
	}
}

func TestWallet_NegativeBalanceIsRejected(t *testing.T) {
	ctx, c := connect(t)
	uid := newUser(t, ctx, c, "254712345678")
	_, err := c.Exec(ctx, `INSERT INTO wallet.wallets (user_id, balance_kes) VALUES ($1,-1)`, uid)
	wantState(t, err, codeCheckViolation)
}

func TestWallet_BalanceMustEqualSumOfTransactionsAtCommit(t *testing.T) {
	ctx, c := connect(t)
	uid := newUser(t, ctx, c, "254712345678")
	post := func(balance, amount int64) error {
		tx, _ := c.Begin(ctx)
		defer func() { _ = tx.Rollback(ctx) }()
		j := newJournal(t, ctx, tx, randomUUID)
		mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',$3)`, j, accountID(t, ctx, c, "MPESA_CLEARING"), amount)
		mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',$3)`, j, accountID(t, ctx, c, "WALLET_LIABILITY"), amount)
		mustExec(t, ctx, tx, `INSERT INTO wallet.wallets (user_id, balance_kes) VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET balance_kes = EXCLUDED.balance_kes`, uid, balance)
		mustExec(t, ctx, tx, `INSERT INTO wallet.wallet_transactions (user_id, journal_id, kind, amount_kes) VALUES ($1,$2,'deposit',$3)`, uid, j, amount)
		return tx.Commit(ctx)
	}
	wantState(t, post(150, 100), codeCheckViolation) // cached balance drifted from the transactions
	if err := post(100, 100); err != nil {
		t.Fatalf("consistent wallet rejected: %v", err)
	}
}

func newPurchase(t *testing.T, ctx context.Context, c *pgx.Conn, uid string) string {
	t.Helper()
	var id string
	if err := c.QueryRow(ctx, `INSERT INTO tickets.purchases (user_id, idempotency_key, quantity, unit_price_kes, total_kes, config_id, created_at)
		VALUES ($1, gen_random_uuid()::text, 1, 50, 50, (SELECT id FROM tickets.ticket_configs WHERE version = 1), now()) RETURNING id::text`, uid).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTickets_NumbersAreUniqueWellFormedAndNeverChange(t *testing.T) {
	ctx, c := connect(t)
	uid := newUser(t, ctx, c, "254712345678")
	purchase := newPurchase(t, ctx, c, uid)
	ins := func(number string, price int64) (string, error) {
		var id string
		err := c.QueryRow(ctx, `INSERT INTO tickets.tickets (ticket_number, user_id, purchase_id, config_id, price_kes, purchase_date, created_at)
			VALUES ($1, $2, $3, (SELECT id FROM tickets.ticket_configs WHERE version = 1), $4, '2026-12-04', now()) RETURNING id::text`,
			number, uid, purchase, price).Scan(&id)
		return id, err
	}
	id, err := ins("4D7K-M2QX-9H3A", 50)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ins("4D7K-M2QX-9H3A", 50)
	wantState(t, err, codeUniqueViolation)
	for _, bad := range []string{"4d7k-m2qx-9h3a", "4D7K-M2QX-9H3U", "4D7KM2QX9H3A", "0000-0000-001"} {
		_, err = ins(bad, 50)
		wantState(t, err, codeCheckViolation)
	}
	_, err = ins("8PRT-Z5WN-0C1E", 0)
	wantState(t, err, codeCheckViolation)
	// an issued ticket keeps its number, owner and price; it may only be refunded, with who, when and why
	_, err = c.Exec(ctx, `UPDATE tickets.tickets SET ticket_number = '8PRT-Z5WN-0C1E' WHERE id = $1`, id)
	wantState(t, err, "23001") // restrict_violation, raised by the trigger
	_, err = c.Exec(ctx, `UPDATE tickets.tickets SET status = 'refunded' WHERE id = $1`, id)
	wantState(t, err, codeCheckViolation)
	mustExec(t, ctx, c, `UPDATE tickets.tickets SET status = 'refunded', refunded_at = now(), refunded_by = 'staff:x', refund_reason = 'test' WHERE id = $1`, id)
	_, err = c.Exec(ctx, `UPDATE tickets.tickets SET status = 'paid', refunded_at = NULL, refunded_by = NULL, refund_reason = NULL WHERE id = $1`, id)
	wantState(t, err, "23001") // restrict_violation, raised by the trigger
	_, err = c.Exec(ctx, `DELETE FROM tickets.tickets WHERE id = $1`, id)
	if err == nil {
		t.Fatal("a ticket was deleted")
	}
}

func TestTicketConfigs_TheSplitIsThePriceAndVersionsOnlyStartFromNow(t *testing.T) {
	ctx, c := connect(t)
	ins := func(version int, daily int64, from string) error {
		_, err := c.Exec(ctx, `INSERT INTO tickets.ticket_configs (version, price_kes, daily_kes, weekly_kes, monthly_kes, quarterly_kes, operator_kes,
			max_per_purchase, max_per_day, effective_from, reason, created_by) VALUES ($1, 50, $2, 8, 6, 6, 20, 10, 50, `+from+`, 'test', 'test')`, version, daily)
		return err
	}
	// version 2 is the charity split (migration 00073)
	wantState(t, ins(3, 11, "now() + interval '1 day'"), codeCheckViolation) // 51 is not the price
	wantState(t, ins(3, 10, "now() - interval '1 day'"), codeCheckViolation) // in the past
	if err := ins(3, 10, "now() + interval '1 day'"); err != nil {
		t.Fatalf("a valid version refused: %v", err)
	}
	_, err := c.Exec(ctx, `UPDATE tickets.ticket_configs SET daily_kes = 9, operator_kes = 21 WHERE version = 3`)
	if err == nil {
		t.Fatal("a configuration version was edited")
	}
	_, err = c.Exec(ctx, `INSERT INTO draws.pool_rules (draw_type, version, payout_bps, company_bps, weights, effective_from, reason, created_by)
		VALUES ('daily', 2, 9000, 2000, ARRAY[1], now() + interval '1 day', 'x', 'x')`)
	wantState(t, err, codeCheckViolation) // more than 100%
}

func TestJackpotFunding_IsAlwaysManualAndAppendOnly(t *testing.T) {
	ctx, c := connect(t)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	j := newJournal(t, ctx, tx, randomUUID)
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'D',100)`, j, accountID(t, ctx, c, "JACKPOT_FUNDING"))
	mustExec(t, ctx, tx, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes) VALUES ($1,$2,'C',100)`, j, accountID(t, ctx, c, "PRIZE_POOL_DAILY"))
	ins := `INSERT INTO ledger.jackpot_fundings (pool, funding_type, amount_kes, source, funded_on, entry_method, recorded_by, recorded_by_name,
		idempotency_key, journal_id, created_at) VALUES ('daily', 'opening', 100, 'bank', '2026-12-04', $1, 'staff:x', 'X', 'k', $2, now())`
	_, err = tx.Exec(ctx, "SAVEPOINT s")
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, ins, "verified", j)
	wantState(t, err, codeCheckViolation)
	mustExec(t, ctx, tx, "ROLLBACK TO SAVEPOINT s")
	mustExec(t, ctx, tx, ins, "manual", j)
	_, err = tx.Exec(ctx, `UPDATE ledger.jackpot_fundings SET amount_kes = 1000 WHERE journal_id = $1`, j)
	if err == nil {
		t.Fatal("a funding entry was edited")
	}
}

func TestDraws_SecondSeedForTheSameDrawIsRejected(t *testing.T) {
	ctx, c := connect(t)
	var id string
	if err := c.QueryRow(ctx, `INSERT INTO draws.draws (draw_type, period_start, period_end) VALUES ('daily','2026-10-18','2026-10-18') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, c, `UPDATE draws.draws SET seed_enc = '\x01', seed_commit = repeat('a',64) WHERE id = $1`, id)
	_, err := c.Exec(ctx, `UPDATE draws.draws SET seed_enc = '\x02', seed_commit = repeat('b',64) WHERE id = $1`, id)
	if err == nil {
		t.Fatal("second seed accepted")
	}
}

func TestDraws_OneLiveDrawPerPeriodButVoidedOnesMayBeRerun(t *testing.T) {
	ctx, c := connect(t)
	ins := func() error {
		_, err := c.Exec(ctx, `INSERT INTO draws.draws (draw_type, period_start, period_end) VALUES ('daily','2026-10-18','2026-10-18')`)
		return err
	}
	if err := ins(); err != nil {
		t.Fatal(err)
	}
	wantState(t, ins(), codeUniqueViolation)
	mustExec(t, ctx, c, `UPDATE draws.draws SET status = 'voided', voided_reason = 'late sign-off'`)
	if err := ins(); err != nil {
		t.Fatalf("rerun after void: %v", err)
	}
}

func TestPayments_ReceiptAndCheckoutRequestAreUnique(t *testing.T) {
	ctx, c := connect(t)
	uid := newUser(t, ctx, c, "254712345678")
	ins := func(checkout, receipt string) error {
		_, err := c.Exec(ctx, `INSERT INTO payments.payments (user_id, channel, amount_requested_kes, checkout_request_id, mpesa_receipt, idempotency_key)
			VALUES ($1,'stk',100,$2,$3,gen_random_uuid()::text)`, uid, checkout, receipt)
		return err
	}
	if err := ins("ws_CO_1", "QWE123"); err != nil {
		t.Fatal(err)
	}
	wantState(t, ins("ws_CO_2", "QWE123"), codeUniqueViolation)
	wantState(t, ins("ws_CO_1", "RTY456"), codeUniqueViolation)
}

func TestIdempotencyKeys_ArePerPrincipal(t *testing.T) {
	ctx, c := connect(t)
	ins := func(principal, key string) error {
		_, err := c.Exec(ctx, `INSERT INTO platform.idempotency_keys (principal, key, request_hash, expires_at) VALUES ($1,$2,'\x00', now() + interval '1 day')`, principal, key)
		return err
	}
	if err := ins("user:a", "k1"); err != nil {
		t.Fatal(err)
	}
	if err := ins("user:b", "k1"); err != nil {
		t.Fatalf("same key for another principal must be allowed: %v", err)
	}
	wantState(t, ins("user:a", "k1"), codeUniqueViolation)
}

func TestKraOutbox_WorkerMayOnlyMarkExported(t *testing.T) {
	ctx, c := connect(t)
	mustExec(t, ctx, c, `INSERT INTO audit.kra_outbox (event_type, payload) VALUES ('stake','{}')`)
	asRole := func(role, sql string) error {
		mustExec(t, ctx, c, "SET ROLE "+role)
		defer mustExec(t, ctx, c, "RESET ROLE")
		_, err := c.Exec(ctx, sql)
		return err
	}
	if err := asRole("app_worker", `UPDATE audit.kra_outbox SET exported_at = now()`); err != nil {
		t.Fatalf("worker cannot mark exported: %v", err)
	}
	wantState(t, asRole("app_worker", `UPDATE audit.kra_outbox SET payload = '{"x":1}'`), codeInsufficientPriv)
	wantState(t, asRole("app_api", `UPDATE audit.kra_outbox SET exported_at = now()`), codeInsufficientPriv)
	wantState(t, asRole("app_worker", `DELETE FROM audit.kra_outbox`), codeInsufficientPriv)
}

func TestRoles_AppRolesCannotChangeSchema(t *testing.T) {
	ctx, c := connect(t)
	for _, role := range []string{"app_api", "app_worker", "app_readonly"} {
		for _, s := range []string{`CREATE TABLE wallet.evil (id int)`, `DROP TABLE wallet.wallets`, `ALTER TABLE wallet.wallets DROP COLUMN balance_kes`} {
			mustExec(t, ctx, c, "SET ROLE "+role)
			_, err := c.Exec(ctx, s)
			mustExec(t, ctx, c, "RESET ROLE")
			if sqlState(err) == "" {
				t.Errorf("%s: %q succeeded", role, s)
			}
		}
	}
}

func TestRoles_ReadonlyCannotWriteAnything(t *testing.T) {
	ctx, c := connect(t)
	mustExec(t, ctx, c, "SET ROLE app_readonly")
	_, err := c.Exec(ctx, `INSERT INTO identity.users (msisdn) VALUES ('254700000000')`)
	wantState(t, err, codeInsufficientPriv)
	var n int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM identity.users`).Scan(&n); err != nil {
		t.Fatalf("readonly cannot read: %v", err)
	}
}

func TestRoles_OnlyTheMigratorOwnsTables(t *testing.T) {
	ctx, c := connect(t)
	rows, err := c.Query(ctx, `SELECT schemaname || '.' || tablename, tableowner FROM pg_tables
		WHERE schemaname IN ('identity','kyc','rg','wallet','payments','ledger','tickets','game','draws','payouts','audit','platform')
		AND tableowner <> 'app_migrator'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var tbl, owner string
		_ = rows.Scan(&tbl, &owner)
		t.Errorf("%s is owned by %s, want app_migrator", tbl, owner)
	}
}

func TestSchema_MoneyIsIntegerAndTimeIsTimestamptz(t *testing.T) {
	ctx, c := connect(t)
	rows, err := c.Query(ctx, `SELECT table_schema||'.'||table_name||'.'||column_name, data_type FROM information_schema.columns
		WHERE table_schema IN ('identity','kyc','rg','wallet','payments','ledger','tickets','game','draws','payouts','audit','platform')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	kes := regexp.MustCompile(`_kes$`)
	for rows.Next() {
		var col, typ string
		_ = rows.Scan(&col, &typ)
		switch {
		case typ == "real" || typ == "double precision" || typ == "money":
			t.Errorf("%s is %s: floats and money are banned", col, typ)
		case typ == "timestamp without time zone":
			t.Errorf("%s is timestamp without time zone", col)
		case kes.MatchString(col) && typ != "bigint":
			t.Errorf("%s is %s, want bigint", col, typ)
		}
	}
}

func TestSchema_UUIDv7DefaultProducesVersion7(t *testing.T) {
	ctx, c := connect(t)
	var ver int
	if err := c.QueryRow(ctx, `SELECT (get_byte(uuid_send(platform.uuid_v7()), 6) >> 4)`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver != 7 {
		t.Fatalf("uuid version = %d, want 7", ver)
	}
}

func TestPostgresClock_IsStableInsideATransaction(t *testing.T) {
	ctx, c := connect(t)
	tx, _ := c.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	var cl clock.Postgres
	a, err := cl.Now(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) //nolint:forbidigo // proves now() does not advance inside a transaction
	b, _ := cl.Now(ctx, tx)
	if !a.Equal(b) {
		t.Fatalf("clock moved inside a transaction: %v then %v", a, b)
	}
}

func TestRiver_TablesExistInTheirOwnSchemaAndTheApiCanEnqueue(t *testing.T) {
	ctx, c := connect(t)
	var n int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'river' AND table_name IN ('river_job','river_leader','river_migration')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("river tables: %d, %v", n, err)
	}
	mustExec(t, ctx, c, "SET ROLE app_api")
	_, err := c.Exec(ctx, `INSERT INTO river.river_job (kind, args, queue, state, max_attempts, priority) VALUES ('probe','{}','default','available',3,1)`)
	mustExec(t, ctx, c, "RESET ROLE")
	if err != nil {
		t.Fatalf("app_api cannot enqueue: %v", err)
	}
	mustExec(t, ctx, c, "SET ROLE app_readonly")
	_, err = c.Exec(ctx, `DELETE FROM river.river_job`)
	mustExec(t, ctx, c, "RESET ROLE")
	if sqlState(err) != codeInsufficientPriv {
		t.Fatalf("readonly delete on river_job = %v, want permission denied", err)
	}
}

func TestMigrateUpExclusive_ConcurrentStartersAllSucceedAndMigrateOnce(t *testing.T) {
	dsn, _ := testpg.Start(t) // a fresh, unmigrated database
	ctx := context.Background()
	const n = 4
	errs := make(chan error, n)
	for range n {
		go func() { errs <- db.MigrateUpExclusive(ctx, dsn) }()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent migrate: %v", err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var versions, distinct int
	if err := conn.QueryRow(ctx, `SELECT count(*), count(DISTINCT version_id) FROM goose_db_version WHERE version_id > 0`).Scan(&versions, &distinct); err != nil {
		t.Fatal(err)
	}
	if versions != distinct || versions < 13 {
		t.Fatalf("%d version rows, %d distinct: a migration ran twice or not at all", versions, distinct)
	}
}

func TestUsers_APhoneNumberIsUniqueOnlyOnceItIsVerified(t *testing.T) {
	ctx, c := connect(t)
	claim := func() string {
		var id string
		if err := c.QueryRow(ctx, `INSERT INTO identity.users (msisdn, password_hash) VALUES ('254712345678', 'h') RETURNING id::text`).Scan(&id); err != nil {
			t.Fatalf("claiming an unverified number must be allowed any number of times: %v", err)
		}
		return id
	}
	a, b := claim(), claim()
	mustExec(t, ctx, c, `UPDATE identity.users SET msisdn_verified_at = now() WHERE id = $1`, a)
	_, err := c.Exec(ctx, `UPDATE identity.users SET msisdn_verified_at = now() WHERE id = $1`, b)
	wantState(t, err, codeUniqueViolation) // someone else proved ownership first
	claim()                                // an unverified claim of a verified number is still allowed; it can never be verified
}

// An account created with Google or Apple has no password and still proves its number (ADR 0020, migration 00035).
func TestUsers_AVerifiedPhoneNeedsNoPassword(t *testing.T) {
	ctx, c := connect(t)
	if _, err := c.Exec(ctx, `INSERT INTO identity.users (msisdn, msisdn_verified_at) VALUES ('254712345678', now())`); err != nil {
		t.Fatalf("a proved number without a password: %v", err)
	}
}

func TestSchema_SmsOtpTableIsGone(t *testing.T) {
	ctx, c := connect(t)
	var n int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'identity' AND table_name = 'phone_otps'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("phone_otps exists: %d %v", n, err)
	}
}

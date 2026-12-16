//go:build integration

package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

// mayPlay makes the player able to top up and buy: a verified identity and a confirmed number, with an empty wallet.
func (e *env) mayPlay(t *testing.T, s session) {
	t.Helper()
	e.verified(t, s)
	e.exec(t, `UPDATE identity.users SET msisdn_verified_at = now() WHERE msisdn = $1`, s.msisdn)
}

// paid settles an M-Pesa top-up as Safaricom confirming it would: credited with its receipt, here from the statement.
func (e *env) paid(t *testing.T, id, receipt string, amount int) {
	t.Helper()
	e.ownerExec(t, `UPDATE payments.payments SET status = 'unconfirmed', failure_reason = 'paid_without_callback',
		checkout_request_id = coalesce(checkout_request_id, 'ws_CO_test_'||id::text) WHERE id = $1`, id)
	tok := e.member(staff.Staff)
	if r := e.do(t, http.MethodPost, "/v1/staff/topups/"+id+"/resolve", tok, map[string]any{"receipt": receipt, "amount_kes": amount,
		"note": "on the statement"}); r.Code != http.StatusNoContent {
		t.Fatalf("resolve: %d %s", r.Code, r.Raw)
	}
}

// One step (ADR 0057): a player with too little in the wallet asks for a ticket, pays by M-Pesa, and once the payment
// is credited the ticket is bought in the same transaction: its number is on the top-up, in My tickets, and the
// wallet shows the deposit and the purchase.
func TestAPI_ATicketBoughtWithMPesaIsIssuedWhenThePaymentIsCredited(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.mayPlay(t, s)

	r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "mpesa-1", map[string]any{"quantity": 1})
	order, _ := r.Body["ticket_order"].(map[string]any)
	if r.Code != http.StatusAccepted || r.Body["amount_requested_kes"] != float64(50) || r.Body["status"] != "pending" ||
		order["status"] != "waiting" || order["quantity"] != float64(1) {
		t.Fatalf("order: %d %s", r.Code, r.Raw)
	}
	id := r.Body["id"].(string)
	if len(e.pay.jobs) != 1 || e.pay.jobs[0] != "push:"+id {
		t.Fatalf("jobs = %v", e.pay.jobs)
	}
	// the same request again answers with the same top-up and sends no second prompt
	again := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "mpesa-1", map[string]any{"quantity": 1})
	if again.Body["id"] != id || again.Header.Get("Idempotent-Replay") != "true" || len(e.pay.jobs) != 1 {
		t.Fatalf("replay: %d %s (jobs %v)", again.Code, again.Raw, e.pay.jobs)
	}

	// while the prompt waits, nothing is issued
	if mine := e.do(t, http.MethodGet, "/v1/tickets", s.access, nil); len(mine.Body["tickets"].([]any)) != 0 {
		t.Fatalf("a ticket before the payment: %s", mine.Raw)
	}
	// M-Pesa confirms 9 minutes after the prompt: the ticket is bought then, not when it was asked for
	asked, _ := e.clk.Now(t.Context(), nil)
	e.clk.Advance(9 * time.Minute)
	e.paid(t, id, "QJ7XK2M9PL", 50)

	got := e.do(t, http.MethodGet, "/v1/payments/"+id, s.access, nil)
	order, _ = got.Body["ticket_order"].(map[string]any)
	tickets, _ := order["tickets"].([]any)
	if got.Body["status"] != "credited" || order["status"] != "bought" || len(tickets) != 1 {
		t.Fatalf("after the payment: %s", got.Raw)
	}
	ticket := tickets[0].(map[string]any)
	number, _ := ticket["ticket_number"].(string)
	if len(number) != 14 || len(ticket["draws"].([]any)) != 4 || ticket["status"] != "paid" || ticket["purchased_at"] == nil {
		t.Fatalf("ticket: %v", ticket)
	}
	if bought, _ := time.Parse(time.RFC3339Nano, ticket["purchased_at"].(string)); !bought.Equal(asked.Add(9 * time.Minute)) {
		t.Fatalf("purchased at %v, want the credit's instant, 9 minutes after %v", ticket["purchased_at"], asked)
	}
	if entries, _ := order["entries"].(map[string]any); entries["total"] != float64(4) || entries["daily"] != float64(1) {
		t.Fatalf("order entries: %s", got.Raw)
	}
	if c, _ := ticket["jackpot_contributions"].(map[string]any); c["daily_kes"] == nil || c["quarterly_kes"] == nil {
		t.Fatalf("contributions: %v", ticket)
	}
	noSplit(t, got.Raw)
	mine := e.do(t, http.MethodGet, "/v1/tickets", s.access, nil)
	if list, _ := mine.Body["tickets"].([]any); len(list) != 1 || list[0].(map[string]any)["ticket_number"] != number {
		t.Fatalf("my tickets: %s", mine.Raw)
	}
	if w := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); w.Body["balance_kes"] != float64(0) {
		t.Fatalf("wallet: %s", w.Raw)
	}
	if list := e.do(t, http.MethodGet, "/v1/payments", s.access, nil); list.Body["payments"].([]any)[0].(map[string]any)["ticket_order"].(map[string]any)["status"] != "bought" {
		t.Fatalf("payments list: %s", list.Raw)
	}
	var purchases int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit.audit_log WHERE action = 'ticket.purchase' AND details->>'payment_id' = $1`, id).Scan(&purchases); err != nil {
		t.Fatal(err)
	}
	if purchases != 1 {
		t.Fatalf("%d audit records of the purchase naming the payment", purchases)
	}
	// the back office shows what the top-up paid for, with the ticket's number, in the list and the detail
	tok := e.member(staff.Staff)
	list := e.do(t, http.MethodGet, "/v1/staff/topups?q="+id[:8], tok, nil)
	row := list.Body["topups"].([]any)[0].(map[string]any)
	so, _ := row["ticket_order"].(map[string]any)
	if so["status"] != "bought" || so["quantity"] != float64(1) || len(so["ticket_numbers"].([]any)) != 1 || so["ticket_numbers"].([]any)[0] != number {
		t.Fatalf("staff list: %s", list.Raw)
	}
	d := e.do(t, http.MethodGet, "/v1/staff/topups/"+id, tok, nil)
	if do, _ := d.Body["ticket_order"].(map[string]any); do["status"] != "bought" || do["purchase_id"] == nil {
		t.Fatalf("staff detail: %s", d.Raw)
	}
	plain := e.topUp(t, s, 50)
	if d := e.do(t, http.MethodGet, "/v1/staff/topups/"+plain, tok, nil); d.Body["ticket_order"] != nil {
		t.Fatalf("a plain top-up shows an order: %s", d.Raw)
	}
}

// The prompt asks only for what the wallet is short, and never less than the smallest top-up; a wallet that holds the
// price is told to buy from it. A payment confirmed after the order's window only tops up the wallet.
func TestAPI_AnMPesaTicketOrderAsksForWhatTheWalletIsShortAndALatePaymentStaysInTheWallet(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.mayPlay(t, s)
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "three", map[string]any{"quantity": 3}); r.Code != http.StatusAccepted ||
		r.Body["amount_requested_kes"] != float64(150) {
		t.Fatalf("three tickets: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "no-key-reuse", map[string]any{"quantity": 0}); r.Code != http.StatusAccepted ||
		r.Body["amount_requested_kes"] != float64(50) {
		t.Fatalf("quantity defaults to one: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "", map[string]any{"quantity": 1}); r.Code != http.StatusBadRequest ||
		!hasType(r, "idempotency-key-required") {
		t.Fatalf("without a key: %d %s", r.Code, r.Raw)
	}
	// KES 30 in the wallet: one ticket asks for the KES 20 it is short
	plain := e.topUp(t, s, 30)
	e.paid(t, plain, "QJ7XK2M9PB", 30)
	short := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "short", map[string]any{"quantity": 1})
	if short.Code != http.StatusAccepted || short.Body["amount_requested_kes"] != float64(20) {
		t.Fatalf("short by 20: %d %s", short.Code, short.Raw)
	}
	// confirmed 31 minutes after the order: credited, but the ticket is not bought; the money stays in the wallet
	e.ownerExec(t, `ALTER TABLE tickets.mpesa_orders DISABLE TRIGGER mpesa_orders_guard;
		UPDATE tickets.mpesa_orders SET created_at = created_at - interval '31 minutes' WHERE payment_id = '`+short.Body["id"].(string)+`';
		ALTER TABLE tickets.mpesa_orders ENABLE TRIGGER mpesa_orders_guard`)
	e.paid(t, short.Body["id"].(string), "QJ7XK2M9PC", 20)
	late := e.do(t, http.MethodGet, "/v1/payments/"+short.Body["id"].(string), s.access, nil)
	order, _ := late.Body["ticket_order"].(map[string]any)
	if late.Body["status"] != "credited" || order["status"] != "not_bought" || order["reason"] != "too_late" || order["tickets"] != nil {
		t.Fatalf("late: %s", late.Raw)
	}
	if w := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); w.Body["balance_kes"] != float64(50) {
		t.Fatalf("wallet: %s", w.Raw)
	}
	if mine := e.do(t, http.MethodGet, "/v1/tickets", s.access, nil); len(mine.Body["tickets"].([]any)) != 0 {
		t.Fatalf("tickets: %s", mine.Raw)
	}
	// the wallet now holds the price: buy from it
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "enough", map[string]any{"quantity": 1}); r.Code != http.StatusConflict ||
		!hasType(r, "balance-enough") {
		t.Fatalf("enough: %d %s", r.Code, r.Raw)
	}
}

// An order the player could not buy is refused before any prompt is sent: nobody pays for tickets they cannot have.
func TestAPI_AnMPesaTicketOrderIsRefusedBeforeThePromptWhenTheTicketsCouldNotBeBought(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.mayPlay(t, s)
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "many", map[string]any{"quantity": 11}); r.Code != http.StatusBadRequest ||
		!hasType(r, "invalid-quantity") {
		t.Fatalf("over the most per purchase: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/rg/timeout", s.access, map[string]any{"duration": "24h"}); r.Code != http.StatusNoContent {
		t.Fatalf("timeout: %d", r.Code)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "timed-out", map[string]any{"quantity": 1}); r.Code != http.StatusForbidden ||
		!hasType(r, "restricted") {
		t.Fatalf("timed out: %d %s", r.Code, r.Raw)
	}
	if len(e.pay.jobs) != 0 {
		t.Fatalf("a prompt was queued: %v", e.pay.jobs)
	}
}

// A new player's number is not proved yet: the approved prompt proves it, and then the ticket is bought.
func TestAPI_AFirstMPesaPaymentProvesTheNumberAndBuysTheTicket(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.verified(t, s)
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "wallet", map[string]any{"quantity": 1}); r.Code != http.StatusForbidden {
		t.Fatalf("from the wallet before the number is proved: %d %s", r.Code, r.Raw)
	}
	r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "first", map[string]any{"quantity": 1})
	if r.Code != http.StatusAccepted {
		t.Fatalf("order: %d %s", r.Code, r.Raw)
	}
	id := r.Body["id"].(string)
	e.paid(t, id, "QJ7XK2M9PE", 50)
	got := e.do(t, http.MethodGet, "/v1/payments/"+id, s.access, nil)
	if order, _ := got.Body["ticket_order"].(map[string]any); order["status"] != "bought" {
		t.Fatalf("after the first payment: %s", got.Raw)
	}
	if a := e.do(t, http.MethodGet, "/v1/account", s.access, nil); a.Body["phone_verified"] != true {
		t.Fatalf("account: %s", a.Raw)
	}
}

// A purchase refused when the payment is credited (here the player took a time-out after ordering) is undone alone:
// the deposit stands, the money stays in the wallet and the order says why.
func TestAPI_AnMPesaTicketOrderRefusedAtPaymentLeavesTheMoneyInTheWallet(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.mayPlay(t, s)
	r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "then-timeout", map[string]any{"quantity": 1})
	if r.Code != http.StatusAccepted {
		t.Fatalf("order: %d %s", r.Code, r.Raw)
	}
	id := r.Body["id"].(string)
	if r := e.do(t, http.MethodPost, "/v1/rg/timeout", s.access, map[string]any{"duration": "24h"}); r.Code != http.StatusNoContent {
		t.Fatalf("timeout: %d", r.Code)
	}
	e.paid(t, id, "QJ7XK2M9PD", 50)
	got := e.do(t, http.MethodGet, "/v1/payments/"+id, s.access, nil)
	order, _ := got.Body["ticket_order"].(map[string]any)
	if got.Body["status"] != "credited" || order["status"] != "not_bought" || order["reason"] != "restricted" {
		t.Fatalf("after the payment: %s", got.Raw)
	}
	if w := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); w.Body["balance_kes"] != float64(50) {
		t.Fatalf("wallet: %s", w.Raw)
	}
	var tickets int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM tickets.tickets`).Scan(&tickets); err != nil {
		t.Fatal(err)
	}
	if tickets != 0 {
		t.Fatalf("%d tickets issued", tickets)
	}
}

// A credit that pays for tickets takes the player's purchase lock before it touches the wallet, the order a purchase
// from the wallet takes them in (ADR 0057). Here a purchase holds the player lock: the credit waits for it without
// having locked the wallet, so the purchase can still lock the wallet and finish; the two cannot deadlock.
func TestAPI_ACreditThatBuysTicketsTakesThePlayerLockBeforeTheWallet(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.mayPlay(t, s)
	plain := e.topUp(t, s, 10) // the wallet row exists, with something in it
	e.paid(t, plain, "QJ7XK2M9PF", 10)
	r := e.doKey(t, http.MethodPost, "/v1/tickets/mpesa", s.access, "locks", map[string]any{"quantity": 1})
	if r.Code != http.StatusAccepted {
		t.Fatalf("order: %d %s", r.Code, r.Raw)
	}
	id := r.Body["id"].(string)
	user := e.userID(t, s)
	e.ownerExec(t, `UPDATE payments.payments SET status = 'unconfirmed', failure_reason = 'paid_without_callback',
		checkout_request_id = coalesce(checkout_request_id, 'ws_CO_test_'||id::text) WHERE id = $1`, id)

	ctx := context.Background()
	cfg := e.pool.Config().Copy()
	cfg.AfterConnect = nil // the owner's role, to lock the wallet row as the wallet does
	owner, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	purchase, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = purchase.Rollback(ctx) }()
	if _, err := purchase.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('tickets.player'), hashtext($1))", user); err != nil {
		t.Fatal(err)
	}

	tok := e.member(staff.Staff)
	done := make(chan resp, 1)
	go func() {
		done <- e.do(t, http.MethodPost, "/v1/staff/topups/"+id+"/resolve", tok, map[string]any{"receipt": "QJ7XK2M9PG", "amount_kes": 50, "note": "on the statement"})
	}()
	// wait until the credit is blocked on the player lock
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case r := <-done:
			t.Fatalf("the credit did not wait for the purchase: %d %s", r.Code, r.Raw)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the credit never waited for the player lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var balance int64
	err = purchase.QueryRow(ctx, `SELECT balance_kes FROM wallet.wallets WHERE user_id = $1 FOR UPDATE NOWAIT`, user).Scan(&balance)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "55P03" {
		t.Fatal("the credit holds the wallet while waiting for the player lock: a purchase would deadlock with it")
	} else if errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("no wallet row: the test proves nothing")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := purchase.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.Code != http.StatusNoContent {
		t.Fatalf("resolve: %d %s", r.Code, r.Raw)
	}
	got := e.do(t, http.MethodGet, "/v1/payments/"+id, s.access, nil)
	if order, _ := got.Body["ticket_order"].(map[string]any); order["status"] != "bought" {
		t.Fatalf("after the purchase let go: %s", got.Raw)
	}
}

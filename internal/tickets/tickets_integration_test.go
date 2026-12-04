//go:build integration

package tickets_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// gates stands in for identity and responsible gambling; restricted players are refused.
type gates struct{ restricted sync.Map }

func (*gates) AssertCanPlay(context.Context, pgx.Tx, string) error { return nil }
func (g *gates) AssertNotRestricted(_ context.Context, _ pgx.Tx, user string) error {
	if _, ok := g.restricted.Load(user); ok {
		return &rg.RestrictedError{Kind: rg.KindSelfExclusion}
	}
	return nil
}

type env struct {
	pool   *pgxpool.Pool
	clk    *clock.Manual
	svc    *tickets.Service
	gates  *gates
	wallet *wallet.Service
}

var seq atomic.Int64

func setup(t *testing.T) *env {
	t.Helper()
	pool := testpg.Pool(t, "app_api")
	ls := ledger.NewStore()
	e := &env{pool: pool, clk: clock.NewManual(time.Date(2030, 1, 8, 9, 0, 0, 0, time.UTC)), gates: &gates{}, wallet: wallet.NewService(ls)}
	e.svc = tickets.NewService(pool, e.clk, e.gates, e.gates, e.wallet, ls, audit.NewWriter(), wallet.ErrInsufficientFunds)
	return e
}

func (e *env) player(t *testing.T, balance int64) string {
	t.Helper()
	ctx := context.Background()
	n := seq.Add(1)
	var user string
	if err := e.pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash, msisdn_verified_at)
		VALUES ($1, 'verified', $2, 'x', now()) RETURNING id::text`, fmt.Sprintf("2547%08d", 60_000_000+n), []byte(fmt.Sprint("ticket-id-", n))).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if balance > 0 {
		p, err := ledger.Deposit(fmt.Sprintf("00000000-0000-7000-8000-%012d", n), user, balance, ledger.TaxRule{Rate: ledger.RateFromE5(0), Rounding: ledger.HalfUp}, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error { _, err := e.wallet.Apply(ctx, tx, p); return err }); err != nil {
			t.Fatal(err)
		}
	}
	return user
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) balance(t *testing.T, user string) int64 {
	t.Helper()
	var b int64
	if err := e.pool.QueryRow(context.Background(), `SELECT balance_kes FROM wallet.wallets WHERE user_id = $1`, user).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBuy_IssuesNumberedTicketsAndAReplayChargesNothing(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	u := e.player(t, 500)
	p, err := e.svc.Buy(ctx, u, 3, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Replayed || p.Quantity != 3 || p.TotalKES != 150 || p.BalanceKES != 350 || len(p.Tickets) != 3 || e.balance(t, u) != 350 {
		t.Fatalf("purchase %+v", p)
	}
	seen := map[string]bool{}
	for _, tk := range p.Tickets {
		if tickets.NormalizeNumber(tk.Number) != tk.Number || seen[tk.Number] || tk.Number == tk.ID || tk.Status != "paid" || tk.ConfigVersion != 1 ||
			tk.PriceKES != 50 || len(tk.Draws) != 4 {
			t.Fatalf("ticket %+v", tk)
		}
		seen[tk.Number] = true
	}
	again, err := e.svc.Buy(ctx, u, 3, "k1")
	if err != nil || !again.Replayed || again.ID != p.ID || again.Tickets[0].Number != p.Tickets[0].Number || e.balance(t, u) != 350 {
		t.Fatalf("replay %+v %v", again, err)
	}
	if _, err := e.svc.Buy(ctx, u, 2, "k1"); !errors.Is(err, tickets.ErrKeyReused) {
		t.Fatalf("same key, other quantity: %v", err)
	}
	if n := e.count(t, `SELECT count(*)::int FROM tickets.tickets WHERE user_id = $1`, u); n != 3 {
		t.Fatalf("%d tickets", n)
	}
	// each ticket: a purchase and an allocation journal, four draws, one audit record for the purchase
	if n := e.count(t, `SELECT count(*)::int FROM ledger.ledger_journals WHERE reference_type = 'ticket'`); n != 6 {
		t.Fatalf("%d journals", n)
	}
	if n := e.count(t, `SELECT count(*)::int FROM audit.audit_log WHERE action = 'ticket.purchase' AND entity_id = $1`, p.ID); n != 1 {
		t.Fatalf("%d audit records", n)
	}
	got, err := e.svc.Get(ctx, u, p.Tickets[0].Number)
	if err != nil || got.ID != p.Tickets[0].ID {
		t.Fatalf("by number: %+v %v", got, err)
	}
	if _, err := e.svc.Get(ctx, e.player(t, 0), p.Tickets[0].ID); !errors.Is(err, tickets.ErrNotFound) {
		t.Fatalf("another player's ticket: %v", err)
	}
	page, err := e.svc.List(ctx, u, 2, "")
	if err != nil || len(page.Tickets) != 2 || page.NextBefore == "" {
		t.Fatalf("page %+v %v", page, err)
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK || r.Totals["tickets_paid"] != 3 || r.Totals["paid_kes"] != 150 {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
}

func TestBuy_AFailedPurchaseLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	poor := e.player(t, 120) // two tickets' worth
	if _, err := e.svc.Buy(ctx, poor, 3, "k"); !errors.Is(err, tickets.ErrInsufficientFunds) {
		t.Fatalf("over the balance: %v", err)
	}
	restricted := e.player(t, 500)
	e.gates.restricted.Store(restricted, true)
	var re *rg.RestrictedError
	if _, err := e.svc.Buy(ctx, restricted, 1, "k"); !errors.As(err, &re) {
		t.Fatalf("restricted: %v", err)
	}
	if _, err := e.svc.Buy(ctx, poor, 1, ""); !errors.Is(err, tickets.ErrIdempotencyKey) {
		t.Fatalf("no key: %v", err)
	}
	for _, q := range []int{0, -1, 11} { // version 1 allows 10 a purchase
		if _, err := e.svc.Buy(ctx, poor, q, fmt.Sprint("q", q)); !errors.Is(err, tickets.ErrQuantity) {
			t.Fatalf("quantity %d: %v", q, err)
		}
	}
	if n := e.count(t, `SELECT (SELECT count(*) FROM tickets.tickets) + (SELECT count(*) FROM tickets.purchases)
		+ (SELECT count(*) FROM ledger.ledger_journals WHERE reference_type = 'ticket')`); n != 0 {
		t.Fatalf("%d rows left behind", n)
	}
	if e.balance(t, poor) != 120 || e.balance(t, restricted) != 500 {
		t.Fatal("a refused purchase moved money")
	}
}

func TestBuy_ConcurrentRetriesOfOnePurchaseChargeOnce(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	u := e.player(t, 1_000)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := e.svc.Buy(ctx, u, 2, "same-key")
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = p.ID
		}()
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("purchases %v", ids)
		}
	}
	if e.balance(t, u) != 900 || e.count(t, `SELECT count(*)::int FROM tickets.tickets WHERE user_id = $1`, u) != 2 {
		t.Fatal("charged more than once")
	}
}

func TestBuy_TheDailyCapAndTheConfigurationVersionInForce(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	u := e.player(t, 2_000)
	old := e.player(t, 500)
	first, err := e.svc.Buy(ctx, old, 1, "before")
	if err != nil {
		t.Fatal(err)
	}
	// version 2: KES 100, at most 2 a purchase and 3 a day, from an hour on
	if _, err := e.svc.NewConfig(ctx, tickets.Config{PriceKES: 100, DailyKES: 20, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10, OperatorKES: 40,
		MaxPerPurchase: 2, MaxPerDay: 3, EffectiveFrom: time.Date(2030, 1, 8, 10, 0, 0, 0, time.UTC)}, "staff:admin", "price change"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []tickets.Config{
		{PriceKES: 100, DailyKES: 21, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10, OperatorKES: 40, MaxPerPurchase: 2, MaxPerDay: 3, EffectiveFrom: time.Date(2030, 1, 9, 0, 0, 0, 0, time.UTC)},
		{PriceKES: 100, DailyKES: 20, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10, OperatorKES: 40, MaxPerPurchase: 2, MaxPerDay: 3, EffectiveFrom: time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC)},
		{PriceKES: 100, DailyKES: 20, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10, OperatorKES: 40, MaxPerPurchase: 5, MaxPerDay: 3, EffectiveFrom: time.Date(2030, 1, 9, 0, 0, 0, 0, time.UTC)},
	} {
		if _, err := e.svc.NewConfig(ctx, bad, "staff:admin", "bad"); !errors.Is(err, tickets.ErrConfig) {
			t.Fatalf("invalid version %+v accepted: %v", bad, err)
		}
	}
	e.clk.Set(time.Date(2030, 1, 8, 10, 30, 0, 0, time.UTC))
	if _, err := e.svc.Buy(ctx, u, 3, "too-many"); !errors.Is(err, tickets.ErrQuantity) {
		t.Fatalf("over the purchase cap: %v", err)
	}
	p, err := e.svc.Buy(ctx, u, 2, "a")
	if err != nil || p.UnitPrice != 100 || p.Tickets[0].ConfigVersion != 2 || e.balance(t, u) != 1_800 {
		t.Fatalf("new price: %+v %v", p, err)
	}
	if _, err := e.svc.Buy(ctx, u, 1, "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Buy(ctx, u, 1, "c"); !errors.Is(err, tickets.ErrDailyCap) {
		t.Fatalf("over the daily cap: %v", err)
	}
	cfg, left, err := e.svc.Current(ctx, u)
	if err != nil || cfg.Version != 2 || left != 0 {
		t.Fatalf("current %+v %d %v", cfg, left, err)
	}
	// a ticket sold under version 1 keeps its price
	if got, err := e.svc.Get(ctx, old, first.Tickets[0].ID); err != nil || got.PriceKES != 50 || got.ConfigVersion != 1 {
		t.Fatalf("old ticket %+v %v", got, err)
	}
	// the next Nairobi day the cap starts again
	e.clk.Set(time.Date(2030, 1, 8, 21, 0, 0, 0, time.UTC)) // 00:00 EAT on the 9th
	if _, err := e.svc.Buy(ctx, u, 1, "d"); err != nil {
		t.Fatalf("next day: %v", err)
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
}

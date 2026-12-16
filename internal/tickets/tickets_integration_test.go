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
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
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
		if tickets.NormalizeNumber(tk.Number) != tk.Number || seen[tk.Number] || tk.Number == tk.ID || tk.Status != "paid" || tk.ConfigVersion != 2 ||
			tk.PriceKES != 50 || len(tk.Draws) != 4 {
			t.Fatalf("ticket %+v", tk)
		}
		seen[tk.Number] = true
		// one instant for the whole purchase, from the server's clock; the number names its Nairobi hour
		bought := time.Date(2030, 1, 8, 9, 0, 0, 0, time.UTC)
		if !tk.PurchasedAt.Equal(bought) || !p.PurchasedAt.Equal(bought) || tk.PurchaseDate != "2030-01-08" {
			t.Fatalf("purchased at %v / %v (%s), want %v", tk.PurchasedAt, p.PurchasedAt, tk.PurchaseDate, bought)
		}
		if at, ok := tickets.DecodeNumber(tk.Number); !ok || !at.Equal(bought.Truncate(time.Hour)) || at.Hour() != 12 || at.Weekday() != time.Tuesday {
			t.Fatalf("%s names %v %v", tk.Number, at, ok)
		}
		if tk.JackpotContributions.DailyKES == 0 || tk.Draws[0].DrawType != "daily" || tk.Draws[3].DrawType != "quarterly" {
			t.Fatalf("ticket %+v", tk)
		}
	}
	if p.Entries != (tickets.EntryCounts{Daily: 3, Weekly: 3, Monthly: 3, Quarterly: 3, Total: 12}) {
		t.Fatalf("entries %+v", p.Entries)
	}
	// a replay later answers with the original purchase and its original time
	e.clk.Set(time.Date(2030, 1, 8, 11, 0, 0, 0, time.UTC))
	again, err := e.svc.Buy(ctx, u, 3, "k1")
	if err != nil || !again.Replayed || again.ID != p.ID || again.Tickets[0].Number != p.Tickets[0].Number || e.balance(t, u) != 350 ||
		!again.PurchasedAt.Equal(p.PurchasedAt) || !again.Tickets[2].PurchasedAt.Equal(p.PurchasedAt) || again.Entries != p.Entries {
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
	// a refund keeps when the ticket was bought
	refunded, err := e.svc.Refund(ctx, p.Tickets[1].ID, "staff:admin", "bought by mistake")
	if err != nil || refunded.Status != "refunded" || !refunded.PurchasedAt.Equal(p.PurchasedAt) || refunded.Number != p.Tickets[1].Number ||
		refunded.JackpotContributions != p.Tickets[1].JackpotContributions {
		t.Fatalf("refunded %+v %v", refunded, err)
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
	if err != nil || p.UnitPrice != 100 || p.Tickets[0].ConfigVersion != 3 || e.balance(t, u) != 1_800 {
		t.Fatalf("new price: %+v %v", p, err)
	}
	if _, err := e.svc.Buy(ctx, u, 1, "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Buy(ctx, u, 1, "c"); !errors.Is(err, tickets.ErrDailyCap) {
		t.Fatalf("over the daily cap: %v", err)
	}
	cfg, left, err := e.svc.Current(ctx, u)
	if err != nil || cfg.Version != 3 || left != 0 {
		t.Fatalf("current %+v %d %v", cfg, left, err)
	}
	// a ticket sold under version 1 keeps its price
	if got, err := e.svc.Get(ctx, old, first.Tickets[0].ID); err != nil || got.PriceKES != 50 || got.ConfigVersion != 2 {
		t.Fatalf("old ticket %+v %v", got, err)
	}
	// and what it gave each jackpot: its own version's figures, not those in force now
	configs, err := e.svc.Configs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var v2 tickets.Config
	for _, c := range configs {
		if c.Version == 2 {
			v2 = c
		}
	}
	wantOld := tickets.JackpotContributions{DailyKES: v2.DailyKES, WeeklyKES: v2.WeeklyKES, MonthlyKES: v2.MonthlyKES, QuarterlyKES: v2.QuarterlyKES}
	if wantOld == (tickets.JackpotContributions{DailyKES: 20, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10}) || wantOld.DailyKES == 0 {
		t.Fatalf("the test needs two different splits: %+v", v2)
	}
	for _, id := range []string{first.Tickets[0].ID, first.Tickets[0].Number} {
		if got, err := e.svc.Get(ctx, old, id); err != nil || got.JackpotContributions != wantOld {
			t.Fatalf("old ticket's contributions %+v %v, want %+v", got.JackpotContributions, err, wantOld)
		}
	}
	if first.Tickets[0].JackpotContributions != wantOld {
		t.Fatalf("at purchase: %+v", first.Tickets[0].JackpotContributions)
	}
	wantNew := tickets.JackpotContributions{DailyKES: 20, WeeklyKES: 20, MonthlyKES: 10, QuarterlyKES: 10}
	if p.Tickets[0].JackpotContributions != wantNew || p.Tickets[1].JackpotContributions != wantNew {
		t.Fatalf("new tickets' contributions %+v", p.Tickets[0].JackpotContributions)
	}
	if page, err := e.svc.List(ctx, old, 10, ""); err != nil || page.Tickets[0].JackpotContributions != wantOld {
		t.Fatalf("listed old ticket %+v %v", page, err)
	}
	if page, err := e.svc.List(ctx, u, 10, ""); err != nil || page.Tickets[0].JackpotContributions != wantNew {
		t.Fatalf("listed new ticket %+v %v", page, err)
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

func middlePlan(from time.Time) tickets.Plan {
	rules := make([]draws.PoolRule, 0, 4)
	for _, t := range draws.Types {
		rules = append(rules, draws.PoolRule{DrawType: t, PayoutBps: 8000, CompanyBps: 2000, Weights: []int{75, 50, 25}})
	}
	return tickets.Plan{
		Config: tickets.Config{PriceKES: 50, DailyKES: 14, WeeklyKES: 11, MonthlyKES: 8, QuarterlyKES: 7, OperatorKES: 10,
			MaxPerPurchase: 10, MaxPerDay: 50, EffectiveFrom: from},
		Rules:       rules,
		Assumptions: map[string]any{"tickets_per_day": 1000, "cost_per_ticket_kes": 5},
	}
}

func TestSavePlan_TheSplitAndEveryPoolRuleTakeEffectTogether(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	configs := func() int { return e.count(t, `SELECT count(*) FROM tickets.ticket_configs`) }
	rules := func() int { return e.count(t, `SELECT count(*) FROM draws.pool_rules`) }
	c0, r0 := configs(), rules()

	// a plan with one bad rule writes nothing at all: not the split, not the other rules
	bad := middlePlan(time.Time{})
	bad.Rules[3].Weights = []int{75, 0}
	if _, _, err := e.svc.SavePlan(ctx, bad, "staff:admin", "try"); !errors.Is(err, draws.ErrPoolRule) {
		t.Fatalf("a bad rule: %v", err)
	}
	short := middlePlan(time.Time{})
	short.Rules = short.Rules[:3]
	if _, _, err := e.svc.SavePlan(ctx, short, "staff:admin", "try"); !errors.Is(err, tickets.ErrPlan) {
		t.Fatalf("three rules: %v", err)
	}
	twice := middlePlan(time.Time{})
	twice.Rules[3] = twice.Rules[0]
	if _, _, err := e.svc.SavePlan(ctx, twice, "staff:admin", "try"); !errors.Is(err, tickets.ErrPlan) {
		t.Fatalf("a draw type twice: %v", err)
	}
	wrongSum := middlePlan(time.Time{})
	wrongSum.Config.OperatorKES = 11
	if _, _, err := e.svc.SavePlan(ctx, wrongSum, "staff:admin", "try"); !errors.Is(err, tickets.ErrConfig) {
		t.Fatalf("a split that is not the price: %v", err)
	}
	if _, _, err := e.svc.SavePlan(ctx, middlePlan(time.Time{}), "staff:admin", " "); !errors.Is(err, tickets.ErrReason) {
		t.Fatalf("no reason: %v", err)
	}
	if configs() != c0 || rules() != r0 {
		t.Fatalf("a refused plan left versions behind: %d %d", configs()-c0, rules()-r0)
	}

	// no start: everything takes effect now, at one instant
	now, _ := e.clk.Now(ctx, nil)
	cfg, saved, err := e.svc.SavePlan(ctx, middlePlan(time.Time{}), "staff:admin", "middle ground until the owner decides")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != 3 || !cfg.EffectiveFrom.Equal(now) || cfg.DailyKES != 14 || cfg.OperatorKES != 10 || len(saved) != 4 {
		t.Fatalf("saved %+v %+v", cfg, saved)
	}
	for i, r := range saved {
		if r.DrawType != draws.Types[i] || r.Version != 3 || !r.EffectiveFrom.Equal(now) || r.PayoutBps != 8000 {
			t.Fatalf("rule %+v", r)
		}
	}
	u := e.player(t, 500)
	p, err := e.svc.Buy(ctx, u, 1, "after-the-plan")
	if err != nil || p.Tickets[0].ConfigVersion != 3 {
		t.Fatalf("a ticket bought after the plan: %+v %v", p, err)
	}

	// a later start is kept as given and may not be in the past
	later := now.Add(48 * time.Hour)
	if cfg, _, err := e.svc.SavePlan(ctx, middlePlan(later), "staff:admin", "from the day after tomorrow"); err != nil || !cfg.EffectiveFrom.Equal(later) {
		t.Fatalf("a later plan: %+v %v", cfg, err)
	}
	if _, _, err := e.svc.SavePlan(ctx, middlePlan(now.Add(-time.Hour)), "staff:admin", "backdated"); !errors.Is(err, tickets.ErrConfig) {
		t.Fatalf("a backdated plan: %v", err)
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
}

// refuseSpend stands in for the responsible-gambling spending limits: it refuses any purchase over a ceiling.
type refuseSpend struct{ ceiling int64 }

var errOverLimit = errors.New("over the player's spending limit")

func (r refuseSpend) AssertCanSpend(_ context.Context, _ pgx.Tx, _ string, amount int64) error {
	if amount > r.ceiling {
		return errOverLimit
	}
	return nil
}

func TestBuy_SpendingLimitsAndALowBalanceRefuseWithNothingCharged(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.svc.WithSpendLimits(refuseSpend{ceiling: 100})
	u := e.player(t, 500)
	if _, err := e.svc.Buy(ctx, u, 3, "over"); !errors.Is(err, errOverLimit) {
		t.Fatalf("KES 150 over a KES 100 limit: %v", err)
	}
	if p, err := e.svc.Buy(ctx, u, 2, "within"); err != nil || p.TotalKES != 100 {
		t.Fatalf("within the limit: %+v %v", p, err)
	}
	poor := e.player(t, 30)
	if _, err := e.svc.Buy(ctx, poor, 1, "short"); !errors.Is(err, tickets.ErrInsufficientFunds) {
		t.Fatalf("KES 30 for a KES 50 ticket: %v", err)
	}
	if e.balance(t, u) != 400 || e.balance(t, poor) != 30 || e.count(t, `SELECT count(*) FROM tickets.tickets`) != 2 {
		t.Fatal("a refused purchase charged or issued something")
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
}

// recordingRules stands in for rg.Service: it records what each check was told was spent and lost, and refuses a
// loss over a ceiling.
type recordingRules struct {
	spent, lost []int64
	lossCeiling int64
}

var errOverLoss = errors.New("over the player's loss limit")

func (r *recordingRules) AssertSpendAllowed(_ context.Context, _ pgx.Tx, _ string, _ int64, spent func(time.Time) (int64, error)) error {
	v, err := spent(time.Time{})
	r.spent = append(r.spent, v)
	return err
}

func (r *recordingRules) AssertLossAllowed(_ context.Context, _ pgx.Tx, _ string, amount int64, lost func(time.Time) (int64, error)) error {
	v, err := lost(time.Time{})
	r.lost = append(r.lost, v)
	if err == nil && v+amount > r.lossCeiling {
		return errOverLoss
	}
	return err
}

func TestBuy_LossLimitsCountWhatWasSpentLessWhatWasWonNeverBelowZero(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	won := int64(30)
	rules := &recordingRules{lossCeiling: 100}
	e.svc.WithSpendLimits(tickets.SpendLimitsFrom(rules, func(context.Context, pgx.Tx, string, time.Time) (int64, error) { return won, nil }))
	u := e.player(t, 1000)
	if _, err := e.svc.Buy(ctx, u, 2, "first"); err != nil { // nothing spent yet: lost 0 (30 won does not go below zero)
		t.Fatal(err)
	}
	if _, err := e.svc.Buy(ctx, u, 1, "second"); !errors.Is(err, errOverLoss) { // spent 100 less 30 won: lost 70, +50 > 100
		t.Fatalf("over the loss limit: %v", err)
	}
	won = 500 // a player ahead has lost nothing
	if _, err := e.svc.Buy(ctx, u, 2, "ahead"); err != nil {
		t.Fatalf("a player ahead: %v", err)
	}
	if got, want := fmt.Sprint(rules.spent, rules.lost), "[0 100 100] [0 70 0]"; got != want {
		t.Fatalf("told spent and lost %s, want %s", got, want)
	}
	if e.balance(t, u) != 800 {
		t.Fatalf("balance %d: the refused purchase charged", e.balance(t, u))
	}
	if v, err := e.svc.SpentSince(ctx, u, time.Time{}); err != nil || v != 200 {
		t.Fatalf("spent since %d %v", v, err)
	}
	failing := errors.New("draws unavailable")
	e.svc.WithSpendLimits(tickets.SpendLimitsFrom(rules, func(context.Context, pgx.Tx, string, time.Time) (int64, error) { return 0, failing }))
	if _, err := e.svc.Buy(ctx, u, 1, "no-draws"); !errors.Is(err, failing) {
		t.Fatalf("winnings unavailable: %v", err)
	}
}

func TestReads_ConfigsCurrentAndRefusedLookups(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	cs, err := e.svc.Configs(ctx)
	// migration 00073 put version 2 in force (ADR 0058): the charity split
	if err != nil || len(cs) != 2 || cs[0].Version != 2 || cs[0].DailyKES != 5 || cs[0].OperatorKES != 24 || cs[0].CharityKES != 15 || cs[1].CharityKES != 0 {
		t.Fatalf("configs %+v %v", cs, err)
	}
	// without a player: the whole day's allowance
	if cfg, left, err := e.svc.Current(ctx, ""); err != nil || cfg.Version != 2 || left != cfg.MaxPerDay {
		t.Fatalf("current %+v %d %v", cfg, left, err)
	}
	u := e.player(t, 500)
	p, err := e.svc.Buy(ctx, u, 1, "one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, u, "0000-0000-0000"); err == nil {
		t.Fatal("a ticket that does not exist was found")
	}
	if _, err := e.svc.GetAny(ctx, "not-a-ticket"); err == nil {
		t.Fatal("GetAny found nothing as something")
	}
	if got, err := e.svc.GetAny(ctx, p.Tickets[0].Number); err != nil || got.ID != p.Tickets[0].ID {
		t.Fatalf("by number %+v %v", got, err)
	}
	if _, err := e.svc.List(ctx, u, 10, "not a cursor"); !errors.Is(err, tickets.ErrBadCursor) {
		t.Fatalf("a bad cursor: %v", err)
	}
	if _, err := e.svc.Refund(ctx, p.Tickets[0].ID, " ", "reason"); !errors.Is(err, tickets.ErrOperator) {
		t.Fatalf("a refund without an operator: %v", err)
	}
	if _, err := e.svc.Refund(ctx, p.Tickets[0].ID, "staff:admin", " "); !errors.Is(err, tickets.ErrReason) {
		t.Fatalf("a refund without a reason: %v", err)
	}
	if _, err := e.svc.NewConfig(ctx, tickets.Config{PriceKES: 50, DailyKES: 50, MaxPerPurchase: 1, MaxPerDay: 1}, " ", "x"); !errors.Is(err, tickets.ErrOperator) {
		t.Fatalf("a configuration without an operator: %v", err)
	}
	// four rules, but one of an unknown type in place of the quarterly
	plan := middlePlan(time.Time{})
	plan.Rules[3].DrawType = "yearly"
	if _, _, err := e.svc.SavePlan(ctx, plan, "staff:admin", "x"); !errors.Is(err, tickets.ErrPlan) {
		t.Fatalf("a plan without a quarterly rule: %v", err)
	}
}

// tamper changes rows as the database owner with triggers off, the way only an attacker with superuser could.
func (e *env) tamper(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	c, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if _, err := c.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, "SET session_replication_role = replica"); err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, sql, args...)
	_, _ = c.Exec(ctx, "SET session_replication_role = origin")
	_, _ = c.Exec(ctx, "SET ROLE app_api")
	if err != nil {
		t.Fatal(err)
	}
}

func TestReconcile_CatchesTicketsTamperedWith(t *testing.T) {
	for name, tc := range map[string]struct {
		sql  string
		want string
	}{
		"a draw dropped":         {`DELETE FROM tickets.ticket_draws WHERE draw_type = 'weekly'`, "tickets_without_four_draws"},
		"refunded on paper only": {`UPDATE tickets.tickets SET status = 'refunded', refunded_at = now(), refund_reason = 'x', refunded_by = 'x'`, "refund_mismatch"},
		"clearing left holding": {`INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes)
			SELECT (SELECT id FROM ledger.ledger_journals WHERE kind = 'ticket_purchase' LIMIT 1), id, 'C', 5 FROM ledger.ledger_accounts WHERE code = 'TICKET_SALES_CLEARING'`, "clearing_not_empty"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t)
			if _, err := e.svc.Buy(ctx, e.player(t, 500), 2, "k"); err != nil {
				t.Fatal(err)
			}
			e.tamper(t, tc.sql)
			r, err := e.svc.Reconcile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if r.OK || len(r.Mismatches[tc.want]) == 0 {
				t.Fatalf("want %s, got %+v", tc.want, r.Mismatches)
			}
		})
	}
}

func TestBuy_DebtAndTwoSplitsForOneInstantAreRefused(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	owes := e.player(t, 500)
	// a reversed top-up left KES 20 owed
	e.tamper(t, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes, user_id)
		SELECT (SELECT id FROM ledger.ledger_journals ORDER BY created_at LIMIT 1), id, 'D', 20, $1 FROM ledger.ledger_accounts WHERE code = 'PLAYER_DEBT'`, owes)
	if _, err := e.svc.Buy(ctx, owes, 1, "in-debt"); !errors.Is(err, tickets.ErrInDebt) {
		t.Fatalf("a player in debt bought: %v", err)
	}

	if e.balance(t, owes) != 500 {
		t.Fatal("a refused purchase charged")
	}

	// two splits cannot start at the same instant: the second is refused whole
	at := time.Date(2030, 2, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := e.svc.SavePlan(ctx, middlePlan(at), "staff:admin", "first"); err != nil {
		t.Fatal(err)
	}
	rules := e.count(t, `SELECT count(*) FROM draws.pool_rules`)
	if _, _, err := e.svc.SavePlan(ctx, middlePlan(at), "staff:admin", "second"); !errors.Is(err, tickets.ErrConfig) {
		t.Fatalf("a second split from the same instant: %v", err)
	}
	if e.count(t, `SELECT count(*) FROM draws.pool_rules`) != rules {
		t.Fatal("the refused split left pool rules behind")
	}
}

// Under the charity split (migration 00073, ADR 0058) each ticket owes KES 15 to charity, credits the company 24 and the
// jackpots 5/3/2/1; a refund takes the charity share back too, and the reconciliation checks it.
func TestBuy_TheCharitySplitOwesFifteenShillingsATicketToCharity(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	u := e.player(t, 500)
	owed := func() int {
		return e.count(t, `SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)::int
			FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = $1`, "CHARITY_PAYABLE")
	}
	credited := func(code string) int {
		return e.count(t, `SELECT coalesce(sum(e.amount_kes), 0)::int FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id
			JOIN ledger.ledger_journals j ON j.id = e.journal_id WHERE a.code = $1 AND e.direction = 'C' AND j.kind = 'ticket_allocation'`, code)
	}
	p, err := e.svc.Buy(ctx, u, 2, "charity")
	if err != nil || p.Tickets[0].ConfigVersion != 2 {
		t.Fatalf("buy %+v %v", p, err)
	}
	if got := owed(); got != 30 {
		t.Fatalf("owed to charity %d, want 30", got)
	}
	for code, want := range map[string]int{"TICKET_REVENUE": 48, "PRIZE_POOL_DAILY": 10, "PRIZE_POOL_WEEKLY": 6, "PRIZE_POOL_MONTHLY": 4, "PRIZE_POOL_QUARTERLY": 2} {
		if got := credited(code); got != want {
			t.Errorf("%s credited %d, want %d", code, got, want)
		}
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("reconcile %+v %v", r, err)
	}
	if _, err := e.svc.Refund(ctx, p.Tickets[0].ID, "staff:admin", "bought by mistake"); err != nil {
		t.Fatal(err)
	}
	if got := owed(); got != 15 {
		t.Fatalf("owed to charity after a refund %d, want 15", got)
	}
	if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("reconcile after the refund %+v %v", r, err)
	}
}

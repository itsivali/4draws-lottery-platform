//go:build integration

package jackpots_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
)

var manager = jackpots.Operator{ID: "staff:0192f000-0000-7000-8000-0000000000aa", Name: "Achieng Otieno"}

type env struct {
	pool *pgxpool.Pool
	clk  *clock.Manual
	svc  *jackpots.Service
}

func setup(t *testing.T) *env {
	t.Helper()
	pool := testpg.Pool(t, "app_api")
	clk := clock.NewManual(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC))
	return &env{pool: pool, clk: clk, svc: jackpots.NewService(pool, clk, ledger.NewStore(), audit.NewWriter())}
}

func (e *env) account(t *testing.T, code string) int64 {
	t.Helper()
	var b int64
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)
		FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = $1`, code).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func in(pool, typ string, kes int64) jackpots.FundingInput {
	return jackpots.FundingInput{Pool: pool, FundingType: typ, AmountKES: kes, Source: "mpesa", Reference: "SJA1ABCDE2",
		FundedOn: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), Description: "seed money"}
}

func TestFund_RecordsTheEntryAndItsJournalTogetherAsManual(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	f, err := e.svc.Fund(ctx, in("weekly", ledger.FundingOpening, 250_000), manager, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if f.EntryMethod != "manual" || f.Verified || f.RecordedBy != manager.ID || f.RecordedByName != manager.Name || f.JournalID == "" ||
		f.Source != "mpesa" || f.Reference != "SJA1ABCDE2" || f.FundedOn != "2026-12-03" {
		t.Fatalf("funding %+v", f)
	}
	if e.account(t, "PRIZE_POOL_WEEKLY") != 250_000 || e.account(t, "JACKPOT_FUNDING") != -250_000 {
		t.Fatal("the journal did not credit the weekly jackpot from the company's funding")
	}
	// the other three jackpots are untouched: four separate pools
	for _, p := range []string{"DAILY", "MONTHLY", "QUARTERLY"} {
		if e.account(t, "PRIZE_POOL_"+p) != 0 {
			t.Fatalf("%s moved", p)
		}
	}
	var desc string
	if err := e.pool.QueryRow(ctx, `SELECT description FROM ledger.ledger_journals WHERE id = $1`, f.JournalID).Scan(&desc); err != nil ||
		!strings.Contains(desc, "not independently verified") {
		t.Fatalf("journal description %q %v", desc, err)
	}
	var details string
	if err := e.pool.QueryRow(ctx, `SELECT details::text FROM audit.audit_log WHERE action = 'jackpot.funding.record' AND entity_id = $1`, f.ID).Scan(&details); err != nil ||
		!strings.Contains(details, `"independently_verified": false`) {
		t.Fatalf("audit %s %v", details, err)
	}
	// the same key returns the same entry
	if again, err := e.svc.Fund(ctx, in("weekly", ledger.FundingOpening, 250_000), manager, "k1"); err != nil || again.ID != f.ID {
		t.Fatalf("replay %+v %v", again, err)
	}
	// one live opening funding per pool; additional funding as often as needed
	if _, err := e.svc.Fund(ctx, in("weekly", ledger.FundingOpening, 1), manager, "k2"); !errors.Is(err, jackpots.ErrOpeningExists) {
		t.Fatalf("second opening: %v", err)
	}
	if _, err := e.svc.Fund(ctx, in("weekly", ledger.FundingAdditional, 5_000), manager, "k3"); err != nil {
		t.Fatal(err)
	}
	if e.account(t, "PRIZE_POOL_WEEKLY") != 255_000 {
		t.Fatal("additional funding not added")
	}
}

func TestFund_RefusesBadInputAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	future := in("daily", ledger.FundingAdditional, 10)
	future.FundedOn = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	for want, bad := range map[error]jackpots.FundingInput{
		jackpots.ErrPool:        in("yearly", ledger.FundingOpening, 10),
		jackpots.ErrFundingType: in("daily", "verified", 10),
		jackpots.ErrAmount:      in("daily", ledger.FundingOpening, 0),
		jackpots.ErrFundedOn:    future,
		jackpots.ErrSource: func() jackpots.FundingInput {
			x := in("daily", ledger.FundingOpening, 10)
			x.Source = "cheque"
			return x
		}(),
		jackpots.ErrText: func() jackpots.FundingInput {
			x := in("daily", ledger.FundingOpening, 10)
			x.Reference = strings.Repeat("R", 101)
			return x
		}(),
	} {
		if _, err := e.svc.Fund(ctx, bad, manager, "k-"+want.Error()); !errors.Is(err, want) {
			t.Errorf("%+v: %v, want %v", bad, err, want)
		}
	}
	if _, err := e.svc.Fund(ctx, in("daily", ledger.FundingOpening, 10), jackpots.Operator{}, "k"); !errors.Is(err, jackpots.ErrOperator) {
		t.Errorf("no operator: %v", err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM ledger.jackpot_fundings) + (SELECT count(*) FROM ledger.ledger_journals)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows written %v", n, err)
	}
}

func TestReverse_RecordsAReversalInsteadOfEditingAndOnlyWhileThePoolHoldsTheMoney(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	f, err := e.svc.Fund(ctx, in("daily", ledger.FundingOpening, 1_000), manager, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Reverse(ctx, f.ID, " ", manager); !errors.Is(err, jackpots.ErrReason) {
		t.Fatalf("no reason: %v", err)
	}
	r, err := e.svc.Reverse(ctx, f.ID, "entered on the wrong pool", manager)
	if err != nil || r.ReversedAt == nil || r.ReversalReason != "entered on the wrong pool" || r.ReversalJournal == "" || r.AmountKES != 1_000 {
		t.Fatalf("reversal %+v %v", r, err)
	}
	if e.account(t, "PRIZE_POOL_DAILY") != 0 || e.account(t, "JACKPOT_FUNDING") != 0 {
		t.Fatal("the reversal did not undo the funding")
	}
	if _, err := e.svc.Reverse(ctx, f.ID, "again", manager); !errors.Is(err, jackpots.ErrReversed) {
		t.Fatalf("second reversal: %v", err)
	}
	// once reversed, the pool may be opened again
	g, err := e.svc.Fund(ctx, in("daily", ledger.FundingOpening, 300), manager, "k2")
	if err != nil {
		t.Fatal(err)
	}
	// money already reserved by a draw cannot be reversed out of the pool
	j, _ := ledger.PrizeReservation("0192f000-0000-7000-8000-0000000000dd", "daily", 200)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.NewStore().Post(ctx, tx, j); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Reverse(ctx, g.ID, "too late", manager); !errors.Is(err, jackpots.ErrInsufficient) {
		t.Fatalf("reversal of reserved money: %v", err)
	}
	// the history keeps the funding, its reversal and the new opening, newest first, each with its journal
	h, err := e.svc.History(ctx, "daily", "", 10, "")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, x := range h.Entries {
		kinds[x.Kind]++
		if x.JournalID == "" || x.CreatedBy == "" {
			t.Fatalf("entry %+v", x)
		}
	}
	if kinds["jackpot_funding_opening"] != 2 || kinds["jackpot_funding_reversal"] != 1 || kinds["prize_reservation"] != 2 {
		t.Fatalf("history %+v", kinds)
	}
	jd, err := e.svc.Journal(ctx, r.ReversalJournal)
	if err != nil || jd.Kind != "jackpot_funding_reversal" || len(jd.Lines) != 2 || !strings.Contains(jd.Description, "entered on the wrong pool") {
		t.Fatalf("journal %+v %v", jd, err)
	}
	page, err := e.svc.Fundings(ctx, "daily", 1, "")
	if err != nil || len(page.Fundings) != 1 || page.Fundings[0].ID != g.ID || page.NextBefore == "" {
		t.Fatalf("fundings %+v %v", page, err)
	}
}

func TestOverviews_AreComputedFromTheLedgerPerPool(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	if _, err := e.svc.Fund(ctx, in("monthly", ledger.FundingOpening, 9_000), manager, "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Fund(ctx, in("monthly", ledger.FundingAdditional, 1_000), manager, "k2"); err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	draw := "0192f000-0000-7000-8000-0000000000ee"
	res, _ := ledger.PrizeReservation(draw, "monthly", 10_000)
	award, _ := ledger.PrizeAward(draw, "monthly", 7_000, 2_000)
	carry, _ := ledger.JackpotCarryForward(draw, "monthly", 1_000)
	for _, j := range []ledger.Journal{res, award, carry} {
		if _, err := ls.Post(ctx, tx, j); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	os, err := e.svc.Overviews(ctx)
	if err != nil || len(os) != 4 {
		t.Fatalf("%+v %v", os, err)
	}
	m := os[2]
	if m.Pool != "monthly" || m.OpeningFundingKES != 9_000 || m.AdditionalFundKES != 1_000 || m.ReservedTotalKES != 10_000 || m.AwardedKES != 7_000 ||
		m.CompanyShareKES != 2_000 || m.CarriedForwardKES != 1_000 || m.AvailableKES != 1_000 || m.ReservedKES != 0 || m.OutstandingKES != 7_000 ||
		m.NetKES != 1_000 {
		t.Fatalf("monthly %+v", m)
	}
	if os[0].AvailableKES != 0 || os[1].AvailableKES != 0 || os[3].AvailableKES != 0 {
		t.Fatalf("other pools moved: %+v", os)
	}
	avail, err := e.svc.Available(ctx)
	if err != nil || avail["monthly"] != 1_000 {
		t.Fatalf("available %+v %v", avail, err)
	}
}

func TestPoolRules_NewVersionsStartFromNowAndAreAudited(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	pool := e.pool
	svc := draws.NewService(pool, e.clk, nil, nil, ledger.NewStore())
	rule := draws.PoolRule{DrawType: "weekly", PayoutBps: 7000, CompanyBps: 2000, Weights: []int{60, 30, 10},
		EffectiveFrom: time.Date(2030, 12, 7, 0, 0, 0, 0, time.UTC)}
	got, err := svc.NewPoolRule(ctx, rule, "staff:admin", "a bigger carry for the weekly jackpot", audit.NewWriter())
	if err != nil || got.Version != 3 || got.CarryBps != 1000 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []draws.PoolRule{
		{DrawType: "weekly", PayoutBps: 9000, CompanyBps: 2000, Weights: []int{1}, EffectiveFrom: rule.EffectiveFrom},
		{DrawType: "weekly", PayoutBps: 8000, CompanyBps: 2000, Weights: nil, EffectiveFrom: rule.EffectiveFrom},
		{DrawType: "weekly", PayoutBps: 8000, CompanyBps: 2000, Weights: []int{1}, EffectiveFrom: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{DrawType: "yearly", PayoutBps: 8000, CompanyBps: 2000, Weights: []int{1}, EffectiveFrom: rule.EffectiveFrom},
	} {
		if _, err := svc.NewPoolRule(ctx, bad, "staff:admin", "bad", audit.NewWriter()); !errors.Is(err, draws.ErrPoolRule) {
			t.Errorf("%+v accepted: %v", bad, err)
		}
	}
	rules, err := svc.PoolRules(ctx)
	// four from 00062, four from 00073 (the charity split), and the one this test added
	if err != nil || len(rules) != 9 {
		t.Fatalf("%d rules %v", len(rules), err)
	}
}

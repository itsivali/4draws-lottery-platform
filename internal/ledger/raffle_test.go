package ledger_test

import (
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

var split = ledger.Split{Daily: 10, Weekly: 8, Monthly: 6, Quarterly: 6, Operator: 20}

func sides(j ledger.Journal) map[string]int64 {
	m := map[string]int64{}
	for _, e := range j.Entries {
		m[string(e.Dir)+":"+e.Account] += e.AmountKES
	}
	return m
}

func same(t *testing.T, got, want map[string]int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("entries %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("entries %v, want %v", got, want)
		}
	}
}

func TestTicketPurchaseAndAllocation_AllocateThePriceExactlyOnce(t *testing.T) {
	p, err := ledger.TicketPurchase("t1", "u1", 50)
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(p.Journal), map[string]int64{"D:WALLET_LIABILITY": 50, "C:TICKET_SALES_CLEARING": 50})
	if p.WalletDelta() != -50 || p.WalletTxs[0].Kind != "ticket" || p.Journal.Entries[0].UserID != "u1" {
		t.Fatalf("wallet %+v", p)
	}
	a, err := ledger.TicketAllocation("t1", split)
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(a), map[string]int64{"D:TICKET_SALES_CLEARING": 50, "C:PRIZE_POOL_DAILY": 10, "C:PRIZE_POOL_WEEKLY": 8,
		"C:PRIZE_POOL_MONTHLY": 6, "C:PRIZE_POOL_QUARTERLY": 6, "C:TICKET_REVENUE": 20})
	if a.Kind != "ticket_allocation" || a.RefType != "ticket" || a.RefID != "t1" {
		t.Fatalf("journal %+v", a)
	}
	// a zero part posts no entry rather than a zero one
	a, err = ledger.TicketAllocation("t2", ledger.Split{Daily: 50})
	if err != nil || len(a.Entries) != 2 {
		t.Fatalf("%v %+v", err, a)
	}
	if _, err := ledger.TicketAllocation("t3", ledger.Split{Daily: -1, Weekly: 51}); err == nil {
		t.Fatal("negative part accepted")
	}
}

func TestTicketRefund_TakesBackExactlyTheAllocation(t *testing.T) {
	p, err := ledger.TicketRefund("t1", "u1", split, "bought twice by mistake")
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(p.Journal), map[string]int64{"C:WALLET_LIABILITY": 50, "D:PRIZE_POOL_DAILY": 10, "D:PRIZE_POOL_WEEKLY": 8,
		"D:PRIZE_POOL_MONTHLY": 6, "D:PRIZE_POOL_QUARTERLY": 6, "D:TICKET_REVENUE": 20})
	if p.WalletDelta() != 50 || p.Journal.Description != "bought twice by mistake" {
		t.Fatalf("%+v", p)
	}
}

func TestJackpotFunding_IsTheCompanysExpenseAndReversesExactly(t *testing.T) {
	j, err := ledger.JackpotFunding("f1", "weekly", ledger.FundingOpening, 100_000, "seed")
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(j), map[string]int64{"D:JACKPOT_FUNDING": 100_000, "C:PRIZE_POOL_WEEKLY": 100_000})
	if j.Kind != "jackpot_funding_opening" || j.RefType != "jackpot_funding" {
		t.Fatalf("%+v", j)
	}
	if j, _ := ledger.JackpotFunding("f2", "daily", ledger.FundingAdditional, 1, ""); j.Kind != "jackpot_funding_additional" {
		t.Fatalf("%+v", j)
	}
	r, err := ledger.JackpotFundingReversal("f1", "weekly", 100_000, "wrong pool")
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(r), map[string]int64{"C:JACKPOT_FUNDING": 100_000, "D:PRIZE_POOL_WEEKLY": 100_000})
	for _, bad := range []func() error{
		func() error { _, err := ledger.JackpotFunding("f", "yearly", ledger.FundingOpening, 1, ""); return err },
		func() error { _, err := ledger.JackpotFunding("f", "daily", "verified", 1, ""); return err },
		func() error { _, err := ledger.JackpotFunding("f", "daily", ledger.FundingOpening, 0, ""); return err },
		func() error { _, err := ledger.JackpotFunding("f", "daily", ledger.FundingOpening, -5, ""); return err },
	} {
		if bad() == nil {
			t.Fatal("invalid funding accepted")
		}
	}
}

func TestDrawJournals_MoveMoneyBetweenAJackpotsOwnAccounts(t *testing.T) {
	res, _ := ledger.PrizeReservation("d1", "monthly", 1000)
	same(t, sides(res), map[string]int64{"D:PRIZE_POOL_MONTHLY": 1000, "C:PRIZE_RESERVED_MONTHLY": 1000})
	rel, _ := ledger.PrizeReservationRelease("d1", "monthly", 1000)
	same(t, sides(rel), map[string]int64{"C:PRIZE_POOL_MONTHLY": 1000, "D:PRIZE_RESERVED_MONTHLY": 1000})
	cf, _ := ledger.JackpotCarryForward("d1", "monthly", 7)
	same(t, sides(cf), map[string]int64{"C:PRIZE_POOL_MONTHLY": 7, "D:PRIZE_RESERVED_MONTHLY": 7})
	aw, err := ledger.PrizeAward("d1", "monthly", 793, 200)
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(aw), map[string]int64{"D:PRIZE_RESERVED_MONTHLY": 993, "C:PRIZES_PAYABLE_MONTHLY": 793, "C:JACKPOT_COMPANY_SHARE": 200})
	if aw, err := ledger.PrizeAward("d2", "daily", 0, 5); err != nil || len(aw.Entries) != 2 {
		t.Fatalf("company only: %v %+v", err, aw)
	}
	if _, err := ledger.PrizeAward("d3", "daily", 0, 0); err == nil {
		t.Fatal("empty award accepted")
	}
}

func TestPoolAccounts_AreFourSeparateSets(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range ledger.Pools {
		for _, a := range []string{ledger.PoolAccount(p), ledger.ReservedAccount(p), ledger.PayableAccount(p)} {
			if a == "" || seen[a] {
				t.Fatalf("pool %s account %q missing or shared", p, a)
			}
			seen[a] = true
		}
	}
	if ledger.PoolAccount("yearly") != "" {
		t.Fatal("unknown pool has an account")
	}
}

// The charity share (ADR 0058) is credited to CHARITY_PAYABLE with the ticket's allocation, and a refund takes exactly
// that back.
func TestCharityShare_IsOwedFromEachTicketAndRefundedExactly(t *testing.T) {
	s := ledger.Split{Daily: 5, Weekly: 3, Monthly: 2, Quarterly: 1, Operator: 24, Charity: 15}
	if s.Total() != 50 {
		t.Fatalf("total %d", s.Total())
	}
	a, err := ledger.TicketAllocation("t1", s)
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(a), map[string]int64{"D:TICKET_SALES_CLEARING": 50, "C:PRIZE_POOL_DAILY": 5, "C:PRIZE_POOL_WEEKLY": 3,
		"C:PRIZE_POOL_MONTHLY": 2, "C:PRIZE_POOL_QUARTERLY": 1, "C:TICKET_REVENUE": 24, "C:CHARITY_PAYABLE": 15})
	r, err := ledger.TicketRefund("t1", "u1", s, "operator error")
	if err != nil {
		t.Fatal(err)
	}
	same(t, sides(r.Journal), map[string]int64{"D:PRIZE_POOL_DAILY": 5, "D:PRIZE_POOL_WEEKLY": 3, "D:PRIZE_POOL_MONTHLY": 2,
		"D:PRIZE_POOL_QUARTERLY": 1, "D:TICKET_REVENUE": 24, "D:CHARITY_PAYABLE": 15, "C:WALLET_LIABILITY": 50})
	if err := (ledger.Split{Daily: 50, Charity: -1}).Validate(); err == nil {
		t.Fatal("a negative charity share was accepted")
	}
}

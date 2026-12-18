//go:build integration

package draws_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"testing"

	"pgregory.net/rapid"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// TestTicketsAndDraws_Property_RandomDaysKeepEveryReconciliationClean plays random sequences of what happens to money
// around the draws: players buy tickets (some cannot afford them, some hit the daily cap), staff refund some, jackpots
// are funded, time passes across day, week, month, quarter and year ends, and officials sign and approve some draws
// while others are left to be voided and rerun. After every step the
// ledger balances and every wallet is never negative and equals both its transactions and its ledger liability; after
// every sequence the draw and ticket reconciliations are clean.
func TestTicketsAndDraws_Property_RandomDaysKeepEveryReconciliationClean(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 28, 9, 0)) // the week, the month, the quarter and the year all end within days
	e.schedule(t)
	var players []string
	rapid.Check(t, func(rt *rapid.T) {
		mine := []string{e.player(t, 2_000), e.player(t, 300), e.player(t, 50)}
		players = append(players, mine...)
		var bought []tickets.Ticket

		rt.Repeat(map[string]func(*rapid.T){
			"buy": func(rt *rapid.T) {
				u := rapid.SampledFrom(mine).Draw(rt, "player")
				n := rapid.IntRange(1, 10).Draw(rt, "tickets")
				before := e.walletBalance(t, u)
				p, err := e.tickets.Buy(ctx, u, n, fmt.Sprint("prop-", seq.Add(1)))
				switch {
				case err == nil:
					if p.TotalKES != p.UnitPrice*int64(n) || len(p.Tickets) != n || p.BalanceKES != before-p.TotalKES || e.walletBalance(t, u) != p.BalanceKES {
						rt.Fatalf("purchase of %d with KES %d: %+v", n, before, p)
					}
					bought = append(bought, p.Tickets...)
				case errors.Is(err, tickets.ErrInsufficientFunds):
					if before >= 50*int64(n) {
						rt.Fatalf("%d tickets refused with KES %d in the wallet", n, before)
					}
				case errors.Is(err, tickets.ErrDailyCap), errors.Is(err, tickets.ErrDrawClosed):
				default:
					rt.Fatalf("buy: %v", err)
				}
				if errors.Is(err, tickets.ErrInsufficientFunds) || errors.Is(err, tickets.ErrDailyCap) || errors.Is(err, tickets.ErrDrawClosed) {
					if got := e.walletBalance(t, u); got != before {
						rt.Fatalf("a refused purchase moved KES %d", before-got)
					}
				}
			},
			"refund": func(rt *rapid.T) {
				if len(bought) == 0 {
					return // nothing to act on yet
				}
				i := rapid.IntRange(0, len(bought)-1).Draw(rt, "ticket")
				tk := bought[i]
				bought = append(bought[:i], bought[i+1:]...)
				before := e.walletBalance(t, tk.UserID)
				r, err := e.tickets.Refund(ctx, tk.ID, "staff:x", "property test")
				switch {
				case err == nil:
					if r.Status != "refunded" || e.walletBalance(t, tk.UserID) != before+50 {
						rt.Fatalf("refund %+v: KES %d → %d", r, before, e.walletBalance(t, tk.UserID))
					}
				case errors.Is(err, tickets.ErrNotRefundable):
					if e.walletBalance(t, tk.UserID) != before {
						rt.Fatal("a refused refund moved money")
					}
				default:
					rt.Fatalf("refund: %v", err)
				}
			},
			"fund": func(rt *rapid.T) {
				e.fund(t, rapid.SampledFrom(draws.Types).Draw(rt, "pool"), rapid.Int64Range(1, 5_000).Draw(rt, "kes"))
			},
			"time": func(rt *rapid.T) {
				e.clk.Set(e.now(t).Add(time.Duration(rapid.IntRange(1, 36*60).Draw(rt, "minutes")) * time.Minute))
				e.schedule(t)
			},
			"sign": func(rt *rapid.T) {
				for _, id := range e.drawIDs(t, "frozen") {
					for _, official := range []string{"operator:alice", "operator:bob"} {
						if _, err := e.svc.Sign(ctx, id, official); err != nil && !errors.Is(err, draws.ErrTooLate) && !errors.Is(err, draws.ErrMethod) {
							rt.Fatalf("sign %s: %v", id, err)
						}
					}
				}
			},
			"approve": func(rt *rapid.T) {
				for _, id := range e.drawIDs(t, "conducted") {
					for _, official := range []string{"operator:carol", "operator:dave"} {
						if _, err := e.svc.Approve(ctx, id, official); err != nil && !errors.Is(err, draws.ErrMethod) {
							rt.Fatalf("approve %s: %v", id, err)
						}
					}
				}
			},
			"": func(rt *rapid.T) {
				var debits, credits int64
				if err := e.pool.QueryRow(ctx, `SELECT coalesce(sum(amount_kes) FILTER (WHERE direction = 'D'), 0)::bigint,
					coalesce(sum(amount_kes) FILTER (WHERE direction = 'C'), 0)::bigint FROM ledger.ledger_entries`).Scan(&debits, &credits); err != nil || debits != credits {
					rt.Fatalf("ledger: debits %d, credits %d %v", debits, credits, err)
				}
				for _, u := range mine {
					var bal, txSum, liability int64
					if err := e.pool.QueryRow(ctx, `SELECT coalesce((SELECT balance_kes FROM wallet.wallets WHERE user_id = $1), 0),
						coalesce((SELECT sum(amount_kes) FROM wallet.wallet_transactions WHERE user_id = $1), 0)::bigint,
						coalesce((SELECT sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END) FROM ledger.ledger_entries e
						          JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = 'WALLET_LIABILITY' AND e.user_id = $1), 0)::bigint`,
						u).Scan(&bal, &txSum, &liability); err != nil {
						rt.Fatal(err)
					}
					if bal < 0 || bal != txSum || bal != liability {
						rt.Fatalf("player %s: balance %d, transactions %d, ledger %d", u, bal, txSum, liability)
					}
				}
			},
		})
		// the reconciliations read the whole database: once a sequence, not after every step
		if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
			rt.Fatalf("draw reconciliation %+v %v", r, err)
		}
		if r, err := e.tickets.Reconcile(ctx); err != nil || !r.OK {
			rt.Fatalf("ticket reconciliation %+v %v", r, err)
		}
	})
	t.Logf("%d players; the clock ended at %s", len(players), clock.InNairobi(e.now(t)).Format(time.RFC3339))
}

func (e *env) walletBalance(t *testing.T, user string) int64 {
	t.Helper()
	var b int64
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce((SELECT balance_kes FROM wallet.wallets WHERE user_id = $1), 0)`, user).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *env) drawIDs(t *testing.T, status string) []string {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT id::text FROM draws.draws WHERE status = $1 ORDER BY created_at`, status)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

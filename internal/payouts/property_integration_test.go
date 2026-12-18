//go:build integration

package payouts_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"pgregory.net/rapid"

	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
	"github.com/itsivali/4draws-lottery-platform/internal/payouts"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// b2cFaults are the ways M-Pesa can answer a payout (TestWithdrawal_FaultMatrix has what each one should end as).
var b2cFaults = func() []darajamock.B2CFault {
	claimSuccess := 0
	return []darajamock.B2CFault{
		{}, {}, {}, // mostly it works
		{RequestHTTP: 400},
		{LostAnswer: true},
		{ResultCode: 2001},
		{ResultTimeout: true},
		{ResultCode: 1, ClaimResultCode: &claimSuccess},
		{DropResult: true},
		{DuplicateResult: true},
		{StatusAmountKES: 1},
		{RequestHTTP: 503},
	}
}()

// TestPayouts_Property_RandomWithdrawalsFaultsAndDebtNeverLoseOrPayTwice plays random sequences of top-ups,
// withdrawals of any size (the large ones held for two approvals, then approved or rejected), every way M-Pesa can
// answer a payout, and reversed top-ups that leave players in debt. After every step the payout reconciliation is
// clean, the ledger balances, every wallet is never negative and equals its transactions and its ledger liability,
// M-Pesa paid no payout twice, a payout M-Pesa paid is never failed (refunded) and one marked succeeded was paid, and
// a refused request moves no money.
func TestPayouts_Property_RandomWithdrawalsFaultsAndDebtNeverLoseOrPayTwice(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	minKES, maxKES := e.svc.WithdrawalBounds()
	seen := map[string]int{}
	rapid.Check(t, func(rt *rapid.T) {
		players := []string{e.player(t, 0), e.player(t, 0)}

		rt.Repeat(map[string]func(*rapid.T){
			"topup": func(rt *rapid.T) {
				u := rapid.SampledFrom(players).Draw(rt, "player")
				debt := e.debt(t, u)
				pay := e.credit(t, u, rapid.Int64Range(50, 260_000).Draw(rt, "gross"))
				// a credited top-up pays back what the player owes first, as the payments service does
				if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
					_, err := wallet.NewService(ledger.NewStore()).RecoverDebt(ctx, tx, u, pay)
					return err
				}); err != nil {
					rt.Fatalf("recover debt: %v", err)
				}
				if after := e.debt(t, u); after > debt || (debt > 0 && after == debt) {
					rt.Fatalf("debt %d before a top-up, %d after", debt, after)
				}
			},
			"withdraw": func(rt *rapid.T) {
				u := rapid.SampledFrom(players).Draw(rt, "player")
				amount := rapid.Int64Range(minKES, maxKES).Draw(rt, "amount")
				e.mock.SetNextB2CFault(rapid.SampledFrom(b2cFaults).Draw(rt, "fault"))
				before := e.balance(t, u)
				p, replayed, err := e.svc.RequestWithdrawal(ctx, u, amount, fmt.Sprint("prop-", seq.Add(1)))
				switch {
				case err == nil:
					seen["requested"]++
					if replayed || e.balance(t, u) != before-amount {
						rt.Fatalf("withdrawal of %d from %d: balance %d, replayed %v", amount, before, e.balance(t, u), replayed)
					}
					if p.State != "held" {
						e.run(t, p.ID)
					}
				case errors.Is(err, payouts.ErrInsufficientFunds):
					if before >= amount && e.debt(t, u) == 0 {
						rt.Fatalf("%d refused with %d in the wallet", amount, before)
					}
				case errors.Is(err, payouts.ErrInDebt):
					if e.debt(t, u) == 0 {
						rt.Fatal("refused as in debt without a debt")
					}
				case errors.Is(err, payouts.ErrDailyLimit):
				default:
					rt.Fatalf("withdraw: %v", err)
				}
				if err != nil {
					seen["refused: "+err.Error()]++
				}
				if err != nil && e.balance(t, u) != before {
					rt.Fatalf("a refused withdrawal moved KES %d", before-e.balance(t, u))
				}
			},
			"approve": func(rt *rapid.T) {
				held, _, err := e.svc.InState(ctx, "held", 50, "")
				if err != nil {
					rt.Fatal(err)
				}
				if len(held) == 0 {
					return // nothing to act on yet
				}
				p := rapid.SampledFrom(held).Draw(rt, "payout")
				e.mock.SetNextB2CFault(rapid.SampledFrom(b2cFaults).Draw(rt, "fault"))
				for _, staff := range []string{"staff:alice", "staff:bob"} {
					if _, err := e.svc.Approve(ctx, p.ID, staff); err != nil && !errors.Is(err, payouts.ErrPayeeIneligible) {
						rt.Fatalf("approve %s: %v", p.ID, err)
					}
				}
				if st, _, _ := e.state(t, p.ID); st != "held" {
					e.run(t, p.ID)
				}
			},
			"reject": func(rt *rapid.T) {
				held, _, err := e.svc.InState(ctx, "held", 50, "")
				if err != nil {
					rt.Fatal(err)
				}
				if len(held) == 0 {
					return // nothing to act on yet
				}
				p := rapid.SampledFrom(held).Draw(rt, "payout")
				before := e.balance(t, p.UserID)
				if _, err := e.svc.Reject(ctx, p.ID, "staff:bob", "property test"); err != nil {
					rt.Fatalf("reject: %v", err)
				}
				if e.balance(t, p.UserID) != before+p.GrossKES {
					rt.Fatalf("rejected %d: balance %d → %d", p.GrossKES, before, e.balance(t, p.UserID))
				}
			},
			"time": func(rt *rapid.T) {
				e.clk.Advance(time.Duration(rapid.IntRange(1, 30).Draw(rt, "hours")) * time.Hour)
			},
			"reversal": func(rt *rapid.T) {
				e.owe(t, rapid.SampledFrom(players).Draw(rt, "player"), rapid.Int64Range(1, 5_000).Draw(rt, "kes"))
			},
			"": func(rt *rapid.T) {
				if r, err := e.svc.Reconcile(ctx); err != nil || !r.OK {
					rt.Fatalf("payout reconciliation %+v %v", r, err)
				}
				var debits, credits int64
				if err := e.pool.QueryRow(ctx, `SELECT coalesce(sum(amount_kes) FILTER (WHERE direction = 'D'), 0)::bigint,
					coalesce(sum(amount_kes) FILTER (WHERE direction = 'C'), 0)::bigint FROM ledger.ledger_entries`).Scan(&debits, &credits); err != nil || debits != credits {
					rt.Fatalf("ledger: debits %d, credits %d %v", debits, credits, err)
				}
				for _, u := range players {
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
				paid := map[string]int{}
				for _, m := range e.mock.Payouts() {
					if m.Paid {
						paid[m.OriginatorConversationID]++
					}
				}
				rows, err := e.pool.Query(ctx, `SELECT id::text, status, originator_conversation_id FROM payouts.payouts WHERE kind = 'withdrawal'`)
				if err != nil {
					rt.Fatal(err)
				}
				defer rows.Close()
				for rows.Next() {
					var id, status, orig string
					if err := rows.Scan(&id, &status, &orig); err != nil {
						rt.Fatal(err)
					}
					switch {
					case paid[orig] > 1:
						rt.Fatalf("payout %s paid %d times", id, paid[orig])
					case paid[orig] == 1 && status == "failed":
						rt.Fatalf("payout %s was paid by M-Pesa and failed (refunded) too", id)
					case paid[orig] == 0 && status == "succeeded":
						rt.Fatalf("payout %s succeeded but M-Pesa paid nothing", id)
					}
				}
				if err := rows.Err(); err != nil {
					rt.Fatal(err)
				}
			},
		})
	})
	rows, err := e.pool.Query(ctx, `SELECT status || coalesce(' ' || reason, ''), count(*) FROM payouts.payouts GROUP BY 1 ORDER BY 2 DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			t.Fatal(err)
		}
		seen["ended "+st] = n
	}
	t.Logf("what happened: %v", seen)
}

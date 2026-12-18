//go:build integration

package payouts_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
)

// GCA-19: a prize nobody is paying (a winner who cannot be paid, or a failed payout) warns after three days and pages
// after ten, before the Third Schedule's 14 days; one a payout is paying, or has paid, raises nothing.
func TestPrizeUnpaid_APrizeNobodyIsPayingWarnsThenPagesBeforeFourteenDays(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	suspended, failing, paid := e.player(t, 0), e.player(t, 0), e.player(t, 0)
	if _, err := e.pool.Exec(ctx, `UPDATE identity.users SET status = 'suspended' WHERE id = $1`, suspended); err != nil {
		t.Fatal(err)
	}
	drawID, results := e.approvedDraw(t, winner{suspended, 300}, winner{failing, 200}, winner{paid, 100})
	now, err := e.clk.Now(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE draws.draws SET updated_at = $1 WHERE id = $2`, now, drawID); err != nil {
		t.Fatal(err)
	}
	// the first payout created fails, the second succeeds; the suspended winner gets none
	e.mock.SetNextB2CFault(darajamock.B2CFault{ResultCode: 2001})
	if n, err := e.svc.PayPrizes(ctx); err != nil || n != 2 {
		t.Fatalf("created %d %v", n, err)
	}
	for _, r := range results[1:] {
		e.run(t, e.prizePayout(t, r).ID)
	}
	failedOne, other := results[1], results[2]
	if st, _, _ := e.state(t, e.prizePayout(t, failedOne).ID); st != "failed" {
		failedOne, other = other, failedOne
	}
	if st, _, _ := e.state(t, e.prizePayout(t, other).ID); st != "succeeded" {
		t.Fatalf("the other prize %s", st)
	}
	check := alerts.PayoutsCheck(e.pool, e.clk, alerts.DefaultThresholds())
	unpaid := func() map[string]alerts.Alert {
		t.Helper()
		got, err := check.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]alerts.Alert{}
		for _, a := range got {
			if a.Kind == alerts.KindPrizeUnpaid {
				out[a.Subject] = a
			}
		}
		return out
	}
	if got := unpaid(); len(got) != 0 {
		t.Fatalf("at approval %v", got)
	}
	e.clk.Advance(73 * time.Hour)
	got := unpaid()
	never, failed := got[results[0]], got[failedOne]
	if len(got) != 2 || never.Severity != alerts.Warn || !strings.Contains(never.Summary, "KES 300") || !strings.Contains(never.Summary, "never sent") ||
		failed.Severity != alerts.Warn || !strings.Contains(failed.Summary, "payout failed (b2c_failed_2001)") {
		t.Fatalf("after three days %+v", got)
	}
	e.clk.Advance(7 * 24 * time.Hour) // ten days and an hour after approval
	if got := unpaid(); got[results[0]].Severity != alerts.Page || got[failedOne].Severity != alerts.Page {
		t.Fatalf("after ten days %+v", got)
	}
	// paid again by an operator: only the winner who cannot be paid is left
	again, err := e.svc.RetryPrize(ctx, failedOne, "staff:alice")
	if err != nil {
		t.Fatal(err)
	}
	if got := unpaid(); len(got) != 1 || got[results[0]].Subject == "" {
		t.Fatalf("with the retry in flight %+v", got)
	}
	if st := e.run(t, again.ID); st != "succeeded" {
		t.Fatalf("retry %s", st)
	}
	if got := unpaid(); len(got) != 1 {
		t.Fatalf("after the retry %+v", got)
	}
}

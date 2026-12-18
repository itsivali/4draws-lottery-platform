//go:build integration

package draws_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// race starts every f at once (as far as goroutines can) and waits for them all.
func race(fs ...func()) {
	var start, done sync.WaitGroup
	start.Add(1)
	for _, f := range fs {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			f()
		}()
	}
	start.Done()
	done.Wait()
}

// §9.3: purchases still in flight for a period when its freeze runs. Each one either got in before the freeze (its
// numbers are in the frozen manifest) or is refused whole (ErrDrawClosed: no ticket, no number, no money moved).
// No ticket is lost from the manifest and none is in it twice.
func TestRaces_PurchasesAgainstTheFreeze(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 23, 59))
	for _, typ := range draws.Types {
		must(e.svc.SetMethod(ctx, typ, draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	}
	e.fund(t, "daily", 5_000)
	const n = 16
	users := make([]string, n)
	for i := range users {
		users[i] = e.player(t, 1_000)
	}
	e.buy(t, users[0], 1) // the period has a ticket before the race
	// the purchases read 23:59 (still the 14th); the freeze is run as if the clock had passed 00:05
	results := make([]error, n)
	fs := []func(){}
	for i := range n {
		fs = append(fs, func() { _, results[i] = e.tickets.Buy(ctx, users[i], 1, fmt.Sprint("race-", i)) })
	}
	fs = append(fs, func() {
		e.clk.Set(nairobi(2026, 12, 15, 0, 6))
		if err := e.svc.Schedule(ctx); err != nil {
			t.Error(err)
		}
	})
	race(fs...)

	bought, refused := 1, 0
	for i, err := range results {
		switch {
		case err == nil:
			bought++
		case errors.Is(err, tickets.ErrDrawClosed):
			refused++
			if c := e.count(t, `SELECT count(*) FROM tickets.purchases WHERE idempotency_key = $1`, fmt.Sprint("race-", i)); c != 0 {
				t.Fatalf("a refused purchase left %d rows", c)
			}
		default:
			t.Fatalf("purchase %d: %v", i, err)
		}
	}
	d := e.draw(t, "daily", "2026-12-14", "frozen")
	inPeriod := e.count(t, `SELECT count(*) FROM tickets.ticket_draws td JOIN tickets.tickets tk ON tk.id = td.ticket_id
		WHERE td.draw_type = 'daily' AND td.period_start = '2026-12-14' AND tk.status = 'paid'`)
	entries := e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1`, d.ID)
	distinct := e.count(t, `SELECT count(DISTINCT ticket_id) FROM draws.draw_entries WHERE draw_id = $1`, d.ID)
	// a purchase that read 23:59 but reached the period after the freeze is refused; one that read 00:06 entered the
	// 15th. Every ticket bought is in exactly one of the two days, and the frozen day's are exactly its manifest.
	next := e.count(t, `SELECT count(*) FROM tickets.ticket_draws WHERE draw_type = 'daily' AND period_start = '2026-12-15'`)
	if entries != inPeriod || distinct != entries || inPeriod+next != bought || bought+refused != n+1 {
		t.Fatalf("bought %d refused %d; the 14th holds %d tickets, the manifest %d (%d distinct), the 15th %d",
			bought, refused, inPeriod, entries, distinct, next)
	}
	if late := e.count(t, `SELECT count(*) FROM tickets.ticket_draws td JOIN tickets.tickets tk ON tk.id = td.ticket_id
		JOIN draws.draws d ON d.draw_type = td.draw_type AND d.period_start = td.period_start AND d.status <> 'voided'
		WHERE td.period_start = '2026-12-14' AND td.draw_type = 'daily' AND tk.created_at > d.frozen_at`); late != 0 {
		t.Fatalf("%d tickets joined the frozen day after its freeze", late)
	}
	// the money: every paid ticket debited once, every refused purchase debited nothing
	if spent := e.count(t, `SELECT coalesce(sum(total_kes), 0) FROM tickets.purchases`); spent != 50*bought {
		t.Fatalf("KES %d taken for %d tickets", spent, bought)
	}
	m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	if !m.Verified || m.EntryCount != entries {
		t.Fatalf("manifest %+v", m)
	}
}

// §9.3: refunds racing the freeze. Each ticket ends either refunded (and out of the manifest, its number a gap) or
// frozen into the manifest (and its refund refused), never both and never neither.
func TestRaces_RefundsAgainstTheFreeze(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 12, 0))
	must(e.svc.SetMethod(ctx, "daily", draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	e.fund(t, "daily", 5_000)
	var ids []string
	for range 6 {
		for _, tk := range e.buy(t, e.player(t, 1_000), 2) {
			ids = append(ids, tk.ID)
		}
	}
	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	results := make([]error, len(ids))
	fs := []func(){}
	for i, id := range ids {
		fs = append(fs, func() { _, results[i] = e.tickets.Refund(ctx, id, "staff:support", "asked for it back") })
	}
	fs = append(fs, func() {
		if err := e.svc.Schedule(ctx); err != nil {
			t.Error(err)
		}
	})
	race(fs...)

	// The draw freezes with the tickets that stayed in; if every refund won, it had no entries and was voided instead.
	status := ""
	if err := e.pool.QueryRow(ctx, `SELECT status FROM draws.draws WHERE draw_type = 'daily' AND period_start = '2026-12-14'
		ORDER BY created_at DESC LIMIT 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "frozen" && status != "voided" {
		t.Fatalf("daily draw 2026-12-14 is %s, want frozen or voided", status)
	}
	d := e.draw(t, "daily", "2026-12-14", status)
	refunded := 0
	for i, id := range ids {
		in := e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1 AND ticket_id = $2`, d.ID, id)
		status := ""
		if err := e.pool.QueryRow(ctx, `SELECT status FROM tickets.tickets WHERE id = $1`, id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		switch {
		case results[i] == nil && status == "refunded" && in == 0:
			refunded++
		case errors.Is(results[i], tickets.ErrNotRefundable) && status == "paid" && in == 1:
		default:
			t.Fatalf("ticket %s: refund %v, status %s, in the manifest %d times", id, results[i], status, in)
		}
	}
	if e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1`, d.ID) != len(ids)-refunded {
		t.Fatalf("%d refunded of %d, manifest %d", refunded, len(ids), e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1`, d.ID))
	}
	if (status == "voided") != (refunded == len(ids)) {
		t.Fatalf("draw %s with %d of %d tickets refunded", status, refunded, len(ids))
	}
	e.reconcileOK(t)
}

// The other end of the race above, made certain: every ticket is refunded before the freeze, so the draw has no
// entries and is voided, and the books still balance.
func TestRaces_EveryRefundBeforeTheFreeze(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 12, 0))
	must(e.svc.SetMethod(ctx, "daily", draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	e.fund(t, "daily", 5_000)
	var ids []string
	for range 3 {
		for _, tk := range e.buy(t, e.player(t, 1_000), 2) {
			ids = append(ids, tk.ID)
		}
	}
	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	for _, id := range ids {
		if _, err := e.tickets.Refund(ctx, id, "staff:support", "asked for it back"); err != nil {
			t.Fatal(err)
		}
	}
	e.schedule(t)

	d := e.draw(t, "daily", "2026-12-14", "voided")
	if n := e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1`, d.ID); n != 0 {
		t.Fatalf("voided draw has %d entries", n)
	}
	e.reconcileOK(t)
}

// §9.3: purchases racing the switch to four_distinct while the current draws are digital. Each purchase is either
// sold under mixed_sandbox before the switch, or refused whole after it; none is recorded as four_distinct, and none
// is half written.
func TestRaces_PurchasesAgainstThePolicySwitch(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 17, 10, 0))
	e.schedule(t) // the draws open digital
	const n = 12
	users := make([]string, n)
	for i := range users {
		users[i] = e.player(t, 1_000)
	}
	results := make([]error, n)
	fs := []func(){}
	for i := range n {
		fs = append(fs, func() { _, results[i] = e.tickets.Buy(ctx, users[i], 1, fmt.Sprint("switch-", i)) })
	}
	fs = append(fs, func() {
		if _, err := e.svc.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "four numbers", "staff:admin"); err != nil {
			t.Error(err)
		}
	})
	race(fs...)
	sold := 0
	for i, err := range results {
		rows := e.count(t, `SELECT count(*) FROM tickets.purchases WHERE idempotency_key = $1`, fmt.Sprint("switch-", i))
		switch {
		case err == nil && rows == 1:
			sold++
		case errors.Is(err, tickets.ErrNotFourPhysical) && rows == 0:
		default:
			t.Fatalf("purchase %d: %v, %d rows", i, err, rows)
		}
	}
	if c := e.count(t, `SELECT count(*) FROM tickets.purchases WHERE numbering_policy = 'four_distinct'`); c != 0 {
		t.Fatalf("%d mixed purchases recorded as four_distinct", c)
	}
	if c := e.count(t, `SELECT count(*) FROM tickets.ticket_draws`); c != 4*sold {
		t.Fatalf("%d participations for %d tickets", c, sold)
	}
	// after the switch every purchase is refused
	if _, err := e.tickets.Buy(ctx, users[0], 1, "after"); !errors.Is(err, tickets.ErrNotFourPhysical) {
		t.Fatalf("after the switch: %v", err)
	}
}

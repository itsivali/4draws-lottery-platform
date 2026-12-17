//go:build integration

package draws_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

func blockerCodes(r draws.Readiness, typ string) map[string]bool {
	out := map[string]bool{}
	for _, b := range r.Blockers {
		if b.DrawType == typ {
			out[b.Code] = true
		}
	}
	return out
}

// AT-03, AT-05, AT-35: readiness reads the persisted draws, not the method rules. Setting every type to physical in
// the middle of December leaves December's digital draws digital; the platform says when the guarantee starts, refuses
// four_distinct sales until then, and is ready once the last digital period has ended.
func TestReadiness_ReadsThePersistedDrawsThroughTheCutover(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 17, 10, 0)) // a Thursday
	e.schedule(t)                               // the current periods' draws open as drand (no rule set)

	r := must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.State != draws.NotReadyState || r.Guaranteed || !r.SalesOpen || r.Policy != draws.PolicyMixedSandbox || r.EligibleFrom != nil {
		t.Fatalf("before any rule: %+v", r)
	}
	for _, d := range r.Draws {
		if !d.Opened || d.Method != draws.MethodDrand || d.Allocation != "at_freeze" || d.Counter.Status != "not_used" ||
			!blockerCodes(r, d.DrawType)["rule_not_physical"] {
			t.Fatalf("%s: %+v", d.DrawType, d)
		}
	}

	for _, typ := range draws.Types {
		must(e.svc.SetMethod(ctx, typ, draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	}
	r = must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.State != draws.TransitionState || r.Guaranteed {
		t.Fatalf("after the rules: %+v", r)
	}
	// the quarter (and month) end last: four-number tickets begin at 00:00 Nairobi on 1 January 2027
	if r.EligibleFrom == nil || !r.EligibleFrom.Equal(nairobi(2027, 1, 1, 0, 0)) {
		t.Fatalf("eligible from %v", r.EligibleFrom)
	}
	for _, d := range r.Draws {
		if d.Method != draws.MethodDrand || d.RuleMethod != draws.MethodPhysical || d.NextMethod != draws.MethodPhysical ||
			!blockerCodes(r, d.DrawType)["current_draw_digital"] {
			t.Fatalf("%s kept its method? %+v", d.DrawType, d)
		}
	}
	// the existing draws really kept their method (AT-05)
	if n := e.count(t, `SELECT count(*) FROM draws.draws WHERE status = 'open' AND selection_method = 'drand'`); n != 4 {
		t.Fatalf("%d open drand draws", n)
	}

	// under four_distinct a ticket bought now would mix methods: refused, before any money moves (AT-04 in sandbox)
	must(e.svc.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "four numbers from now on", "staff:admin"))(t)
	user := e.player(t, 1_000)
	if _, err := e.tickets.Buy(ctx, user, 1, "mixed"); !errors.Is(err, tickets.ErrNotFourPhysical) || !errors.Is(err, draws.ErrNotFourPhysical) {
		t.Fatalf("mixed purchase: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM tickets.purchases`); n != 0 {
		t.Fatalf("%d purchases", n)
	}
	r = must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.SalesOpen || !blockerCodes(r, "")["sales_refused"] {
		t.Fatalf("sales under four_distinct: %+v", r)
	}

	// the daily and weekly draws turn physical first; still not all four
	e.clk.Set(nairobi(2026, 12, 21, 0, 10))
	e.schedule(t)
	r = must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.State != draws.TransitionState || !r.Draws[0].Physical || !r.Draws[1].Physical || r.Draws[2].Physical || r.Draws[3].Physical {
		t.Fatalf("21 December: %+v", r)
	}

	// 1 January 2027: every period new, every draw physical
	e.clk.Set(nairobi(2027, 1, 1, 0, 10))
	e.schedule(t)
	r = must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.State != draws.ReadyState || !r.Guaranteed || !r.SalesOpen || len(r.Blockers) != 0 {
		t.Fatalf("1 January: %+v", r)
	}
	for _, d := range r.Draws {
		if !d.Physical || d.Allocation != "at_purchase" || d.Counter.Status != "not_started" {
			t.Fatalf("%s: %+v", d.DrawType, d)
		}
	}
	tk := e.buy(t, user, 2)
	r = must(e.svc.Readiness(ctx, "sandbox", true))(t)
	for _, d := range r.Draws {
		if d.Counter.Status != "consistent" || d.Counter.Participations != 2 || d.Counter.Unnumbered != 0 || d.Counter.MaxGiven != d.Counter.LastNo {
			t.Fatalf("%s counter after a purchase: %+v", d.DrawType, d.Counter)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM tickets.purchases WHERE numbering_policy = 'four_distinct'`); n != 1 || len(tk) != 2 {
		t.Fatalf("purchases %d tickets %d", n, len(tk))
	}

	// operations stopped: blocked, whatever the draws
	r = must(e.svc.Readiness(ctx, "disabled", false))(t)
	if r.State != draws.BlockedState || r.SalesOpen || !blockerCodes(r, "")["operations_stopped"] {
		t.Fatalf("disabled: %+v", r)
	}
}

// Live mode knows one policy: mixed_sandbox can be neither set nor take effect there.
func TestNumberingPolicy_LiveIsAlwaysFourDistinct(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 17, 10, 0))
	live := e.svc.WithEnvironment(func(context.Context, store.DBTX) (bool, error) { return false, nil })
	if _, err := live.SetNumberingPolicy(ctx, draws.PolicyMixedSandbox, "practice", "staff:admin"); !errors.Is(err, draws.ErrPolicyLive) {
		t.Fatalf("mixed in live: %v", err)
	}
	if _, err := live.SetNumberingPolicy(ctx, "anything", "practice", "staff:admin"); !errors.Is(err, draws.ErrPolicy) {
		t.Fatalf("unknown policy: %v", err)
	}
	if _, err := live.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "", "staff:admin"); !errors.Is(err, draws.ErrReason) {
		t.Fatalf("no reason: %v", err)
	}
	// the migration's mixed_sandbox setting is in force in the sandbox and ignored in live mode
	for _, c := range []struct {
		live bool
		want string
	}{{false, draws.PolicyMixedSandbox}, {true, draws.PolicyFourDistinct}} {
		var got string
		if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
			var err error
			got, err = draws.NumberingPolicy(ctx, tx, c.live)
			return err
		}); err != nil || got != c.want {
			t.Fatalf("live=%v: %q %v", c.live, got, err)
		}
	}
	r := must(e.svc.Readiness(ctx, "live", true))(t)
	if r.Policy != draws.PolicyFourDistinct || r.SalesOpen {
		t.Fatalf("live readiness %+v", r)
	}
	// a policy change is audited
	must(e.svc.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "four numbers from now on", "staff:admin"))(t)
	if n := e.count(t, `SELECT count(*) FROM audit.audit_log WHERE action = 'draws.numbering_set'`); n != 1 {
		t.Fatalf("%d audit events", n)
	}
	rules := must(e.svc.NumberingRules(ctx))(t)
	if len(rules) != 2 || rules[0].Policy != draws.PolicyFourDistinct || rules[1].CreatedBy != "migration:00077" {
		t.Fatalf("rules %+v", rules)
	}
}

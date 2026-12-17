//go:build integration

package draws_test

import (
	"context"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
)

// fired runs a check and returns its alerts of kind.
func fired(t *testing.T, c alerts.Check, kind string) []alerts.Alert {
	t.Helper()
	all, err := c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []alerts.Alert
	for _, a := range all {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// every alert of the four-draw controls says what must stop, which runbook applies and what to keep
func saysWhatStops(t *testing.T, a alerts.Alert, sales, publication, payouts string) {
	t.Helper()
	d := a.Details
	if d["sales"] != sales || d["publication"] != publication || d["payouts"] != payouts || d["runbook"] == "" || d["evidence"] == "" {
		t.Fatalf("%s details %v", a.Kind, d)
	}
}

// A manifest that does not recompute pages: do not print or authorise, keep the evidence.
func TestAlerts_AManifestThatDoesNotMatchPages(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	check := alerts.PhysicalCheck(e.pool, e.clk)
	if got := fired(t, check, alerts.KindManifestMismatch); len(got) != 0 {
		t.Fatalf("before any check: %+v", got)
	}
	e.tamper(t, `UPDATE draws.manifests SET manifest_hash = repeat('1', 64) WHERE draw_id = $1`, d.ID)
	_, _ = e.svc.VerifyManifest(ctx, d.ID, alice) // records the failed check
	got := fired(t, check, alerts.KindManifestMismatch)
	if len(got) != 1 || got[0].Severity != alerts.Page || got[0].Subject != d.ID {
		t.Fatalf("mismatch alerts %+v", got)
	}
	saysWhatStops(t, got[0], "continue", "stop", "stop")
}

// The physical controls raise and clear as the draw moves: a count that disagrees, a slip waiting for its second
// official (warn, then page), and an exception that holds the draw. No alert names a player.
func TestAlerts_PhysicalControlsRaiseAndClear(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	check := alerts.PhysicalCheck(e.pool, e.clk)
	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	b := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b.ID, b.SlipCount, alice))(t)
	must(e.svc.RecordCount(ctx, b.ID, b.SlipCount-1, 1, 0, 0, "one slip missing", alice))(t)
	got := fired(t, check, alerts.KindBatchDiscrepancy)
	if len(got) != 1 || got[0].Severity != alerts.Warn || got[0].Subject != b.ID {
		t.Fatalf("discrepancy alerts %+v", got)
	}
	saysWhatStops(t, got[0], "continue", "stop", "continue")
	must(e.svc.RecordCount(ctx, b.ID, b.SlipCount, 0, 0, 0, "", alice))(t) // found under the printer
	if got := fired(t, check, alerts.KindBatchDiscrepancy); len(got) != 0 {
		t.Fatalf("after the recount: %+v", got)
	}
	b = must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "studio", DrumRef: "DRUM-01", SlipsInDrum: b.SlipCount}, alice))(t)
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	must(e.svc.Authorise(ctx, d.ID, alice))(t)
	must(e.svc.Authorise(ctx, d.ID, bob))(t)
	must(e.svc.Start(ctx, d.ID, carol))(t)

	// a slip recorded and left waiting for its confirmation
	no := refs["b"][0]
	s := must(e.svc.Record(ctx, d.ID, no, "slow", alice))(t)
	if got := fired(t, check, alerts.KindSelectionUnconfirmed); len(got) != 0 {
		t.Fatalf("at once: %+v", got)
	}
	e.clk.Set(e.now(t).Add(alerts.SelectionConfirmWarn + time.Minute))
	if got := fired(t, check, alerts.KindSelectionUnconfirmed); len(got) != 1 || got[0].Severity != alerts.Warn {
		t.Fatalf("after 11 min: %+v", got)
	}
	e.clk.Set(e.now(t).Add(alerts.SelectionConfirmPage))
	if got := fired(t, check, alerts.KindSelectionUnconfirmed); len(got) != 1 || got[0].Severity != alerts.Page {
		t.Fatalf("after an hour: %+v", got)
	}
	must(e.svc.Confirm(ctx, s.ID, no, bob))(t)
	if got := fired(t, check, alerts.KindSelectionUnconfirmed); len(got) != 0 {
		t.Fatalf("after confirmation: %+v", got)
	}

	// the same number announced again holds the draw: an exception pages until it is resolved
	_, err := e.svc.Record(ctx, d.ID, no, "again", alice)
	refuses(t, err, draws.ErrAlreadyDrawn)
	got = fired(t, check, alerts.KindExceptionOpen)
	if len(got) != 1 || got[0].Severity != alerts.Page {
		t.Fatalf("exception alerts %+v", got)
	}
	saysWhatStops(t, got[0], "continue", "stop", "continue")
	for _, a := range must(check.Run(ctx))(t) {
		if phone.MatchString(a.Summary) {
			t.Fatalf("an alert names a phone number: %s", a.Summary)
		}
	}
	must(e.svc.ResolveException(ctx, got[0].Subject, "procedure_repeated", "slip put back by mistake, removed", bob))(t)
	if got := fired(t, check, alerts.KindExceptionOpen); len(got) != 0 {
		t.Fatalf("after resolution: %+v", got)
	}
}

// Under four_distinct, refused sales page with when they resume; an inconsistent counter pages to stop sales.
func TestAlerts_NumberingPagesWhileSalesAreRefused(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 17, 10, 0))
	e.schedule(t) // December's draws open digital
	for _, typ := range draws.Types {
		must(e.svc.SetMethod(ctx, typ, draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	}
	check := alerts.NumberingCheck(func(ctx context.Context) (draws.Readiness, error) { return e.svc.Readiness(ctx, "sandbox", true) })
	if got := fired(t, check, alerts.KindNumberingSalesRefused); len(got) != 0 {
		t.Fatalf("under mixed_sandbox: %+v", got)
	}
	must(e.svc.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "four numbers", "staff:admin"))(t)
	got := fired(t, check, alerts.KindNumberingSalesRefused)
	if len(got) != 1 || got[0].Severity != alerts.Page || got[0].Details["eligible_from"] == nil {
		t.Fatalf("sales refused %+v", got)
	}
	saysWhatStops(t, got[0], "stop", "continue", "continue")
	e.clk.Set(nairobi(2027, 1, 1, 0, 10))
	e.schedule(t)
	if got := fired(t, check, alerts.KindNumberingSalesRefused); len(got) != 0 {
		t.Fatalf("on 1 January: %+v", got)
	}

	// a counter behind the numbers it handed out (only the owner, triggers off, could do it)
	user := e.player(t, 1_000)
	e.buy(t, user, 2)
	e.tamper(t, `UPDATE draws.entry_counters SET last_no = 1 WHERE draw_type = 'daily'`)
	got = fired(t, check, alerts.KindNumberingInconsistent)
	if len(got) != 1 || got[0].Severity != alerts.Page {
		t.Fatalf("inconsistent %+v", got)
	}
	saysWhatStops(t, got[0], "stop", "stop", "continue")
}

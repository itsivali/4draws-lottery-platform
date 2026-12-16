//go:build integration

package draws_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
)

// A physical draw whose ceremony cannot go ahead falls back to the digital pick (ADR 0061): two different officials
// decide it, with reasons, before the round; the server then draws it from the manifest with the seed and round
// committed at the freeze; two officials approve it; it verifies and reconciles; it never takes a physical step again.
func TestFallback_TwoOfficialsHaveAPhysicalDrawDrawnDigitally(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	if d.SeedCommit == "" || d.RoundAt == nil || d.FallbackBy == nil || !d.FallbackBy.Equal(*d.RoundAt) {
		t.Fatalf("a physical draw must commit its fallback at the freeze: %+v", d)
	}
	// a reason is required, and one official is not enough
	_, err := e.svc.Fallback(ctx, d.ID, alice, "  ")
	refuses(t, err, draws.ErrReason)
	d = must(e.svc.Fallback(ctx, d.ID, alice, "the studio flooded"))(t)
	if d.Status != "frozen" || d.FallbackAt != nil {
		t.Fatalf("one official fell it back: %+v", d)
	}
	_, err = e.svc.Fallback(ctx, d.ID, alice, "again")
	refuses(t, err, draws.ErrAlreadySigned)
	d = must(e.svc.Fallback(ctx, d.ID, bob, "no venue today"))(t)
	if d.Status != "signed" || d.FallbackAt == nil || d.FallbackReason != "no venue today" || d.FallbackBy != nil {
		t.Fatalf("two officials fell it back: %+v", d)
	}
	// it is never drawn from the drum again, nor signed again
	_, err = e.svc.GenerateBatch(ctx, d.ID, 10, alice)
	refuses(t, err, draws.ErrFellBack)
	_, err = e.svc.Authorise(ctx, d.ID, alice)
	refuses(t, err, draws.ErrFellBack)
	_, err = e.svc.CancelPhysical(ctx, d.ID, "changed our minds", alice)
	refuses(t, err, draws.ErrFellBack)
	_, err = e.svc.Fallback(ctx, d.ID, carol, "third")
	refuses(t, err, draws.ErrFellBack)
	_, err = e.svc.Sign(ctx, d.ID, carol)
	refuses(t, err, draws.ErrMethod)

	// at the round the scheduler draws it, like a digital draw
	e.clk.Set(d.RoundAt.Add(1))
	e.schedule(t)
	d = e.draw(t, "daily", "2026-12-14", "conducted")
	var cert draws.Certificate
	if err := json.Unmarshal(d.Certificate, &cert); err != nil {
		t.Fatal(err)
	}
	if cert.Fallback == nil || cert.Fallback.Reason != "no venue today" || cert.Algorithm != draws.FallbackAlgorithm ||
		cert.EntryListHash != d.EntryListHash || cert.Entries != 6 || len(cert.Prizes) == 0 {
		t.Fatalf("certificate %+v", cert)
	}
	held := slices.Concat(refs["a"], refs["b"], refs["c"])
	for _, w := range cert.Prizes {
		if w.Position < 1 || w.Position > 6 || !slices.Contains(held, draws.FormatEntryNo(w.EntryNo, 6)) {
			t.Fatalf("prize %+v names no entry the players hold (%v)", w, held)
		}
	}
	// its results stay private until two officials approve them, as for any physical draw
	if pub := d.Public(); len(pub.Results) != 0 || pub.Certificate != nil {
		t.Fatal("a fallen-back draw's results are public before approval")
	}
	_, err = e.svc.ApprovePhysical(ctx, d.ID, alice)
	refuses(t, err, draws.ErrMethod)
	must(e.svc.Approve(ctx, d.ID, alice))(t)
	d = must(e.svc.Approve(ctx, d.ID, bob))(t)
	if d.Status != "approved" || len(d.Public().Results) != len(cert.Prizes) {
		t.Fatalf("approved %+v", d)
	}
	for i, r := range d.Results {
		if r.EntryNo != cert.Prizes[i].EntryNo || r.TicketNumber != cert.Prizes[i].TicketNumber {
			t.Fatalf("result %d %+v, certified %+v", i, r, cert.Prizes[i])
		}
	}
	v := must(e.svc.VerifyPhysical(ctx, d.ID))(t)
	if v.Statement != draws.FallbackStatement {
		t.Fatalf("statement %q", v.Statement)
	}
	for _, c := range v.Checks {
		if !c.OK {
			t.Fatalf("verification check failed: %+v", c)
		}
	}
	e.reconcileOK(t)
}

// Falling back is possible only while the draw is frozen and before its round, and only for a physical draw.
func TestFallback_OnlyBeforeTheRoundAndBeforeAuthorisation(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	must(e.svc.Fallback(ctx, d.ID, alice, "the presenter is ill"))(t)
	// the round is published: the decision can no longer be taken (nor finished)
	e.clk.Set(d.RoundAt.Add(1))
	_, err := e.svc.Fallback(ctx, d.ID, bob, "too late")
	refuses(t, err, draws.ErrTooLate)
	if got := e.draw(t, "daily", "2026-12-14", "frozen"); got.FallbackAt != nil {
		t.Fatal("a draw fell back after its round")
	}
	// the scheduler never voids or draws a physical draw that did not fall back, round or not
	e.schedule(t)
	e.draw(t, "daily", "2026-12-14", "frozen")

	// once authorised (the slips may be drawn), it cannot fall back
	e2 := physicalSetup(t)
	d2, _ := frozenPhysical(t, e2)
	live(t, e2, d2)
	_, err = e2.svc.Fallback(ctx, d2.ID, alice, "mid-ceremony")
	refuses(t, err, draws.ErrState)

	// a digital draw has no fallback
	e3 := setup(t, nairobi(2026, 12, 14, 10, 0))
	e3.fund(t, "daily", 10_000)
	e3.buy(t, e3.player(t, 500), 1)
	e3.clk.Set(nairobi(2026, 12, 15, 0, 6))
	e3.schedule(t)
	d3 := e3.draw(t, "daily", "2026-12-14", "frozen")
	if d3.FallbackBy != nil {
		t.Fatal("a digital draw offers a fallback")
	}
	_, err = e3.svc.Fallback(ctx, d3.ID, alice, "no")
	refuses(t, err, draws.ErrMethod)
}

//go:build integration

package draws_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

func TestPhysical_ExceptionOutcomesAndHolds(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	live(t, e, d)

	// accepted: the pending record stands and is then confirmed
	s1 := must(e.svc.Record(ctx, d.ID, refs["a"][0], "k1", alice))(t)
	x1 := must(e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "illegible", SelectionID: s1.ID, Description: "a smudge", Witnesses: "all"}, alice))(t)
	_, err := e.svc.Release(ctx, d.ID, "go on", carol)
	refuses(t, err, draws.ErrOpenException)
	must(e.svc.ResolveException(ctx, x1.ID, "selection_accepted", "the smudge is not on the number", bob))(t)
	must(e.svc.Resume(ctx, d.ID, carol))(t)
	must(e.svc.Confirm(ctx, s1.ID, refs["a"][0], bob))(t)

	// invalidated: the pending record is rejected and kept
	s2 := must(e.svc.Record(ctx, d.ID, refs["b"][0], "k2", alice))(t)
	x2 := must(e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "misprinted", SelectionID: s2.ID, Description: "two numbers on it", Witnesses: "all"}, alice))(t)
	must(e.svc.ResolveException(ctx, x2.ID, "selection_invalidated", "slip in the evidence envelope", bob))(t)
	if e.count(t, `SELECT count(*) FROM draws.physical_selections WHERE id = $1 AND status = 'rejected'`, s2.ID) != 1 {
		t.Fatal("the invalidated record was not rejected")
	}
	_, err = e.svc.ResolveException(ctx, x2.ID, "draw_held", "again", carol)
	refuses(t, err, draws.ErrState)

	// held: stays on hold until lifted, by anyone, once nothing is open
	must(e.svc.Resume(ctx, d.ID, carol))(t)
	x3 := must(e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "tampered", Description: "seal looks lifted", Witnesses: "all", Evidence: "camera 1"}, alice))(t)
	_, err = e.svc.ResolveException(ctx, x3.ID, "selection_invalidated", "nothing pending", bob)
	refuses(t, err, draws.ErrState)
	must(e.svc.ResolveException(ctx, x3.ID, "draw_held", "the seal is intact on inspection; hold while we photograph it", bob))(t)
	if st := must(e.svc.PhysicalState(ctx, d.ID))(t); st.Session.Status != "on_hold" {
		t.Fatalf("held session %s", st.Session.Status)
	}
	_, err = e.svc.Release(ctx, d.ID, "", carol)
	refuses(t, err, draws.ErrReason)
	must(e.svc.Release(ctx, d.ID, "photographed; go on", carol))(t)
	_, err = e.svc.Release(ctx, d.ID, "again", carol)
	refuses(t, err, draws.ErrSession)
	must(e.svc.Resume(ctx, d.ID, carol))(t)

	// bad input is refused before anything is written
	for _, in := range []draws.ExceptionInput{{Kind: "nope", Description: "x", Witnesses: "y"}, {Kind: "other", Witnesses: "y"},
		{Kind: "other", Description: "x", Witnesses: "y", AnnouncedNo: "12a"}, {Kind: "other", Description: "x", Witnesses: "y", SelectionID: "01a27950-ba47-7ba9-bc86-10e1f060bf7f"}} {
		_, err := e.svc.RaiseException(ctx, d.ID, in, alice)
		refuses(t, err, draws.ErrInput)
	}
	_, err = e.svc.ResolveException(ctx, x3.ID, "nope", "x", bob)
	refuses(t, err, draws.ErrInput)
	_, err = e.svc.ResolveException(ctx, "not-an-id", "draw_held", "x", bob)
	refuses(t, err, draws.ErrNotFound)
	_, err = e.svc.Pause(ctx, d.ID, " ", carol)
	refuses(t, err, draws.ErrReason)
	_, err = e.svc.Reject(ctx, s1.ID, "x", bob)
	refuses(t, err, draws.ErrState)
	_, err = e.svc.Confirm(ctx, "01a27950-ba47-7ba9-bc86-10e1f060bf7f", "000001", bob)
	refuses(t, err, draws.ErrNotFound)
	_, err = e.svc.Record(ctx, d.ID, "000001", "", alice)
	refuses(t, err, draws.ErrInput)
	_, err = e.svc.Record(ctx, d.ID, "000001", "k", "")
	refuses(t, err, draws.ErrOfficial)
	e.reconcileOK(t)
}

func TestPhysical_LiveEnvironmentRevocationOfAPreparedBatchAndRefusals(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	e.svc.WithEnvironment(func(context.Context, store.DBTX) (bool, error) { return false, nil })
	d, _ := frozenPhysical(t, e)

	// the steps refuse what they cannot do, and a drand draw has no physical steps
	_, err := e.svc.GenerateBatch(ctx, d.ID, 9, alice)
	refuses(t, err, draws.ErrInput)
	_, err = e.svc.Authorise(ctx, d.ID, "")
	refuses(t, err, draws.ErrOfficial)
	_, err = e.svc.SetMethod(ctx, "daily", draws.MethodPhysical, "", "staff:admin")
	refuses(t, err, draws.ErrReason)
	_, err = e.svc.Start(ctx, d.ID, carol)
	refuses(t, err, draws.ErrSession)
	_, err = e.svc.Complete(ctx, d.ID, carol)
	refuses(t, err, draws.ErrState)
	weekly := e.draw(t, "weekly", "2026-12-14", "open")
	for _, f := range []func() error{
		func() error { _, err := e.svc.PhysicalState(ctx, weekly.ID); return err },
		func() error { _, err := e.svc.VerifyPhysical(ctx, weekly.ID); return err },
		func() error { _, _, err := e.svc.ManifestFile(ctx, weekly.ID, alice); return err },
		func() error { _, err := e.svc.Register(ctx, weekly.ID, draws.RegisterQuery{}); return err },
	} {
		refuses(t, f(), draws.ErrMethod)
	}
	if v := must(e.svc.VerifyPhysical(ctx, d.ID))(t); !v.OK || v.Published {
		t.Fatalf("a frozen draw's records %+v", v)
	}

	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	b := must(e.svc.GenerateBatch(ctx, d.ID, 0, alice))(t) // the default layout
	if b.Sandbox || b.SlipsPerPage != 10 {
		t.Fatalf("a live batch %+v", b)
	}
	_, err = e.svc.RecordPrinted(ctx, b.ID, 6, alice)
	refuses(t, err, draws.ErrBatchState) // not downloaded yet
	_, err = e.svc.OpenBatch(ctx, "01a27950-ba47-7ba9-bc86-10e1f060bf7f", alice)
	refuses(t, err, draws.ErrNotFound)
	must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	_, err = e.svc.RecordPrinted(ctx, b.ID, -1, alice)
	refuses(t, err, draws.ErrInput)
	must(e.svc.RecordPrinted(ctx, b.ID, 6, alice))(t)
	_, err = e.svc.RecordCount(ctx, b.ID, 6, 0, 0, -2, "", alice)
	refuses(t, err, draws.ErrInput)
	must(e.svc.RecordCount(ctx, b.ID, 6, 0, 0, 0, "", alice))(t)
	must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
	_, err = e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "", DrumRef: "D", SlipsInDrum: 6}, alice)
	refuses(t, err, draws.ErrInput)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "D", SlipsInDrum: 6, Note: "seal 0042"}, alice))(t)
	_, err = e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "D", SlipsInDrum: 6}, alice)
	refuses(t, err, draws.ErrSession)

	// revoking the batch in the drum cancels its preparation; a new one is printed and prepared afresh
	_, err = e.svc.RequestRevoke(ctx, b.ID, "", alice)
	refuses(t, err, draws.ErrReason)
	must(e.svc.RequestRevoke(ctx, b.ID, "the drum was left unattended", alice))(t)
	_, err = e.svc.RequestRevoke(ctx, b.ID, "again", carol)
	refuses(t, err, draws.ErrBatchState)
	must(e.svc.ConfirmRevoke(ctx, b.ID, bob))(t)
	st := must(e.svc.PhysicalState(ctx, d.ID))(t)
	if st.Session != nil || e.count(t, `SELECT count(*) FROM draws.physical_sessions WHERE draw_id = $1 AND status = 'cancelled'`, d.ID) != 1 {
		t.Fatal("the preparation with the revoked batch was not cancelled")
	}
	_, err = e.svc.RecordDestruction(ctx, b.ID, "", alice)
	refuses(t, err, draws.ErrReason)
	_, err = e.svc.WitnessDestruction(ctx, b.ID, bob)
	refuses(t, err, draws.ErrBatchState) // nothing recorded yet
	must(e.svc.RecordDestruction(ctx, b.ID, "shredded", alice))(t)
	_, err = e.svc.RecordDestruction(ctx, b.ID, "again", alice)
	refuses(t, err, draws.ErrBatchState)
	must(e.svc.WitnessDestruction(ctx, b.ID, bob))(t)

	b2 := must(e.svc.GenerateBatch(ctx, d.ID, 12, alice))(t)
	must(e.svc.OpenBatch(ctx, b2.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b2.ID, 6, alice))(t)
	must(e.svc.RecordCount(ctx, b2.ID, 6, 0, 0, 0, "", alice))(t)
	must(e.svc.ApproveBatch(ctx, b2.ID, bob))(t)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "D", SlipsInDrum: 6}, alice))(t)
	// cancelling before the ceremony also cancels the preparation
	must(e.svc.CancelPhysical(ctx, d.ID, "venue lost power", alice))(t)
	_, err = e.svc.CancelPhysical(ctx, d.ID, "", bob)
	refuses(t, err, draws.ErrReason)
	rerun := must(e.svc.CancelPhysical(ctx, d.ID, "agreed", bob))(t)
	if rerun.ID == d.ID || e.count(t, `SELECT count(*) FROM draws.physical_sessions WHERE draw_id = $1 AND status = 'cancelled'`, d.ID) != 2 {
		t.Fatal("the cancellation did not cancel the preparation")
	}
}

func TestPhysical_ALiveCertificateTheOverdueReportAndTheRegisterOfAnOpenDraw(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	e.svc.WithEnvironment(func(context.Context, store.DBTX) (bool, error) { return false, nil })
	e.clk.Set(nairobi(2026, 12, 14, 12, 0))
	u, v := e.player(t, 500), e.player(t, 500)
	e.buy(t, u, 2)
	e.buy(t, v, 1)

	// the open draw's register: numbers given at payment, a refund shown as such, filters
	open := e.draw(t, "daily", "2026-12-14", "open")
	var refundID string
	if err := e.pool.QueryRow(ctx, `SELECT ticket_id::text FROM tickets.ticket_draws WHERE draw_type = 'daily' AND entry_no = 2`).Scan(&refundID); err != nil {
		t.Fatal(err)
	}
	must(e.tickets.Refund(ctx, refundID, "staff:support", "mistake"))(t)
	reg := must(e.svc.Register(ctx, open.ID, draws.RegisterQuery{}))(t)
	if reg.Frozen || len(reg.Entries) != 3 || reg.Entries[1].Status != "refunded" || reg.Entries[0].Status != "entered" {
		t.Fatalf("open register %+v", reg)
	}
	if r := must(e.svc.Register(ctx, open.ID, draws.RegisterQuery{Status: "refunded"}))(t); len(r.Entries) != 1 {
		t.Fatal("status filter")
	}
	_, err := e.svc.Register(ctx, open.ID, draws.RegisterQuery{Status: "won"})
	refuses(t, err, draws.ErrInput)
	_, err = e.svc.Register(ctx, "nope", draws.RegisterQuery{})
	refuses(t, err, draws.ErrNotFound)
	if st := must(e.svc.PhysicalState(ctx, open.ID))(t); st.Manifest != nil || len(st.Positions) != 0 {
		t.Fatal("an open draw has no manifest or positions yet")
	}
	up := must(e.svc.Upcoming(ctx))(t)
	if up[0].SelectionMethod != draws.MethodPhysical || up[1].SelectionMethod != draws.MethodDrand {
		t.Fatalf("upcoming %+v", up)
	}

	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-12-14", "frozen")
	live(t, e, d)
	st := must(e.svc.PhysicalState(ctx, d.ID))(t)
	for range st.Positions {
		if st.CurrentRank == 0 {
			break
		}
		var no string
		if err := e.pool.QueryRow(ctx, `SELECT lpad(e.entry_no::text, 6, '0') FROM draws.draw_entries e WHERE e.draw_id = $1
			AND NOT EXISTS (SELECT 1 FROM draws.physical_selections s JOIN draws.draw_entries x ON x.id = s.entry_id WHERE s.draw_id = $1 AND x.user_id = e.user_id)
			ORDER BY e.entry_no LIMIT 1`, d.ID).Scan(&no); err != nil {
			break // every player holds a prize
		}
		s := must(e.svc.Record(ctx, d.ID, no, "r"+no, alice))(t)
		must(e.svc.Confirm(ctx, s.ID, no, bob))(t)
		st = must(e.svc.PhysicalState(ctx, d.ID))(t)
	}
	if !st.CanComplete {
		t.Fatalf("two players, three prizes: complete once both hold one (%+v)", st.Positions)
	}
	done := must(e.svc.Complete(ctx, d.ID, carol))(t)
	var cert draws.PhysicalCertificate
	if err := json.Unmarshal(done.Certificate, &cert); err != nil || cert.Environment != "live" || len(cert.Prizes) != 2 {
		t.Fatalf("certificate %s", done.Certificate)
	}
	disp := must(e.svc.DisplayOf(ctx, d.ID))(t)
	if disp.Sandbox || disp.Status != "conducted" || !disp.Positions[0].Confirmed || disp.Positions[2].Confirmed {
		t.Fatalf("display %+v", disp)
	}

	// a completed physical draw not approved within a day is reported late
	e.clk.Set(e.now(t).Add(25 * time.Hour))
	late := must(e.svc.Overdue(ctx))(t)
	found := false
	for _, l := range late {
		found = found || (l.DrawID == d.ID && l.Status == "conducted")
	}
	if !found {
		t.Fatalf("overdue %+v", late)
	}
	e.schedule(t) // the scheduler logs it as "draw overdue" and leaves the draw alone
	if e.draw(t, "daily", "2026-12-14", "conducted").ID != d.ID {
		t.Fatal("the scheduler touched a completed physical draw")
	}
	must(e.svc.ApprovePhysical(ctx, d.ID, alice))(t)
	must(e.svc.ApprovePhysical(ctx, d.ID, bob))(t)
	if v := must(e.svc.VerifyPhysical(ctx, d.ID))(t); !v.OK {
		t.Fatalf("verification %+v", v)
	}
	e.reconcileOK(t)
}

func TestPhysical_DrawNowInSandboxFreezesAPhysicalDrawWithoutARound(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	e.clk.Set(nairobi(2026, 12, 14, 12, 0))
	if up := must(e.svc.Upcoming(ctx))(t); up[0].DrawID != "" || up[0].SelectionMethod != draws.MethodPhysical {
		t.Fatalf("before the first ticket the feed must say the draw will be physical: %+v", up[0])
	}
	e.buy(t, e.player(t, 500), 1)
	d := must(e.svc.FreezeEarly(ctx))(t)
	// no round to be drawn from: only the digital fallback's sealed seed and round, 24 hours out (ADR 0061)
	if d.Status != "frozen" || d.SelectionMethod != draws.MethodPhysical || d.SeedCommit == "" || d.RoundAt == nil ||
		d.FallbackBy == nil || d.RoundAt.Before(e.now(t).Add(draws.FallbackWindow)) || d.FallbackAt != nil {
		t.Fatalf("early physical freeze %+v", d)
	}
	// the upcoming feed then shows tomorrow's daily draw, which the next tickets enter
	if up := must(e.svc.Upcoming(ctx))(t); up[0].PeriodStart != "2026-12-15" || up[0].DrawID == d.ID {
		t.Fatalf("upcoming after an early draw %+v", up[0])
	}
	if m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t); !m.Verified || m.EntryCount != 1 {
		t.Fatalf("manifest %+v", m)
	}
}

// With the database gone, every physical-draw operation fails closed: an error, never a partial answer.
func TestPhysical_EveryStepFailsClosedWithoutTheDatabase(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	pool, err := pgxpool.NewWithConfig(ctx, e.pool.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	svc := draws.NewService(pool, e.clk, nil, e.beacon, ledger.NewStore())
	id, other := d.ID, "01a27950-ba47-7ba9-bc86-10e1f060bf7f"
	for name, f := range map[string]func() error{
		"methods":        func() error { _, _, err := svc.MethodsInForce(ctx); return err },
		"set method":     func() error { _, err := svc.SetMethod(ctx, "daily", draws.MethodPhysical, "r", alice); return err },
		"verify":         func() error { _, err := svc.VerifyManifest(ctx, id, alice); return err },
		"manifest":       func() error { _, _, err := svc.ManifestFile(ctx, id, alice); return err },
		"generate":       func() error { _, err := svc.GenerateBatch(ctx, id, 10, alice); return err },
		"open batch":     func() error { _, err := svc.OpenBatch(ctx, other, alice); return err },
		"printed":        func() error { _, err := svc.RecordPrinted(ctx, other, 1, alice); return err },
		"count":          func() error { _, err := svc.RecordCount(ctx, other, 1, 0, 0, 0, "", alice); return err },
		"approve batch":  func() error { _, err := svc.ApproveBatch(ctx, other, alice); return err },
		"revoke":         func() error { _, err := svc.RequestRevoke(ctx, other, "r", alice); return err },
		"confirm revoke": func() error { _, err := svc.ConfirmRevoke(ctx, other, alice); return err },
		"destruction":    func() error { _, err := svc.RecordDestruction(ctx, other, "n", alice); return err },
		"witness destr":  func() error { _, err := svc.WitnessDestruction(ctx, other, alice); return err },
		"prepare": func() error {
			_, err := svc.Prepare(ctx, id, draws.PrepareInput{Location: "l", DrumRef: "d", SlipsInDrum: 1}, alice)
			return err
		},
		"witness prep": func() error { _, err := svc.WitnessPreparation(ctx, id, alice); return err },
		"authorise":    func() error { _, err := svc.Authorise(ctx, id, alice); return err },
		"start":        func() error { _, err := svc.Start(ctx, id, alice); return err },
		"pause":        func() error { _, err := svc.Pause(ctx, id, "r", alice); return err },
		"resume":       func() error { _, err := svc.Resume(ctx, id, alice); return err },
		"release":      func() error { _, err := svc.Release(ctx, id, "r", alice); return err },
		"record":       func() error { _, err := svc.Record(ctx, id, "000001", "k", alice); return err },
		"confirm":      func() error { _, err := svc.Confirm(ctx, other, "000001", alice); return err },
		"reject":       func() error { _, err := svc.Reject(ctx, other, "r", alice); return err },
		"raise": func() error {
			_, err := svc.RaiseException(ctx, id, draws.ExceptionInput{Kind: "other", Description: "d", Witnesses: "w"}, alice)
			return err
		},
		"resolve":     func() error { _, err := svc.ResolveException(ctx, other, "draw_held", "n", alice); return err },
		"cancel":      func() error { _, err := svc.CancelPhysical(ctx, id, "r", alice); return err },
		"complete":    func() error { _, err := svc.Complete(ctx, id, alice); return err },
		"approve":     func() error { _, err := svc.ApprovePhysical(ctx, id, alice); return err },
		"state":       func() error { _, err := svc.PhysicalState(ctx, id); return err },
		"display":     func() error { _, err := svc.DisplayOf(ctx, id); return err },
		"register":    func() error { _, err := svc.Register(ctx, id, draws.RegisterQuery{}); return err },
		"verify draw": func() error { _, err := svc.VerifyPhysical(ctx, id); return err },
		"freeze":      func() error { _, err := svc.Freeze(ctx, id); return err },
	} {
		if err := f(); err == nil {
			t.Errorf("%s: no error without a database", name)
		}
	}
}

func TestPoolRule_NewVersionsAreCheckedAndAudited(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 10, 0))
	future := time.Now().Add(time.Hour)
	ok := draws.PoolRule{DrawType: "daily", PayoutBps: 7500, CompanyBps: 2500, Weights: []int{75, 50, 25}, EffectiveFrom: future}
	r := must(e.svc.NewPoolRule(ctx, ok, "staff:admin", "a new split", audit.NewWriter()))(t)
	if r.Version < 2 || r.PayoutBps != 7500 || len(r.Weights) != 3 {
		t.Fatalf("rule %+v", r)
	}
	if e.count(t, `SELECT count(*) FROM audit.audit_log WHERE action = 'config.pool_rule' AND entity_id = $1`, r.ID) != 1 {
		t.Fatal("not audited")
	}
	bad := func(f func(*draws.PoolRule)) draws.PoolRule {
		c := ok
		c.Weights = append([]int(nil), ok.Weights...)
		f(&c)
		return c
	}
	for name, c := range map[string]draws.PoolRule{
		"unknown type": bad(func(r *draws.PoolRule) { r.DrawType = "yearly" }),
		"over 100%":    bad(func(r *draws.PoolRule) { r.CompanyBps = 2600 }),
		"negative":     bad(func(r *draws.PoolRule) { r.PayoutBps = -1 }),
		"no weights":   bad(func(r *draws.PoolRule) { r.Weights = nil }),
		"zero weight":  bad(func(r *draws.PoolRule) { r.Weights[1] = 0 }),
		"huge weight":  bad(func(r *draws.PoolRule) { r.Weights[0] = draws.MaxWeight + 1 }),
		"in the past":  bad(func(r *draws.PoolRule) { r.EffectiveFrom = nairobi(2026, 12, 1, 0, 0) }),
	} {
		if _, err := e.svc.NewPoolRule(ctx, c, "staff:admin", "x", audit.NewWriter()); !errors.Is(err, draws.ErrPoolRule) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := e.svc.NewPoolRule(ctx, ok, "", "x", audit.NewWriter())
	refuses(t, err, draws.ErrPoolRule)
	_, err = e.svc.NewPoolRule(ctx, ok, "staff:admin", " ", audit.NewWriter())
	refuses(t, err, draws.ErrPoolRule)
}

// drawAll records and confirms, for each prize, the lowest entry of a player who holds none yet, then completes.
func drawAll(t *testing.T, e *env, d draws.Draw) draws.Draw {
	t.Helper()
	ctx := context.Background()
	for {
		var no string
		if err := e.pool.QueryRow(ctx, `SELECT lpad(e.entry_no::text, 6, '0') FROM draws.draw_entries e WHERE e.draw_id = $1
			AND NOT EXISTS (SELECT 1 FROM draws.physical_selections s JOIN draws.draw_entries x ON x.id = s.entry_id
			                WHERE s.draw_id = $1 AND x.user_id = e.user_id AND s.status <> 'rejected')
			ORDER BY e.entry_no LIMIT 1`, d.ID).Scan(&no); err != nil {
			break
		}
		s, err := e.svc.Record(ctx, d.ID, no, "all-"+no, alice)
		if errors.Is(err, draws.ErrAllDrawn) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		must(e.svc.Confirm(ctx, s.ID, no, bob))(t)
	}
	return must(e.svc.Complete(ctx, d.ID, carol))(t)
}

// Records changed behind the application's back (here by the database owner, triggers off) are caught by the record
// verification and by the daily reconciliation.
func TestPhysical_TamperedRecordsAreDetected(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	live(t, e, d)
	drawAll(t, e, d)
	if v := must(e.svc.VerifyPhysical(ctx, d.ID))(t); !v.OK {
		t.Fatalf("clean draw %+v", v)
	}
	cfg := e.pool.Config().Copy()
	cfg.AfterConnect = nil
	owner, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	for _, sql := range []string{
		`ALTER TABLE draws.manifests DISABLE TRIGGER USER`,
		`UPDATE draws.manifests SET manifest_hash = repeat('1', 64) WHERE draw_id = $1`,
		`ALTER TABLE draws.print_batches DISABLE TRIGGER USER`,
		`UPDATE draws.print_batches SET pdf_sha256 = repeat('2', 64) WHERE draw_id = $1`,
		`ALTER TABLE draws.draws DISABLE TRIGGER USER`,
		`UPDATE draws.draws SET certificate_json = '{"forged":true}' WHERE id = $1`,
	} {
		if strings.Contains(sql, "$1") {
			_, err = owner.Exec(ctx, sql, d.ID)
		} else {
			_, err = owner.Exec(ctx, sql)
		}
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// even the owner, with the triggers off, cannot make a selection confirmed by the official who recorded it
	if _, err := owner.Exec(ctx, `UPDATE draws.physical_selections SET confirmed_by = recorded_by WHERE draw_id = $1 AND seq = 1`, d.ID); err == nil {
		t.Fatal("a self-confirmed selection was stored")
	}
	v := must(e.svc.VerifyPhysical(ctx, d.ID))(t)
	failed := map[string]bool{}
	for _, c := range v.Checks {
		if !c.OK {
			failed[c.Check] = true
		}
	}
	for _, want := range []string{"manifest hash recomputes", "print batch is of this manifest", "print batch PDF hash", "certificate hash",
		"certificate matches the records"} {
		if !failed[want] {
			t.Errorf("verification missed %q: %+v", want, v.Checks)
		}
	}
	if v.OK {
		t.Fatal("tampered records verified")
	}
	r, err := e.svc.Reconcile(ctx)
	if err != nil || r.OK {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
}

// A step that fails part-way leaves nothing behind: here the worker's role loses a privilege the step needs, after
// its earlier writes, and the whole step is rolled back.
func TestPhysical_AStepThatFailsPartWayChangesNothing(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	cfg := e.pool.Config().Copy()
	cfg.AfterConnect = nil
	owner, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func(sql string) int { return e.count(t, sql, d.ID) }

	// generating a batch fails at its event: no batch is recorded
	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	exec(`REVOKE INSERT ON draws.print_batch_events FROM app_worker`)
	if _, err := e.svc.GenerateBatch(ctx, d.ID, 10, alice); err == nil {
		t.Fatal("generated without its event")
	}
	if count(`SELECT count(*) FROM draws.print_batches WHERE draw_id = $1`) != 0 {
		t.Fatal("a batch was left behind")
	}
	exec(`GRANT INSERT ON draws.print_batch_events TO app_worker`)

	// reading the manifest's checks fails: printing, authorising and the state view refuse
	exec(`REVOKE SELECT ON draws.manifest_checks FROM app_worker`)
	_, err = e.svc.GenerateBatch(ctx, d.ID, 10, alice)
	if err == nil {
		t.Fatal("printed without reading the manifest checks")
	}
	if _, err := e.svc.Authorise(ctx, d.ID, alice); err == nil {
		t.Fatal("authorised without the checklist")
	}
	if _, err := e.svc.PhysicalState(ctx, d.ID); err == nil {
		t.Fatal("a state without its manifest checks")
	}
	exec(`GRANT SELECT ON draws.manifest_checks TO app_worker`)

	b := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b.ID, 6, alice))(t)
	must(e.svc.RecordCount(ctx, b.ID, 6, 0, 0, 0, "", alice))(t)
	must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)

	// preparing fails at its event: no session
	exec(`REVOKE INSERT ON draws.physical_session_events FROM app_worker`)
	if _, err := e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "S", DrumRef: "D", SlipsInDrum: 6}, alice); err == nil {
		t.Fatal("prepared without its event")
	}
	if count(`SELECT count(*) FROM draws.physical_sessions WHERE draw_id = $1`) != 0 {
		t.Fatal("a session was left behind")
	}
	exec(`GRANT INSERT ON draws.physical_session_events TO app_worker`)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "S", DrumRef: "D", SlipsInDrum: 6}, alice))(t)
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	must(e.svc.Authorise(ctx, d.ID, alice))(t)
	must(e.svc.Authorise(ctx, d.ID, bob))(t)
	must(e.svc.Start(ctx, d.ID, carol))(t)

	// recording fails at its audit entry: no selection; the retry with the same key then records it once
	exec(`REVOKE INSERT ON audit.audit_log FROM app_worker`)
	if _, err := e.svc.Record(ctx, d.ID, refs["a"][0], "k1", alice); err == nil {
		t.Fatal("recorded without its audit entry")
	}
	if count(`SELECT count(*) FROM draws.physical_selections WHERE draw_id = $1`) != 0 {
		t.Fatal("a selection was left behind")
	}
	if _, err := e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "other", Description: "d", Witnesses: "w"}, alice); err == nil {
		t.Fatal("an exception without its audit entry")
	}
	if count(`SELECT count(*) FROM draws.draw_exceptions WHERE draw_id = $1`) != 0 || must(e.svc.PhysicalState(ctx, d.ID))(t).Session.Status != "live" {
		t.Fatal("the failed exception held the draw")
	}
	exec(`GRANT INSERT ON audit.audit_log TO app_worker`)
	s := must(e.svc.Record(ctx, d.ID, refs["a"][0], "k1", alice))(t)
	if again := must(e.svc.Record(ctx, d.ID, refs["a"][0], "k1", alice))(t); again.ID != s.ID {
		t.Fatal("the retry recorded twice")
	}

	// reading session events fails: every session step and the state view refuse
	exec(`REVOKE SELECT ON draws.physical_session_events FROM app_worker`)
	if _, err := e.svc.Pause(ctx, d.ID, "r", carol); err == nil {
		t.Fatal("paused without reading its events")
	}
	if _, err := e.svc.DisplayOf(ctx, d.ID); err == nil {
		t.Fatal("a display without its session")
	}
	exec(`GRANT SELECT ON draws.physical_session_events TO app_worker`)
	if st := must(e.svc.PhysicalState(ctx, d.ID))(t); st.Session.Status != "live" {
		t.Fatalf("the failed pause changed the session: %s", st.Session.Status)
	}

	// a confirmation, a manifest check and a method change that cannot be written leave everything as it was
	exec(`REVOKE UPDATE ON draws.physical_selections FROM app_worker`)
	if _, err := e.svc.Confirm(ctx, s.ID, refs["a"][0], bob); err == nil {
		t.Fatal("confirmed without writing it")
	}
	if _, err := e.svc.Reject(ctx, s.ID, "typo", bob); err == nil {
		t.Fatal("rejected without writing it")
	}
	exec(`GRANT UPDATE ON draws.physical_selections TO app_worker`)
	if count(`SELECT count(*) FROM draws.physical_selections WHERE draw_id = $1 AND status = 'pending'`) != 1 {
		t.Fatal("the selection changed")
	}
	exec(`REVOKE INSERT ON draws.manifest_checks FROM app_worker`)
	exec(`REVOKE INSERT ON draws.method_rules FROM app_worker`)
	exec(`REVOKE SELECT ON draws.print_batch_events FROM app_worker`)
	if _, err := e.svc.VerifyManifest(ctx, d.ID, alice); err == nil {
		t.Fatal("a manifest check without its row")
	}
	if _, err := e.svc.SetMethod(ctx, "weekly", draws.MethodPhysical, "r", "staff:admin"); err == nil {
		t.Fatal("a method set without its row")
	}
	if _, err := e.svc.PhysicalState(ctx, d.ID); err == nil {
		t.Fatal("a state without its batch events")
	}
	if current, _, err := e.svc.MethodsInForce(ctx); err != nil || current["weekly"] != draws.MethodDrand {
		t.Fatalf("methods %v %v", current, err)
	}
}

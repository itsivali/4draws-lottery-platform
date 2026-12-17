//go:build integration

package draws_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/slips"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

const (
	alice = "staff:alice"
	bob   = "staff:bob"
	carol = "staff:carol"
)

// must(f())(t) is f's value, failing the test on its error.
func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func refuses(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// physicalSetup is a fresh platform whose daily draws are physical, with a funded daily jackpot.
func physicalSetup(t *testing.T) *env {
	t.Helper()
	e := setup(t, nairobi(2026, 12, 14, 10, 0))
	must(e.svc.SetMethod(context.Background(), "daily", draws.MethodPhysical, "the ceremony moves to paper", "staff:admin"))(t)
	e.fund(t, "daily", 10_000)
	return e
}

func entryRef(t *testing.T, tk tickets.Ticket, typ string) string {
	t.Helper()
	for _, p := range tk.Draws {
		if p.DrawType == typ {
			return p.EntryRef
		}
	}
	t.Fatalf("ticket %s has no %s draw", tk.Number, typ)
	return ""
}

// frozenPhysical buys tickets (players a: 3, b: 1, c: 2), freezes the day and returns the draw and the buyers.
func frozenPhysical(t *testing.T, e *env) (draws.Draw, map[string][]string) {
	t.Helper()
	e.clk.Set(nairobi(2026, 12, 14, 12, 0))
	a, b, c := e.player(t, 500), e.player(t, 500), e.player(t, 500)
	refs := map[string][]string{}
	for _, u := range []string{a, b, a, c, a, c} {
		for _, tk := range e.buy(t, u, 1) {
			refs[u] = append(refs[u], entryRef(t, tk, "daily"))
		}
	}
	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	e.schedule(t)
	return e.draw(t, "daily", "2026-12-14", "frozen"), map[string][]string{"a": refs[a], "b": refs[b], "c": refs[c]}
}

// live takes a frozen physical draw through verification, printing, preparation and two authorisations to a live session.
func live(t *testing.T, e *env, d draws.Draw) draws.PrintBatch {
	t.Helper()
	ctx := context.Background()
	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	b := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b.ID, b.SlipCount, alice))(t)
	must(e.svc.RecordCount(ctx, b.ID, b.SlipCount, 0, 0, 0, "", alice))(t)
	b = must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "4draws studio, Nairobi", DrumRef: "DRUM-01", SlipsInDrum: b.SlipCount}, alice))(t)
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	must(e.svc.Authorise(ctx, d.ID, alice))(t)
	must(e.svc.Authorise(ctx, d.ID, bob))(t)
	must(e.svc.Start(ctx, d.ID, carol))(t)
	return b
}

func TestPhysical_FullCeremonyFromPaymentToPublishedResult(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)

	// numbers were given at payment, in order, one per ticket; the weekly draw (drand) has none until its freeze
	if strings.Join(refs["a"], ",") != "000001,000003,000005" || strings.Join(refs["b"], ",") != "000002" || strings.Join(refs["c"], ",") != "000004,000006" {
		t.Fatalf("entry numbers %v", refs)
	}
	// drawn from the drum: its sealed seed and round are only the digital fallback's, 24 hours out (ADR 0061)
	if d.SelectionMethod != draws.MethodPhysical || d.Reference != "DLY-20261214" || d.SeedCommit == "" || d.RevealedSeed != "" ||
		d.RoundAt == nil || d.RoundAt.Before(d.FreezeAt.Add(draws.FallbackWindow)) || d.FallbackBy == nil || d.Entries != 6 {
		t.Fatalf("frozen physical draw %+v", d)
	}
	weekly := e.draw(t, "weekly", "2026-12-14", "open")
	if weekly.SelectionMethod != draws.MethodDrand {
		t.Fatal("the weekly draw must stay drand")
	}
	// the scheduler never voids a physical draw for want of a drand round
	e.clk.Set(nairobi(2026, 12, 15, 11, 0))
	e.schedule(t)
	e.draw(t, "daily", "2026-12-14", "frozen")
	// the drand steps refuse it
	_, err := e.svc.Sign(ctx, d.ID, alice)
	refuses(t, err, draws.ErrMethod)
	_, err = e.svc.Void(ctx, d.ID, alice, "no")
	refuses(t, err, draws.ErrMethod)

	// nothing is printed before an official has recomputed the manifest
	_, err = e.svc.GenerateBatch(ctx, d.ID, 10, alice)
	refuses(t, err, draws.ErrManifestUnverified)
	m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	if !m.Verified || m.EntryCount != 6 || m.FirstNo != 1 || m.LastNo != 6 || m.NumberWidth != 6 || m.Hash != d.EntryListHash {
		t.Fatalf("manifest %+v", m)
	}
	raw, _, err := e.svc.ManifestFile(ctx, d.ID, carol)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != m.Hash || !strings.HasPrefix(string(raw), "pm1|"+d.ID+"|daily|") {
		t.Fatal("the manifest file does not hash to the manifest hash")
	}

	b := must(e.svc.GenerateBatch(ctx, d.ID, 8, alice))(t)
	if b.SlipCount != 6 || b.Reference != "PB-DLY-20261214-V1" || b.Status != "generated" || !b.Sandbox || b.PDFPages != 2 {
		t.Fatalf("batch %+v", b)
	}
	_, err = e.svc.GenerateBatch(ctx, d.ID, 8, alice)
	refuses(t, err, draws.ErrBatchInUse)
	f := must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	var pdf bytes.Buffer
	must(f.WriteTo(&pdf))(t)
	if s := sha256.Sum256(pdf.Bytes()); hex.EncodeToString(s[:]) != b.PDFSHA256 {
		t.Fatal("the download does not hash to the recorded value")
	}
	pages := must(slips.Extract(pdf.Bytes()))(t)
	if got := slips.EntryNumbers(pages[1], 6); fmt.Sprint(got) != "[1 2 3 4 5 6]" {
		t.Fatalf("slips %v", got)
	}
	if bytes.Contains(pdf.Bytes(), []byte("2547")) {
		t.Fatal("a phone number is printed")
	}
	_, err = e.svc.Authorise(ctx, d.ID, alice)
	refuses(t, err, draws.ErrNotReady)

	must(e.svc.RecordPrinted(ctx, b.ID, 6, alice))(t)
	_, err = e.svc.OpenBatch(ctx, b.ID, alice) // a printed batch is never downloaded again
	refuses(t, err, draws.ErrBatchState)
	_, err = e.svc.RecordCount(ctx, b.ID, 5, 1, 0, 0, "", alice)
	refuses(t, err, draws.ErrReason)
	b = must(e.svc.RecordCount(ctx, b.ID, 5, 1, 0, 0, "one slip fell behind the guillotine", alice))(t)
	if b.Status != "discrepancy" {
		t.Fatalf("count %s", b.Status)
	}
	_, err = e.svc.ApproveBatch(ctx, b.ID, bob)
	refuses(t, err, draws.ErrBatchState)
	b = must(e.svc.RecordCount(ctx, b.ID, 6, 0, 0, 0, "found it; counted again with Bob", alice))(t)
	_, err = e.svc.ApproveBatch(ctx, b.ID, alice)
	refuses(t, err, draws.ErrSameOfficial)
	b = must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
	if b.Status != "active" {
		t.Fatal(b.Status)
	}

	_, err = e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "DRUM-01", SlipsInDrum: 7}, alice)
	refuses(t, err, draws.ErrSlipCount)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "DRUM-01", SlipsInDrum: 6}, alice))(t)
	_, err = e.svc.WitnessPreparation(ctx, d.ID, alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	_, err = e.svc.Record(ctx, d.ID, "000001", "k0", alice)
	refuses(t, err, draws.ErrState) // not authorised
	must(e.svc.Authorise(ctx, d.ID, alice))(t)
	_, err = e.svc.Authorise(ctx, d.ID, alice)
	refuses(t, err, draws.ErrAlreadySigned)
	if must(e.svc.Authorise(ctx, d.ID, bob))(t).Status != "signed" {
		t.Fatal("two authorisations must sign the draw")
	}
	_, err = e.svc.Record(ctx, d.ID, "000001", "k0", alice)
	refuses(t, err, draws.ErrSession) // not started
	must(e.svc.Start(ctx, d.ID, carol))(t)

	// invalid numbers are refused, audited, and change nothing
	_, err = e.svc.Record(ctx, d.ID, "000099", "k-bad", alice)
	refuses(t, err, draws.ErrNoSuchEntry)
	_, err = e.svc.Record(ctx, d.ID, "12", "k-bad2", alice)
	refuses(t, err, draws.ErrEntryNumber)
	if e.count(t, `SELECT count(*) FROM audit.audit_log WHERE action = 'draws.selection_refused' AND entity_id = $1`, d.ID) != 2 {
		t.Fatal("refusals are not audited")
	}

	// first prize: a's entry 000003
	s1 := must(e.svc.Record(ctx, d.ID, refs["a"][1], "k1", alice))(t)
	if s1.Status != "pending" || s1.Outcome != "winner" || *s1.Rank != 1 || s1.EntryRef != "000003" {
		t.Fatalf("selection %+v", s1)
	}
	if again := must(e.svc.Record(ctx, d.ID, refs["a"][1], "k1", alice))(t); again.ID != s1.ID || !again.Replayed {
		t.Fatal("a retry must return the original selection")
	}
	_, err = e.svc.Record(ctx, d.ID, refs["b"][0], "k1", alice)
	refuses(t, err, draws.ErrKeyReused)
	_, err = e.svc.Record(ctx, d.ID, refs["b"][0], "k2", alice)
	refuses(t, err, draws.ErrPendingSelection)
	// the display shows no number before it is confirmed
	disp := must(e.svc.DisplayOf(ctx, d.ID))(t)
	if !disp.Confirming || disp.Positions[0].EntryRef != "" || disp.CurrentRank != 1 {
		t.Fatalf("display %+v", disp)
	}
	_, err = e.svc.Confirm(ctx, s1.ID, "000003", alice)
	refuses(t, err, draws.ErrSameOfficial)
	_, err = e.svc.Confirm(ctx, s1.ID, "000005", bob)
	refuses(t, err, draws.ErrMismatch)
	must(e.svc.Pause(ctx, d.ID, "presenter's microphone", carol))(t)
	_, err = e.svc.Confirm(ctx, s1.ID, "000003", bob)
	refuses(t, err, draws.ErrSession)
	must(e.svc.Resume(ctx, d.ID, carol))(t)
	if c := must(e.svc.Confirm(ctx, s1.ID, "000003", bob))(t); c.Status != "confirmed" || *c.ConfirmedBy != bob {
		t.Fatalf("confirm %+v", c)
	}
	// the same number announced again (a duplicate slip, or one put back): refused, and the draw is held by an exception
	// that a different official must resolve (AT-22)
	_, err = e.svc.Record(ctx, d.ID, "000003", "k3", alice)
	refuses(t, err, draws.ErrAlreadyDrawn)
	held := must(e.svc.PhysicalState(ctx, d.ID))(t)
	if held.Session == nil || held.Session.Status != "on_hold" || len(held.Exceptions) != 1 || held.Exceptions[0].Kind != "already_selected" ||
		held.Exceptions[0].ReportedBy != alice {
		t.Fatalf("after a duplicate: session %+v exceptions %+v", held.Session, held.Exceptions)
	}
	_, err = e.svc.Record(ctx, d.ID, refs["a"][0], "k3b", alice)
	refuses(t, err, draws.ErrSession)
	_, err = e.svc.ResolveException(ctx, held.Exceptions[0].ID, "procedure_repeated", "the duplicate slip was removed", alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.ResolveException(ctx, held.Exceptions[0].ID, "procedure_repeated", "the duplicate slip was removed and set aside as evidence", bob))(t)
	must(e.svc.Resume(ctx, d.ID, carol))(t)

	// a's second entry is set aside: one prize per player per draw
	s2 := must(e.svc.Record(ctx, d.ID, refs["a"][0], "k4", alice))(t)
	if s2.Outcome != "set_aside" || s2.Rank != nil {
		t.Fatalf("set aside %+v", s2)
	}
	must(e.svc.Confirm(ctx, s2.ID, refs["a"][0], bob))(t)

	// second prize: b's entry, first mistyped and rejected by the second official, then recorded again
	typo := must(e.svc.Record(ctx, d.ID, refs["c"][0], "k5", alice))(t)
	_, err = e.svc.Reject(ctx, typo.ID, "Alice typed 000004; the slip says 000002", alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.Reject(ctx, typo.ID, "Alice typed 000004; the slip says 000002", bob))(t)
	s3 := must(e.svc.Record(ctx, d.ID, refs["b"][0], "k6", alice))(t)
	if *s3.Rank != 2 {
		t.Fatalf("rank %v", *s3.Rank)
	}
	must(e.svc.Confirm(ctx, s3.ID, refs["b"][0], bob))(t)

	// an exception holds the draw until a different official resolves it
	x := must(e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "damaged", AnnouncedNo: "0000", Description: "slip torn across the number",
		Witnesses: "Alice, Bob, Carol", Evidence: "studio camera 2, 19:42:10"}, alice))(t)
	_, err = e.svc.Record(ctx, d.ID, refs["c"][0], "k7", alice)
	refuses(t, err, draws.ErrSession)
	_, err = e.svc.ResolveException(ctx, x.ID, "procedure_repeated", "slip set aside in an evidence envelope; draw again", alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.ResolveException(ctx, x.ID, "procedure_repeated", "slip set aside in an evidence envelope; draw again", bob))(t)
	_, err = e.svc.Complete(ctx, d.ID, carol)
	refuses(t, err, draws.ErrSession) // paused after the hold
	must(e.svc.Resume(ctx, d.ID, carol))(t)
	_, err = e.svc.Complete(ctx, d.ID, carol)
	refuses(t, err, draws.ErrNotAllDrawn)

	// third prize: c
	s4 := must(e.svc.Record(ctx, d.ID, refs["c"][1], "k8", alice))(t)
	must(e.svc.Confirm(ctx, s4.ID, refs["c"][1], bob))(t)
	_, err = e.svc.Record(ctx, d.ID, refs["c"][0], "k9", alice)
	refuses(t, err, draws.ErrAllDrawn)
	done := must(e.svc.Complete(ctx, d.ID, carol))(t)
	if done.Status != "conducted" || len(done.Results) != 3 || done.Results[0].EntryNo != 3 || done.Results[1].EntryNo != 2 || done.Results[2].EntryNo != 6 {
		t.Fatalf("completed %+v", done)
	}
	if pub := done.Public(); len(pub.Results) != 0 || pub.CertificateHash != "" {
		t.Fatal("results are public before approval")
	}
	if _, _, err := e.svc.CertificateOf(ctx, d.ID); !errors.Is(err, draws.ErrState) {
		t.Fatal("the certificate is public before approval")
	}
	var cert draws.PhysicalCertificate
	if err := json.Unmarshal(done.Certificate, &cert); err != nil {
		t.Fatal(err)
	}
	if cert.SelectionMethod != "physical_presenter" || cert.CertificateVersion != "physical/v1" || cert.Manifest.Hash != m.Hash ||
		cert.PrintBatch.PDFSHA256 != b.PDFSHA256 || len(cert.Selections) != 5 || len(cert.Prizes) != 3 || len(cert.Exceptions) != 2 ||
		cert.Environment != "sandbox" || len(cert.Authorisations) != 2 || strings.Contains(string(done.Certificate), "drand") {
		t.Fatalf("certificate %s", done.Certificate)
	}
	for _, p := range cert.Prizes {
		if strings.Contains(string(done.Certificate), "2547") {
			t.Fatalf("the certificate names a phone number (%v)", p)
		}
	}
	v := must(e.svc.VerifyPhysical(ctx, d.ID))(t)
	if !v.OK || v.Published {
		t.Fatalf("verification %+v", v)
	}

	// approval, by two officials, publishes it; the drand approval refuses a physical draw
	_, err = e.svc.Approve(ctx, d.ID, alice)
	refuses(t, err, draws.ErrMethod)
	must(e.svc.ApprovePhysical(ctx, d.ID, alice))(t)
	approved := must(e.svc.ApprovePhysical(ctx, d.ID, bob))(t)
	if approved.Status != "approved" || len(approved.Public().Results) != 3 {
		t.Fatalf("approved %+v", approved)
	}
	if v := must(e.svc.VerifyPhysical(ctx, d.ID))(t); !v.OK || !v.Published {
		t.Fatalf("verification after approval %+v", v)
	}
	e.reconcileOK(t)

	// the players see their own entry numbers and, now, their prize
	tk := must(e.tickets.List(ctx, playerOf(t, e, d.ID, 3), 10, ""))(t)
	won := false
	for _, x := range tk.Tickets {
		for _, p := range x.Draws {
			if p.DrawType == "daily" && p.EntryRef == "000003" {
				won = p.Won && p.PrizeRank == 1 && p.SelectionMethod == draws.MethodPhysical
			}
		}
	}
	if !won {
		t.Fatal("the winner does not see the prize on the ticket")
	}

	// recorded facts cannot be changed or removed, even by the worker's own database role
	for _, sql := range []string{
		`UPDATE draws.physical_selections SET entry_no = 4 WHERE draw_id = $1 AND status = 'confirmed'`,
		`UPDATE draws.physical_selections SET status = 'rejected', rejected_by = 'x', rejected_at = now(), reject_reason = 'x' WHERE draw_id = $1 AND status = 'confirmed'`,
		`DELETE FROM draws.physical_selections WHERE draw_id = $1`,
		`UPDATE draws.manifests SET manifest_hash = repeat('0', 64) WHERE draw_id = $1`,
		`UPDATE draws.print_batches SET pdf_sha256 = repeat('0', 64) WHERE draw_id = $1`,
		`UPDATE draws.draws SET selection_method = 'drand' WHERE id = $1`,
		`UPDATE draws.draws SET certificate_hash = repeat('0', 64) WHERE id = $1`,
		`UPDATE draws.draw_exceptions SET resolution = 'draw_held' WHERE draw_id = $1`,
		`DELETE FROM draws.physical_session_events WHERE session_id IN (SELECT id FROM draws.physical_sessions WHERE draw_id = $1)`,
	} {
		if _, err := e.pool.Exec(ctx, sql, d.ID); err == nil {
			t.Fatalf("allowed: %s", sql)
		}
	}
}

func playerOf(t *testing.T, e *env, drawID string, entryNo int) string {
	t.Helper()
	var u string
	if err := e.pool.QueryRow(context.Background(), `SELECT user_id::text FROM draws.draw_entries WHERE draw_id = $1 AND entry_no = $2`, drawID, entryNo).Scan(&u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPhysical_EntryNumbersUnderConcurrentPurchasesAndRefunds(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	e.clk.Set(nairobi(2026, 12, 14, 12, 0))
	const buyers = 12
	users := make([]string, buyers)
	for i := range users {
		users[i] = e.player(t, 500)
	}
	var wg sync.WaitGroup
	errs := make(chan error, buyers)
	for _, u := range users {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			_, err := e.tickets.Buy(ctx, u, 2, "c-"+u)
			errs <- err
		}(u)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// a repeated request (a retried callback) buys nothing more and takes no number
	must(e.tickets.Buy(ctx, users[0], 2, "c-"+users[0]))(t)
	if n := e.count(t, `SELECT count(DISTINCT entry_no) FROM tickets.ticket_draws WHERE draw_type = 'daily' AND entry_no IS NOT NULL`); n != 2*buyers {
		t.Fatalf("%d distinct numbers for %d tickets", n, 2*buyers)
	}
	if e.count(t, `SELECT max(entry_no) FROM tickets.ticket_draws WHERE draw_type = 'daily'`) != 2*buyers {
		t.Fatal("numbers are not contiguous from 1")
	}
	// a refunded ticket keeps its number, unused: the manifest skips it and nothing is renumbered
	var refundID string
	if err := e.pool.QueryRow(ctx, `SELECT ticket_id::text FROM tickets.ticket_draws WHERE draw_type = 'daily' AND entry_no = 7`).Scan(&refundID); err != nil {
		t.Fatal(err)
	}
	must(e.tickets.Refund(ctx, refundID, "staff:support", "bought by mistake"))(t)
	e.buy(t, users[1], 1) // the next ticket takes the next number, never 7
	if e.count(t, `SELECT count(*) FROM tickets.ticket_draws WHERE draw_type = 'daily' AND entry_no = 2 * $1 + 1`, buyers) != 1 {
		t.Fatal("the next ticket did not take the next number")
	}
	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-12-14", "frozen")
	m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	if m.EntryCount != 2*buyers || m.FirstNo != 1 || m.LastNo != 2*buyers+1 || e.count(t, `SELECT count(*) FROM draws.draw_entries WHERE draw_id = $1 AND entry_no = 7`, d.ID) != 0 {
		t.Fatalf("manifest %+v", m)
	}
	// a late refund or callback cannot touch the frozen draw
	if _, err := e.tickets.Refund(ctx, refundID, "staff:support", "again"); err == nil {
		t.Fatal("refunded twice")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE draws.draw_entries SET entry_no = 99 WHERE draw_id = $1 AND entry_no = 1`, d.ID); err == nil {
		t.Fatal("a frozen entry number changed")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE draws.entry_counters SET last_no = 1 WHERE draw_type = 'daily'`); err == nil {
		t.Fatal("the counter went back")
	}
}

func TestPhysical_ConcurrentOfficialsCannotDoubleRecordOrConfirm(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	live(t, e, d)
	numbers := []string{refs["a"][0], refs["b"][0], refs["c"][0], refs["c"][1]}
	var wg sync.WaitGroup
	results := make(chan error, len(numbers))
	for i, n := range numbers {
		wg.Add(1)
		go func(i int, n string) {
			defer wg.Done()
			_, err := e.svc.Record(ctx, d.ID, n, fmt.Sprint("race-", i), []string{alice, carol}[i%2])
			results <- err
		}(i, n)
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, draws.ErrPendingSelection):
			t.Fatal(err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d selections recorded at once", ok)
	}
	st := must(e.svc.PhysicalState(ctx, d.ID))(t)
	pending := st.Selections[0]
	confirmers := []string{bob, "staff:dave"}
	if pending.RecordedBy == carol {
		confirmers = []string{bob, alice}
	}
	results = make(chan error, 2)
	for _, who := range confirmers {
		wg.Add(1)
		go func(who string) {
			defer wg.Done()
			_, err := e.svc.Confirm(ctx, pending.ID, pending.EntryRef, who)
			results <- err
		}(who)
	}
	wg.Wait()
	close(results)
	ok = 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, draws.ErrState):
			t.Fatal(err)
		}
	}
	if ok != 1 || e.count(t, `SELECT count(*) FROM draws.physical_selections WHERE draw_id = $1 AND status = 'confirmed'`, d.ID) != 1 {
		t.Fatal("a selection was confirmed twice")
	}
}

func TestPhysical_ReplacementBatchNeedsRevocationAndWitnessedDestruction(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	b1 := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	must(e.svc.OpenBatch(ctx, b1.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b1.ID, 6, alice))(t)
	must(e.svc.RecordCount(ctx, b1.ID, 6, 0, 1, 0, "printer smudged 000004", alice))(t)
	_, err := e.svc.ConfirmRevoke(ctx, b1.ID, bob)
	refuses(t, err, draws.ErrBatchState) // nobody asked yet
	must(e.svc.RequestRevoke(ctx, b1.ID, "a damaged slip: replace the batch", alice))(t)
	_, err = e.svc.ConfirmRevoke(ctx, b1.ID, alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.ConfirmRevoke(ctx, b1.ID, bob))(t)
	b2 := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	if b2.Version != 2 || b2.Reference != "PB-DLY-20261214-V2" || b2.PDFSHA256 == b1.PDFSHA256 {
		t.Fatalf("replacement %+v", b2)
	}
	must(e.svc.OpenBatch(ctx, b2.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b2.ID, 6, alice))(t)
	must(e.svc.RecordCount(ctx, b2.ID, 6, 0, 0, 0, "", alice))(t)
	must(e.svc.ApproveBatch(ctx, b2.ID, bob))(t)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "Studio", DrumRef: "DRUM-01", SlipsInDrum: 6}, alice))(t)
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	// the old paper is not destroyed yet: the draw cannot be authorised
	_, err = e.svc.Authorise(ctx, d.ID, alice)
	refuses(t, err, draws.ErrNotReady)
	must(e.svc.RecordDestruction(ctx, b1.ID, "shredded in the cross-cut shredder, 16 Dec 09:10", alice))(t)
	_, err = e.svc.WitnessDestruction(ctx, b1.ID, alice)
	refuses(t, err, draws.ErrSameOfficial)
	must(e.svc.WitnessDestruction(ctx, b1.ID, bob))(t)
	must(e.svc.Authorise(ctx, d.ID, alice))(t)
	must(e.svc.Authorise(ctx, d.ID, bob))(t)
	// once authorised, the batch in the drum cannot be revoked: problems are draw exceptions
	_, err = e.svc.RequestRevoke(ctx, b2.ID, "second thoughts", alice)
	refuses(t, err, draws.ErrBatchState)
	st := must(e.svc.PhysicalState(ctx, d.ID))(t)
	if len(st.Batches) != 2 || st.Batches[0].Status != "destroyed" || st.Batches[1].Status != "active" || len(st.Batches[0].Events) != 8 {
		t.Fatalf("batches %+v", st.Batches)
	}
}

func TestPhysical_CancelledDuringTheCeremonyIsReRunWithTheSameNumbers(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	live(t, e, d)
	reserved := e.account(t, "PRIZE_RESERVED_DAILY")
	s := must(e.svc.Record(ctx, d.ID, refs["a"][0], "k1", alice))(t)
	x := must(e.svc.RaiseException(ctx, d.ID, draws.ExceptionInput{Kind: "duplicate_slip", SelectionID: s.ID,
		Description: "two slips reading 000001 came out of the drum together", Witnesses: "Alice, Bob, Carol"}, alice))(t)
	rerun := must(e.svc.ResolveException(ctx, x.ID, "draw_cancelled", "the drum cannot be trusted: void and re-run", bob))(t)
	if rerun.ID == d.ID || rerun.Status != "frozen" || rerun.RerunOf != d.ID || rerun.Reference != "DLY-20261214-R1" || rerun.SelectionMethod != draws.MethodPhysical {
		t.Fatalf("re-run %+v", rerun)
	}
	old := must(e.svc.Get(ctx, d.ID))(t)
	if old.Status != "voided" {
		t.Fatal(old.Status)
	}
	if e.count(t, `SELECT count(*) FROM draws.physical_selections WHERE id = $1 AND status = 'rejected'`, s.ID) != 0 ||
		e.count(t, `SELECT count(*) FROM draws.physical_selections WHERE id = $1 AND status = 'pending'`, s.ID) != 1 {
		t.Fatal("the pending selection must stay on record as it was")
	}
	// the re-run keeps the numbers given at payment, under a new manifest
	if e.count(t, `SELECT count(*) FROM draws.draw_entries a JOIN draws.draw_entries b ON a.ticket_id = b.ticket_id AND a.entry_no = b.entry_no
		WHERE a.draw_id = $1 AND b.draw_id = $2`, d.ID, rerun.ID) != 6 || rerun.EntryListHash == d.EntryListHash {
		t.Fatal("the re-run renumbered the entries or reused the manifest")
	}
	if e.account(t, "PRIZE_RESERVED_DAILY") != reserved {
		t.Fatal("the re-run must reserve what the voided draw released")
	}
	// the voided draw's batch is still in use until two officials revoke it and its paper is destroyed
	st := must(e.svc.PhysicalState(ctx, rerun.ID))(t)
	if st.Manifest == nil || st.Manifest.Verified {
		t.Fatal("the re-run's manifest must be verified afresh")
	}
	e.reconcileOK(t)
}

func TestPhysical_MethodIsFixedWhenTheDrawOpens(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 10, 0))
	e.clk.Set(nairobi(2026, 12, 14, 12, 0))
	u := e.player(t, 500)
	tk := e.buy(t, u, 1)[0] // the day's draws open as drand
	if entryRef(t, tk, "daily") != "" {
		t.Fatal("a drand draw has no entry number before its freeze")
	}
	must(e.svc.SetMethod(ctx, "daily", draws.MethodPhysical, "from tomorrow", "staff:admin"))(t)
	e.buy(t, u, 1)
	d := e.draw(t, "daily", "2026-12-14", "open")
	if d.SelectionMethod != draws.MethodDrand {
		t.Fatal("an open draw changed method")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE draws.draws SET selection_method = 'physical' WHERE id = $1`, d.ID); err == nil {
		t.Fatal("the database let a draw change method")
	}
	_, err := e.svc.VerifyManifest(ctx, d.ID, alice)
	refuses(t, err, draws.ErrMethod)
	_, err = e.svc.Record(ctx, d.ID, "000001", "k", alice)
	refuses(t, err, draws.ErrMethod)
	// the next day's draw is physical
	e.clk.Set(nairobi(2026, 12, 15, 12, 0))
	if ref := entryRef(t, e.buy(t, u, 1)[0], "daily"); ref != "000001" {
		t.Fatalf("next day's entry %q", ref)
	}
	if e.draw(t, "daily", "2026-12-15", "open").SelectionMethod != draws.MethodPhysical {
		t.Fatal("the next day's draw did not take the new method")
	}
	_, err = e.svc.SetMethod(ctx, "daily", "lottery-machine", "no", "staff:admin")
	refuses(t, err, draws.ErrInput)
	current, history, err := e.svc.MethodsInForce(ctx)
	if err != nil || current["daily"] != draws.MethodPhysical || current["weekly"] != draws.MethodDrand || len(history) != 1 {
		t.Fatalf("methods %v %v %v", current, history, err)
	}
}

func TestPhysical_CancelBeforeTheCeremonyTakesTwoOfficials(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, _ := frozenPhysical(t, e)
	if got := must(e.svc.CancelPhysical(ctx, d.ID, "the studio is unavailable", alice))(t); got.Status != "frozen" || got.ID != d.ID {
		t.Fatalf("one official voided it: %+v", got)
	}
	_, err := e.svc.CancelPhysical(ctx, d.ID, "again", alice)
	refuses(t, err, draws.ErrAlreadySigned)
	rerun := must(e.svc.CancelPhysical(ctx, d.ID, "agreed", bob))(t)
	if rerun.ID == d.ID || rerun.Status != "frozen" {
		t.Fatalf("re-run %+v", rerun)
	}
	e.reconcileOK(t)
}

func TestPhysical_RegisterSearchesAndMasks(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	d, refs := frozenPhysical(t, e)
	page := must(e.svc.Register(ctx, d.ID, draws.RegisterQuery{Limit: 4}))(t)
	if len(page.Entries) != 4 || page.NextAfter != 4 || !page.Frozen || page.Entries[0].EntryRef != "000001" ||
		!strings.Contains(page.Entries[0].Player, "•") || page.Entries[0].Status != "eligible" {
		t.Fatalf("page %+v", page)
	}
	rest := must(e.svc.Register(ctx, d.ID, draws.RegisterQuery{After: page.NextAfter, Limit: 4}))(t)
	if len(rest.Entries) != 2 || rest.NextAfter != 0 {
		t.Fatalf("rest %+v", rest)
	}
	one := must(e.svc.Register(ctx, d.ID, draws.RegisterQuery{EntryNo: refs["b"][0]}))(t)
	if len(one.Entries) != 1 || one.Entries[0].EntryRef != refs["b"][0] {
		t.Fatalf("by number %+v", one)
	}
	byTicket := must(e.svc.Register(ctx, d.ID, draws.RegisterQuery{TicketNumber: strings.ToLower(one.Entries[0].TicketNumber)}))(t)
	if len(byTicket.Entries) != 1 {
		t.Fatal("search by ticket number")
	}
	_, err := e.svc.Register(ctx, d.ID, draws.RegisterQuery{EntryNo: "abc"})
	refuses(t, err, draws.ErrEntryNumber)
	_ = time.Second
}

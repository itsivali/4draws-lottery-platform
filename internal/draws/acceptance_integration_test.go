//go:build integration

package draws_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/slips"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// acceptanceRecord is what the four-draw acceptance run leaves for each draw: enough to check it again by hand.
type acceptanceRecord struct {
	DrawType        string   `json:"draw_type"`
	Reference       string   `json:"reference"`
	PeriodStart     string   `json:"period_start"`
	PeriodEnd       string   `json:"period_end"`
	FreezeAt        string   `json:"freeze_at"`
	Entries         int      `json:"entries"`
	ManifestHash    string   `json:"manifest_hash"`
	PDFSHA256       string   `json:"pdf_sha256"`
	CertificateHash string   `json:"certificate_hash"`
	Winners         []string `json:"winning_entry_numbers"`
	Refusals        []string `json:"refusals_checked"`
	Verifier        string   `json:"public_verifier_output"`
	Payouts         int      `json:"prize_payouts_succeeded"`
}

// evidenceDir is where the run writes its evidence: $ACCEPTANCE_EVIDENCE when set (make acceptance), else a temp dir.
func evidenceDir(t *testing.T) string {
	t.Helper()
	if d := os.Getenv("ACCEPTANCE_EVIDENCE"); d != "" {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		return d
	}
	return t.TempDir()
}

func writeEvidence(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// The four-draw physical acceptance run (ADR 0060–0062, release acceptance AT-01/02/06–09/16–17/19–21/27–32/35):
// one cycle of all four draws, from purchase to a published, independently verified result that reconciles.
//
//   - the numbering policy is four_distinct and readiness, read from the persisted draws, says ready;
//   - four players buy tickets; every ticket holds four different numbers, one per draw and period;
//   - for each draw, at its own Nairobi period end (Daily 14 Dec, Weekly 14–20 Dec, Monthly December, Quarterly Q4
//     2026, the last two freezing on 1 January 2027): the frozen manifest carries exactly the numbers the players
//     were shown; the slip PDF carries exactly the manifest and no ticket or phone number; two officials count and
//     approve the batch, prepare and witness the drum and authorise the draw; refused selections (a number not in the
//     draw, a confirmation by the official who recorded it, a number already drawn) change nothing; each slip is
//     recorded by one official and confirmed by another; two officials approve; the platform's verification and
//     the public verifier (tools/verifier, run as a separate program on the published certificate, the manifest and
//     the PDF) both agree; a changed byte in the PDF or the manifest is refused;
//   - the winners see their prizes on their tickets and the draws reconcile with the ledger.
//
// Evidence (certificates, manifests, PDFs, verifier output, summary.json) goes to $ACCEPTANCE_EVIDENCE.
func TestAcceptance_FourDrawPhysicalCycle(t *testing.T) {
	ctx := context.Background()
	dir := evidenceDir(t)
	e := setup(t, nairobi(2026, 12, 14, 9, 0)) // a Monday: the week, the month and the quarter are all open
	for _, typ := range draws.Types {
		must(e.svc.SetMethod(ctx, typ, draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
		e.fund(t, typ, 20_000)
	}
	e.schedule(t) // the four current draws open, physical
	r := must(e.svc.Readiness(ctx, "sandbox", true))(t)
	if r.State != draws.ReadyState || !r.Guaranteed {
		t.Fatalf("readiness before the policy: %+v", r)
	}
	must(e.svc.SetNumberingPolicy(ctx, draws.PolicyFourDistinct, "four different numbers on every ticket", "staff:admin"))(t)
	if r = must(e.svc.Readiness(ctx, "sandbox", true))(t); r.State != draws.ReadyState || !r.SalesOpen || r.Policy != draws.PolicyFourDistinct {
		t.Fatalf("readiness: %+v", r)
	}

	// purchases: four players, one to three tickets each, at different times of the day
	held := map[string][]int{}
	var all []tickets.Ticket
	players := []string{e.player(t, 1_000), e.player(t, 1_000), e.player(t, 1_000), e.player(t, 1_000)}
	for i, n := range []int{3, 1, 2, 1, 2} {
		e.clk.Set(nairobi(2026, 12, 14, 10+i, 0))
		for _, tk := range e.buy(t, players[i%len(players)], n) {
			all = append(all, tk)
			if len(tk.Draws) != 4 {
				t.Fatalf("ticket %s in %d draws", tk.Number, len(tk.Draws))
			}
			mine := map[int]bool{}
			for _, p := range tk.Draws {
				if p.SelectionMethod != draws.MethodPhysical || p.EntryNo < 1 || mine[p.EntryNo] {
					t.Fatalf("ticket %s: %+v", tk.Number, tk.Draws)
				}
				start, _, _ := draws.Period(p.DrawType, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
				if p.PeriodStart != start.Format(time.DateOnly) {
					t.Fatalf("ticket %s %s period %s", tk.Number, p.DrawType, p.PeriodStart)
				}
				mine[p.EntryNo] = true
				held[p.DrawType] = append(held[p.DrawType], p.EntryNo)
			}
		}
	}
	for _, typ := range draws.Types {
		if len(held[typ]) != 9 || !slices.IsSorted(held[typ]) || len(slices.Compact(slices.Clone(held[typ]))) != 9 {
			t.Fatalf("%s numbers %v", typ, held[typ])
		}
	}

	payer := newPrizePayer(t, e)
	var records []acceptanceRecord
	run := func(typ, start string) {
		t.Helper()
		d := e.draw(t, typ, start, "frozen")
		rec := acceptanceRecord{DrawType: typ, PeriodStart: d.PeriodStart, PeriodEnd: d.PeriodEnd, Entries: d.Entries,
			FreezeAt: d.FreezeAt.Format(time.RFC3339)}

		// the manifest: verified by an official, exactly the numbers on the tickets
		m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
		manifest, _, err := e.svc.ManifestFile(ctx, d.ID, carol)
		if err != nil {
			t.Fatal(err)
		}
		var inManifest []int
		for _, line := range strings.Split(strings.TrimSpace(string(manifest)), "\n")[1:] {
			n, err := strconv.Atoi(strings.SplitN(line, "|", 2)[0])
			if err != nil {
				t.Fatal(err)
			}
			inManifest = append(inManifest, n)
		}
		if !m.Verified || m.EntryCount != 9 || !slices.Equal(inManifest, held[typ]) {
			t.Fatalf("%s manifest %+v: %v, tickets show %v", typ, m, inManifest, held[typ])
		}
		rec.ManifestHash = m.Hash

		// the slips: generated from the manifest, read back, nothing else on them
		b := must(e.svc.GenerateBatch(ctx, d.ID, 12, alice))(t)
		f := must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
		var pdf bytes.Buffer
		must(f.WriteTo(&pdf))(t)
		if sha(pdf.Bytes()) != b.PDFSHA256 {
			t.Fatalf("%s PDF hash %s, batch says %s", typ, sha(pdf.Bytes()), b.PDFSHA256)
		}
		pages := must(slips.Extract(pdf.Bytes()))(t)
		var onSlips []int
		for _, p := range pages[1:] {
			onSlips = append(onSlips, slips.EntryNumbers(p, m.NumberWidth)...)
			if phone.MatchString(strings.Join(p.Strings, " ")) {
				t.Fatalf("a phone number on a %s slip page", typ)
			}
		}
		if !slices.Equal(onSlips, held[typ]) || b.SlipCount != 9 {
			t.Fatalf("%s slips %v (%d), tickets show %v", typ, onSlips, b.SlipCount, held[typ])
		}
		for _, tk := range all {
			if bytes.Contains(pdf.Bytes(), []byte(tk.Number)) || bytes.Contains(pdf.Bytes(), []byte(strings.ReplaceAll(tk.Number, "-", ""))) {
				t.Fatalf("ticket number %s on a %s slip", tk.Number, typ)
			}
		}
		rec.PDFSHA256 = b.PDFSHA256

		// two officials: count and approve, prepare and witness, authorise
		must(e.svc.RecordPrinted(ctx, b.ID, b.SlipCount, alice))(t)
		// a duplicate printed slip found at the count: a discrepancy, and the batch cannot be approved (AT-18)
		_, err = e.svc.RecordCount(ctx, b.ID, b.SlipCount+1, 0, 0, 1, "", alice)
		refuses(t, err, draws.ErrReason)
		if c := must(e.svc.RecordCount(ctx, b.ID, b.SlipCount+1, 0, 0, 1, "one slip printed twice", alice))(t); c.Status != "discrepancy" {
			t.Fatalf("%s count with a duplicate slip: %+v", typ, c)
		}
		_, err = e.svc.ApproveBatch(ctx, b.ID, bob)
		refuses(t, err, draws.ErrBatchState)
		rec.Refusals = append(rec.Refusals, "a batch with a duplicate printed slip cannot be approved")
		must(e.svc.RecordCount(ctx, b.ID, b.SlipCount, 0, 0, 0, "", alice))(t) // the duplicate removed and kept as evidence
		_, err = e.svc.ApproveBatch(ctx, b.ID, alice)
		refuses(t, err, draws.ErrSameOfficial)
		rec.Refusals = append(rec.Refusals, "batch approved by the official who counted it")
		b = must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
		must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "4draws studio, Nairobi", DrumRef: "DRUM-01", SlipsInDrum: b.SlipCount}, alice))(t)
		must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
		must(e.svc.Authorise(ctx, d.ID, alice))(t)
		_, err = e.svc.Authorise(ctx, d.ID, alice)
		refuses(t, err, draws.ErrAlreadySigned)
		rec.Refusals = append(rec.Refusals, "second authorisation by the same official")
		must(e.svc.Authorise(ctx, d.ID, bob))(t)
		must(e.svc.Start(ctx, d.ID, carol))(t)

		// refused selections change nothing
		width := m.NumberWidth
		_, err = e.svc.Record(ctx, d.ID, draws.FormatEntryNo(held[typ][len(held[typ])-1]+1, width), "absent-"+typ, alice)
		refuses(t, err, draws.ErrNoSuchEntry)
		rec.Refusals = append(rec.Refusals, "a number that is not in the draw")
		first := draws.FormatEntryNo(held[typ][0], width)
		s := must(e.svc.Record(ctx, d.ID, first, "first-"+typ, alice))(t)
		_, err = e.svc.Confirm(ctx, s.ID, first, alice)
		refuses(t, err, draws.ErrSameOfficial)
		rec.Refusals = append(rec.Refusals, "a confirmation by the official who recorded the slip")
		_, err = e.svc.Confirm(ctx, s.ID, draws.FormatEntryNo(held[typ][1], width), bob)
		refuses(t, err, draws.ErrMismatch)
		rec.Refusals = append(rec.Refusals, "a confirmation of a different number")
		must(e.svc.Confirm(ctx, s.ID, first, bob))(t)
		// the same number announced again: refused, and the draw held until a different official resolves it (AT-22, AT-23)
		_, err = e.svc.Record(ctx, d.ID, first, "again-"+typ, alice)
		refuses(t, err, draws.ErrAlreadyDrawn)
		st := must(e.svc.PhysicalState(ctx, d.ID))(t)
		if st.Session == nil || st.Session.Status != "on_hold" || len(st.Exceptions) != 1 || st.Exceptions[0].Kind != "already_selected" {
			t.Fatalf("%s after a duplicate: %+v %+v", typ, st.Session, st.Exceptions)
		}
		_, err = e.svc.Record(ctx, d.ID, draws.FormatEntryNo(held[typ][1], width), "while-held-"+typ, alice)
		refuses(t, err, draws.ErrSession)
		_, err = e.svc.ResolveException(ctx, st.Exceptions[0].ID, "procedure_repeated", "the duplicate slip was removed", alice)
		refuses(t, err, draws.ErrSameOfficial)
		must(e.svc.ResolveException(ctx, st.Exceptions[0].ID, "procedure_repeated", "the duplicate slip was removed and bagged as evidence", bob))(t)
		must(e.svc.Resume(ctx, d.ID, carol))(t)
		rec.Refusals = append(rec.Refusals, "a number already drawn holds the draw until a different official resolves it")

		done := drawAll(t, e, d)
		if done.Status != "conducted" || len(done.Results) == 0 {
			t.Fatalf("%s completed %+v", typ, done)
		}
		if _, _, err := e.svc.CertificateOf(ctx, d.ID); err == nil {
			t.Fatalf("%s certificate public before approval", typ)
		}
		// a recorded selection pays nothing: prizes are paid only once two officials have approved the result
		if n, err := payer.svc.PayPrizes(ctx); err != nil || n != 0 {
			t.Fatalf("%s: %d prize payouts before approval (%v)", typ, n, err)
		}
		must(e.svc.ApprovePhysical(ctx, d.ID, alice))(t)
		_, err = e.svc.ApprovePhysical(ctx, d.ID, alice)
		refuses(t, err, draws.ErrAlreadySigned)
		rec.Refusals = append(rec.Refusals, "a second approval by the same official")
		approved := must(e.svc.ApprovePhysical(ctx, d.ID, bob))(t)
		if approved.Status != "approved" {
			t.Fatalf("%s approved %+v", typ, approved)
		}
		v := must(e.svc.VerifyPhysical(ctx, d.ID))(t)
		if !v.OK || !v.Published {
			t.Fatalf("%s verification %+v", typ, v)
		}
		rec.Reference = v.Reference
		for _, w := range approved.Results {
			rec.Winners = append(rec.Winners, draws.FormatEntryNo(w.EntryNo, width))
			if !slices.Contains(held[typ], w.EntryNo) {
				t.Fatalf("%s winner %d is not a ticket's number", typ, w.EntryNo)
			}
		}

		// the published certificate, checked by the public verifier as a separate program
		cert, hash, err := e.svc.CertificateOf(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if phone.Match(cert) {
			t.Fatalf("%s certificate names a phone number", typ)
		}
		rec.CertificateHash = hash
		prefix := strings.ToLower(v.Reference)
		certPath := writeEvidence(t, dir, prefix+"-certificate.json", cert)
		manifestPath := writeEvidence(t, dir, prefix+"-manifest.txt", manifest)
		pdfPath := writeEvidence(t, dir, prefix+"-slips.pdf", pdf.Bytes())
		out, err := verifier(ctx, "draw", "-certificate", certPath, "-hash", hash, "-manifest", manifestPath, "-pdf", pdfPath)
		if err != nil || strings.Contains(out, "MISMATCH") {
			t.Fatalf("%s public verifier: %v\n%s", typ, err, out)
		}
		rec.Verifier = out
		writeEvidence(t, dir, prefix+"-verifier.txt", []byte(out))

		// one changed byte in the PDF, or one changed manifest line, is refused
		bad := bytes.Clone(pdf.Bytes())
		i := bytes.LastIndex(bad, []byte(draws.FormatEntryNo(held[typ][2], width)))
		bad[i+width-1] ^= 1
		if out, err := verifier(ctx, "draw", "-certificate", certPath, "-manifest", manifestPath,
			"-pdf", writeEvidence(t, t.TempDir(), "bad.pdf", bad)); err == nil || !strings.Contains(out, "MISMATCH") {
			t.Fatalf("%s: the verifier accepted a changed PDF:\n%s", typ, out)
		}
		badManifest := bytes.Replace(manifest, []byte("\n"+draws.FormatEntryNo(held[typ][2], width)), []byte("\n"+draws.FormatEntryNo(held[typ][2]+90, width)), 1)
		if out, err := verifier(ctx, "draw", "-certificate", certPath, "-manifest",
			writeEvidence(t, t.TempDir(), "bad.txt", badManifest)); err == nil || !strings.Contains(out, "MISMATCH") {
			t.Fatalf("%s: the verifier accepted a changed manifest:\n%s", typ, out)
		}
		rec.Refusals = append(rec.Refusals, "the public verifier refuses a changed PDF and a changed manifest")

		// the prizes are paid through M-Pesa B2C (Daraja's mock), once each, and the draw becomes paid (AT-30)
		payable := "PRIZES_PAYABLE_" + strings.ToUpper(typ)
		if owed := e.account(t, payable); owed <= 0 {
			t.Fatalf("%s: nothing owed to the winners (%d)", typ, owed)
		}
		if n, err := payer.svc.PayPrizes(ctx); err != nil || n != len(approved.Results) {
			t.Fatalf("%s: %d prize payouts for %d prizes (%v)", typ, n, len(approved.Results), err)
		}
		if n, err := payer.svc.PayPrizes(ctx); err != nil || n != 0 {
			t.Fatalf("%s: prizes paid twice (%d, %v)", typ, n, err)
		}
		for id, st := range payer.settle(t, d.ID) {
			if st != "succeeded" {
				t.Fatalf("%s prize payout %s: %s", typ, id, st)
			}
			rec.Payouts++
		}
		if owed := e.account(t, payable); owed != 0 {
			t.Fatalf("%s: %d still owed to the winners after payment", typ, owed)
		}
		e.schedule(t)
		if paid := must(e.svc.Get(ctx, d.ID))(t); paid.Status != "paid" {
			t.Fatalf("%s after payment: %s", typ, paid.Status)
		}
		records = append(records, rec)
	}

	e.clk.Set(nairobi(2026, 12, 15, 0, 6)) // Daily 14 December freezes at 00:05
	e.schedule(t)
	run("daily", "2026-12-14")
	e.clk.Set(nairobi(2026, 12, 21, 0, 6)) // Weekly 14–20 December, Sunday to Monday
	e.schedule(t)
	run("weekly", "2026-12-14")
	e.clk.Set(nairobi(2027, 1, 1, 0, 6)) // December and Q4 2026 end together, the year turns
	e.schedule(t)
	run("monthly", "2026-12-01")
	run("quarterly", "2026-10-01")

	// the winners see their prizes, each on the ticket and draw it was won with
	won := 0
	for _, p := range players {
		page := must(e.tickets.List(ctx, p, 50, ""))(t)
		for _, tk := range page.Tickets {
			for _, part := range tk.Draws {
				if part.Won {
					won++
					if part.PrizeKES <= 0 || part.DrawStatus != "paid" {
						t.Fatalf("prize %+v", part)
					}
				}
			}
		}
	}
	wins := 0
	for _, r := range records {
		wins += len(r.Winners)
	}
	if won != wins || wins == 0 {
		t.Fatalf("players see %d prizes, the draws published %d", won, wins)
	}
	e.reconcileOK(t)
	if r, err := payer.svc.Reconcile(ctx); err != nil || !r.OK {
		t.Fatalf("payout reconciliation %+v %v", r, err)
	}

	summary := map[string]any{"run": "four-draw physical acceptance", "environment": "sandbox practice: not valid",
		"policy": draws.PolicyFourDistinct, "tickets": len(all), "players": len(players), "draws": records}
	raw, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeEvidence(t, dir, "summary.json", raw)
	t.Logf("evidence in %s", dir)
}

// verifier runs the public verifier (tools/verifier) as its own program, as anyone checking a draw would.
func verifier(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"run", "../../tools/verifier"}, args...)...) //nolint:gosec // fixed program, test paths
	out, err := cmd.CombinedOutput()
	return string(out), err
}

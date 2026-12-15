package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// physicalFixture is a small physical draw: entries 000001..000004 (000003 refunded, so absent), players u1 (two
// entries) and u2, u3; prize fund 1,000 split 75/50/25. u1's 000001 wins first, u1's 000002 is set aside, a mistyped
// 000004 is rejected, then 000004 and 000005 win.
func physicalFixture(t *testing.T) (cert map[string]any, manifest string) {
	t.Helper()
	manifest = "pm1|d1|daily|2026-12-14|2026-12-14|DLY-20261214|width=6|count=4\n" +
		"000001|e1|AAAA-AAAA-AAA1|t1|u1|2026-12-14T09:00:00.000000Z|eligible\n" +
		"000002|e2|AAAA-AAAA-AAA2|t2|u1|2026-12-14T09:01:00.000000Z|eligible\n" +
		"000004|e4|AAAA-AAAA-AAA4|t4|u2|2026-12-14T09:03:00.000000Z|eligible\n" +
		"000005|e5|AAAA-AAAA-AAA5|t5|u3|2026-12-14T09:04:00.000000Z|eligible\n"
	sum := sha256.Sum256([]byte(manifest))
	rank := func(n int) *int { return &n }
	sel := func(seq int, no, outcome, status string, r *int, confirmedBy string) map[string]any {
		m := map[string]any{"seq": seq, "entry_no": no, "outcome": outcome, "status": status, "recorded_by": "staff:a"}
		if r != nil {
			m["rank"] = *r
		}
		if confirmedBy != "" {
			m["confirmed_by"] = confirmedBy
		}
		return m
	}
	cert = map[string]any{
		"certificate_version": "physical/v1", "selection_method": "physical_presenter", "environment": "sandbox",
		"draw_id": "d1", "draw_type": "daily", "period_start": "2026-12-14", "period_end": "2026-12-14", "reference": "DLY-20261214",
		"manifest": map[string]any{"format": "pm1", "entry_count": 4, "first_no": 1, "last_no": 5, "number_width": 6, "hash_alg": "sha256",
			"manifest_hash": hex.EncodeToString(sum[:])},
		"print_batch":    map[string]any{"reference": "PB-DLY-20261214-V1", "pdf_sha256": strings.Repeat("ab", 32), "slip_count": 4, "counted_slips": 4, "counted_by": "staff:a", "approved_by": "staff:b"},
		"session":        map[string]any{"slips_in_drum": 4, "prepared_by": "staff:a", "witnessed_by": "staff:b"},
		"authorisations": []any{map[string]any{"official": "staff:a"}, map[string]any{"official": "staff:b"}},
		"pool_base_kes":  1250, "payout_bps": 8000, "company_bps": 2000, "prize_fund_kes": 1000, "company_share_kes": 250, "weights": []int{75, 50, 25},
		"selections": []any{
			sel(1, "000001", "winner", "confirmed", rank(1), "staff:b"),
			sel(2, "000002", "set_aside", "confirmed", nil, "staff:b"),
			sel(3, "000005", "winner", "rejected", rank(2), ""),
			sel(4, "000004", "winner", "confirmed", rank(2), "staff:b"),
			sel(5, "000005", "winner", "confirmed", rank(3), "staff:b"),
		},
		"prizes": []any{
			map[string]any{"rank": 1, "amount_kes": 500, "entry_no": "000001", "ticket_number": "AAAA-AAAA-AAA1"},
			map[string]any{"rank": 2, "amount_kes": 333, "entry_no": "000004", "ticket_number": "AAAA-AAAA-AAA4"},
			map[string]any{"rank": 3, "amount_kes": 167, "entry_no": "000005", "ticket_number": "AAAA-AAAA-AAA5"},
		},
	}
	return cert, manifest
}

func runPhysicalFixture(t *testing.T, cert map[string]any, manifest string, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	raw, _ := json.Marshal(cert)
	cp, mp := filepath.Join(dir, "cert.json"), filepath.Join(dir, "manifest.txt")
	if err := os.WriteFile(cp, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	var out bytes.Buffer
	err := run(append([]string{"draw", "-certificate", cp, "-hash", hex.EncodeToString(sum[:]), "-manifest", mp}, args...), &out)
	return out.String(), err
}

func TestPhysical_VerifiesAConsistentRecord(t *testing.T) {
	cert, manifest := physicalFixture(t)
	out, err := runPhysicalFixture(t, cert, manifest)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"manifest ok: 4 entries", "selections ok: 3 prizes", "one prize per player ok", "cannot prove how the slips"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestPhysical_RefusesEveryKindOfInconsistency(t *testing.T) {
	sels := func(c map[string]any) []any { return c["selections"].([]any) }
	for name, tamper := range map[string]func(c map[string]any, m *string){
		"manifest changed":    func(_ map[string]any, m *string) { *m = strings.Replace(*m, "u3", "u9", 1) },
		"manifest of another": func(c map[string]any, _ *string) { c["draw_id"] = "d2" },
		"a number not entered": func(c map[string]any, _ *string) {
			sels(c)[4].(map[string]any)["entry_no"] = "000003"
			c["prizes"].([]any)[2].(map[string]any)["entry_no"] = "000003"
		},
		"an entry drawn twice": func(c map[string]any, _ *string) {
			sels(c)[4].(map[string]any)["entry_no"] = "000001"
			c["prizes"].([]any)[2].(map[string]any)["entry_no"] = "000001"
		},
		"self-confirmed":     func(c map[string]any, _ *string) { sels(c)[3].(map[string]any)["confirmed_by"] = "staff:a" },
		"unconfirmed winner": func(c map[string]any, _ *string) { sels(c)[3].(map[string]any)["status"] = "pending" },
		"a player won twice": func(c map[string]any, _ *string) {
			s := sels(c)[1].(map[string]any)
			s["outcome"] = "winner"
			s["rank"] = 2
		},
		"set aside wrongly": func(c map[string]any, _ *string) {
			s := sels(c)[4].(map[string]any)
			s["outcome"] = "set_aside"
			delete(s, "rank")
		},
		"a prize amount":         func(c map[string]any, _ *string) { c["prizes"].([]any)[0].(map[string]any)["amount_kes"] = 501 },
		"one authorisation":      func(c map[string]any, _ *string) { c["authorisations"] = []any{map[string]any{"official": "staff:a"}} },
		"batch self-approved":    func(c map[string]any, _ *string) { c["print_batch"].(map[string]any)["approved_by"] = "staff:a" },
		"slips short in drum":    func(c map[string]any, _ *string) { c["session"].(map[string]any)["slips_in_drum"] = 3 },
		"unwitnessed drum":       func(c map[string]any, _ *string) { c["session"].(map[string]any)["witnessed_by"] = "staff:a" },
		"company share inflated": func(c map[string]any, _ *string) { c["company_share_kes"] = 251 },
		"out of sequence":        func(c map[string]any, _ *string) { sels(c)[0].(map[string]any)["seq"] = 2 },
	} {
		cert, manifest := physicalFixture(t)
		tamper(cert, &manifest)
		if out, err := runPhysicalFixture(t, cert, manifest); err == nil || !strings.Contains(err.Error(), "MISMATCH") {
			t.Errorf("%s: accepted (%v)\n%s", name, err, out)
		}
	}
}

func TestPhysical_ChecksTheSlipPDFWhenGiven(t *testing.T) {
	cert, manifest := physicalFixture(t)
	pdf := []byte("%PDF-1.4 the slips")
	sum := sha256.Sum256(pdf)
	cert["print_batch"].(map[string]any)["pdf_sha256"] = hex.EncodeToString(sum[:])
	p := filepath.Join(t.TempDir(), "batch.pdf")
	if err := os.WriteFile(p, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runPhysicalFixture(t, cert, manifest, "-pdf", p); err != nil || !strings.Contains(out, "slip PDF ok") {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(p, append(pdf, '!'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runPhysicalFixture(t, cert, manifest, "-pdf", p); err == nil {
		t.Fatal("a changed PDF was accepted")
	}
}

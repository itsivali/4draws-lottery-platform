package draws_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/drand"
)

// goldenFallback builds a fallen-back physical draw's certificate the way Conduct does (ADR 0061), from the same
// recorded quicknet beacon as the golden digital certificate, and its pm1 manifest: the entry numbers have gaps (a
// refund and numbers skipped so one ticket's four numbers differ), so a prize's position and entry number differ.
func goldenFallback(t *testing.T) ([]byte, []byte) {
	t.Helper()
	raw, err := os.ReadFile("drand/testdata/round-1000000.json")
	if err != nil {
		t.Fatal(err)
	}
	var b drand.Beacon
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	const drawID = "0192f3a0-0000-7000-8000-0000000000f1"
	players := []string{"0192f3a0-0000-7000-8000-00000000001a", "0192f3a0-0000-7000-8000-00000000001b",
		"0192f3a0-0000-7000-8000-00000000001c", "0192f3a0-0000-7000-8000-00000000001d"}
	numbers := []int{2, 3, 4, 6, 7, 9, 10, 11, 12, 15, 16, 17} // gaps: never handed out, or refunded
	holders := []int{0, 0, 0, 0, 0, 0, 1, 1, 0, 2, 3, 0}
	paid := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	me := make([]draws.ManifestEntry, len(numbers))
	for i, n := range numbers {
		me[i] = draws.ManifestEntry{EntryNo: n, EntryID: fmt.Sprintf("0192f3a0-0000-7000-a000-%012d", n), TicketNumber: fmt.Sprintf("FB%02d-K7MP-Q9XR", n),
			TicketID: fmt.Sprintf("0192f3a0-0000-7000-9000-%012d", n), UserID: players[holders[i]], PaidAt: paid.Add(time.Duration(n) * time.Minute)}
	}
	var manifest bytes.Buffer
	h := draws.ManifestHeader{DrawID: drawID, DrawType: "daily", PeriodStart: "2026-12-18", PeriodEnd: "2026-12-18", Reference: "DLY-20261218", Width: 6}
	if err := draws.WriteManifest(&manifest, h, me); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(manifest.Bytes())
	seed := sha256.Sum256([]byte("golden fallback seed"))
	commit := sha256.Sum256(seed[:])
	f := draws.Figures(1_250, 8000, 2000)
	weights := []int{75, 50, 25}
	cert := draws.Certificate{DrawID: drawID, DrawType: "daily", PeriodStart: "2026-12-18", PeriodEnd: "2026-12-18", Entries: len(me),
		EntryListHash: hex.EncodeToString(sum[:]), SeedCommit: hex.EncodeToString(commit[:]), RevealedSeed: hex.EncodeToString(seed[:]),
		Beacon: b, ChainHash: drand.Quicknet.Hash, PoolRuleVersion: 1, PoolBaseKES: f.Base, PayoutBps: 8000, CompanyBps: 2000,
		PrizeFundKES: f.PrizeFund, CompanyShareKES: f.CompanyShare, Weights: weights, Algorithm: draws.FallbackAlgorithm,
		Fallback: &draws.CertFallback{At: time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC), Reason: "the studio was unavailable", ManifestFormat: draws.ManifestFormat}}
	users, tickets := make([]string, len(me)), make([]string, len(me))
	for i, e := range me {
		users[i], tickets[i] = e.UserID, e.TicketNumber
	}
	randomness, _ := hex.DecodeString(b.Randomness)
	ranks, err := draws.Ranks(f.PrizeFund, weights)
	if err != nil {
		t.Fatal(err)
	}
	wins := draws.Award(draws.Key(randomness, seed[:], cert.EntryListHash, drawID), users, tickets, ranks)
	for i := range wins {
		wins[i].Position, wins[i].EntryNo = wins[i].EntryNo, numbers[wins[i].EntryNo-1]
	}
	cert.Prizes = wins
	out, err := json.Marshal(cert)
	if err != nil {
		t.Fatal(err)
	}
	return out, manifest.Bytes()
}

// The fallback's golden certificate and manifest are shared with tools/verifier.
func TestGoldenFallbackCertificate_NamesEntriesByNumberAtTheirPickedPositions(t *testing.T) {
	cert, manifest := goldenFallback(t)
	if *update {
		if err := os.WriteFile("testdata/fallback_certificate.json", cert, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("testdata/fallback_manifest.txt", manifest, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantCert, err := os.ReadFile("testdata/fallback_certificate.json")
	if err != nil {
		t.Fatal(err)
	}
	wantManifest, err := os.ReadFile("testdata/fallback_manifest.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cert, wantCert) || !bytes.Equal(manifest, wantManifest) {
		t.Fatal("the golden fallback certificate changed (run with -update only if intended)")
	}
	var c draws.Certificate
	if err := json.Unmarshal(cert, &c); err != nil {
		t.Fatal(err)
	}
	moved := false
	for _, w := range c.Prizes {
		moved = moved || w.Position != w.EntryNo
	}
	if len(c.Prizes) != 3 || !moved {
		t.Fatalf("the fixture must name entries whose number is not their position: %+v", c.Prizes)
	}
}

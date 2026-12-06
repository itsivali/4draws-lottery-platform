//go:build distribution

package draws

import (
	"crypto/sha256"
	"testing"
)

// TestPickDistribution10M draws ten million winners from a 97-entry draw (a prime, so no power of two divides it and
// the rejection step in Pick matters) and checks that every entry comes up as often as chance allows: a chi-square
// test against the uniform distribution. The key is fixed, so the run is reproducible, not flaky. Nightly only
// (go test -tags distribution); the per-commit tests check Pick's range and determinism.
func TestPickDistribution10M(t *testing.T) {
	const n, picks = 97, 10_000_000
	key := sha256.Sum256([]byte("4draws nightly distribution check"))
	counts := make([]int, n)
	for i := range picks {
		counts[Pick(key[:], i, n)-1]++ // entry numbers are 1-based
	}
	want := float64(picks) / n
	chi := 0.0
	for _, c := range counts {
		d := float64(c) - want
		chi += d * d / want
	}
	// the 99.9th percentile of chi-square with 96 degrees of freedom is about 145.0
	if chi > 145 {
		t.Fatalf("picks are not uniform: chi-square %.1f over %d entries (counts %v)", chi, n, counts)
	}
	t.Logf("chi-square %.1f with %d degrees of freedom", chi, n-1)
}

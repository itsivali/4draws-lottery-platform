package tickets_test

import (
	"regexp"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

var shape = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

func TestNewNumber_IsWellFormedAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for range 100_000 {
		n, err := tickets.NewNumber()
		if err != nil {
			t.Fatal(err)
		}
		if !shape.MatchString(n) {
			t.Fatalf("number %q has the wrong shape (the database would refuse it)", n)
		}
		if seen[n] {
			t.Fatalf("repeat %s within 100,000 numbers", n)
		}
		seen[n] = true
	}
}

func TestNewNumber_EveryCharacterIsEquallyLikely(t *testing.T) {
	const draws = 20_000
	counts := map[rune]int{}
	for range draws {
		n, _ := tickets.NewNumber()
		for _, r := range n {
			if r != '-' {
				counts[r]++
			}
		}
	}
	if len(counts) != 32 {
		t.Fatalf("%d distinct characters, want 32", len(counts))
	}
	exp := float64(draws*tickets.NumberLen) / 32
	var x2 float64
	for _, c := range counts {
		d := float64(c) - exp
		x2 += d * d / exp
	}
	if x2 > 61.1 { // 31 degrees of freedom, p = 0.001
		t.Fatalf("not uniform: chi-square %.1f", x2)
	}
}

func TestNormalizeNumber_AcceptsWhatPeopleType(t *testing.T) {
	for in, want := range map[string]string{
		"4d7k-m2qx-9h3a": "4D7K-M2QX-9H3A",
		"4D7KM2QX9H3A":   "4D7K-M2QX-9H3A",
		"4d7k m2qx 9h3a": "4D7K-M2QX-9H3A",
		"OIL0-0000-0000": "0110-0000-0000", // O reads as 0, I and L as 1
		"4D7K-M2QX-9H3":  "",
		"4D7K-M2QX-9H3U": "", // U is not in the alphabet
		"":               "",
	} {
		if got := tickets.NormalizeNumber(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

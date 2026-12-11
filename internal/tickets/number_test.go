package tickets_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

var shape = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

func TestNewNumber_IsWellFormedAndUnique(t *testing.T) {
	seen := map[string]bool{}
	start := time.Date(2026, 12, 11, 0, 0, 0, 0, eat)
	for i := range 100_000 { // a hundred thousand tickets over about a year: 1 in 3,000,000 chance of a repeat
		n, err := tickets.NewNumberAt(start.Add(time.Duration(i) * 5 * time.Minute))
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
	at := time.Date(2026, 12, 11, 14, 58, 0, 0, eat) // all in one hour: the time must not show in any character
	for range draws {
		n, _ := tickets.NewNumberAt(at)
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

var eat = time.FixedZone("EAT", 3*3600)

// A number says when it was issued (ADR 0059): the year, month, day and hour, Nairobi time.
func TestDecodeNumber_ReadsWhenANumberWasIssued(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(2026, 12, 11, 14, 58, 41, 0, eat),
		time.Date(2026, 1, 1, 0, 0, 0, 0, eat),
		time.Date(2027, 2, 28, 23, 59, 59, 0, eat),
		time.Date(2057, 12, 31, 12, 1, 0, 0, eat),
		time.Date(2026, 12, 11, 11, 58, 0, 0, time.UTC), // 14:58 in Nairobi
	} {
		for range 200 {
			n, err := tickets.NewNumberAt(at)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := tickets.DecodeNumber(n)
			want := at.In(eat).Truncate(time.Hour)
			if !ok || !got.Equal(want) {
				t.Fatalf("%s from %v decodes to %v %v, want %v", n, at, got, ok, want)
			}
			if got, ok := tickets.DecodeNumber(strings.ToLower(strings.ReplaceAll(n, "-", ""))); !ok || !got.Equal(want) {
				t.Fatalf("as typed: %v %v", got, ok)
			}
		}
	}
}

// Two numbers from the same hour share nothing visible: no position repeats more than chance allows.
func TestNewNumberAt_NumbersFromTheSameMinuteLookUnrelated(t *testing.T) {
	at := time.Date(2026, 12, 11, 14, 58, 0, 0, eat)
	a, _ := tickets.NewNumberAt(at)
	same := 0
	for range 1000 {
		b, _ := tickets.NewNumberAt(at)
		for i := range a {
			if a[i] != '-' && a[i] == b[i] {
				same++
			}
		}
	}
	// 12 positions, 1 in 32 each: about 375 matches in 1,000 numbers
	if same > 500 {
		t.Fatalf("%d matching characters in 1,000 numbers from one minute: the time shows", same)
	}
}

// Every mistyped single character is caught by the check character; malformed input never decodes.
func TestDecodeNumber_CatchesATypoAndRefusesWhatIsNotAnIssuedNumber(t *testing.T) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	n, _ := tickets.NewNumberAt(time.Date(2026, 12, 11, 14, 58, 0, 0, eat))
	missed := 0
	for i := range n {
		if n[i] == '-' {
			continue
		}
		for _, r := range alphabet {
			if byte(r) == n[i] {
				continue
			}
			typo := n[:i] + string(r) + n[i+1:]
			if _, ok := tickets.DecodeNumber(typo); ok {
				missed++
			}
		}
	}
	if missed > 0 {
		t.Fatalf("%d single-character typos decoded", missed)
	}
	for _, bad := range []string{"", "4D7K-M2QX-9H3", "0000-0000-000U"} {
		if _, ok := tickets.DecodeNumber(bad); ok {
			t.Errorf("%q decoded", bad)
		}
	}
}

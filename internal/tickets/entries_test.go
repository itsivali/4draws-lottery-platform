package tickets

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"
)

// distinct reports whether a ticket's numbers all differ.
func distinct(nos []int32) bool {
	seen := map[int32]bool{}
	for _, n := range nos {
		if seen[n] {
			return false
		}
		seen[n] = true
	}
	return true
}

func TestPlanEntryNos_FreshCountersWouldCollideAndDoNot(t *testing.T) {
	// four new periods: independent counters would give the first ticket 1, 1, 1, 1
	nos, last, err := PlanEntryNos([]int32{0, 0, 0, 0}, 3)
	if err != nil {
		t.Fatal(err)
	}
	// daily takes 1; weekly skips 1 (the daily's) and takes 2; monthly skips 1, 2; quarterly skips 1, 2, 3
	want := "[[1 2 3 4] [2 3 4 5] [3 4 5 6]]"
	if fmt.Sprint(nos) != want {
		t.Fatalf("numbers %v, want %s", nos, want)
	}
	if fmt.Sprint(last) != "[3 4 5 6]" {
		t.Fatalf("counters %v", last)
	}
}

func TestPlanEntryNos_ACollisionSkipsTheNumberForGood(t *testing.T) {
	// daily is at 183, weekly at 183: the ticket's weekly number would equal its daily one
	nos, last, err := PlanEntryNos([]int32{183, 183, 52, 1526}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(nos) != "[[184 185 53 1527] [185 186 54 1528]]" {
		t.Fatalf("numbers %v", nos)
	}
	// weekly 184 was skipped: the counter moved past it, so no later purchase can take it
	if fmt.Sprint(last) != "[185 186 54 1528]" {
		t.Fatalf("counters %v", last)
	}
	// the next purchase continues from the counters, never from a skipped number
	next, _, err := PlanEntryNos(last, 1)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(next) != "[[186 187 55 1529]]" {
		t.Fatalf("next %v", next)
	}
}

func TestPlanEntryNos_NoCollisionTakesNoGap(t *testing.T) {
	nos, last, err := PlanEntryNos([]int32{183, 1296, 52, 1526}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(nos) != "[[184 1297 53 1527] [185 1298 54 1528] [186 1299 55 1529]]" {
		t.Fatalf("numbers %v", nos)
	}
	if fmt.Sprint(last) != "[186 1299 55 1529]" {
		t.Fatalf("counters %v", last)
	}
}

func TestPlanEntryNos_OnlyThePhysicalPeriods(t *testing.T) {
	// one physical period: nothing to differ from, never a gap
	nos, last, err := PlanEntryNos([]int32{6}, 2)
	if err != nil || fmt.Sprint(nos) != "[[7] [8]]" || fmt.Sprint(last) != "[8]" {
		t.Fatalf("%v %v %v", nos, last, err)
	}
	// none: every ticket gets an empty row and nothing moves
	nos, last, err = PlanEntryNos(nil, 2)
	if err != nil || len(nos) != 2 || len(nos[0]) != 0 || len(last) != 0 {
		t.Fatalf("%v %v %v", nos, last, err)
	}
}

func TestPlanEntryNos_Exhausted(t *testing.T) {
	if _, _, err := PlanEntryNos([]int32{MaxEntryNo - 1, 0}, 2); !errors.Is(err, ErrEntryNumbersExhausted) {
		t.Fatalf("got %v", err)
	}
	// the skip itself can run out
	if _, _, err := PlanEntryNos([]int32{MaxEntryNo - 1, MaxEntryNo - 1}, 1); !errors.Is(err, ErrEntryNumbersExhausted) {
		t.Fatalf("got %v", err)
	}
	if nos, _, err := PlanEntryNos([]int32{MaxEntryNo - 1}, 1); err != nil || nos[0][0] != MaxEntryNo {
		t.Fatalf("the last number: %v %v", nos, err)
	}
}

// Whatever the counters, every ticket's numbers differ, every period's numbers are increasing (purchase order) and
// above its old counter, the new counter is the period's highest number, and a period only skips a number that the
// same ticket holds in an earlier period.
func TestPlanEntryNos_Properties(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a test's reproducible numbers
	for range 20_000 {
		periods := 1 + r.IntN(4)
		last := make([]int32, periods)
		for i := range last {
			last[i] = int32(r.IntN(12)) //nolint:gosec // small
		}
		q := 1 + r.IntN(8)
		nos, newLast, err := PlanEntryNos(last, q)
		if err != nil {
			t.Fatal(err)
		}
		for i := range periods {
			prev := last[i]
			for k := range q {
				n := nos[k][i]
				if n <= prev {
					t.Fatalf("period %d not increasing: %v from %v", i, nos, last)
				}
				for skipped := prev + 1; skipped < n; skipped++ {
					held := false
					for _, m := range nos[k][:i] {
						held = held || m == skipped
					}
					if !held {
						t.Fatalf("skipped %d without cause: %v from %v", skipped, nos, last)
					}
				}
				prev = n
			}
			if newLast[i] != prev {
				t.Fatalf("counter %d is %d, last number %d", i, newLast[i], prev)
			}
		}
		for _, row := range nos {
			if !distinct(row) {
				t.Fatalf("a ticket holds one number twice: %v from %v", row, last)
			}
		}
	}
}

func TestFourDifferent_OnlyWhatIsStored(t *testing.T) {
	p := func(typ string, no int) Participation { return Participation{DrawType: typ, EntryNo: no} }
	for _, c := range []struct {
		name string
		ps   []Participation
		want bool
	}{
		{"four physical, all different", []Participation{p("daily", 1), p("weekly", 2), p("monthly", 3), p("quarterly", 4)}, true},
		{"a digital draw not frozen yet", []Participation{p("daily", 1), p("weekly", 2), p("monthly", 0), p("quarterly", 4)}, false},
		{"two draws gave the same number (mixed, from before ADR 0062)", []Participation{p("daily", 7), p("weekly", 2), p("monthly", 7), p("quarterly", 4)}, false},
		{"three draws", []Participation{p("daily", 1), p("weekly", 2), p("monthly", 3)}, false},
		{"a draw type twice", []Participation{p("daily", 1), p("daily", 2), p("monthly", 3), p("quarterly", 4)}, false},
		{"none", nil, false},
	} {
		if got := FourDifferent(c.ps); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

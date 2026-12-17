package draws_test

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
)

func day(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

func TestPeriod_EveryDrawTypeContainsTheDay(t *testing.T) {
	for _, tc := range []struct{ typ, on, start, end string }{
		{"daily", "2026-10-24", "2026-10-24", "2026-10-24"},
		{"weekly", "2026-10-24", "2026-10-19", "2026-10-25"}, // a Saturday: Monday to Sunday
		{"weekly", "2026-10-19", "2026-10-19", "2026-10-25"},
		{"weekly", "2026-10-25", "2026-10-19", "2026-10-25"},
		{"monthly", "2026-02-14", "2026-02-01", "2026-02-28"},
		{"quarterly", "2026-11-30", "2026-10-01", "2026-12-31"},
		{"quarterly", "2026-01-01", "2026-01-01", "2026-03-31"},
	} {
		s, e, err := draws.Period(tc.typ, day(tc.on))
		if err != nil || s.Format(time.DateOnly) != tc.start || e.Format(time.DateOnly) != tc.end {
			t.Errorf("%s %s: %s..%s %v", tc.typ, tc.on, s.Format(time.DateOnly), e.Format(time.DateOnly), err)
		}
	}
	if _, _, err := draws.Period("yearly", day("2026-01-01")); err == nil {
		t.Error("unknown type accepted")
	}
}

func TestCutoff_IsMidnightNairobiAfterThePeriod(t *testing.T) {
	// a ticket bought at 23:59:59 on the 24th is in the 24th's draw; one at 00:00:00 on the 25th is not
	if got := draws.Cutoff(day("2026-10-24")); !got.Equal(time.Date(2026, 10, 24, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("cutoff %s", got)
	}
	last := time.Date(2026, 10, 24, 20, 59, 59, 0, time.UTC) // 23:59:59 EAT
	if d := draws.NairobiDate(last); d.Format(time.DateOnly) != "2026-10-24" {
		t.Fatalf("%s is on %s", last, d)
	}
	if d := draws.NairobiDate(last.Add(time.Second)); d.Format(time.DateOnly) != "2026-10-25" {
		t.Fatalf("midnight EAT is on %s", d)
	}
	// periods ending on the last day of a month, quarter and year
	for _, tc := range []struct{ typ, on, end string }{
		{"weekly", "2026-12-31", "2027-01-03"}, {"monthly", "2028-02-29", "2028-02-29"}, {"quarterly", "2026-12-31", "2026-12-31"},
	} {
		_, e, _ := draws.Period(tc.typ, day(tc.on))
		if e.Format(time.DateOnly) != tc.end {
			t.Errorf("%s %s ends %s, want %s", tc.typ, tc.on, e.Format(time.DateOnly), tc.end)
		}
	}
}

func TestSplitByWeights_SumsExactlyAndFollowsTheWeights(t *testing.T) {
	for _, tc := range []struct {
		total int64
		w     []int
		want  []int64
	}{
		{1200, []int{75, 50, 25}, []int64{600, 400, 200}},
		{1000, []int{75, 50, 25}, []int64{500, 333, 167}}, // 500, 333.33, 166.67: the shilling goes to the largest fraction
		{1001, []int{75, 50, 25}, []int64{500, 334, 167}}, // 500.5, 333.67, 166.83: the 2 spare shillings go to the largest fractions
		{1, []int{75, 50, 25}, []int64{1, 0, 0}},
		{2, []int{1, 1, 1}, []int64{1, 1, 0}}, // ties go to the better rank
		{0, []int{75, 50, 25}, []int64{0, 0, 0}},
		{7, []int{3}, []int64{7}},
	} {
		got, err := draws.SplitByWeights(tc.total, tc.w)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for i := range got {
			sum += got[i]
			if got[i] != tc.want[i] {
				t.Errorf("%d by %v = %v, want %v", tc.total, tc.w, got, tc.want)
				break
			}
		}
		if sum != tc.total {
			t.Errorf("%d by %v sums to %d", tc.total, tc.w, sum)
		}
	}
	for _, bad := range [][]int{nil, {0}, {-1, 2}, {draws.MaxWeight + 1}} {
		if _, err := draws.SplitByWeights(10, bad); err == nil {
			t.Errorf("weights %v accepted", bad)
		}
	}
	// property: any total, any weights, never a shilling made or lost
	for total := int64(0); total < 5000; total += 37 {
		for _, w := range [][]int{{75, 50, 25}, {1, 2, 3, 4}, {9}, {5, 5}} {
			parts, _ := draws.SplitByWeights(total, w)
			var sum int64
			for _, p := range parts {
				sum += p
			}
			if sum != total {
				t.Fatalf("%d by %v sums to %d", total, w, sum)
			}
		}
	}
}

func TestRanks_DropRanksWorthNothing(t *testing.T) {
	r, _ := draws.Ranks(1, []int{75, 50, 25})
	if len(r) != 1 || r[0].Rank != 1 || r[0].AmountKES != 1 {
		t.Fatalf("%+v", r)
	}
	r, _ = draws.Ranks(0, []int{75, 50, 25})
	if len(r) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestFigures_EightyToWinnersTwentyToTheCompany(t *testing.T) {
	f := draws.Figures(12_345, 8000, 2000)
	if f.PrizeFund != 9876 || f.CompanyShare != 2469 || f.Base-f.PrizeFund-f.CompanyShare != 0 {
		t.Fatalf("%+v", f)
	}
	f = draws.Figures(10_001, 8000, 1000) // 10% carried forward
	if f.PrizeFund != 8000 || f.CompanyShare != 1000 {
		t.Fatalf("%+v", f)
	}
}

func TestAward_OnePrizePerPlayerAndPresentationCannotChooseWinners(t *testing.T) {
	key := sha256.Sum256([]byte("draw"))
	users := []string{"a", "a", "a", "b", "c", "c"}
	numbers := []string{"N1", "N2", "N3", "N4", "N5", "N6"}
	ranks, _ := draws.Ranks(1200, []int{75, 50, 25})
	wins := draws.Award(key[:], users, numbers, ranks)
	if len(wins) != 3 {
		t.Fatalf("%+v", wins)
	}
	seen := map[string]bool{}
	var paid int64
	for i, w := range wins {
		if seen[w.UserID] || w.Rank != i+1 || numbers[w.EntryNo-1] != w.TicketNumber || users[w.EntryNo-1] != w.UserID {
			t.Fatalf("%+v", wins)
		}
		seen[w.UserID] = true
		paid += w.AmountKES
	}
	if paid != 1200 {
		t.Fatalf("paid %d", paid)
	}
	// the same key gives the same winners: the outcome depends on nothing but the key and the entry list
	if again := draws.Award(key[:], users, numbers, ranks); again[0] != wins[0] || again[1] != wins[1] || again[2] != wins[2] {
		t.Fatal("not reproducible")
	}
	// two players: only two ranks can be awarded
	if w := draws.Award(key[:], []string{"a", "b", "a"}, []string{"1", "2", "3"}, ranks); len(w) != 2 {
		t.Fatalf("%+v", w)
	}
}

func TestFreezeTime_Is0005NairobiTheDayAfter(t *testing.T) {
	if got := draws.FreezeTime(day("2026-10-24")); !got.Equal(time.Date(2026, 10, 24, 21, 5, 0, 0, time.UTC)) {
		t.Fatalf("freeze %s", got)
	}
}

func TestPick_IsInRangeDeterministicAndUniform(t *testing.T) {
	key := sha256.Sum256([]byte("draw"))
	if draws.Pick(key[:], 0, 1) != 1 {
		t.Fatal("one entry")
	}
	first := draws.Pick(key[:], 7, 13)
	for range 3 {
		if draws.Pick(key[:], 7, 13) != first {
			t.Fatal("not deterministic")
		}
	}
	const n, picks = 7, 70_000
	counts := make([]int, n+1)
	for i := range picks {
		p := draws.Pick(key[:], i, n)
		if p < 1 || p > n {
			t.Fatalf("pick %d out of range", p)
		}
		counts[p]++
	}
	var x2 float64
	for _, c := range counts[1:] {
		d := float64(c) - picks/n
		x2 += d * d / (picks / n)
	}
	if x2 > 22.46 { // 6 degrees of freedom, p = 0.001
		t.Fatalf("not uniform: chi-square %.2f", x2)
	}
}

// The calendar boundaries a ticket can be bought across (release acceptance AT-10): the end of a day, Sunday to Monday,
// the end of a month and of a quarter, December to January, and February in a leap year. A purchase's Nairobi date
// comes from UTC: 20:59 UTC is still that day in Nairobi, 21:00 UTC is the next.
func TestPeriod_CalendarBoundariesFromUTC(t *testing.T) {
	for _, c := range []struct {
		utc                 string // the purchase instant
		typ, start, end, at string // at: the Nairobi date it falls on
	}{
		{"2026-12-14T20:59:59Z", "daily", "2026-12-14", "2026-12-14", "2026-12-14"},
		{"2026-12-14T21:00:00Z", "daily", "2026-12-15", "2026-12-15", "2026-12-15"},
		{"2026-12-20T20:59:59Z", "weekly", "2026-12-14", "2026-12-20", "2026-12-20"}, // Sunday night
		{"2026-12-20T21:00:00Z", "weekly", "2026-12-21", "2026-12-27", "2026-12-21"}, // Monday 00:00
		{"2026-11-30T20:59:59Z", "monthly", "2026-11-01", "2026-11-30", "2026-11-30"},
		{"2026-11-30T21:00:00Z", "monthly", "2026-12-01", "2026-12-31", "2026-12-01"},
		{"2026-09-30T21:00:00Z", "quarterly", "2026-10-01", "2026-12-31", "2026-10-01"},
		{"2026-12-31T20:59:59Z", "quarterly", "2026-10-01", "2026-12-31", "2026-12-31"},
		{"2026-12-31T21:00:00Z", "quarterly", "2027-01-01", "2027-03-31", "2027-01-01"}, // Q4 to Q1, the year turns
		{"2026-12-31T21:00:00Z", "weekly", "2026-12-28", "2027-01-03", "2027-01-01"},    // a week across the year
		{"2026-12-31T21:00:00Z", "monthly", "2027-01-01", "2027-01-31", "2027-01-01"},
		{"2028-02-28T21:00:00Z", "monthly", "2028-02-01", "2028-02-29", "2028-02-29"}, // leap day
		{"2028-02-29T21:00:00Z", "monthly", "2028-03-01", "2028-03-31", "2028-03-01"},
		{"2027-02-28T21:00:00Z", "monthly", "2027-03-01", "2027-03-31", "2027-03-01"}, // no leap day in 2027
		{"2028-03-31T21:00:00Z", "quarterly", "2028-04-01", "2028-06-30", "2028-04-01"},
	} {
		at, err := time.Parse(time.RFC3339, c.utc)
		if err != nil {
			t.Fatal(err)
		}
		day := draws.NairobiDate(at)
		start, end, err := draws.Period(c.typ, day)
		if err != nil || day.Format(time.DateOnly) != c.at || start.Format(time.DateOnly) != c.start || end.Format(time.DateOnly) != c.end {
			t.Errorf("%s %s: on %s, %s – %s (%v); want %s, %s – %s", c.utc, c.typ, day.Format(time.DateOnly),
				start.Format(time.DateOnly), end.Format(time.DateOnly), err, c.at, c.start, c.end)
		}
		// the period closes at 00:00 Nairobi after its last day, which is 21:00 UTC that day
		if cut := draws.Cutoff(end); !cut.Equal(time.Date(end.Year(), end.Month(), end.Day(), 21, 0, 0, 0, time.UTC)) {
			t.Errorf("%s cutoff %s", c.typ, cut)
		}
	}
}

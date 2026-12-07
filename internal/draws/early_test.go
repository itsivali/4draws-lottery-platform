package draws_test

import (
	"errors"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
)

func TestDailyPeriodFrom_SkipsOnlyDailyDrawsFrozenEarly(t *testing.T) {
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	early := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)  // before the 7th's cut-off (midnight Nairobi)
	onTime := time.Date(2026, 12, 7, 21, 5, 0, 0, time.UTC) // 00:05 Nairobi on the 8th: after the cut-off
	frozen := map[string]*time.Time{"2026-12-07": &early, "2026-12-08": &early}
	status := func(start time.Time) (*time.Time, time.Time, bool, error) {
		f, ok := frozen[start.Format(time.DateOnly)]
		return f, start, ok, nil
	}
	if start, _, err := draws.DailyPeriodFrom(day, status); err != nil || start.Format(time.DateOnly) != "2026-12-09" {
		t.Fatalf("after two early draws: %v %v", start, err)
	}
	frozen = map[string]*time.Time{"2026-12-07": &onTime}
	if start, _, _ := draws.DailyPeriodFrom(day, status); start.Format(time.DateOnly) != "2026-12-07" {
		t.Fatalf("a draw frozen on time is not skipped: %v", start)
	}
	if draws.FrozenEarly(nil, day) || !draws.FrozenEarly(&early, day) || draws.FrozenEarly(&onTime, day) {
		t.Fatal("FrozenEarly")
	}
	boom := errors.New("boom")
	if _, _, err := draws.DailyPeriodFrom(day, func(time.Time) (*time.Time, time.Time, bool, error) { return nil, time.Time{}, false, boom }); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
}

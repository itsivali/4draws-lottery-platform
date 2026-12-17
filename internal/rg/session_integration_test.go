//go:build integration

package rg_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/rg"
)

func (e *env) withinSession(t *testing.T) error {
	t.Helper()
	return pgx.BeginFunc(context.Background(), e.pool, func(tx pgx.Tx) error { return e.svc.AssertWithinSession(context.Background(), tx, e.user) })
}

// active touches the player once in each of n consecutive minutes (several times in the first: counted once).
func (e *env) active(t *testing.T, n int) {
	t.Helper()
	for i := range n {
		for range 3 {
			if err := e.svc.Touch(context.Background(), e.user); err != nil {
				t.Fatal(err)
			}
		}
		if i < n-1 {
			e.clk.Advance(time.Minute)
		}
	}
}

// ADR 0064: a daily play-time limit counts the minutes the player was active on the Nairobi day; at the limit,
// play is refused until midnight; signing out does not reset it; a lower limit applies at once, a higher one after the
// cooling-off; only a daily limit of 15 minutes to 24 hours is accepted.
func TestSession_TheDailyPlayTimeLimit(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.clk.Set(time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)) // 09:00 Nairobi
	for _, c := range []struct {
		p rg.Period
		m int64
	}{{rg.Weekly, 60}, {rg.Daily, 14}, {rg.Daily, 1441}} {
		if _, err := e.svc.SetLimitOf(ctx, e.user, rg.Session, c.p, c.m); !errors.Is(err, rg.ErrInvalidLimit) {
			t.Fatalf("%s %d: %v", c.p, c.m, err)
		}
	}
	// without a limit, any amount of play
	e.active(t, 20)
	if err := e.withinSession(t); err != nil {
		t.Fatal(err)
	}
	if st := must(e.svc.Session(ctx, e.user))(t); st.ActiveMinutes != 20 || st.Limit != nil {
		t.Fatalf("session %+v", st)
	}
	// a first limit applies at once; 20 minutes are already past 15
	must(e.svc.SetLimitOf(ctx, e.user, rg.Session, rg.Daily, 15))(t)
	var le *rg.LimitError
	if err := e.withinSession(t); !errors.As(err, &le) || le.Kind != rg.Session || le.Limit != 15 {
		t.Fatalf("over the limit: %v", err)
	}
	// a raise waits out the cooling-off; play stays refused today
	l := must(e.svc.SetLimitOf(ctx, e.user, rg.Session, rg.Daily, 120))(t)
	if !l.EffectiveFrom.Equal(e.now(t).Add(24 * time.Hour)) {
		t.Fatalf("raise effective %s", l.EffectiveFrom)
	}
	if err := e.withinSession(t); !errors.As(err, &le) {
		t.Fatalf("raise applied at once: %v", err)
	}
	// a gap is not counted, and the day ends at midnight Nairobi (21:00 UTC)
	e.clk.Set(time.Date(2026, 12, 17, 20, 59, 0, 0, time.UTC))
	e.active(t, 1)
	if st := must(e.svc.Session(ctx, e.user))(t); st.ActiveMinutes != 21 || !st.ResetsAt.Equal(time.Date(2026, 12, 17, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("late evening %+v", st)
	}
	e.clk.Set(time.Date(2026, 12, 17, 21, 0, 30, 0, time.UTC)) // 00:00:30 on the 18th
	if err := e.withinSession(t); err != nil {
		t.Fatalf("a new day: %v", err)
	}
	e.active(t, 15)
	if err := e.withinSession(t); !errors.As(err, &le) {
		t.Fatalf("15 minutes on the new day: %v", err)
	}
	// the raise takes effect after its cooling-off; then a lower limit applies at once
	e.clk.Set(time.Date(2026, 12, 18, 6, 30, 0, 0, time.UTC)) // 09:30 on the 18th, past 24 h after the raise
	if err := e.withinSession(t); err != nil {
		t.Fatalf("after the raise to 120: %v", err)
	}
	must(e.svc.SetLimitOf(ctx, e.user, rg.Session, rg.Daily, 15))(t)
	if err := e.withinSession(t); !errors.As(err, &le) || le.Limit != 15 {
		t.Fatalf("lowered to 15 with 15 used: %v", err)
	}
	if st := must(e.svc.Session(ctx, e.user))(t); st.Pending != nil || st.Limit == nil || st.Limit.AmountKES != 15 || st.ActiveMinutes != 15 {
		t.Fatalf("after lowering %+v", st)
	}
}

func (e *env) now(t *testing.T) time.Time {
	t.Helper()
	n, err := e.clk.Now(context.Background(), e.pool)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

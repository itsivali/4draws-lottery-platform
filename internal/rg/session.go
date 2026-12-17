package rg

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/rg/store"
)

// Play-time (session) limits (ADR 0064, LN 112 reg 84). The server counts, for each Nairobi day, the distinct minutes
// in which a player made a signed-in request (Touch, from the API). Signing out and in again does not reset the count
// and gaps are not counted. Once the day's minutes reach the player's session limit, buying tickets and starting
// top-ups are refused until midnight Nairobi; withdrawals, reading and changing their own limits are not.

func nairobiDay(t time.Time) pgtype.Date {
	n := clock.InNairobi(t)
	return pgtype.Date{Time: time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

// touched remembers, per player, the last minute this process counted, so a burst of requests writes once.
var touched sync.Map // user id → time.Time (a minute)

// Touch counts the current minute as active for the player: once per minute, whatever the number of requests (the
// database ignores a minute already counted, so several processes agree).
func (s *Service) Touch(ctx context.Context, userID string) error {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return err
	}
	minute := now.Truncate(time.Minute)
	if last, ok := touched.Load(userID); ok && last.(time.Time).Equal(minute) {
		return nil
	}
	if err := store.New(s.pool).TouchActiveMinute(ctx, store.TouchActiveMinuteParams{UserID: userID, Day: nairobiDay(now), Minute: minute}); err != nil {
		return err
	}
	touched.Store(userID, minute)
	return nil
}

// SessionState is the player's play time today and the session limit in force, with any pending raise.
type SessionState struct {
	ActiveMinutes int       `json:"active_minutes_today"`
	Limit         *Limit    `json:"-"`
	Pending       *Limit    `json:"-"`
	ResetsAt      time.Time `json:"resets_at"` // the next midnight, Nairobi
}

// Session reads the player's play time today and their session limit.
func (s *Service) Session(ctx context.Context, userID string) (SessionState, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return SessionState{}, err
	}
	return s.session(ctx, store.New(s.pool), userID, now)
}

func (s *Service) session(ctx context.Context, q *store.Queries, userID string, now time.Time) (SessionState, error) {
	day := nairobiDay(now)
	m, err := q.ActiveMinutes(ctx, store.ActiveMinutesParams{UserID: userID, Day: day})
	if err != nil {
		return SessionState{}, err
	}
	st, err := s.state(ctx, q, userID, Session, now)
	if err != nil {
		return SessionState{}, err
	}
	start, _ := WindowStart(Daily, now)
	return SessionState{ActiveMinutes: int(m), Limit: st[Daily].Current, Pending: st[Daily].Pending, ResetsAt: start.AddDate(0, 0, 1)}, nil
}

// AssertWithinSession returns a *LimitError (kind Session, daily) once the player's active minutes today have reached
// their session limit. Callers invoke it in the transaction of a ticket purchase or a top-up.
func (s *Service) AssertWithinSession(ctx context.Context, tx pgx.Tx, userID string) error {
	now, err := s.clk.Now(ctx, tx)
	if err != nil {
		return err
	}
	st, err := s.session(ctx, store.New(tx), userID, now)
	if err != nil {
		return err
	}
	if st.Limit != nil && int64(st.ActiveMinutes) >= st.Limit.AmountKES {
		return &LimitError{Kind: Session, Period: Daily, Limit: st.Limit.AmountKES, Remaining: 0}
	}
	return nil
}

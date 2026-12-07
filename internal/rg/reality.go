package rg

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/rg/store"
)

// DefaultRealityCheckMinutes is how often the app stops a player who has not chosen (ADR 0046).
const DefaultRealityCheckMinutes = 60

// RealityCheckChoices are the intervals a player may choose. There is no "off": a player may space the reminder out,
// not silence it.
var RealityCheckChoices = []int{15, 30, 60, 120}

// RealityCheckWindow is how far back a reality check may look: an app session longer than a day is not one session.
const RealityCheckWindow = 24 * time.Hour

// Errors.
var (
	ErrInvalidInterval     = errors.New("rg: invalid reality-check interval")
	ErrInvalidSessionStart = errors.New("rg: a session start must be within the last 24 hours")
)

// CheckSessionStart accepts the start of an app session a reality check reports on: not in the future (a minute's
// clock skew aside) and within RealityCheckWindow.
func (s *Service) CheckSessionStart(ctx context.Context, since time.Time) error {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return err
	}
	if since.After(now.Add(time.Minute)) || since.Before(now.Add(-RealityCheckWindow)) {
		return ErrInvalidSessionStart
	}
	return nil
}

// RealityCheck returns how often, in minutes, the app reminds the player how long they have played.
func (s *Service) RealityCheck(ctx context.Context, userID string) (int, error) {
	m, err := store.New(s.pool).RealityCheckInterval(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultRealityCheckMinutes, nil
	}
	return int(m), err
}

// SetRealityCheck sets how often the app reminds the player. It applies at once either way: a reminder is not a limit
// on play, so spacing it out has no cooling-off.
func (s *Service) SetRealityCheck(ctx context.Context, userID string, minutes int) error {
	if !slices.Contains(RealityCheckChoices, minutes) {
		return ErrInvalidInterval
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := store.New(tx).UpsertRealityCheck(ctx, store.UpsertRealityCheckParams{UserID: userID, IntervalMinutes: int32(minutes), UpdatedAt: now}); err != nil { //nolint:gosec // one of RealityCheckChoices
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "rg.reality_check.set", EntityType: "user",
			EntityID: userID, Details: map[string]any{"interval_minutes": minutes}})
	})
}

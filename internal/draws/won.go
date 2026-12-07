package draws

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// WonSince is what a player has won in prizes since an instant: the results of approved (or paid) draws made at or
// after it, in the caller's transaction: a loss limit reads it inside the purchase (ADR 0046). It has the shape of
// tickets.Winnings.
func WonSince(ctx context.Context, tx pgx.Tx, userID string, since time.Time) (int64, error) {
	return store.New(tx).WonSince(ctx, store.WonSinceParams{UserID: userID, Since: since})
}

// WonSince is the package function on the service's pool, for a player's reality check.
func (s *Service) WonSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	return store.New(s.pool).WonSince(ctx, store.WonSinceParams{UserID: userID, Since: since})
}

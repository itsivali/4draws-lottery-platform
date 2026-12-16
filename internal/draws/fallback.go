package draws

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// A physical draw's digital fallback (ADR 0061).
//
// At its freeze a physical draw seals a company seed, commits to it and fixes a drand round FallbackWindow ahead, as a
// digital draw does. If its ceremony cannot go ahead, two different draw officials fall back to the digital pick: the
// first asks, the second confirms, each with a reason. That is possible only while the draw is frozen (before it is
// authorised, so before any slip is drawn) and before the round: nobody knows the seed, and the round's randomness is
// not yet published, when they decide. The confirmation counts as the draw's two signatures; the server then picks the
// winners from the frozen manifest's entries, in number order, exactly as for a digital draw, and two officials approve
// them. A draw that fell back never takes a physical step again, and its certificate says so.

// FallbackWindow is how long after its freeze a physical draw may still fall back: its drand round is the first at or
// after the freeze plus this (owner, 2026-12-16).
const FallbackWindow = 24 * time.Hour

var (
	// ErrFellBack is returned for a physical step on a draw that fell back to the digital pick.
	ErrFellBack = errors.New("draws: the draw fell back to the digital pick; it is no longer drawn from the drum")
	// ErrNoFallback is returned for a physical draw frozen before fallbacks existed: it has no sealed seed or round.
	ErrNoFallback = errors.New("draws: this draw was frozen without a sealed seed and cannot fall back")
)

// fallbackRound is the drand round of a physical draw frozen now: the first at or after now + FallbackWindow.
func (s *Service) fallbackRound(now time.Time) uint64 {
	return s.beacon.Chain().RoundAt(now.Add(FallbackWindow))
}

// FellBack reports whether a draw is drawn by the server: a digital draw, or a physical one that fell back.
func FellBack(d store.DrawsDraw) bool {
	return d.SelectionMethod == MethodPhysical && d.FallbackAt != nil
}

// drawnDigitally reports whether the server picks a draw's winners from its seed and round.
func drawnDigitally(d store.DrawsDraw) bool { return d.SelectionMethod == MethodDrand || FellBack(d) }

// Fallback records one draw official's step towards falling back to the digital pick, with their reason. The second
// different official makes it final: the draw is signed, to be drawn from its round. It returns the draw.
func (s *Service) Fallback(ctx context.Context, drawID, official, reason string) (Draw, error) {
	if err := needOperator(official); err != nil {
		return Draw{}, err
	}
	reason, ok := trimmed(reason, 500)
	if !ok {
		return Draw{}, ErrReason
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "frozen" {
			return ErrState // authorised (so possibly being drawn), conducted, or voided
		}
		if d.SeedCommit == nil || d.BeaconRound == nil {
			return ErrNoFallback
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if !now.Before(s.roundTime(d)) {
			return ErrTooLate
		}
		n, err := signoff(ctx, q, "fallback", official, d, now, reason)
		if err != nil {
			return err
		}
		action := "draws.fallback_requested"
		if n >= Officials {
			action = "draws.fallback_confirmed"
		}
		if err := record(ctx, tx, official, action, "draw", d.ID, map[string]any{"reason": reason, "officials": n,
			"seed_commit": deref(d.SeedCommit), "drand_round": derefInt(d.BeaconRound)}); err != nil {
			return err
		}
		if n < Officials {
			return nil
		}
		return q.SetFallback(ctx, store.SetFallbackParams{At: &now, Reason: &reason, ID: d.ID})
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// FallbackAlgorithm describes, in a fallen-back draw's certificate, how its winners were drawn.
const FallbackAlgorithm = "digital fallback of a physical draw (ADR 0061): the entries are the frozen manifest's, in " +
	"number order, and entry list hash is the manifest's SHA-256 (format pm1); key = SHA-256(drand randomness || " +
	"company seed || entry list hash || draw id); pick i = first 64-bit big-endian word w of HMAC-SHA256(key, " +
	"\"pick:i:round\") with w < 2^64 - (2^64 mod n), position w mod n + 1; each prize names the entry number at its " +
	"position; an entry of a player who already won is skipped; prize fund and split as for a digital draw (ADR 0043)"

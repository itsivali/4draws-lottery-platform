package draws

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// EarlyRoundDelay is how far ahead an early draw's drand round is: the time two officials have to sign it.
const EarlyRoundDelay = 10 * time.Minute

// earlyDays is how many daily draws ahead an early draw, or a purchase after one, looks.
const earlyDays = 31

// ErrNothingToDraw: the daily draw tickets are entering now has no tickets.
var ErrNothingToDraw = errors.New("draws: the daily draw has no tickets yet")

// FrozenEarly reports whether a draw was frozen before its period's cut-off: only FreezeEarly does that.
func FrozenEarly(frozenAt *time.Time, periodEnd time.Time) bool {
	return frozenAt != nil && frozenAt.Before(Cutoff(periodEnd))
}

// DailyPeriodFrom is the first daily period from day whose draw was not frozen early (ADR 0053), given each period's
// draw: tickets bought after an early draw enter the next day's daily draw. status reports a period's live draw (ok
// false when it has none yet).
func DailyPeriodFrom(day time.Time, status func(start time.Time) (frozenAt *time.Time, periodEnd time.Time, ok bool, err error)) (time.Time, time.Time, error) {
	for k := range earlyDays {
		start, end, _ := Period("daily", day.AddDate(0, 0, k))
		frozenAt, periodEnd, ok, err := status(start)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if !ok || !FrozenEarly(frozenAt, periodEnd) {
			return start, end, nil
		}
	}
	return time.Time{}, time.Time{}, ErrState
}

// FreezeEarly freezes, now, the daily draw tickets are entering, before its period ends (ADR 0053): sandbox mode only,
// which the caller checks. Its drand round is EarlyRoundDelay away; signing, conducting and approving are as for any
// draw. Tickets bought afterwards enter the next day's daily draw.
func (s *Service) FreezeEarly(ctx context.Context) (Draw, error) {
	var id string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		start, _, err := DailyPeriodFrom(NairobiDate(now), func(start time.Time) (*time.Time, time.Time, bool, error) {
			d, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: "daily", PeriodStart: start})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, time.Time{}, false, nil
			}
			return d.FrozenAt, d.PeriodEnd, err == nil, err
		})
		if err != nil {
			return err
		}
		live, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: "daily", PeriodStart: start})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNothingToDraw
		} else if err != nil {
			return err
		}
		d, err := lock(ctx, q, live.ID)
		if err != nil {
			return err
		}
		if d.Status != "open" {
			return ErrState
		}
		if n, err := q.PeriodTicketCount(ctx, store.PeriodTicketCountParams{DrawType: "daily", PeriodStart: start}); err != nil {
			return err
		} else if n == 0 {
			return ErrNothingToDraw
		}
		id = d.ID
		_, err = s.freezeTx(ctx, tx, d, now, s.beacon.Chain().RoundAt(now.Add(EarlyRoundDelay)))
		return err
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, id)
}

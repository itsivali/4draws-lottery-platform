// Package rg implements responsible-gaming controls: deposit, spending and loss limits with a cooling-off on
// increases, reality-check reminders, time-outs and self-exclusion. Restrictions are append-only and can never be
// shortened.
package rg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/rg/store"
)

// Period of a deposit limit.
type Period string

// Limit periods.
const (
	Daily   Period = "daily"
	Weekly  Period = "weekly"
	Monthly Period = "monthly"
)

var periods = []Period{Daily, Weekly, Monthly}

// Restriction kinds.
const (
	KindTimeout       = "timeout"
	KindSelfExclusion = "self_exclusion"
)

// maxLimitKES bounds a limit so arithmetic on it can never overflow.
const maxLimitKES int64 = 1_000_000_000

// Errors.
var (
	ErrInvalidLimit    = errors.New("rg: invalid limit")
	ErrInvalidDuration = errors.New("rg: invalid duration")
)

// RestrictedError says why a player may not top up or play. Until is nil for permanent exclusion.
type RestrictedError struct {
	Kind  string
	Until *time.Time
}

func (e *RestrictedError) Error() string { return "rg: account is restricted (" + e.Kind + ")" }

// LimitError says a deposit would exceed a limit.
type LimitError struct {
	Kind      LimitKind
	Period    Period
	Limit     int64
	Remaining int64
}

func (e *LimitError) Error() string {
	switch e.Kind {
	case Spend:
		return "rg: ticket purchase would exceed the " + string(e.Period) + " spending limit"
	case Loss:
		return "rg: ticket purchase would exceed the " + string(e.Period) + " loss limit"
	case Session:
		return "rg: today's play-time limit is reached"
	}
	return "rg: deposit would exceed the " + string(e.Period) + " limit"
}

// LimitKind is what a limit caps: money put into the wallet, money spent on tickets, or money lost on them.
type LimitKind string

// Limit kinds.
const (
	Deposit LimitKind = "deposit"
	Spend   LimitKind = "spend" // ticket purchases, net of refunds
	Loss    LimitKind = "loss"  // ticket purchases less prizes won (ADR 0046)
	// Session caps a Nairobi day's active minutes (ADR 0064); its amount is minutes, its period always daily.
	Session LimitKind = "session"
)

// Session limits are 15 minutes to a whole day.
const (
	MinSessionMinutes = 15
	MaxSessionMinutes = 1440
)

// LimitKinds lists every kind of limit, in the order they are shown.
var LimitKinds = []LimitKind{Deposit, Spend, Loss, Session}

func validKind(k LimitKind) bool { return k == Deposit || k == Spend || k == Loss || k == Session }

// Limit is one limit version.
type Limit struct {
	Period        Period
	AmountKES     int64
	EffectiveFrom time.Time
}

// LimitState is the limit in force plus an increase waiting out its cooling-off.
type LimitState struct {
	Current *Limit
	Pending *Limit
}

// Config tunes the service.
type Config struct {
	CoolingOff time.Duration // delay before a limit increase applies (DECISION, default 24h)
}

// Service manages limits and restrictions.
type Service struct {
	pool  *pgxpool.Pool
	clk   clock.Clock
	audit *audit.Writer
	cfg   Config
	ender SessionEnder
}

// SessionEnder ends every session of an account in the caller's transaction (the identity module).
type SessionEnder interface {
	EndSessionsForSelfExclusion(ctx context.Context, tx pgx.Tx, userID string) error
}

// WithSessionEnder makes a self-exclusion sign the player out everywhere, in the same transaction (ADR 0030).
func (s *Service) WithSessionEnder(e SessionEnder) *Service {
	s.ender = e
	return s
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, clk clock.Clock, a *audit.Writer, cfg Config) *Service {
	return &Service{pool: pool, clk: clk, audit: a, cfg: cfg}
}

func validPeriod(p Period) bool { return p == Daily || p == Weekly || p == Monthly }

// SetLimit sets a deposit limit (SetLimitOf with Deposit).
func (s *Service) SetLimit(ctx context.Context, userID string, p Period, amountKES int64) (Limit, error) {
	return s.SetLimitOf(ctx, userID, Deposit, p, amountKES)
}

// SetLimitOf lowers a limit of a kind immediately or raises it after the cooling-off. Any pending raise of the same
// kind and period is voided.
func (s *Service) SetLimitOf(ctx context.Context, userID string, kind LimitKind, p Period, amountKES int64) (Limit, error) {
	if !validKind(kind) || !validPeriod(p) || amountKES <= 0 || amountKES > maxLimitKES {
		return Limit{}, ErrInvalidLimit
	}
	if kind == Session && (p != Daily || amountKES < MinSessionMinutes || amountKES > MaxSessionMinutes) {
		return Limit{}, ErrInvalidLimit
	}
	var out Limit
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		q := store.New(tx)
		state, err := s.state(ctx, q, userID, kind, now)
		if err != nil {
			return err
		}
		if err := q.CancelPendingLimits(ctx, store.CancelPendingLimitsParams{At: &now, UserID: userID, Kind: string(kind), Period: string(p)}); err != nil {
			return err
		}
		eff := now
		if c := state[p].Current; c != nil && amountKES > c.AmountKES {
			eff = now.Add(s.cfg.CoolingOff)
		}
		if err := q.UpsertLimit(ctx, store.UpsertLimitParams{UserID: userID, Kind: string(kind), Period: string(p), AmountKes: amountKES, EffectiveFrom: eff, RequestedAt: now}); err != nil {
			return err
		}
		out = Limit{Period: p, AmountKES: amountKES, EffectiveFrom: eff}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "rg.limit.set", EntityType: "user", EntityID: userID,
			Details: map[string]any{"kind": string(kind), "period": string(p), "amount_kes": amountKES, "effective_from": eff}})
	})
	return out, err
}

func (s *Service) state(ctx context.Context, q *store.Queries, userID string, kind LimitKind, now time.Time) (map[Period]LimitState, error) {
	rows, err := q.ListLimits(ctx, store.ListLimitsParams{UserID: userID, Kind: string(kind)})
	if err != nil {
		return nil, err
	}
	out := map[Period]LimitState{}
	for _, r := range rows { // ordered by period, effective_from
		l := Limit{Period: Period(r.Period), AmountKES: r.AmountKes, EffectiveFrom: r.EffectiveFrom}
		st := out[l.Period]
		if !l.EffectiveFrom.After(now) {
			c := l
			st.Current = &c
		} else if st.Pending == nil {
			pnd := l
			st.Pending = &pnd
		}
		out[l.Period] = st
	}
	return out, nil
}

// Limits returns the deposit limits in force and any pending raises (LimitsOf with Deposit).
func (s *Service) Limits(ctx context.Context, userID string) (map[Period]LimitState, error) {
	return s.LimitsOf(ctx, userID, Deposit)
}

// LimitsOf returns the limits of a kind in force and any pending raises for every period that has one.
func (s *Service) LimitsOf(ctx context.Context, userID string, kind LimitKind) (map[Period]LimitState, error) {
	if !validKind(kind) {
		return nil, ErrInvalidLimit
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	return s.state(ctx, store.New(s.pool), userID, kind, now)
}

var timeoutDurations = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

// Timeout blocks the player for 24h, 7d or 30d.
func (s *Service) Timeout(ctx context.Context, userID, duration string) error {
	d, ok := timeoutDurations[duration]
	if !ok {
		return ErrInvalidDuration
	}
	return s.restrict(ctx, userID, KindTimeout, "rg.timeout", duration, func(now time.Time) *time.Time {
		end := now.Add(d)
		return &end
	})
}

// SelfExclude blocks the player for 6 months, 1 year or permanently, and ends every session they have (WithSessionEnder).
func (s *Service) SelfExclude(ctx context.Context, userID, term string) error {
	return s.selfExclude(ctx, userID, term, audit.Event{ActorType: audit.Player, ActorID: userID})
}

// SelfExcludeFor records a self-exclusion a player asked staff for (by phone, in person; ADR 0032), audited as the
// staff member with the reason. It is the player's exclusion, with the same terms and effects; nobody can lift or
// shorten it, staff included.
func (s *Service) SelfExcludeFor(ctx context.Context, userID, term, staff, reason string) error {
	if strings.TrimSpace(staff) == "" || strings.TrimSpace(reason) == "" {
		return ErrReasonRequired
	}
	return s.selfExclude(ctx, userID, term, audit.Event{ActorType: audit.Staff, ActorID: staff, Details: map[string]any{"reason": strings.TrimSpace(reason)}})
}

func (s *Service) selfExclude(ctx context.Context, userID, term string, actor audit.Event) error {
	var end func(time.Time) *time.Time
	switch term {
	case "6m":
		end = func(n time.Time) *time.Time { e := n.AddDate(0, 6, 0); return &e }
	case "1y":
		end = func(n time.Time) *time.Time { e := n.AddDate(1, 0, 0); return &e }
	case "permanent":
		end = func(time.Time) *time.Time { return nil }
	default:
		return ErrInvalidDuration
	}
	return s.restrictAs(ctx, userID, KindSelfExclusion, "rg.self_exclusion", term, end, actor)
}

// ErrReasonRequired: staff recording a player's request must say who and why.
var ErrReasonRequired = errors.New("rg: a staff member and a reason are required")

func (s *Service) restrict(ctx context.Context, userID, kind, action, term string, end func(time.Time) *time.Time) error {
	return s.restrictAs(ctx, userID, kind, action, term, end, audit.Event{ActorType: audit.Player, ActorID: userID})
}

func (s *Service) restrictAs(ctx context.Context, userID, kind, action, term string, end func(time.Time) *time.Time, actor audit.Event) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := store.New(tx).InsertRestriction(ctx, store.InsertRestrictionParams{UserID: userID, Kind: kind, StartsAt: now, EndsAt: end(now)}); err != nil {
			return err
		}
		// a self-excluded player is signed out everywhere at once; a time-out keeps the session (it is a pause)
		if kind == KindSelfExclusion && s.ender != nil {
			if err := s.ender.EndSessionsForSelfExclusion(ctx, tx, userID); err != nil {
				return err
			}
		}
		details := map[string]any{"term": term}
		for k, v := range actor.Details {
			details[k] = v
		}
		actor.Action, actor.EntityType, actor.EntityID, actor.Details = action, "user", userID, details
		return s.audit.Record(ctx, tx, actor)
	})
}

// AssertNotRestricted returns a *RestrictedError if the player is in a time-out or self-excluded. Callers invoke it in
// the same transaction as the debit or top-up (invariant 12).
func (s *Service) AssertNotRestricted(ctx context.Context, tx pgx.Tx, userID string) error {
	now, err := s.clk.Now(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := store.New(tx).ActiveRestrictions(ctx, store.ActiveRestrictionsParams{UserID: userID, StartsAt: now})
	if err != nil {
		return err
	}
	var worst *RestrictedError
	for _, r := range rows {
		if r.EndsAt == nil { // permanent beats everything
			return &RestrictedError{Kind: r.Kind}
		}
		if worst == nil || r.EndsAt.After(*worst.Until) {
			end := *r.EndsAt
			worst = &RestrictedError{Kind: r.Kind, Until: &end}
		}
	}
	if worst != nil {
		return worst
	}
	return nil
}

// AssertDepositAllowed returns a *LimitError if depositing amount would take the player past any deposit limit in
// force. deposited reports what the player has deposited since a window start; the payments module, which owns
// deposits, supplies it. Called in the same transaction as the top-up (invariant 12).
func (s *Service) AssertDepositAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, deposited func(since time.Time) (int64, error)) error {
	return s.assertWithin(ctx, tx, userID, Deposit, amount, deposited)
}

// AssertSpendAllowed returns a *LimitError if spending amount on tickets would take the player past any spending limit
// in force. spent reports what the player has spent on tickets since a window start; the tickets module, which owns
// purchases, supplies it. Called in the same transaction as the purchase.
func (s *Service) AssertSpendAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, spent func(since time.Time) (int64, error)) error {
	return s.assertWithin(ctx, tx, userID, Spend, amount, spent)
}

// AssertLossAllowed returns a *LimitError if spending amount on tickets could take the player's losses past any loss
// limit in force. lost reports what the player has lost since a window start (spent on tickets less prizes won, never
// below zero); the tickets module supplies it. Called in the same transaction as the purchase.
func (s *Service) AssertLossAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, lost func(since time.Time) (int64, error)) error {
	return s.assertWithin(ctx, tx, userID, Loss, amount, lost)
}

func (s *Service) assertWithin(ctx context.Context, tx pgx.Tx, userID string, kind LimitKind, amount int64, used func(since time.Time) (int64, error)) error {
	now, err := s.clk.Now(ctx, tx)
	if err != nil {
		return err
	}
	state, err := s.state(ctx, store.New(tx), userID, kind, now)
	if err != nil {
		return err
	}
	limits, spent := map[Period]int64{}, map[Period]int64{}
	for _, p := range periods {
		c := state[p].Current
		if c == nil {
			continue
		}
		since, err := WindowStart(p, now)
		if err != nil {
			return err
		}
		if spent[p], err = used(since); err != nil {
			return err
		}
		limits[p] = c.AmountKES
	}
	return CheckLimits(kind, limits, spent, amount)
}

// WindowStart returns the start of the limit window containing now, on Africa/Nairobi calendar boundaries
// (weeks start on Monday).
func WindowStart(p Period, now time.Time) (time.Time, error) {
	n := clock.InNairobi(now)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, clock.Nairobi)
	switch p {
	case Daily:
		return day, nil
	case Weekly:
		return day.AddDate(0, 0, -((int(n.Weekday()) + 6) % 7)), nil
	case Monthly:
		return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, clock.Nairobi), nil
	}
	return time.Time{}, ErrInvalidLimit
}

// CheckDeposit refuses a deposit that would push any period past its limit (CheckLimits with Deposit).
func CheckDeposit(limits, spent map[Period]int64, amount int64) error {
	return CheckLimits(Deposit, limits, spent, amount)
}

// CheckLimits refuses an amount that would push any period past its limit of a kind. spent is what the player has
// already deposited or spent in each current window, limits the amounts in force.
func CheckLimits(kind LimitKind, limits, spent map[Period]int64, amount int64) error {
	if amount <= 0 {
		return errors.New("rg: amount must be positive")
	}
	for _, p := range periods {
		lim, ok := limits[p]
		if !ok {
			continue
		}
		if spent[p]+amount > lim {
			return &LimitError{Kind: kind, Period: p, Limit: lim, Remaining: max(lim-spent[p], 0)}
		}
	}
	return nil
}

// Restriction returns the player's time-out or self-exclusion in force (the longest, a permanent one first), or nil.
func (s *Service) Restriction(ctx context.Context, userID string) (*RestrictedError, error) {
	var out *RestrictedError
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := s.AssertNotRestricted(ctx, tx, userID)
		if errors.As(err, &out) {
			return nil
		}
		return err
	})
	return out, err
}

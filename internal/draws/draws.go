// Package draws runs the daily, weekly, monthly and quarterly raffle draws (ADR 0043).
//
// Periods are shared calendar periods in Africa/Nairobi: the day; Monday to Sunday; the calendar month; the calendar
// quarter. A period's cut-off is 00:00 the day after it ends. Every ticket bought in a period is one entry in that
// period's draw of each type.
//
// Lifecycle: open (the current period) → frozen (00:05 after the cut-off: the paid tickets numbered in purchase order
// and hashed, the jackpot's figures fixed and reserved (its balance less what tickets and funding added after the
// cut-off), a secret company seed committed, the drand round fixed: the
// first one at or after 09:00) → signed (two different officials, before that round is published) → conducted (the
// verified beacon and the revealed seed pick the winning tickets) → approved (two officials; the prizes become owed and
// the company takes its share) → paid. A frozen or signed draw may be voided before its round, and one not signed in
// time is voided; either way its reservation is released and it is re-run as a new draw with a new seed and round.
// The database refuses any other transition (migrations 00021, 00062).
//
// Entry list hash: SHA-256 over the lines "entry_no|ticket_number|ticket_id|user_id\n" in entry order. Winners: key =
// SHA-256(drand randomness ‖ company seed ‖ entry list hash ‖ draw id); the i-th pick is the first 64-bit big-endian
// word w of HMAC-SHA256(key, "pick:i:round") with w < 2^64 - (2^64 mod n), giving entry w mod n + 1. An entry of a
// player who already won is skipped (one prize per player per draw; the same player may win in each draw type).
package draws

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/drand"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
)

// Types are the draw types, in display order; each has its own jackpot.
var Types = ledger.Pools

// Officials needed for each sign-off step.
const Officials = 2

// Times of day (Nairobi) after a period ends.
const (
	freezeAt = 5 * time.Minute // 00:05
	roundAt  = 9 * time.Hour   // 09:00
)

// BasisPoints is 100%.
const BasisPoints = 10_000

// MaxWeight bounds a rank weight so that amount × weight never overflows (1e12 × 1e6 < 2^63).
const MaxWeight = 1_000_000

// Errors.
var (
	ErrNotFound      = errors.New("draws: not found")
	ErrState         = errors.New("draws: the draw is not in a state that allows this")
	ErrTooEarly      = errors.New("draws: the period has not ended yet")
	ErrTooLate       = errors.New("draws: the drand round has been published; the outcome is public")
	ErrAlreadySigned = errors.New("draws: this official has already signed this step")
	ErrOfficial      = errors.New("draws: an official's name is required")
	ErrNoPoolRule    = errors.New("draws: no pool rule in force")
	// ErrMethod: the step belongs to the other selection method (a physical draw is never drawn from drand, and a drand
	// draw has no slips).
	ErrMethod = errors.New("draws: this step is not part of the draw's selection method")
)

// Beacon fetches verified drand rounds, and verifies stored ones again (offline) for the reconciliation.
type Beacon interface {
	Chain() drand.Chain
	Fetch(ctx context.Context, now time.Time, round uint64) (drand.Beacon, error)
	Verify(b drand.Beacon) error
}

// Ledger posts journals that touch no wallet.
type Ledger interface {
	Post(ctx context.Context, tx pgx.Tx, j ledger.Journal) (string, error)
}

// Service runs draws.
type Service struct {
	pool   *pgxpool.Pool
	clk    clock.Clock
	keys   *crypto.Keyring
	beacon Beacon
	ledger Ledger
	env    Environment // sandbox or live, for physical draws (nil: sandbox)
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, clk clock.Clock, keys *crypto.Keyring, b Beacon, l Ledger) *Service {
	return &Service{pool: pool, clk: clk, keys: keys, beacon: b, ledger: l}
}

// NairobiDate is t's Nairobi calendar day as a date (midnight UTC).
func NairobiDate(t time.Time) time.Time {
	y, m, d := clock.InNairobi(t).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// at is the instant of a time of day in Nairobi on a date.
func at(date time.Time, offset time.Duration) time.Time {
	y, m, d := date.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, clock.Nairobi).Add(offset).UTC()
}

// Period is the calendar period of drawType containing day (a Nairobi date): the day; Monday to Sunday; the month;
// the quarter.
func Period(drawType string, day time.Time) (time.Time, time.Time, error) {
	y, m, _ := day.Date()
	switch drawType {
	case "daily":
		return day, day, nil
	case "weekly":
		start := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)) // Monday
		return start, start.AddDate(0, 0, 6), nil
	case "monthly":
		start := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, -1), nil
	case "quarterly":
		start := time.Date(y, ((m-1)/3)*3+1, 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 3, -1), nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("draws: unknown draw type %q", drawType)
}

// Cutoff is the instant a period closes: 00:00 Nairobi the day after it ends.
func Cutoff(periodEnd time.Time) time.Time { return at(periodEnd.AddDate(0, 0, 1), 0) }

// FreezeTime is when a period's entries freeze: 00:05 Nairobi the day after it ends.
func FreezeTime(periodEnd time.Time) time.Time { return at(periodEnd.AddDate(0, 0, 1), freezeAt) }

// LockPeriod takes the period's advisory lock for the rest of the transaction: shared by purchases (and refunds) that
// enter or take tickets out of the period, exclusive for the freeze, so no ticket is added once the list is fixed.
func LockPeriod(ctx context.Context, tx pgx.Tx, drawType string, periodStart time.Time, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.Exec(ctx, "SELECT "+fn+"(hashtext('draws.period'), hashtext($1))", drawType+":"+periodStart.Format(time.DateOnly))
	return err
}

// roundFor picks the drand round: the first at or after 09:00 Nairobi the day after the period, or, when that has
// passed (a late freeze or a re-run), the next 09:00 at least an hour away, so the officials always have time to sign.
func (s *Service) roundFor(periodEnd, now time.Time) uint64 {
	target := at(periodEnd.AddDate(0, 0, 1), roundAt)
	for !target.After(now.Add(time.Hour)) {
		target = at(NairobiDate(target).AddDate(0, 0, 1), roundAt)
	}
	return s.beacon.Chain().RoundAt(target)
}

// Schedule does whatever is due: opens the current periods' draws, freezes those whose period has ended, voids and
// re-runs those not signed before their round, and conducts signed draws whose round is published. It runs every few
// minutes in the worker; each draw is handled in its own transaction and one failure does not stop the others. It
// marks approved draws paid once every prize has a confirmed payout, then reports the draws whose step is late.
func (s *Service) Schedule(ctx context.Context) error {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	today := NairobiDate(now)
	var errs []error
	for _, t := range Types {
		start, end, _ := Period(t, today)
		if err := q.EnsureOpenDraw(ctx, store.EnsureOpenDrawParams{DrawType: t, PeriodStart: start, PeriodEnd: end, At: now}); err != nil {
			errs = append(errs, err)
		}
	}
	each := func(status string, f func(store.DrawsDraw) error) {
		ids, err := q.DrawsInStatus(ctx, status)
		if err != nil {
			errs = append(errs, err)
			return
		}
		for _, id := range ids {
			d, err := q.GetDraw(ctx, id)
			if err == nil {
				err = f(d)
			}
			if err != nil {
				slog.ErrorContext(ctx, "draw step failed", "draw", id, "status", status, "err", err)
				errs = append(errs, fmt.Errorf("draw %s: %w", id, err))
			}
		}
	}
	each("open", func(d store.DrawsDraw) error {
		if now.Before(FreezeTime(d.PeriodEnd)) {
			return nil
		}
		_, err := s.Freeze(ctx, d.ID)
		return err
	})
	each("frozen", func(d store.DrawsDraw) error {
		if d.SelectionMethod == MethodPhysical || now.Before(s.roundTime(d)) { // a physical draw waits for its ceremony
			return nil
		}
		_, err := s.voidAndRerun(ctx, d.ID, "", "not signed by two officials before the drand round")
		return err
	})
	each("signed", func(d store.DrawsDraw) error {
		// a physical draw is drawn at its ceremony, unless it fell back to the digital pick (ADR 0061)
		if !drawnDigitally(d) || now.Before(s.roundTime(d)) {
			return nil
		}
		_, err := s.Conduct(ctx, d.ID)
		if errors.Is(err, drand.ErrNotYet) || errors.Is(err, drand.ErrUnavailable) {
			slog.WarnContext(ctx, "drand round not available yet; trying again", "draw", d.ID, "err", err)
			return nil
		}
		return err
	})
	// an approved draw is paid once every prize has a confirmed payout
	if ids, err := q.ApprovedDrawsFullyPaid(ctx); err != nil {
		errs = append(errs, err)
	} else {
		for _, id := range ids {
			if err := q.SetStatus(ctx, store.SetStatusParams{Status: "paid", At: now, ID: id}); err != nil {
				errs = append(errs, fmt.Errorf("draw %s: %w", id, err))
			}
		}
	}
	if err := s.reportOverdue(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (s *Service) roundTime(d store.DrawsDraw) time.Time {
	if d.BeaconRound == nil {
		return time.Time{}
	}
	return s.beacon.Chain().TimeOf(uint64(*d.BeaconRound)) //nolint:gosec // rounds are positive (CHECK)
}

// Freeze closes a draw's entry list once its period has ended. A draw with no entries is voided and reserves nothing.
func (s *Service) Freeze(ctx context.Context, drawID string) (Draw, error) {
	var voided bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lock(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "open" {
			return ErrState
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if now.Before(Cutoff(d.PeriodEnd)) {
			return ErrTooEarly
		}
		voided, err = s.freezeTx(ctx, tx, d, now, 0)
		return err
	})
	if err != nil {
		return Draw{}, err
	}
	if voided {
		slog.InfoContext(ctx, "draw had no entries and was voided", "draw", drawID)
	}
	return s.Get(ctx, drawID)
}

// PoolFigures are what a draw takes from its jackpot, fixed at the freeze.
type PoolFigures struct {
	Base, PrizeFund, CompanyShare int64
}

// Figures applies a pool rule to the jackpot's base: the prize fund and the company share are rounded down, and what
// neither takes stays in the jackpot.
func Figures(base int64, payoutBps, companyBps int32) PoolFigures {
	return PoolFigures{Base: base, PrizeFund: base * int64(payoutBps) / BasisPoints, CompanyShare: base * int64(companyBps) / BasisPoints}
}

// freezeTx fixes the entry list, the jackpot figures and the seed. It reports whether the draw was voided instead
// (no entries).
func (s *Service) freezeTx(ctx context.Context, tx pgx.Tx, d store.DrawsDraw, now time.Time, round uint64) (bool, error) {
	q := store.New(tx)
	if err := LockPeriod(ctx, tx, d.DrawType, d.PeriodStart, true); err != nil {
		return false, err
	}
	if d.SelectionMethod == MethodPhysical {
		return s.freezePhysical(ctx, tx, d, now)
	}
	tickets, err := q.PeriodTickets(ctx, store.PeriodTicketsParams{DrawType: d.DrawType, PeriodStart: d.PeriodStart})
	if err != nil {
		return false, err
	}
	if len(tickets) == 0 {
		return true, q.VoidDraw(ctx, store.VoidDrawParams{Reason: strPtr("no entries"), At: now, ID: d.ID})
	}
	rows := make([]store.InsertEntriesParams, len(tickets))
	h := sha256.New()
	for i, t := range tickets {
		n := int32(i + 1) //nolint:gosec // entries stay far below 2^31
		rows[i] = store.InsertEntriesParams{DrawID: d.ID, EntryNo: n, UserID: t.UserID, TicketID: t.TicketID}
		_, _ = fmt.Fprintf(h, "%d|%s|%s|%s\n", n, t.TicketNumber, t.TicketID, t.UserID)
	}
	if _, err := q.InsertEntries(ctx, rows); err != nil {
		return false, err
	}
	rule, f, err := s.reserve(ctx, tx, d)
	if err != nil {
		return false, err
	}
	enc, commit, err := s.sealSeed(d.ID)
	if err != nil {
		return false, err
	}
	if round == 0 {
		round = s.roundFor(d.PeriodEnd, now)
	}
	r := int64(round) //nolint:gosec // drand rounds stay far below 2^63
	return false, q.Freeze(ctx, store.FreezeParams{EntryListHash: strPtr(hex.EncodeToString(h.Sum(nil))), SeedCommit: &commit,
		SeedEnc: enc, BeaconRound: &r, At: &now, PoolRuleID: &rule.ID, PoolBaseKes: &f.Base, PrizeFundKes: &f.PrizeFund,
		CompanyShareKes: &f.CompanyShare, ID: d.ID})
}

// reserve fixes the draw's jackpot figures under the pool rule in force at its cut-off and reserves the prize fund and
// the company share: the jackpot as it stands, less what tickets and funding added after the cut-off (they belong to
// the next period); money another draw has reserved is already out of it.
func (s *Service) reserve(ctx context.Context, tx pgx.Tx, d store.DrawsDraw) (store.DrawsPoolRule, PoolFigures, error) {
	q := store.New(tx)
	cutoff := Cutoff(d.PeriodEnd)
	rule, err := q.PoolRuleAt(ctx, store.PoolRuleAtParams{DrawType: d.DrawType, At: cutoff})
	if errors.Is(err, pgx.ErrNoRows) {
		return rule, PoolFigures{}, ErrNoPoolRule
	} else if err != nil {
		return rule, PoolFigures{}, err
	}
	current, err := q.AccountBalance(ctx, ledger.PoolAccount(d.DrawType))
	if err != nil {
		return rule, PoolFigures{}, err
	}
	late, err := q.CreditsSince(ctx, store.CreditsSinceParams{DrawType: d.DrawType, Since: cutoff})
	if err != nil {
		return rule, PoolFigures{}, err
	}
	f := Figures(max(current-late, 0), rule.PayoutBps, rule.CompanyBps)
	if reserve := f.PrizeFund + f.CompanyShare; reserve > 0 {
		j, err := ledger.PrizeReservation(d.ID, d.DrawType, reserve)
		if err != nil {
			return rule, PoolFigures{}, err
		}
		if _, err := s.ledger.Post(ctx, tx, j); err != nil {
			return rule, PoolFigures{}, err
		}
	}
	return rule, f, nil
}

func seedAAD(drawID string) []byte { return []byte("draws.seed:" + drawID) }

// sealSeed draws a fresh 32-byte company seed for a draw and returns it encrypted (only the server can read it) and
// its hex SHA-256 commitment, published at the freeze and checked when the seed is revealed.
func (s *Service) sealSeed(drawID string) ([]byte, string, error) {
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, "", err
	}
	enc, err := s.keys.Encrypt(seed, seedAAD(drawID))
	if err != nil {
		return nil, "", err
	}
	commit := sha256.Sum256(seed)
	return enc, hex.EncodeToString(commit[:]), nil
}

func strPtr(s string) *string { return &s }

func lock(ctx context.Context, q *store.Queries, id string) (store.DrawsDraw, error) {
	d, err := q.LockDraw(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return d, ErrNotFound
	}
	return d, err
}

// attestation is what an official's sign-off commits to: the step, the draw and everything fixed about it so far.
// A physical draw's authorisation also commits to the manifest and the print batch in the drum (extra).
func attestation(step, official string, d store.DrawsDraw, extra ...string) string {
	fields := []string{step, d.ID, d.DrawType, d.PeriodStart.Format(time.DateOnly), d.PeriodEnd.Format(time.DateOnly), deref(d.EntryListHash),
		deref(d.SeedCommit), strconv.FormatInt(derefInt(d.BeaconRound), 10), deref(d.CertificateHash), official,
		strconv.FormatInt(derefInt(d.PoolBaseKes), 10), strconv.FormatInt(derefInt(d.PrizeFundKes), 10), strconv.FormatInt(derefInt(d.CompanyShareKes), 10)}
	fields = append(fields, extra...)
	sum := sha256.Sum256([]byte(strings.Join(fields, "|")))
	return hex.EncodeToString(sum[:])
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// signoff records one official's step and reports how many different officials have signed it.
func signoff(ctx context.Context, q *store.Queries, step, official string, d store.DrawsDraw, now time.Time, extra ...string) (int, error) {
	err := q.InsertSignoff(ctx, store.InsertSignoffParams{DrawID: d.ID, Step: step, Official: official, Signature: attestation(step, official, d, extra...), SignedAt: now})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return 0, ErrAlreadySigned
	}
	if err != nil {
		return 0, err
	}
	n, err := q.SignoffCount(ctx, store.SignoffCountParams{DrawID: d.ID, Step: step})
	return int(n), err
}

// Sign records an official's signature on a frozen draw's entry list, jackpot figures, seed commitment and round.
// The second different official makes it signed. Signing closes when the round is published.
func (s *Service) Sign(ctx context.Context, drawID, official string) (Draw, error) {
	if strings.TrimSpace(official) == "" {
		return Draw{}, ErrOfficial
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lock(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.SelectionMethod != MethodDrand {
			return ErrMethod
		}
		if d.Status != "frozen" {
			return ErrState
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if !now.Before(s.roundTime(d)) {
			return ErrTooLate
		}
		n, err := signoff(ctx, q, "sign", official, d, now)
		if err != nil || n < Officials {
			return err
		}
		return q.SetStatus(ctx, store.SetStatusParams{Status: "signed", At: now, ID: d.ID})
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// Void voids a frozen or signed draw before its round is published and re-runs it. It returns the re-run.
func (s *Service) Void(ctx context.Context, drawID, official, reason string) (Draw, error) {
	if strings.TrimSpace(official) == "" || strings.TrimSpace(reason) == "" {
		return Draw{}, ErrOfficial
	}
	if d, err := store.New(s.pool).GetDraw(ctx, drawID); err == nil && d.SelectionMethod != MethodDrand {
		return Draw{}, ErrMethod // a physical draw is cancelled by two officials (CancelPhysical)
	}
	return s.voidAndRerun(ctx, drawID, official, reason)
}

func (s *Service) voidAndRerun(ctx context.Context, drawID, official, reason string) (Draw, error) {
	var rerun string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lock(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "frozen" && d.Status != "signed" {
			return ErrState
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if official != "" && d.SelectionMethod == MethodDrand {
			if !now.Before(s.roundTime(d)) {
				return ErrTooLate
			}
			if _, err := signoff(ctx, q, "void", official, d, now); err != nil {
				return err
			}
		}
		rerun, err = s.voidTx(ctx, tx, d, now, reason)
		return err
	})
	if err != nil {
		return Draw{}, err
	}
	slog.WarnContext(ctx, "draw voided and re-run", "draw", drawID, "rerun", rerun, "reason", reason, "official", official)
	return s.Get(ctx, rerun)
}

// voidTx voids a frozen or signed draw, releases what it reserved and re-runs it as a new draw of the same period and
// method, frozen at once. It returns the re-run's id.
func (s *Service) voidTx(ctx context.Context, tx pgx.Tx, d store.DrawsDraw, now time.Time, reason string) (string, error) {
	q := store.New(tx)
	if err := q.VoidDraw(ctx, store.VoidDrawParams{Reason: &reason, At: now, ID: d.ID}); err != nil {
		return "", err
	}
	if reserved := derefInt(d.PrizeFundKes) + derefInt(d.CompanyShareKes); reserved > 0 {
		j, err := ledger.PrizeReservationRelease(d.ID, d.DrawType, reserved)
		if err != nil {
			return "", err
		}
		if _, err := s.ledger.Post(ctx, tx, j); err != nil {
			return "", err
		}
	}
	rerun, err := q.InsertRerun(ctx, store.InsertRerunParams{DrawType: d.DrawType, PeriodStart: d.PeriodStart,
		PeriodEnd: d.PeriodEnd, RerunOf: &d.ID, SelectionMethod: d.SelectionMethod, At: now})
	if err != nil {
		return "", err
	}
	r, err := q.LockDraw(ctx, rerun)
	if err != nil {
		return "", err
	}
	_, err = s.freezeTx(ctx, tx, r, now, 0)
	return rerun, err
}

// Certificate is the public record of a conducted draw: everything needed to recompute the winning tickets. It names
// winning entries and ticket numbers, never the players who hold them: the entry list (regulator-only) binds each
// entry to its player through entry_list_hash, and each winner sees their own prize.
type Certificate struct {
	DrawID          string         `json:"draw_id"`
	DrawType        string         `json:"draw_type"`
	PeriodStart     string         `json:"period_start"`
	PeriodEnd       string         `json:"period_end"`
	Entries         int            `json:"entries"`
	EntryListHash   string         `json:"entry_list_hash"`
	SeedCommit      string         `json:"seed_commit"`
	RevealedSeed    string         `json:"revealed_seed"`
	Beacon          drand.Beacon   `json:"beacon"`
	ChainHash       string         `json:"drand_chain_hash"`
	PoolRuleVersion int            `json:"pool_rule_version"`
	PoolBaseKES     int64          `json:"pool_base_kes"`
	PayoutBps       int            `json:"payout_bps"`
	CompanyBps      int            `json:"company_bps"`
	PrizeFundKES    int64          `json:"prize_fund_kes"`
	CompanyShareKES int64          `json:"company_share_kes"`
	Weights         []int          `json:"weights"`
	Prizes          []CertifiedWin `json:"prizes"`
	Algorithm       string         `json:"algorithm"`
	Fallback        *CertFallback  `json:"fallback,omitempty"` // a physical draw drawn digitally instead (ADR 0061)
}

// CertifiedWin is one awarded rank. UserID is the winner, known to the platform and never written to the certificate.
type CertifiedWin struct {
	Rank         int    `json:"rank"`
	Weight       int    `json:"weight"`
	AmountKES    int64  `json:"amount_kes"`
	EntryNo      int    `json:"entry_no"`
	Position     int    `json:"position,omitempty"` // a fallen-back physical draw's: the picked position among its entries (ADR 0061)
	TicketNumber string `json:"ticket_number"`
	UserID       string `json:"-"`
}

// CertFallback is, in a physical draw's certificate, the record that it fell back to the digital pick (ADR 0061).
type CertFallback struct {
	At             time.Time `json:"confirmed_at"`
	Reason         string    `json:"reason"`
	ManifestFormat string    `json:"manifest_format"`
}

// entryNos lists the entries' numbers, in entry order.
func entryNos(entries []store.EntriesRow) []int {
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = int(e.EntryNo)
	}
	return out
}

// atEntryNumbers turns picked positions (1-based, in entry order) into the entries' own numbers, keeping each position.
func atEntryNumbers(wins []CertifiedWin, nos []int) []CertifiedWin {
	out := make([]CertifiedWin, len(wins))
	for i, w := range wins {
		w.Position, w.EntryNo = w.EntryNo, nos[w.EntryNo-1]
		out[i] = w
	}
	return out
}

// Algorithm describes, in the certificate, how the winners are drawn and paid.
const Algorithm = "entry list hash = SHA-256 of \"entry_no|ticket_number|ticket_id|user_id\\n\" in entry order; " +
	"key = SHA-256(drand randomness || company seed || entry list hash || draw id); pick i = first 64-bit " +
	"big-endian word w of HMAC-SHA256(key, \"pick:i:round\") with w < 2^64 - (2^64 mod n), entry w mod n + 1; " +
	"an entry of a player who already won is skipped; prize fund = floor(pool base * payout_bps / 10000), split by " +
	"weight rounding down with the remainder to the largest fractions (ties to the better rank); ranks of 0 dropped"

// Pick returns the i-th pick (1-based entry number) among n entries.
func Pick(key []byte, i, n int) int {
	nn := uint64(n) //nolint:gosec // n is a positive entry count
	rem := -nn % nn // 2^64 mod n, computed as (2^64 - n) mod n; words at or above 2^64 - rem are rejected
	for round := 0; ; round++ {
		m := hmac.New(sha256.New, key)
		_, _ = m.Write([]byte("pick:" + strconv.Itoa(i) + ":" + strconv.Itoa(round)))
		sum := m.Sum(nil)
		for j := 0; j < len(sum); j += 8 {
			if w := binary.BigEndian.Uint64(sum[j:]); rem == 0 || w < -rem {
				return int(w%nn) + 1 //nolint:gosec // w % nn < n
			}
		}
	}
}

// Key derives the draw's random key.
func Key(randomness, seed []byte, entryListHash, drawID string) []byte {
	h := sha256.New()
	h.Write(randomness)
	h.Write(seed)
	elh, _ := hex.DecodeString(entryListHash)
	h.Write(elh)
	h.Write([]byte(drawID))
	return h.Sum(nil)
}

// SplitByWeights divides total by the weights exactly: each part is rounded down, then the shillings left over go
// one each to the parts with the largest remainders, ties to the earlier (better) rank. The parts always sum to total.
func SplitByWeights(total int64, weights []int) ([]int64, error) {
	if total < 0 || total > ledger.MaxAmountKES || len(weights) == 0 {
		return nil, errors.New("draws: bad split")
	}
	var sum int64
	for _, w := range weights {
		if w <= 0 || w > MaxWeight {
			return nil, fmt.Errorf("draws: weight %d out of range", w)
		}
		sum += int64(w)
	}
	parts := make([]int64, len(weights))
	rems := make([]int64, len(weights))
	var given int64
	for i, w := range weights {
		parts[i] = total * int64(w) / sum
		rems[i] = total * int64(w) % sum
		given += parts[i]
	}
	for left := total - given; left > 0; left-- {
		best := 0
		for i := range rems {
			if rems[i] > rems[best] {
				best = i
			}
		}
		parts[best]++
		rems[best] = -1
	}
	return parts, nil
}

// Rank is one prize rank with its amount.
type Rank struct {
	Rank, Weight int
	AmountKES    int64
}

// Ranks splits the prize fund by the weights and drops ranks worth nothing.
func Ranks(fund int64, weights []int) ([]Rank, error) {
	parts, err := SplitByWeights(fund, weights)
	if err != nil {
		return nil, err
	}
	out := make([]Rank, 0, len(parts))
	for i, a := range parts {
		if a > 0 {
			out = append(out, Rank{Rank: i + 1, Weight: weights[i], AmountKES: a})
		}
	}
	return out, nil
}

// Award picks the winning entries (users[i] is the player of entry i+1): pick after pick from the key, skipping entries
// of players who already won, until every rank is awarded or every player has won.
func Award(key []byte, users, numbers []string, ranks []Rank) []CertifiedWin {
	players := map[string]bool{}
	for _, u := range users {
		players[u] = true
	}
	wins := []CertifiedWin{}
	won := map[string]bool{}
	for i, r := 0, 0; r < len(ranks) && len(won) < len(players); i++ {
		no := Pick(key, i, len(users))
		if won[users[no-1]] {
			continue
		}
		won[users[no-1]] = true
		wins = append(wins, CertifiedWin{Rank: ranks[r].Rank, Weight: ranks[r].Weight, AmountKES: ranks[r].AmountKES, EntryNo: no,
			TicketNumber: numbers[no-1], UserID: users[no-1]})
		r++
	}
	return wins
}

func ints(xs []int32) []int {
	out := make([]int, len(xs))
	for i, x := range xs {
		out[i] = int(x)
	}
	return out
}

// Conduct fetches the draw's verified beacon, reveals the company seed and picks the winning tickets.
func (s *Service) Conduct(ctx context.Context, drawID string) (Draw, error) {
	d, err := store.New(s.pool).GetDraw(ctx, drawID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Draw{}, ErrNotFound
	} else if err != nil {
		return Draw{}, err
	}
	if !drawnDigitally(d) {
		return Draw{}, ErrMethod
	}
	if d.Status != "signed" || d.BeaconRound == nil {
		return Draw{}, ErrState
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return Draw{}, err
	}
	// the network call happens before the transaction (never inside one)
	b, err := s.beacon.Fetch(ctx, now, uint64(*d.BeaconRound)) //nolint:gosec // rounds are positive
	if err != nil {
		return Draw{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lock(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "signed" {
			return ErrState
		}
		seed, err := s.keys.Decrypt(d.SeedEnc, seedAAD(d.ID))
		if err != nil {
			return err
		}
		if c := sha256.Sum256(seed); hex.EncodeToString(c[:]) != deref(d.SeedCommit) {
			return fmt.Errorf("draws: draw %s seed does not match its commitment", d.ID)
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		cert, err := s.certify(ctx, q, d, seed, b, now)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(cert)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		return q.Conduct(ctx, store.ConductParams{RevealedSeed: strPtr(cert.RevealedSeed), BeaconValue: strPtr(b.Randomness),
			CertificateJson: raw, CertificateHash: strPtr(hex.EncodeToString(sum[:])), At: now, ID: d.ID})
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// certify picks the winners, records them and returns the certificate.
func (s *Service) certify(ctx context.Context, q *store.Queries, d store.DrawsDraw, seed []byte, b drand.Beacon, now time.Time) (Certificate, error) {
	entries, err := q.Entries(ctx, d.ID)
	if err != nil {
		return Certificate{}, err
	}
	if d.PoolRuleID == nil {
		return Certificate{}, ErrNoPoolRule
	}
	rule, err := q.PoolRuleByID(ctx, *d.PoolRuleID)
	if err != nil {
		return Certificate{}, err
	}
	weights := ints(rule.Weights)
	ranks, err := Ranks(derefInt(d.PrizeFundKes), weights)
	if err != nil {
		return Certificate{}, err
	}
	randomness, err := hex.DecodeString(b.Randomness)
	if err != nil {
		return Certificate{}, err
	}
	cert := Certificate{DrawID: d.ID, DrawType: d.DrawType, PeriodStart: d.PeriodStart.Format(time.DateOnly), PeriodEnd: d.PeriodEnd.Format(time.DateOnly),
		Entries: len(entries), EntryListHash: deref(d.EntryListHash), SeedCommit: deref(d.SeedCommit), RevealedSeed: hex.EncodeToString(seed),
		Beacon: b, ChainHash: s.beacon.Chain().Hash, PoolRuleVersion: int(rule.Version), PoolBaseKES: derefInt(d.PoolBaseKes),
		PayoutBps: int(rule.PayoutBps), CompanyBps: int(rule.CompanyBps), PrizeFundKES: derefInt(d.PrizeFundKes),
		CompanyShareKES: derefInt(d.CompanyShareKes), Weights: weights, Algorithm: Algorithm}
	if FellBack(d) {
		cert.Algorithm = FallbackAlgorithm
		cert.Fallback = &CertFallback{At: *d.FallbackAt, Reason: deref(d.FallbackReason), ManifestFormat: ManifestFormat}
	}
	users := make([]string, len(entries))
	numbers := make([]string, len(entries))
	for i, e := range entries {
		users[i], numbers[i] = e.UserID, e.TicketNumber
	}
	wins := Award(Key(randomness, seed, cert.EntryListHash, d.ID), users, numbers, ranks)
	for _, w := range wins {
		if err := q.InsertResult(ctx, store.InsertResultParams{DrawID: d.ID, EntryID: entries[w.EntryNo-1].ID, PrizeRank: int32(w.Rank), AmountKes: w.AmountKES, CreatedAt: now}); err != nil { //nolint:gosec // ranks are small
			return Certificate{}, err
		}
	}
	if FellBack(d) {
		wins = atEntryNumbers(wins, entryNos(entries)) // a manifest's numbers have gaps: name the entry, keep the position
	}
	cert.Prizes = wins
	return cert, nil
}

// Approve records an official's approval of a conducted draw. The second different official approves it: the awarded
// prizes become owed to the winners, the company takes its share, and what could not be awarded returns to the jackpot.
func (s *Service) Approve(ctx context.Context, drawID, official string) (Draw, error) {
	return s.approve(ctx, drawID, official, MethodDrand)
}

func (s *Service) approve(ctx context.Context, drawID, official, method string) (Draw, error) {
	if strings.TrimSpace(official) == "" {
		return Draw{}, ErrOfficial
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lock(ctx, q, drawID)
		if err != nil {
			return err
		}
		if (method == MethodDrand) != drawnDigitally(d) { // a physical draw that fell back is approved as a digital one
			return ErrMethod
		}
		if d.Status != "conducted" {
			return ErrState
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := signoff(ctx, q, "approve", official, d, now)
		if err != nil {
			return err
		}
		if method == MethodPhysical {
			if err := record(ctx, tx, official, "draws.physical_approved", "draw", d.ID, map[string]any{"certificate_hash": deref(d.CertificateHash),
				"approvals": n}); err != nil {
				return err
			}
		}
		if n < Officials {
			return nil
		}
		results, err := q.Results(ctx, d.ID)
		if err != nil {
			return err
		}
		var awarded int64
		for _, r := range results {
			awarded += r.AmountKes
		}
		fund, company := derefInt(d.PrizeFundKes), derefInt(d.CompanyShareKes)
		if awarded > fund {
			return fmt.Errorf("draws: draw %s awards %d out of a fund of %d", d.ID, awarded, fund)
		}
		if awarded+company > 0 {
			j, err := ledger.PrizeAward(d.ID, d.DrawType, awarded, company)
			if err != nil {
				return err
			}
			if _, err := s.ledger.Post(ctx, tx, j); err != nil {
				return err
			}
		}
		if carry := fund - awarded; carry > 0 {
			j, err := ledger.JackpotCarryForward(d.ID, d.DrawType, carry)
			if err != nil {
				return err
			}
			if _, err := s.ledger.Post(ctx, tx, j); err != nil {
				return err
			}
		}
		return q.SetStatus(ctx, store.SetStatusParams{Status: "approved", At: now, ID: d.ID})
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

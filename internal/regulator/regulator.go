// Package regulator is the boundary with the Gambling Regulatory Authority (ADR 0051). The Authority has published no
// interface yet (requirements GCA-07, GCA-11). What it will need is collected as reports in an outbox: each approved
// draw's result, a daily return, the audit chain's head of the day, and complaints referred to it. A Reporter sends
// them once an interface exists; until then none is configured, and staff download a report and record that they
// submitted it by hand.
package regulator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator/store"
)

// Kinds of report.
const (
	KindDrawResult        = "draw_result"
	KindDailyReturn       = "daily_return"
	KindAuditAnchor       = "audit_anchor"
	KindComplaintReferral = "complaint_referral"
)

// Errors.
var (
	ErrNotFound  = errors.New("regulator: no such report")
	ErrInvalid   = errors.New("regulator: a reference is required")
	ErrSubmitted = errors.New("regulator: the report was already submitted")
)

// Report is one report for the regulator: its contents never change once collected.
type Report struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Subject     string          `json:"subject"` // the draw, the day (YYYY-MM-DD) or the complaint it is about
	Payload     json.RawMessage `json:"payload"`
	SHA256      string          `json:"sha256"`
	CreatedAt   time.Time       `json:"created_at"`
	SubmittedAt *time.Time      `json:"submitted_at"`
	SubmittedBy *string         `json:"submitted_by"`
	Receipt     string          `json:"receipt"`
	Attempts    int32           `json:"attempts"`
	LastError   string          `json:"last_error"`
}

// Reporter sends a report to the regulator and returns its receipt. No implementation exists until the Authority
// publishes an interface; an error leaves the report waiting, to be sent again.
type Reporter interface {
	Name() string
	Submit(ctx context.Context, r Report) (receipt string, err error)
}

// ExclusionRegister is the national self-exclusion register the regulations require operators to check daily
// (GCA-07). It has no interface yet; this is where the check plugs in, and nothing calls it until one exists.
type ExclusionRegister interface {
	Excluded(ctx context.Context, nationalID string) (bool, error)
}

// Service collects and keeps reports.
type Service struct {
	pool     *pgxpool.Pool
	clk      clock.Clock
	audit    *audit.Writer
	reporter Reporter // nil: nothing is sent; reports wait for a manual submission
}

// NewService returns a Service; reporter may be nil.
func NewService(pool *pgxpool.Pool, clk clock.Clock, aw *audit.Writer, reporter Reporter) *Service {
	return &Service{pool: pool, clk: clk, audit: aw, reporter: reporter}
}

// Sending reports whether an adapter sends the reports.
func (s *Service) Sending() bool { return s.reporter != nil }

func of(r store.RegulatorOutbox) Report {
	return Report{ID: r.ID, Kind: r.Kind, Subject: r.Subject, Payload: r.Payload, SHA256: r.Sha256, CreatedAt: r.CreatedAt,
		SubmittedAt: r.SubmittedAt, SubmittedBy: r.SubmittedBy, Receipt: r.Receipt, Attempts: r.Attempts, LastError: r.LastError}
}

// FirstDay is the first day a daily return covers: the platform's first day of tickets.
var FirstDay = time.Date(2026, 12, 6, 0, 0, 0, 0, clock.Nairobi)

// DailyBackfill is how many days back the daily reports start when there are none yet.
const DailyBackfill = 30

func put(ctx context.Context, q *store.Queries, kind, subject string, payload any, now time.Time) (bool, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(raw)
	n, err := q.InsertReport(ctx, store.InsertReportParams{Kind: kind, Subject: subject, Payload: raw, Sha256: hex.EncodeToString(sum[:]), CreatedAt: now})
	return n == 1, err
}

// Collect adds the reports that are due and returns how many it added: every approved draw's result, a daily return
// and the audit chain's anchor for each finished Nairobi day, and every complaint referred to the regulator.
func (s *Service) Collect(ctx context.Context) (int, error) {
	added := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('regulator.collect'))`); err != nil {
			return err
		}
		q := store.New(tx)
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		count := func(ok bool, err error) error {
			if ok {
				added++
			}
			return err
		}
		draws, err := q.UnreportedDraws(ctx)
		if err != nil {
			return err
		}
		for _, d := range draws {
			if err := count(put(ctx, q, KindDrawResult, d.ID, map[string]any{"draw": d.ID, "draw_type": d.DrawType, "period_start": d.PeriodStart,
				"period_end": d.PeriodEnd, "status": d.Status, "certificate_sha256": d.CertificateHash, "certificate": json.RawMessage(d.Certificate)}, now)); err != nil {
				return err
			}
		}
		refs, err := q.UnreportedReferrals(ctx)
		if err != nil {
			return err
		}
		for _, c := range refs {
			if err := count(put(ctx, q, KindComplaintReferral, c.ID, map[string]any{"reference": c.Reference, "category": c.Category, "subject": c.Subject,
				"lodged_at": c.CreatedAt, "referred_at": c.ResolvedAt, "referral": c.Outcome}, now)); err != nil {
				return err
			}
		}
		for _, kind := range []string{KindDailyReturn, KindAuditAnchor} {
			n, err := s.collectDays(ctx, q, kind, now)
			added += n
			if err != nil {
				return err
			}
		}
		return nil
	})
	return added, err
}

// collectDays adds a kind's report for every finished Nairobi day after its latest one (from FirstDay, at most
// DailyBackfill days back).
func (s *Service) collectDays(ctx context.Context, q *store.Queries, kind string, now time.Time) (int, error) {
	n := clock.InNairobi(now)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, clock.Nairobi)
	day := today.AddDate(0, 0, -DailyBackfill)
	if day.Before(FirstDay) {
		day = FirstDay
	}
	latest, err := q.LatestSubject(ctx, kind)
	if err != nil {
		return 0, err
	}
	if latest != "" {
		if t, err := time.ParseInLocation("2006-01-02", latest, clock.Nairobi); err == nil && !t.Before(day) {
			day = t.AddDate(0, 0, 1)
		}
	}
	added := 0
	for ; day.Before(today); day = day.AddDate(0, 0, 1) {
		next := day.AddDate(0, 0, 1)
		subject := day.Format("2006-01-02")
		var payload any
		switch kind {
		case KindDailyReturn:
			f, err := q.DayFigures(ctx, store.DayFiguresParams{Since: day, Until: next})
			if err != nil {
				return added, err
			}
			payload = map[string]any{"day": subject, "timezone": "Africa/Nairobi", "figures": map[string]int64{
				"tickets_sold": f.TicketsSold, "tickets_sold_kes": f.TicketsSoldKes, "tickets_refunded": f.TicketsRefunded,
				"tickets_refunded_kes": f.TicketsRefundedKes, "top_ups": f.TopUps, "top_ups_kes": f.TopUpsKes, "withdrawals": f.Withdrawals,
				"withdrawals_kes": f.WithdrawalsKes, "prizes_paid": f.PrizesPaid, "prizes_paid_kes": f.PrizesPaidKes, "new_players": f.NewPlayers,
				"self_exclusions": f.SelfExclusions, "time_outs": f.TimeOuts, "complaints_lodged": f.ComplaintsLodged,
				"complaints_answered": f.ComplaintsAnswered,
			}}
		case KindAuditAnchor:
			c, err := q.DayChainCheck(ctx, store.DayChainCheckParams{Since: day, Until: next})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // no clean check that day: nothing to anchor (a broken chain is an incident, not a report)
			} else if err != nil {
				return added, err
			}
			payload = map[string]any{"day": subject, "checked_at": c.RanAt, "check": json.RawMessage(c.Report)}
		}
		ok, err := put(ctx, q, kind, subject, payload, now)
		if err != nil {
			return added, err
		}
		if ok {
			added++
		}
	}
	return added, nil
}

// Send hands the waiting reports to the reporter, if there is one; a report it refuses stays waiting, with the error.
func (s *Service) Send(ctx context.Context) (int, error) {
	if s.reporter == nil {
		return 0, nil
	}
	q := store.New(s.pool)
	waiting, err := q.WaitingReports(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range waiting {
		receipt, err := s.reporter.Submit(ctx, of(r))
		if err != nil {
			slog.WarnContext(ctx, "regulator report not accepted; trying again later", "report", r.ID, "kind", r.Kind, "reporter", s.reporter.Name(), "err", err)
			msg := err.Error()
			if len(msg) > 1000 {
				msg = msg[:1000]
			}
			if err := q.RecordAttempt(ctx, store.RecordAttemptParams{LastError: msg, ID: r.ID}); err != nil {
				return sent, err
			}
			continue
		}
		if err := s.markSubmitted(ctx, r.ID, receipt, "adapter:"+s.reporter.Name(), audit.Event{ActorType: audit.System}); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// Reports lists the reports waiting (submitted false) or submitted, newest first.
func (s *Service) Reports(ctx context.Context, submitted bool) ([]Report, error) {
	rows, err := store.New(s.pool).ListReports(ctx, submitted)
	if err != nil {
		return nil, err
	}
	out := make([]Report, 0, len(rows))
	for _, r := range rows {
		out = append(out, of(r))
	}
	return out, nil
}

// Get is one report.
func (s *Service) Get(ctx context.Context, id string) (Report, error) {
	r, err := store.New(s.pool).GetReport(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return Report{}, ErrNotFound
	} else if err != nil {
		return Report{}, err
	}
	return of(r), nil
}

// RecordManualSubmission records that a staff member submitted a report by hand, with the regulator's reference.
func (s *Service) RecordManualSubmission(ctx context.Context, id, reference, operator string) (Report, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" || len(reference) > 200 {
		return Report{}, ErrInvalid
	}
	if _, err := s.Get(ctx, id); err != nil {
		return Report{}, err
	}
	if err := s.markSubmitted(ctx, id, reference, operator, audit.Event{ActorType: audit.Staff, ActorID: operator}); err != nil {
		return Report{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) markSubmitted(ctx context.Context, id, receipt, by string, actor audit.Event) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := store.New(tx).MarkSubmitted(ctx, store.MarkSubmittedParams{At: &now, By: &by, Receipt: receipt, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrSubmitted
		}
		actor.Action, actor.EntityType, actor.EntityID = "regulator.report_submitted", "regulator_report", id
		actor.Details = map[string]any{"receipt": receipt, "by": by}
		return s.audit.Record(ctx, tx, actor)
	})
}

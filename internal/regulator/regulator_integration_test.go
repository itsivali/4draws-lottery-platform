//go:build integration

package regulator_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator"
)

const op = "staff:0192f000-0000-7000-8000-000000000001"

// nairobi is a moment on a Nairobi calendar day.
func nairobi(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, clock.Nairobi) }

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

type fakeReporter struct {
	got  []regulator.Report
	fail bool
}

func (f *fakeReporter) Name() string { return "fake" }
func (f *fakeReporter) Submit(_ context.Context, r regulator.Report) (string, error) {
	if f.fail {
		return "", errors.New("the authority's gateway is down")
	}
	f.got = append(f.got, r)
	return "GRA-" + r.Subject, nil
}

func TestCollect_DailyReturnsAnchorsAndReferralsOncePerDayAndManualSubmission(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	clk := clock.NewManual(nairobi(9, 8)) // 9 December, 08:00 Nairobi: the 6th, 7th and 8th are finished days
	svc := regulator.NewService(pool, clk, audit.NewWriter(), nil)

	var user string
	if err := pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, created_at) VALUES ('254700000201', $1) RETURNING id::text`, nairobi(7, 10)).Scan(&user); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO rg.restrictions (user_id, kind, starts_at, ends_at) VALUES ($1, 'timeout', $2, $3)`, user, nairobi(7, 11), nairobi(8, 11))
	exec(t, pool, `INSERT INTO complaints.complaints (reference, user_id, channel, category, subject, description, status, acknowledge_by, answer_by,
		acknowledged_at, resolved_at, outcome, created_by, created_at, updated_at)
		VALUES ('C-2026-00009', $1::uuid, 'app', 'prize', 's', 'd', 'escalated', $2, $2, $2, $3, 'Referred to the GRA, letter 12', $1::text, $2, $3)`, user, nairobi(7, 12), nairobi(8, 9))
	exec(t, pool, `INSERT INTO audit.audit_chain_checks (ran_at, ok, report) VALUES ($1, true, '{"ok":true,"head":"ab","links":3}'),
		($2, false, '{"ok":false}')`, nairobi(7, 3), nairobi(8, 3))

	n, err := svc.Collect(ctx)
	// three daily returns (6th, 7th, 8th), one anchor (the 7th: the 8th's check failed), one referral
	if err != nil || n != 5 {
		t.Fatalf("collected %d: %v", n, err)
	}
	if n, _ := svc.Collect(ctx); n != 0 {
		t.Fatalf("collected again: %d", n)
	}
	waiting, err := svc.Reports(ctx, false)
	if err != nil || len(waiting) != 5 {
		t.Fatalf("waiting %d %v", len(waiting), err)
	}
	by := map[string]regulator.Report{}
	for _, r := range waiting {
		by[r.Kind+" "+r.Subject] = r
	}
	var ret struct {
		Figures map[string]int64 `json:"figures"`
	}
	if err := json.Unmarshal(by["daily_return 2026-12-07"].Payload, &ret); err != nil || ret.Figures["new_players"] != 1 || ret.Figures["time_outs"] != 1 ||
		ret.Figures["complaints_lodged"] != 1 || len(by["daily_return 2026-12-07"].SHA256) != 64 {
		t.Fatalf("return for the 7th %s %v", by["daily_return 2026-12-07"].Payload, err)
	}
	if _, ok := by["audit_anchor 2026-12-07"]; !ok {
		t.Fatalf("no anchor for the 7th: %v", by)
	}
	if _, ok := by["audit_anchor 2026-12-08"]; ok {
		t.Fatal("a failed check was anchored")
	}
	if _, ok := by["daily_return 2026-12-09"]; ok {
		t.Fatal("today, unfinished, was reported")
	}

	// the next day adds one return; contents never change
	clk.Set(nairobi(10, 8))
	if n, _ := svc.Collect(ctx); n != 1 {
		t.Fatalf("the next day: %d", n)
	}
	r := by["daily_return 2026-12-07"]
	if _, err := pool.Exec(ctx, `UPDATE regulator.outbox SET payload = '{}' WHERE id = $1`, r.ID); err == nil {
		t.Fatal("a report's contents changed")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM regulator.outbox WHERE id = $1`, r.ID); err == nil {
		t.Fatal("a report was deleted")
	}

	// no reporter: nothing is sent; staff record a manual submission once
	if n, err := svc.Send(ctx); n != 0 || err != nil {
		t.Fatalf("sent without a reporter: %d %v", n, err)
	}
	if _, err := svc.RecordManualSubmission(ctx, r.ID, " ", op); !errors.Is(err, regulator.ErrInvalid) {
		t.Fatalf("without a reference: %v", err)
	}
	got, err := svc.RecordManualSubmission(ctx, r.ID, "GRA/RET/2026/1207", op)
	if err != nil || got.SubmittedAt == nil || *got.SubmittedBy != op || got.Receipt != "GRA/RET/2026/1207" {
		t.Fatalf("manual %+v %v", got, err)
	}
	if _, err := svc.RecordManualSubmission(ctx, r.ID, "again", op); !errors.Is(err, regulator.ErrSubmitted) {
		t.Fatalf("submitted twice: %v", err)
	}
	if _, err := svc.Get(ctx, "nope"); !errors.Is(err, regulator.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	// with a reporter: a refusal leaves it waiting with the error; then everything waiting goes
	rep := &fakeReporter{fail: true}
	with := regulator.NewService(pool, clk, audit.NewWriter(), rep)
	if n, err := with.Send(ctx); n != 0 || err != nil {
		t.Fatalf("a refusing gateway: %d %v", n, err)
	}
	after, _ := with.Get(ctx, by["audit_anchor 2026-12-07"].ID)
	if after.Attempts != 1 || after.LastError == "" {
		t.Fatalf("attempt not recorded %+v", after)
	}
	rep.fail = false
	if n, err := with.Send(ctx); n != 5 || err != nil || len(rep.got) != 5 {
		t.Fatalf("sent %d %v", n, err)
	}
	if left, _ := with.Reports(ctx, false); len(left) != 0 {
		t.Fatalf("still waiting: %d", len(left))
	}
	done, _ := with.Get(ctx, by["complaint_referral "+waitingID(waiting, "complaint_referral")].ID)
	if done.SubmittedBy == nil || *done.SubmittedBy != "adapter:fake" {
		t.Fatalf("sent by %+v", done.SubmittedBy)
	}
}

func waitingID(rs []regulator.Report, kind string) string {
	for _, r := range rs {
		if r.Kind == kind {
			return r.Subject
		}
	}
	return ""
}

func TestReport_TheFileIsExactlyWhatItsSHA256Covers(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	svc := regulator.NewService(pool, clock.NewManual(nairobi(8, 8)), audit.NewWriter(), nil)
	if _, err := svc.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	reports, err := svc.Reports(ctx, false)
	if err != nil || len(reports) == 0 {
		t.Fatalf("%d %v", len(reports), err)
	}
	for _, r := range reports {
		sum := sha256.Sum256(r.Payload)
		if hex.EncodeToString(sum[:]) != r.SHA256 {
			t.Fatalf("%s %s: the stored payload does not match its SHA-256", r.Kind, r.Subject)
		}
	}
}

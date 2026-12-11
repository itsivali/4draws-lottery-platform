//go:build integration

package tickets

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

type openGates struct{}

func (openGates) AssertCanPlay(context.Context, pgx.Tx, string) error       { return nil }
func (openGates) AssertNotRestricted(context.Context, pgx.Tx, string) error { return nil }

// a service on a fresh database with one player holding KES 500
func numbersSetup(t *testing.T) (*Service, string) {
	t.Helper()
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	ls := ledger.NewStore()
	ws := wallet.NewService(ls)
	svc := NewService(pool, clock.NewManual(time.Date(2030, 1, 8, 9, 0, 0, 0, time.UTC)), openGates{}, openGates{}, ws, ls, audit.NewWriter(),
		wallet.ErrInsufficientFunds)
	var user string
	if err := pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash, msisdn_verified_at)
		VALUES ('254799000001', 'verified', 'n1', 'x', now()) RETURNING id::text`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	p, err := ledger.Deposit("00000000-0000-7000-8000-000000000001", user, 500, ledger.TaxRule{Rate: ledger.RateFromE5(0), Rounding: ledger.HalfUp}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { _, err := ws.Apply(ctx, tx, p); return err }); err != nil {
		t.Fatal(err)
	}
	return svc, user
}

// scripted serves the given numbers in turn, then fails.
func scripted(numbers ...string) func(time.Time) (string, error) {
	i := 0
	return func(time.Time) (string, error) {
		if i == len(numbers) {
			return "", errors.New("no more scripted numbers")
		}
		i++
		return numbers[i-1], nil
	}
}

func TestIssue_ACollidingNumberIsDrawnAgainAndNeverReused(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	svc.numbers = scripted("AAAA-AAAA-AAAA", "AAAA-AAAA-AAAA", "BBBB-BBBB-BBBB")
	p, err := svc.Buy(ctx, user, 2, "two")
	if err != nil || p.Tickets[0].Number != "AAAA-AAAA-AAAA" || p.Tickets[1].Number != "BBBB-BBBB-BBBB" {
		t.Fatalf("the second ticket should skip the taken number: %+v %v", p, err)
	}

	// every draw collides: the purchase gives up, and nothing is charged or left behind
	taken := make([]string, MaxNumberAttempts)
	for i := range taken {
		taken[i] = "AAAA-AAAA-AAAA"
	}
	svc.numbers = scripted(taken...)
	if _, err := svc.Buy(ctx, user, 1, "unlucky"); !errors.Is(err, ErrNumberSpace) {
		t.Fatalf("all %d draws taken: %v", MaxNumberAttempts, err)
	}
	// the secure generator itself failing stops the purchase too
	svc.numbers = func(time.Time) (string, error) { return "", fmt.Errorf("entropy: %w", context.DeadlineExceeded) }
	if _, err := svc.Buy(ctx, user, 1, "no-entropy"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a failing generator: %v", err)
	}
	var balance int64
	if err := svc.pool.QueryRow(ctx, `SELECT balance_kes FROM wallet.wallets WHERE user_id = $1`, user).Scan(&balance); err != nil || balance != 400 {
		t.Fatalf("balance %d %v", balance, err)
	}

	// the daily reconciliation job runs the reconciliation
	svc.numbers = NewNumberAt
	if err := (&reconcileWorker{svc: svc}).Work(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var runs int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM tickets.reconciliation_runs WHERE ok`).Scan(&runs); err != nil || runs != 1 {
		t.Fatalf("%d clean reconciliation runs %v", runs, err)
	}
}

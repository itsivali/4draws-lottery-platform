// Package testcredit lets an admin credit a player's wallet with test money while the platform runs in sandbox mode
// (ADR 0052), so tickets can be bought and drawn when Safaricom's sandbox delivers no prompts. It is refused in any
// other mode, and the database refuses it once the platform has ever operated live.
package testcredit

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

// MaxKES is the most one test credit may be.
const MaxKES = 100_000

// Errors.
var (
	ErrNotSandbox = errors.New("testcredit: test credits are only for sandbox mode")
	ErrInvalid    = errors.New("testcredit: give an amount from KES 1 to KES 100,000 and a reason")
	ErrNoPlayer   = errors.New("testcredit: no such player")
)

// Wallet posts to the player's wallet (wallet.Service).
type Wallet interface {
	Apply(ctx context.Context, tx pgx.Tx, p ledger.Posting) (int64, error)
}

// Service credits test money.
type Service struct {
	pool   *pgxpool.Pool
	gate   *compliance.Gate
	wallet Wallet
	audit  *audit.Writer
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, gate *compliance.Gate, w Wallet, aw *audit.Writer) *Service {
	return &Service{pool: pool, gate: gate, wallet: w, audit: aw}
}

// Allowed reports whether test credits can be made now: the platform runs in sandbox mode, as configured.
func (s *Service) Allowed(ctx context.Context) (bool, error) {
	st, err := s.gate.Status(ctx, s.pool)
	if err != nil {
		return false, err
	}
	return st.Mode == compliance.Sandbox && st.Configured == compliance.Sandbox, nil
}

// Credit credits the player's wallet with amount KES of test money, with a reason, and returns the new balance.
func (s *Service) Credit(ctx context.Context, userID string, amount int64, reason, operator string) (int64, error) {
	reason = strings.TrimSpace(reason)
	if amount < 1 || amount > MaxKES || reason == "" || len(reason) > 500 || !strings.HasPrefix(operator, "staff:") {
		return 0, ErrInvalid
	}
	var balance int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st, err := s.gate.Status(ctx, tx)
		if err != nil {
			return err
		}
		if st.Mode != compliance.Sandbox || st.Configured != compliance.Sandbox {
			return ErrNotSandbox
		}
		var exists bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM identity.users WHERE id::text = $1)`, userID).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNoPlayer
		}
		var id string
		if err := tx.QueryRow(ctx, `SELECT platform.uuid_v7()::text`).Scan(&id); err != nil {
			return err
		}
		post, err := ledger.SandboxTestCredit(id, userID, amount, reason)
		if err != nil {
			return err
		}
		if balance, err = s.wallet.Apply(ctx, tx, post); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23514" && strings.Contains(pe.Message, "operated live") {
				return ErrNotSandbox
			}
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "wallet.test_credit", EntityType: "user",
			EntityID: userID, Details: map[string]any{"user_id": userID, "amount_kes": amount, "reason": reason, "credit": id}})
	})
	return balance, err
}

// Errors of a sandbox phone confirmation.
var (
	ErrPhoneReason    = errors.New("testcredit: a reason is required")
	ErrPhoneConfirmed = errors.New("testcredit: the player's phone is already confirmed")
	ErrPhoneTaken     = errors.New("testcredit: another account has confirmed this number")
)

// ConfirmPhone confirms a test account's phone number in sandbox mode, in place of the credited M-Pesa top-up that
// proves it in real use (Safaricom's sandbox delivers no prompts). Like a test credit it needs sandbox mode, as
// configured and in effect; the database refuses it once the platform has ever operated live. Each confirmation is
// kept in identity.sandbox_phone_confirmations (the accounts to reset before going live) and audited as
// identity.phone_confirmed_sandbox.
func (s *Service) ConfirmPhone(ctx context.Context, userID, reason, operator string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len([]rune(reason)) > 500 || !strings.HasPrefix(operator, "staff:") {
		return ErrPhoneReason
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st, err := s.gate.Status(ctx, tx)
		if err != nil {
			return err
		}
		if st.Mode != compliance.Sandbox || st.Configured != compliance.Sandbox {
			return ErrNotSandbox
		}
		var msisdn string
		var confirmed bool
		err = tx.QueryRow(ctx, `SELECT msisdn, msisdn_verified_at IS NOT NULL FROM identity.users WHERE id::text = $1 FOR UPDATE`, userID).Scan(&msisdn, &confirmed)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoPlayer
		} else if err != nil {
			return err
		}
		if confirmed {
			return ErrPhoneConfirmed
		}
		var pe *pgconn.PgError
		if _, err := tx.Exec(ctx, `INSERT INTO identity.sandbox_phone_confirmations (user_id, msisdn, reason, confirmed_by, confirmed_at)
			VALUES ($1, $2, $3, $4, now())`, userID, msisdn, reason, operator); err != nil {
			if errors.As(err, &pe) && pe.Code == "23514" && strings.Contains(pe.Message, "operated live") {
				return ErrNotSandbox
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE identity.users SET msisdn_verified_at = now(), updated_at = now() WHERE id = $1 AND msisdn_verified_at IS NULL`, userID); err != nil {
			if errors.As(err, &pe) && pe.Code == "23505" {
				return ErrPhoneTaken
			}
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "identity.phone_confirmed_sandbox",
			EntityType: "user", EntityID: userID, Details: map[string]any{"msisdn": msisdn, "reason": reason}})
	})
}

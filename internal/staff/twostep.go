package staff

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/totp"
	"github.com/itsivali/4draws-lottery-platform/internal/staff/store"
)

// TwoStep is where a session stands with its second step (ADR 0047).
type TwoStep string

// Two-step states.
const (
	TwoStepDone  TwoStep = "done"  // the session passed its second step, or two-step sign-in is off
	TwoStepEnrol TwoStep = "enrol" // the member has no authenticator yet: the session may only set one up
	TwoStepCode  TwoStep = "code"  // the member has one: the session waits for a code from it
)

// TwoStepPending reports whether the session still waits for its second step.
func (m Member) TwoStepPending() bool { return m.TwoStep == TwoStepEnrol || m.TwoStep == TwoStepCode }

// TwoStepIssuer labels the entry in the member's authenticator app.
const TwoStepIssuer = "4draws back office"

// Two-step errors.
var (
	ErrTwoStepCode      = errors.New("staff: that code is wrong or was already used")
	ErrTwoStepEnrolled  = errors.New("staff: two-step sign-in is already set up; an admin can reset it")
	ErrTwoStepNotSetUp  = errors.New("staff: start setting up two-step sign-in first")
	ErrTwoStepCompleted = errors.New("staff: this session has already passed its second step")
)

// Sealer encrypts the members' authenticator secrets at rest (crypto.Keyring).
type Sealer interface {
	Encrypt(plaintext, aad []byte) ([]byte, error)
	Decrypt(blob, aad []byte) ([]byte, error)
}

// WithTwoStep makes every staff session pass a second step, a code from an authenticator app, before it can do
// anything (ADR 0047). Without it two-step sign-in is off and every session counts as done.
func (s *Service) WithTwoStep(keys Sealer) *Service {
	s.keys = keys
	return s
}

func secretAAD(memberID string) []byte { return []byte("staff-totp:" + memberID) }

func (s *Service) twoStep(enrolled, done bool) TwoStep {
	switch {
	case s.keys == nil || done:
		return TwoStepDone
	case enrolled:
		return TwoStepCode
	}
	return TwoStepEnrol
}

// Enrolment is a new authenticator secret for the member to add to their app: typed in, or read from URI's QR code.
type Enrolment struct {
	Secret string
	URI    string
}

// StartTwoStep gives a member without an authenticator a new secret. Starting again replaces one not yet confirmed.
func (s *Service) StartTwoStep(ctx context.Context, m Member) (Enrolment, error) {
	if s.keys == nil {
		return Enrolment{}, ErrUnavailable
	}
	secret, err := totp.NewSecret()
	if err != nil {
		return Enrolment{}, err
	}
	sealed, err := s.keys.Encrypt(secret, secretAAD(m.ID))
	if err != nil {
		return Enrolment{}, err
	}
	err = s.tx(ctx, func(tx pgx.Tx, q *store.Queries, now time.Time) error {
		row, err := q.LockMemberTOTP(ctx, m.ID)
		if err != nil {
			return err
		}
		if row.TotpEnrolledAt != nil {
			return ErrTwoStepEnrolled
		}
		if err := q.SetTOTPSecret(ctx, store.SetTOTPSecretParams{Secret: sealed, At: now, ID: m.ID}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: m.Operator(), Action: "staff.two_step.started",
			EntityType: "staff_member", EntityID: m.ID})
	})
	if err != nil {
		return Enrolment{}, err
	}
	return Enrolment{Secret: totp.Encode(secret), URI: totp.URI(secret, TwoStepIssuer, m.Email)}, nil
}

// CompleteTwoStep takes a code from the member's authenticator for the session of token. The first code confirms a
// new authenticator. A code works once, and only within a step of now.
func (s *Service) CompleteTwoStep(ctx context.Context, m Member, token, code string) error {
	if s.keys == nil {
		return ErrUnavailable
	}
	if !m.TwoStepPending() {
		return ErrTwoStepCompleted
	}
	return s.tx(ctx, func(tx pgx.Tx, q *store.Queries, now time.Time) error {
		row, err := q.LockMemberTOTP(ctx, m.ID)
		if err != nil {
			return err
		}
		if row.TotpSecret == nil {
			return ErrTwoStepNotSetUp
		}
		secret, err := s.keys.Decrypt(row.TotpSecret, secretAAD(m.ID))
		if err != nil {
			return err
		}
		step, ok := totp.Verify(secret, code, now, row.TotpLastStep)
		if !ok {
			return ErrTwoStepCode
		}
		if err := q.UseTOTPStep(ctx, store.UseTOTPStepParams{Step: step, At: now, ID: m.ID}); err != nil {
			return err
		}
		h := sha256.Sum256([]byte(token)) // a random session token, stored as its hash like every session's
		if n, err := q.CompleteSession(ctx, store.CompleteSessionParams{At: &now, TokenHash: h[:]}); err != nil {
			return err
		} else if n == 0 {
			return ErrUnauthenticated
		}
		action := "staff.two_step.passed"
		if row.TotpEnrolledAt == nil {
			action = "staff.two_step.enrolled"
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: m.Operator(), Action: action,
			EntityType: "staff_member", EntityID: m.ID})
	})
}

// ResetTwoStep is an admin clearing another member's authenticator, for a lost phone: every session of the member
// ends and they set up a new one at their next sign-in.
func (s *Service) ResetTwoStep(ctx context.Context, by Member, id, reason string) (Record, error) {
	if id == by.ID {
		return Record{}, ErrSelf
	}
	err := s.tx(ctx, func(tx pgx.Tx, q *store.Queries, now time.Time) error {
		_, err := q.LockMemberTOTP(ctx, id)
		var pe *pgconn.PgError
		if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.ClearTOTP(ctx, store.ClearTOTPParams{At: now, ID: id}); err != nil {
			return err
		}
		if err := q.RevokeMemberSessions(ctx, store.RevokeMemberSessionsParams{At: &now, MemberID: id}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: by.Operator(), Action: "staff.two_step.reset",
			EntityType: "staff_member", EntityID: id, Details: map[string]any{"reason": reason}})
	})
	if err != nil {
		return Record{}, err
	}
	return s.record(ctx, id)
}

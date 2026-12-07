//go:build integration

package staff_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/totp"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestTwoStep_OffEverySessionIsDoneAndNothingCanBeSetUp(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	m := e.admin(t)
	if m.TwoStep != staff.TwoStepDone || m.TwoStepPending() {
		t.Fatalf("without WithTwoStep: %q", m.TwoStep)
	}
	if _, err := e.svc.StartTwoStep(ctx, m); !errors.Is(err, staff.ErrUnavailable) {
		t.Fatalf("start: %v", err)
	}
	if err := e.svc.CompleteTwoStep(ctx, m, "stf_x", "123456"); !errors.Is(err, staff.ErrUnavailable) {
		t.Fatalf("complete: %v", err)
	}
}

func TestTwoStep_TheEmergencyPasswordClearsItAndAWrongKeyCannotReadTheSecret(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	kr, _ := crypto.NewKeyring(1, map[byte][]byte{1: []byte("0123456789abcdef0123456789abcdef")})
	e.svc.WithTwoStep(kr)
	e.admin(t)
	s, err := e.svc.SignIn(ctx, "google", "owner", "n")
	if err != nil || s.Member.TwoStep != staff.TwoStepEnrol {
		t.Fatalf("sign-in %q %v", s.Member.TwoStep, err)
	}
	en, err := e.svc.StartTwoStep(ctx, s.Member)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := totp.Decode(en.Secret)
	if err := e.svc.CompleteTwoStep(ctx, s.Member, s.Token, totp.Code(secret, totp.Step(start))); err != nil {
		t.Fatal(err)
	}
	if m, err := e.svc.Authenticate(ctx, s.Token); err != nil || m.TwoStep != staff.TwoStepDone {
		t.Fatalf("after the code %q %v", m.TwoStep, err)
	}

	// a deployment whose keys changed cannot read the secret: the code is refused, never accepted blindly
	other, _ := crypto.NewKeyring(2, map[byte][]byte{2: []byte("fedcba9876543210fedcba9876543210")})
	wrong := staff.NewService(e.pool, e.clk, e.ids, nil, []byte("test-pepper")).WithTwoStep(other)
	s2, err := e.svc.SignIn(ctx, "google", "owner", "n")
	if err != nil {
		t.Fatal(err)
	}
	if err := wrong.CompleteTwoStep(ctx, s2.Member, s2.Token, totp.Code(secret, totp.Step(start)+1)); err == nil {
		t.Fatal("a secret sealed with other keys was read")
	}

	// lotteryctl's emergency password: the owner sets up a new authenticator at the next sign-in
	if _, err := e.svc.EmergencyPassword(ctx, "owner@example.com", "a long temporary phrase", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Authenticate(ctx, s2.Token); err == nil {
		t.Fatal("a session survived the emergency password")
	}
	s3, err := e.svc.SignIn(ctx, "google", "owner", "n")
	if err != nil || s3.Member.TwoStep != staff.TwoStepEnrol {
		t.Fatalf("after the emergency %q %v", s3.Member.TwoStep, err)
	}
	var since *time.Time
	if err := e.pool.QueryRow(ctx, `SELECT totp_enrolled_at FROM staff.members WHERE email = 'owner@example.com'`).Scan(&since); err != nil || since != nil {
		t.Fatalf("still enrolled: %v %v", since, err)
	}
	if _, err := e.svc.ResetTwoStep(ctx, s3.Member, "not-a-uuid", "x"); !errors.Is(err, staff.ErrNotFound) {
		t.Fatalf("an unknown member: %v", err)
	}
}

//go:build integration

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/api"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/totp"
)

// setupTwoStep is setupStaff with two-step sign-in on, as internal/app wires it (ADR 0047).
func setupTwoStep(t *testing.T) *env {
	t.Helper()
	kr, err := crypto.NewKeyring(1, map[byte][]byte{1: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	e := setupWith(t, func(d *api.Deps) {
		d.StaffServices.Members.WithTwoStep(kr)
		d.Staff = d.StaffServices.Members
	})
	if err := e.deps.StaffServices.Members.Bootstrap(context.Background(), "owner@example.com", ""); err != nil {
		t.Fatal(err)
	}
	return e
}

// code is the authenticator's code at the test clock, steps ahead.
func (e *env) code(t *testing.T, secret []byte, ahead int64) string {
	t.Helper()
	now, _ := e.clk.Now(context.Background(), nil)
	return totp.Code(secret, totp.Step(now)+ahead)
}

// enrol sets up two-step sign-in for the session tok and returns the secret.
func (e *env) enrol(t *testing.T, tok string) []byte {
	t.Helper()
	r := e.do(t, http.MethodPost, "/v1/staff/two-step", tok, nil)
	if r.Code != http.StatusOK || !strings.HasPrefix(r.Body["qr_svg"].(string), "<svg") || !strings.HasPrefix(r.Body["uri"].(string), "otpauth://totp/") {
		t.Fatalf("start: %d %.300s", r.Code, r.Raw)
	}
	secret, err := totp.Decode(r.Body["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestStaffTwoStep_EverySessionSetsUpOrGivesACodeBeforeAnythingElse(t *testing.T) {
	e := setupTwoStep(t)
	in := e.staffSignIn(t, "google", "owner")
	tok := in.Body["token"].(string)
	if in.Code != http.StatusCreated || in.Body["member"].(map[string]any)["two_step"] != "enrol" {
		t.Fatalf("sign-in: %d %s", in.Code, in.Raw)
	}
	// before the second step only /me, sign-out, the password and two-step itself are open
	if r := e.do(t, http.MethodGet, "/v1/staff/members", tok, nil); r.Code != http.StatusForbidden || !hasType(r, "two-step-required") {
		t.Fatalf("before setting up: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/me", tok, nil); r.Code != http.StatusOK || r.Body["two_step"] != "enrol" {
		t.Fatalf("me: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", tok, map[string]any{"code": "123456"}); r.Code != http.StatusConflict || !hasType(r, "two-step-not-started") {
		t.Fatalf("a code before starting: %d %s", r.Code, r.Raw)
	}
	first := e.enrol(t, tok)
	secret := e.enrol(t, tok) // starting again replaces a secret not yet confirmed
	if string(first) == string(secret) {
		t.Fatal("the second start kept the first secret")
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", tok, map[string]any{"code": e.code(t, first, 0)}); r.Code != http.StatusBadRequest || !hasType(r, "wrong-code") {
		t.Fatalf("the replaced secret's code: %d %s", r.Code, r.Raw)
	}
	ok := e.do(t, http.MethodPost, "/v1/staff/two-step/code", tok, map[string]any{"code": e.code(t, secret, 0)})
	if ok.Code != http.StatusOK || ok.Body["two_step"] != "done" {
		t.Fatalf("confirm: %d %s", ok.Code, ok.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/members", tok, nil); r.Code != http.StatusOK {
		t.Fatalf("after the second step: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step", tok, nil); r.Code != http.StatusConflict || !hasType(r, "two-step-set-up") {
		t.Fatalf("setting up again: %d %s", r.Code, r.Raw)
	}

	// the next sign-in asks for a code; the one used before does not work again
	next := e.staffSignIn(t, "google", "owner").Body["token"].(string)
	if r := e.do(t, http.MethodGet, "/v1/staff/me", next, nil); r.Body["two_step"] != "code" {
		t.Fatalf("second sign-in: %s", r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", next, map[string]any{"code": e.code(t, secret, 0)}); r.Code != http.StatusBadRequest || !hasType(r, "wrong-code") {
		t.Fatalf("a used code: %d %s", r.Code, r.Raw)
	}
	e.clk.Advance(30 * time.Second)
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", next, map[string]any{"code": e.code(t, secret, 0)}); r.Code != http.StatusOK {
		t.Fatalf("the next code: %d %s", r.Code, r.Raw)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit.audit_log WHERE action IN ('staff.two_step.started', 'staff.two_step.enrolled', 'staff.two_step.passed')`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("audited %d: %v", n, err)
	}
	// read as the database owner (the players' role cannot see staff tables), then roll the role change back
	tx, err := e.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var stored []byte
	if _, err := tx.Exec(context.Background(), `RESET ROLE`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(context.Background(), `SELECT totp_secret FROM staff.members WHERE email = 'owner@example.com'`).Scan(&stored); err != nil ||
		len(stored) < 40 || strings.Contains(string(stored), string(secret)) || strings.Contains(string(stored), totp.Encode(secret)) {
		t.Fatalf("the secret is not encrypted at rest: %v", err)
	}
}

func TestStaffTwoStep_FiveCodesAMinuteThenTheMemberWaits(t *testing.T) {
	e := setupTwoStep(t)
	tok := e.staffSignIn(t, "google", "owner").Body["token"].(string)
	secret := e.enrol(t, tok)
	for i := range 5 {
		if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", tok, map[string]any{"code": "000000"}); r.Code != http.StatusBadRequest {
			t.Fatalf("try %d: %d %s", i+1, r.Code, r.Raw)
		}
	}
	// even the right code waits: guessing would otherwise go on
	if r := e.do(t, http.MethodPost, "/v1/staff/two-step/code", tok, map[string]any{"code": e.code(t, secret, 0)}); r.Code != http.StatusTooManyRequests {
		t.Fatalf("the sixth: %d %s", r.Code, r.Raw)
	}
}

func TestStaffTwoStep_AnAdminResetsAnotherMembersAuthenticator(t *testing.T) {
	e := setupTwoStep(t)
	owner := e.staffSignIn(t, "google", "owner").Body["token"].(string)
	e.do(t, http.MethodPost, "/v1/staff/two-step/code", owner, map[string]any{"code": e.code(t, e.enrol(t, owner), 0)})
	inv := e.do(t, http.MethodPost, "/v1/staff/members", owner, map[string]any{"email": "amina@example.com", "name": "Amina", "roles": []string{"admin"}})
	id := inv.Body["id"].(string)
	amina := e.staffSignIn(t, "apple", "amina").Body["token"].(string)
	e.clk.Advance(30 * time.Second)
	e.do(t, http.MethodPost, "/v1/staff/two-step/code", amina, map[string]any{"code": e.code(t, e.enrol(t, amina), 0)})

	list := e.do(t, http.MethodGet, "/v1/staff/members", owner, nil)
	for _, m := range list.Body["members"].([]any) {
		if mm := m.(map[string]any); mm["two_step_since"] == nil {
			t.Fatalf("a member without two-step: %s", list.Raw)
		}
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/members/"+id+"/two-step/reset", owner, map[string]any{"reason": ""}); r.Code != http.StatusBadRequest {
		t.Fatalf("without a reason: %d %s", r.Code, r.Raw)
	}
	r := e.do(t, http.MethodPost, "/v1/staff/members/"+id+"/two-step/reset", owner, map[string]any{"reason": "lost her phone"})
	if r.Code != http.StatusOK || r.Body["two_step_since"] != nil {
		t.Fatalf("reset: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/me", amina, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("her session survived the reset: %d", r.Code)
	}
	if r := e.staffSignIn(t, "apple", "amina"); r.Body["member"].(map[string]any)["two_step"] != "enrol" {
		t.Fatalf("after the reset she sets up again: %s", r.Raw)
	}
	// nobody resets their own
	ownerID := e.do(t, http.MethodGet, "/v1/staff/me", owner, nil).Body["id"].(string)
	if r := e.do(t, http.MethodPost, "/v1/staff/members/"+ownerID+"/two-step/reset", owner, map[string]any{"reason": "mine"}); r.Code != http.StatusConflict || !hasType(r, "self") {
		t.Fatalf("own reset: %d %s", r.Code, r.Raw)
	}
	var reason string
	if err := e.pool.QueryRow(context.Background(), `SELECT details->>'reason' FROM audit.audit_log WHERE action = 'staff.two_step.reset'`).Scan(&reason); err != nil || reason != "lost her phone" {
		t.Fatalf("audit %q %v", reason, err)
	}
}

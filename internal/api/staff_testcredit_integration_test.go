//go:build integration

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestTestCredit_AnAdminCreditsTestMoneyInSandboxAndThePlayerBuysTickets(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.verified(t, s) // an identity and a confirmed number, but no money: what the test credit is for
	e.exec(t, `UPDATE identity.users SET msisdn_verified_at = now() WHERE msisdn = $1`, s.msisdn)
	user := e.userID(t, s)
	admin, member := e.member(staff.Admin), e.member(staff.Staff)
	if r := e.do(t, http.MethodGet, "/v1/staff/test-credit", admin, nil); r.Code != http.StatusOK || r.Body["allowed"] != true {
		t.Fatalf("allowed: %d %s", r.Code, r.Raw)
	}
	path := "/v1/staff/players/" + user + "/test-credit"
	if r := e.do(t, http.MethodPost, path, member, map[string]any{"amount_kes": 500, "reason": "testing"}); r.Code != http.StatusForbidden {
		t.Fatalf("staff crediting: %d", r.Code)
	}
	for _, bad := range []map[string]any{{"amount_kes": 0, "reason": "x"}, {"amount_kes": 100001, "reason": "x"}, {"amount_kes": 50, "reason": " "}} {
		if r := e.do(t, http.MethodPost, path, admin, bad); r.Code != http.StatusBadRequest {
			t.Fatalf("%v: %d %s", bad, r.Code, r.Raw)
		}
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/players/0192f000-0000-7000-8000-00000000dead/test-credit", admin, map[string]any{"amount_kes": 50, "reason": "x"}); r.Code != http.StatusNotFound {
		t.Fatalf("unknown player: %d %s", r.Code, r.Raw)
	}
	c := e.do(t, http.MethodPost, path, admin, map[string]any{"amount_kes": 500, "reason": "Daraja sandbox sends no prompts"})
	if c.Code != http.StatusOK || c.Body["balance_kes"] != float64(500) {
		t.Fatalf("credit: %d %s", c.Code, c.Raw)
	}
	// the player sees it as a test credit and buys with it
	st := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil)
	if st.Code != http.StatusOK || !strings.Contains(st.Raw, `"test_credit"`) {
		t.Fatalf("statement: %d %s", st.Code, st.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "tc-buy", map[string]any{"quantity": 2}); r.Code != http.StatusCreated {
		t.Fatalf("buy with test money: %d %s", r.Code, r.Raw)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit.audit_log WHERE action = 'wallet.test_credit'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audited %d: %v", n, err)
	}
	// once the platform has operated live, the database refuses any test credit
	e.exec(t, `INSERT INTO compliance.live_requests (id, licence_reference, approval_reference, evidence_sha256, evidence_location, reason, requested_by, created_at)
		VALUES ('0192f000-0000-7000-8000-0000000000aa', 'L', 'A', repeat('a', 64), 'x', 'r', 'staff:a', now())`)
	e.exec(t, `INSERT INTO compliance.live_approvals (request_id, approved_by, created_at) VALUES ('0192f000-0000-7000-8000-0000000000aa', 'staff:b', now())`)
	e.exec(t, `INSERT INTO compliance.mode_changes (mode, live_request_id, reason, changed_by, created_at) VALUES ('live', '0192f000-0000-7000-8000-0000000000aa', 'r', 'staff:b', now())`)
	if r := e.do(t, http.MethodPost, path, admin, map[string]any{"amount_kes": 50, "reason": "after live"}); r.Code != http.StatusConflict {
		t.Fatalf("after live: %d %s", r.Code, r.Raw)
	}
}

func TestSandboxPhone_AnAdminConfirmsATestPhoneSoTheAccountCanBuyWithTestMoney(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.verified(t, s) // an identity, but no top-up: the phone is not proved
	user := e.userID(t, s)
	admin, member := e.member(staff.Admin), e.member(staff.Staff)
	credit := "/v1/staff/players/" + user + "/test-credit"
	phone := "/v1/staff/players/" + user + "/sandbox-phone"
	if c := e.do(t, http.MethodPost, credit, admin, map[string]any{"amount_kes": 500, "reason": "rehearsal"}); c.Code != http.StatusOK {
		t.Fatalf("credit: %d %s", c.Code, c.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "sp-1", map[string]any{"quantity": 1}); r.Code != http.StatusForbidden || !hasType(r, "phone-not-verified") {
		t.Fatalf("buying before the phone is confirmed: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, phone, member, map[string]any{"reason": "x"}); r.Code != http.StatusForbidden {
		t.Fatalf("staff confirming: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, phone, admin, map[string]any{"reason": " "}); r.Code != http.StatusBadRequest {
		t.Fatalf("no reason: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/players/0192f000-0000-7000-8000-00000000dead/sandbox-phone", admin, map[string]any{"reason": "x"}); r.Code != http.StatusNotFound {
		t.Fatalf("unknown player: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, phone, admin, map[string]any{"reason": "Daraja sandbox sends no prompts"}); r.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, phone, admin, map[string]any{"reason": "again"}); r.Code != http.StatusConflict || !hasType(r, "already-confirmed") {
		t.Fatalf("twice: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "sp-2", map[string]any{"quantity": 1}); r.Code != http.StatusCreated {
		t.Fatalf("buying after: %d %s", r.Code, r.Raw)
	}
	var kept, audited int
	ctx := context.Background()
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM identity.sandbox_phone_confirmations WHERE user_id = $1`, user).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("kept %d: %v", kept, err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action = 'identity.phone_confirmed_sandbox'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audited %d: %v", audited, err)
	}
	// once the platform has operated live, the database refuses it
	other := e.signIn(t)
	e.verified(t, other)
	e.exec(t, `INSERT INTO compliance.live_requests (id, licence_reference, approval_reference, evidence_sha256, evidence_location, reason, requested_by, created_at)
		VALUES ('0192f000-0000-7000-8000-0000000000ab', 'L', 'A', repeat('a', 64), 'x', 'r', 'staff:a', now())`)
	e.exec(t, `INSERT INTO compliance.live_approvals (request_id, approved_by, created_at) VALUES ('0192f000-0000-7000-8000-0000000000ab', 'staff:b', now())`)
	e.exec(t, `INSERT INTO compliance.mode_changes (mode, live_request_id, reason, changed_by, created_at) VALUES ('live', '0192f000-0000-7000-8000-0000000000ab', 'r', 'staff:b', now())`)
	if r := e.do(t, http.MethodPost, "/v1/staff/players/"+e.userID(t, other)+"/sandbox-phone", admin, map[string]any{"reason": "after live"}); r.Code != http.StatusConflict {
		t.Fatalf("after live: %d %s", r.Code, r.Raw)
	}
	// and the database alone refuses it, whatever the service thinks of the mode
	if _, err := e.pool.Exec(ctx, `INSERT INTO identity.sandbox_phone_confirmations (user_id, msisdn, reason, confirmed_by, confirmed_at)
		VALUES ($1, '254700000000', 'direct', 'staff:x', now())`, e.userID(t, other)); err == nil || !strings.Contains(err.Error(), "operated live") {
		t.Fatalf("the database took a sandbox phone confirmation after live: %v", err)
	}
}

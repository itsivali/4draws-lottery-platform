//go:build integration

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestStaffAuditChain_AnAdminChecksTheChainAndSeesTheLastCheck(t *testing.T) {
	e := setup(t)
	admin, member := e.member(staff.Admin), e.member(staff.Staff)
	if r := e.do(t, http.MethodGet, "/v1/staff/activity/chain", admin, nil); r.Code != http.StatusOK || r.Body["last_check"] != nil {
		t.Fatalf("before any check: %d %s", r.Code, r.Raw)
	}
	e.signIn(t) // a player signs in: there is something in the audit log
	if r := e.do(t, http.MethodPost, "/v1/staff/activity/chain/verify", member, nil); r.Code != http.StatusForbidden {
		t.Fatalf("staff checking the chain: %d", r.Code)
	}
	v := e.do(t, http.MethodPost, "/v1/staff/activity/chain/verify", admin, nil)
	if v.Code != http.StatusOK || v.Body["ok"] != true || v.Body["links"].(float64) < 1 || len(v.Body["head"].(string)) != 64 {
		t.Fatalf("verify: %d %s", v.Code, v.Raw)
	}
	last := e.do(t, http.MethodGet, "/v1/staff/activity/chain", admin, nil)
	if lc, _ := last.Body["last_check"].(map[string]any); last.Code != http.StatusOK || lc["head"] != v.Body["head"] || lc["ok"] != true {
		t.Fatalf("last check: %d %s", last.Code, last.Raw)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit.audit_log WHERE action = 'audit.chain.verified'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the check was audited %d times: %v", n, err)
	}
}

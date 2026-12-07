//go:build integration

package api_test

import (
	"net/http"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestStaffRegister_StaffReadAdminsChangeWithAReason(t *testing.T) {
	e := setup(t)
	admin, member := e.member(staff.Admin), e.member(staff.Staff)
	list := e.do(t, http.MethodGet, "/v1/staff/register/requirements", member, nil)
	if list.Code != http.StatusOK || len(list.Body["requirements"].([]any)) != 34 || len(list.Body["statuses"].([]any)) != 12 {
		t.Fatalf("requirements: %d %.300s", list.Code, list.Raw)
	}
	patch := map[string]any{"status": "implemented", "owner": "Compliance officer", "review_due": "2027-01-31", "reason": "complaints log shipped"}
	if r := e.do(t, http.MethodPatch, "/v1/staff/register/requirements/GCA-21", member, patch); r.Code != http.StatusForbidden {
		t.Fatalf("staff changing the register: %d", r.Code)
	}
	if r := e.do(t, http.MethodPatch, "/v1/staff/register/requirements/GCA-21", admin, map[string]any{"status": "implemented"}); r.Code != http.StatusBadRequest || !hasType(r, "invalid") {
		t.Fatalf("without a reason: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPatch, "/v1/staff/register/requirements/GCA-21", admin, patch); r.Code != http.StatusOK || r.Body["status"] != "implemented" || r.Body["review_due"] != "2027-01-31" {
		t.Fatalf("update: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPatch, "/v1/staff/register/requirements/GCA-21", admin, patch); r.Code != http.StatusConflict || !hasType(r, "no-change") {
		t.Fatalf("again: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPatch, "/v1/staff/register/requirements/NOPE-01", admin, patch); r.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/register/requirements/GCA-21/evidence", admin, map[string]any{"title": "Complaints runbook", "location": "docs/runbooks/complaints.md"}); r.Code != http.StatusCreated {
		t.Fatalf("evidence: %d %s", r.Code, r.Raw)
	}
	d := e.do(t, http.MethodGet, "/v1/staff/register/requirements/GCA-21", member, nil)
	if d.Code != http.StatusOK || d.Body["evidence"] != float64(1) || len(d.Body["history"].([]any)) != 1 {
		t.Fatalf("detail: %d %s", d.Code, d.Raw)
	}

	lic := map[string]any{"name": "Public lottery licence", "issuer": "Gambling Regulatory Authority", "reference": "GRA/PL/0001", "status": "active",
		"issued_on": "2026-12-01", "expires_on": "2027-11-30", "reason": "granted"}
	if r := e.do(t, http.MethodPost, "/v1/staff/register/licences", member, lic); r.Code != http.StatusForbidden {
		t.Fatalf("staff adding a licence: %d", r.Code)
	}
	added := e.do(t, http.MethodPost, "/v1/staff/register/licences", admin, lic)
	if added.Code != http.StatusCreated || added.Body["expires_on"] != "2027-11-30" {
		t.Fatalf("add: %d %s", added.Code, added.Raw)
	}
	id := added.Body["id"].(string)
	lic["status"], lic["reason"] = "renewal_due", "renewal filed"
	if r := e.do(t, http.MethodPut, "/v1/staff/register/licences/"+id, admin, lic); r.Code != http.StatusOK || r.Body["status"] != "renewal_due" {
		t.Fatalf("change: %d %s", r.Code, r.Raw)
	}
	all := e.do(t, http.MethodGet, "/v1/staff/register/licences", member, nil)
	hist := e.do(t, http.MethodGet, "/v1/staff/register/licences/"+id+"/history", member, nil)
	if all.Code != http.StatusOK || len(all.Body["licences"].([]any)) != 3 || hist.Code != http.StatusOK || len(hist.Body["history"].([]any)) != 2 {
		t.Fatalf("licences %d %d %s", all.Code, hist.Code, hist.Raw)
	}
}

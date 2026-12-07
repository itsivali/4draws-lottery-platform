//go:build integration

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestStaffRegulator_AdminsDownloadAReportAndRecordItsSubmission(t *testing.T) {
	e := setup(t)
	admin, member := e.member(staff.Admin), e.member(staff.Staff)
	// a complaint referred to the regulator becomes a report
	c := e.do(t, http.MethodPost, "/v1/staff/complaints", member, map[string]any{"contact": "jane@example.com", "channel": "email", "category": "prize",
		"subject": "Prize not paid", "description": "Won on the 7th, nothing arrived"})
	id := c.Body["id"].(string)
	if r := e.do(t, http.MethodPost, "/v1/staff/complaints/"+id+"/actions", member, map[string]any{"kind": "escalate", "body": "Referred to the GRA, letter 12"}); r.Code != http.StatusOK {
		t.Fatalf("escalate: %d %s", r.Code, r.Raw)
	}
	if _, err := e.deps.StaffServices.Regulator.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/regulator/reports", member, nil); r.Code != http.StatusForbidden {
		t.Fatalf("staff reading the reports: %d", r.Code)
	}
	list := e.do(t, http.MethodGet, "/v1/staff/regulator/reports", admin, nil)
	reports := list.Body["reports"].([]any)
	if list.Code != http.StatusOK || len(reports) != 1 || list.Body["sending"] != false {
		t.Fatalf("reports: %d %s", list.Code, list.Raw)
	}
	rep := reports[0].(map[string]any)
	rid := rep["id"].(string)
	f := e.do(t, http.MethodGet, "/v1/staff/regulator/reports/"+rid+"/file", admin, nil)
	sum := sha256.Sum256([]byte(f.Raw))
	if f.Code != http.StatusOK || f.Header.Get("X-File-SHA256") != hex.EncodeToString(sum[:]) || f.Header.Get("X-File-SHA256") != rep["sha256"] ||
		f.Header.Get("Content-Disposition") != `attachment; filename="4draws-complaint_referral-`+id+`.json"` {
		t.Fatalf("file: %d %v %s", f.Code, f.Header, f.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/regulator/reports/"+rid+"/submitted", admin, map[string]any{"reference": ""}); r.Code != http.StatusBadRequest {
		t.Fatalf("without a reference: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/regulator/reports/"+rid+"/submitted", admin, map[string]any{"reference": "GRA/C/12"}); r.Code != http.StatusOK || r.Body["receipt"] != "GRA/C/12" {
		t.Fatalf("submitted: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/regulator/reports/"+rid+"/submitted", admin, map[string]any{"reference": "again"}); r.Code != http.StatusConflict {
		t.Fatalf("twice: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/regulator/reports?state=submitted", admin, nil); len(r.Body["reports"].([]any)) != 1 {
		t.Fatalf("submitted list: %s", r.Raw)
	}
}

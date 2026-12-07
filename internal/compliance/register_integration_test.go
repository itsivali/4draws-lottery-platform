//go:build integration

package compliance_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
)

const staffActor = "staff:0192f000-0000-7000-8000-000000000001"

func ptr(s string) *string { return &s }

func TestRegister_IsSeededFromTheMatrixWithWhatShippedSince(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	reg := compliance.NewRegister(e.pool, e.clk, audit.NewWriter())
	list, err := reg.Requirements(ctx)
	if err != nil || len(list) != 34 {
		t.Fatalf("%d requirements: %v", len(list), err)
	}
	by := map[string]compliance.Requirement{}
	for _, r := range list {
		by[r.ID] = r
	}
	if list[0].Area != "Gambling law" || list[len(list)-1].Area != "Store policy" {
		t.Fatalf("not ordered by area: %s … %s", list[0].Area, list[len(list)-1].Area)
	}
	if r := by["GCA-08"]; r.Status != "partial" || !strings.Contains(r.Control, "loss limits") {
		t.Fatalf("GCA-08 %+v", r)
	}
	if r := by["TAX-01"]; r.Status != "not_applicable" || !strings.Contains(r.Notes, "no tax functionality") {
		t.Fatalf("TAX-01 %+v", r)
	}
	lic, err := reg.Licences(ctx)
	if err != nil || len(lic) != 2 || lic[0].Status != "not_applied" {
		t.Fatalf("licences %+v %v", lic, err)
	}
}

func TestRegister_ChangesAreKeptWithAReasonAndEvidenceIsAppended(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	reg := compliance.NewRegister(e.pool, e.clk, audit.NewWriter())
	if _, err := reg.UpdateRequirement(ctx, "GCA-21", compliance.RequirementPatch{Status: ptr("implemented")}, "", staffActor); !errors.Is(err, compliance.ErrInvalid) {
		t.Fatalf("without a reason: %v", err)
	}
	for _, bad := range []compliance.RequirementPatch{{Status: ptr("done")}, {ReviewDue: ptr("31/12/2026")}} {
		if _, err := reg.UpdateRequirement(ctx, "GCA-21", bad, "why", staffActor); !errors.Is(err, compliance.ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, err := reg.UpdateRequirement(ctx, "NOPE-01", compliance.RequirementPatch{Owner: ptr("x")}, "why", staffActor); !errors.Is(err, compliance.ErrNoRequirement) {
		t.Fatalf("unknown: %v", err)
	}
	r, err := reg.UpdateRequirement(ctx, "GCA-21", compliance.RequirementPatch{Status: ptr("implemented"), Owner: ptr("Compliance officer"),
		ReviewDue: ptr("2027-01-31")}, "complaints log shipped", staffActor)
	if err != nil || r.Status != "implemented" || r.Owner != "Compliance officer" || r.ReviewDue == nil || *r.ReviewDue != "2027-01-31" || r.UpdatedBy != staffActor {
		t.Fatalf("update %+v %v", r, err)
	}
	if _, err := reg.UpdateRequirement(ctx, "GCA-21", compliance.RequirementPatch{Status: ptr("implemented")}, "again", staffActor); !errors.Is(err, compliance.ErrNoChange) {
		t.Fatalf("no change: %v", err)
	}
	// clearing the review date is a change too
	if r, err = reg.UpdateRequirement(ctx, "GCA-21", compliance.RequirementPatch{ReviewDue: ptr("")}, "no review needed", staffActor); err != nil || r.ReviewDue != nil {
		t.Fatalf("clear review %+v %v", r, err)
	}
	if _, err := reg.AddEvidence(ctx, "GCA-21", compliance.Evidence{Title: "Test", Location: "x", SHA256: ptr("nothex")}, staffActor); !errors.Is(err, compliance.ErrInvalid) {
		t.Fatalf("bad sha: %v", err)
	}
	ev, err := reg.AddEvidence(ctx, "GCA-21", compliance.Evidence{Title: "Complaints runbook", Location: "docs/runbooks/complaints.md",
		SHA256: ptr(strings.ToUpper(strings.Repeat("ab", 32)))}, staffActor)
	if err != nil || ev.ID == "" || *ev.SHA256 != strings.Repeat("ab", 32) {
		t.Fatalf("evidence %+v %v", ev, err)
	}
	d, err := reg.Requirement(ctx, "GCA-21")
	if err != nil || d.Evidence != 1 || len(d.EvidenceList) != 1 || len(d.History) != 2 {
		t.Fatalf("detail %+v %v", d, err)
	}
	if ch := d.History[1].Changes; ch["status"] != [2]any{"partial", "implemented"} || ch["review_due"] != [2]any{"", "2027-01-31"} ||
		d.History[1].Reason != "complaints log shipped" {
		t.Fatalf("history %+v", d.History)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM compliance.requirement_evidence`); err == nil {
		t.Fatal("evidence was deleted")
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action IN ('compliance.requirement.updated','compliance.evidence.added')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("audited %d: %v", n, err)
	}
}

func TestRegister_LicencesAreAddedAndChangedWithTheirHistory(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	reg := compliance.NewRegister(e.pool, e.clk, audit.NewWriter())
	l := compliance.Licence{Name: "Public lottery licence", Issuer: "Gambling Regulatory Authority", Reference: "GRA/PL/0001", Status: "active",
		IssuedOn: ptr("2026-12-01"), ExpiresOn: ptr("2027-11-30")}
	for _, bad := range []compliance.Licence{{Name: "x", Issuer: "y", Status: "valid"}, {Name: "x", Issuer: "y", Status: "active", IssuedOn: ptr("2027-01-01"), ExpiresOn: ptr("2026-01-01")}} {
		if _, err := reg.SaveLicence(ctx, bad, "why", staffActor); !errors.Is(err, compliance.ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	added, err := reg.SaveLicence(ctx, l, "granted", staffActor)
	if err != nil || added.ID == "" || *added.ExpiresOn != "2027-11-30" {
		t.Fatalf("add %+v %v", added, err)
	}
	added.Status, added.Notes = "renewal_due", "renewal filed"
	ch, err := reg.SaveLicence(ctx, added, "renewal started", staffActor)
	if err != nil || ch.Status != "renewal_due" || !ch.CreatedAt.Equal(added.CreatedAt) {
		t.Fatalf("change %+v %v", ch, err)
	}
	if _, err := reg.SaveLicence(ctx, ch, "nothing", staffActor); !errors.Is(err, compliance.ErrNoChange) {
		t.Fatalf("no change: %v", err)
	}
	if _, err := reg.SaveLicence(ctx, compliance.Licence{ID: "not-a-uuid", Name: "x", Issuer: "y", Status: "active"}, "why", staffActor); !errors.Is(err, compliance.ErrNoLicence) {
		t.Fatalf("unknown: %v", err)
	}
	hist, err := reg.LicenceHistory(ctx, added.ID)
	if err != nil || len(hist) != 2 || hist[0].Changes["status"] != [2]any{"active", "renewal_due"} || hist[0].Reason != "renewal started" {
		t.Fatalf("history %+v %v", hist, err)
	}
	if _, err := reg.LicenceHistory(ctx, "nope"); !errors.Is(err, compliance.ErrNoLicence) {
		t.Fatalf("bad id: %v", err)
	}
}

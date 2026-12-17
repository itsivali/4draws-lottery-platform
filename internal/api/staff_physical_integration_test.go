//go:build integration

package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

const someID = "0192f000-0000-7000-8000-000000000001"

// Physical draws (ADR 0060): who may do what, over HTTP.
var physicalRoutes = []struct {
	method, path string
	readers      bool // staff and auditors may read it too
}{
	{http.MethodGet, "/v1/staff/physical/draws/" + someID, true},
	{http.MethodGet, "/v1/staff/physical/draws/" + someID + "/display", true},
	{http.MethodGet, "/v1/staff/physical/draws/" + someID + "/register", true},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/manifest/verify", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/batches", false},
	{http.MethodGet, "/v1/staff/physical/batches/" + someID + "/pdf", false},
	{http.MethodPost, "/v1/staff/physical/batches/" + someID + "/approve", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/prepare", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/authorise", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/selections", false},
	{http.MethodPost, "/v1/staff/physical/selections/" + someID + "/confirm", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/exceptions", false},
	{http.MethodPost, "/v1/staff/physical/exceptions/" + someID + "/resolve", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/complete", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/approve", false},
	{http.MethodPost, "/v1/staff/physical/draws/" + someID + "/fallback", false}, // ADR 0061: officials only, never admins
}

func TestPhysicalAPI_OnlyDrawOfficialsRunTheDrawAndNobodyIsImplied(t *testing.T) {
	e := setup(t)
	player := e.signIn(t)
	staffer, admin, auditor, official := e.member(staff.Staff), e.member(staff.Admin), e.member(staff.Auditor), e.member(staff.DrawOfficial)
	for _, rt := range physicalRoutes {
		for name, tok := range map[string]string{"no token": "", "a player": player.access} {
			if r := e.do(t, rt.method, rt.path, tok, `{}`); r.Code != http.StatusUnauthorized {
				t.Errorf("%s %s by %s = %d, want 401", rt.method, rt.path, name, r.Code)
			}
		}
		if r := e.do(t, rt.method, rt.path, official, `{}`); r.Code == http.StatusUnauthorized || r.Code == http.StatusForbidden {
			t.Errorf("%s %s refused a draw official: %d %s", rt.method, rt.path, r.Code, r.Raw)
		}
		for name, tok := range map[string]string{"staff": staffer, "an admin": admin, "an auditor": auditor} {
			r := e.do(t, rt.method, rt.path, tok, `{}`)
			if forbidden := r.Code == http.StatusForbidden; forbidden == rt.readers {
				t.Errorf("%s %s by %s = %d", rt.method, rt.path, name, r.Code)
			}
		}
	}
	// auditors read the evidence; staff do not
	for _, path := range []string{"/verify", "/manifest"} {
		if r := e.do(t, http.MethodGet, "/v1/staff/physical/draws/"+someID+path, auditor, nil); r.Code == http.StatusForbidden {
			t.Errorf("an auditor cannot read %s", path)
		}
		if r := e.do(t, http.MethodGet, "/v1/staff/physical/draws/"+someID+path, staffer, nil); r.Code != http.StatusForbidden {
			t.Errorf("staff read %s: %d", path, r.Code)
		}
	}
	// only admins choose the method
	if r := e.do(t, http.MethodPut, "/v1/staff/physical/methods/daily", official, map[string]any{"method": "physical", "reason": "x"}); r.Code != http.StatusForbidden {
		t.Fatalf("a draw official set the method: %d", r.Code)
	}
}

func TestPhysicalAPI_TheCeremonyEndToEndAndNothingIsPublicBeforeApproval(t *testing.T) {
	e := setup(t)
	admin, alice, bob, auditor, staffer := e.member(staff.Admin), e.member(staff.DrawOfficial), e.member(staff.DrawOfficial), e.member(staff.Auditor), e.member(staff.Staff)
	if r := e.do(t, http.MethodPut, "/v1/staff/physical/methods/daily", admin, map[string]any{"method": "physical", "reason": "paper ceremony"}); r.Code != http.StatusOK {
		t.Fatalf("set method: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/physical/methods", staffer, nil); r.Body["current"].(map[string]any)["daily"] != "physical" {
		t.Fatalf("methods: %s", r.Raw)
	}
	p := e.signIn(t)
	e.canBuy(t, p, 1000)
	buy := e.do(t, http.MethodPost, "/v1/tickets", p.access, map[string]any{"quantity": 1})
	if buy.Code != http.StatusCreated {
		t.Fatalf("buy: %d %s", buy.Code, buy.Raw)
	}
	tk := buy.Body["tickets"].([]any)[0].(map[string]any)
	daily := tk["draws"].([]any)[0].(map[string]any)
	if daily["entry_ref"] != "000001" || daily["selection_method"] != "physical" || tk["ticket_number"] == "000001" {
		t.Fatalf("the ticket's daily entry: %s", buy.Raw)
	}
	id := e.freezeDaily(t)
	e.clk.Set(time.Date(2026, 10, 22, 10, 0, 0, 0, clock.Nairobi).UTC())
	base := "/v1/staff/physical/draws/" + id

	ok := func(r resp, what string) resp {
		t.Helper()
		if r.Code != http.StatusOK && r.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", what, r.Code, r.Raw)
		}
		return r
	}
	ok(e.do(t, http.MethodPost, base+"/manifest/verify", alice, map[string]any{}), "verify manifest")
	batch := ok(e.do(t, http.MethodPost, base+"/batches", alice, map[string]any{"slips_per_page": 12}), "generate")
	bid := batch.Body["id"].(string)
	pdf := e.do(t, http.MethodGet, "/v1/staff/physical/batches/"+bid+"/pdf", alice, nil)
	sum := sha256.Sum256([]byte(pdf.Raw))
	if pdf.Code != http.StatusOK || pdf.Header.Get("Content-Type") != "application/pdf" || hex.EncodeToString(sum[:]) != batch.Body["pdf_sha256"] ||
		!strings.Contains(pdf.Header.Get("Content-Disposition"), "PB-DLY-20261021-V1.pdf") {
		t.Fatalf("pdf: %d %v", pdf.Code, pdf.Header)
	}
	ok(e.do(t, http.MethodPost, "/v1/staff/physical/batches/"+bid+"/printed", alice, map[string]any{"printed_count": 1}), "printed")
	ok(e.do(t, http.MethodPost, "/v1/staff/physical/batches/"+bid+"/count", alice, map[string]any{"counted": 1}), "count")
	if r := e.do(t, http.MethodPost, "/v1/staff/physical/batches/"+bid+"/approve", alice, map[string]any{}); r.Code != http.StatusConflict || !hasType(r, "two-person-rule") {
		t.Fatalf("self-approval: %d %s", r.Code, r.Raw)
	}
	ok(e.do(t, http.MethodPost, "/v1/staff/physical/batches/"+bid+"/approve", bob, map[string]any{}), "approve batch")
	ok(e.do(t, http.MethodPost, base+"/prepare", alice, map[string]any{"location": "Studio A", "drum_ref": "DRUM-01", "slips_in_drum": 1}), "prepare")
	ok(e.do(t, http.MethodPost, base+"/prepare-witness", bob, map[string]any{}), "witness")
	ok(e.do(t, http.MethodPost, base+"/authorise", alice, map[string]any{}), "authorise 1")
	ok(e.do(t, http.MethodPost, base+"/authorise", bob, map[string]any{}), "authorise 2")
	ok(e.do(t, http.MethodPost, base+"/start", alice, map[string]any{}), "start")

	if r := e.doKey(t, http.MethodPost, base+"/selections", alice, "", map[string]any{"number": "000001"}); r.Code != http.StatusBadRequest {
		t.Fatalf("a selection without an idempotency key: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, base+"/selections", alice, map[string]any{"number": "000002"}); r.Code != http.StatusUnprocessableEntity || !hasType(r, "no-such-entry") {
		t.Fatalf("a number not in the draw: %d %s", r.Code, r.Raw)
	}
	rec := ok(e.do(t, http.MethodPost, base+"/selections", alice, map[string]any{"number": "000001"}), "record")
	sel := rec.Body["selection"].(map[string]any)
	if rec.Body["confirmation_required"] != true || sel["status"] != "pending" || sel["ticket_number"] != nil {
		t.Fatalf("recorded: %s", rec.Raw)
	}
	sid := sel["id"].(string)
	if r := e.do(t, http.MethodPost, "/v1/staff/physical/selections/"+sid+"/confirm", alice, map[string]any{"number": "000001"}); !hasType(r, "two-person-rule") {
		t.Fatalf("self-confirmation: %d %s", r.Code, r.Raw)
	}
	ok(e.do(t, http.MethodPost, "/v1/staff/physical/selections/"+sid+"/confirm", bob, map[string]any{"number": "000001"}), "confirm")
	disp := ok(e.do(t, http.MethodGet, base+"/display", staffer, nil), "display")
	if pos := disp.Body["positions"].([]any)[0].(map[string]any); pos["entry_ref"] != "000001" || strings.Contains(disp.Raw, "msisdn") || strings.Contains(disp.Raw, "user_id") {
		t.Fatalf("display: %s", disp.Raw)
	}
	// staff see the result but never the player behind it
	if st := ok(e.do(t, http.MethodGet, base, staffer, nil), "state"); strings.Contains(st.Raw, `"user_id":"0`) {
		t.Fatalf("staff see the winner's id: %s", st.Raw)
	}
	ok(e.do(t, http.MethodPost, base+"/complete", alice, map[string]any{}), "complete")

	// conducted, not approved: nothing of the result is public
	pub := e.do(t, http.MethodGet, "/v1/draws/"+id, "", nil)
	if pub.Code != http.StatusOK || len(pub.Body["results"].([]any)) != 0 || pub.Body["certificate_hash"] != nil || pub.Body["selection_method"] != "physical" {
		t.Fatalf("public before approval: %s", pub.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/draws/"+id+"/certificate", "", nil); r.Code != http.StatusConflict {
		t.Fatalf("certificate before approval: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/draws/"+id+"/approve", alice, map[string]any{}); r.Code != http.StatusForbidden && !hasType(r, "wrong-method") {
		t.Fatalf("the drand approval on a physical draw: %d %s", r.Code, r.Raw)
	}
	ok(e.do(t, http.MethodPost, base+"/approve", alice, map[string]any{}), "approve 1")
	ok(e.do(t, http.MethodPost, base+"/approve", bob, map[string]any{}), "approve 2")
	pub = e.do(t, http.MethodGet, "/v1/draws/"+id, "", nil)
	if res := pub.Body["results"].([]any); pub.Body["status"] != "approved" || len(res) != 1 || res[0].(map[string]any)["entry_no"] != float64(1) {
		t.Fatalf("public after approval: %s", pub.Raw)
	}
	cert := e.do(t, http.MethodGet, "/v1/draws/"+id+"/certificate", "", nil)
	csum := sha256.Sum256([]byte(cert.Raw))
	if cert.Code != http.StatusOK || cert.Header.Get("X-Certificate-SHA256") != hex.EncodeToString(csum[:]) || !strings.Contains(cert.Raw, `"selection_method":"physical_presenter"`) ||
		strings.Contains(cert.Raw, p.msisdn) {
		t.Fatalf("certificate: %d %s", cert.Code, cert.Raw)
	}
	v := ok(e.do(t, http.MethodGet, base+"/verify", auditor, nil), "verify")
	if v.Body["ok"] != true || v.Body["published"] != true {
		t.Fatalf("verification: %s", v.Raw)
	}
	m := e.do(t, http.MethodGet, base+"/manifest", auditor, nil)
	msum := sha256.Sum256([]byte(m.Raw))
	if m.Code != http.StatusOK || hex.EncodeToString(msum[:]) != pub.Body["entry_list_hash"] {
		t.Fatalf("manifest file: %d", m.Code)
	}
	// the player, signed in again (a day has passed), sees the prize on the ticket
	login := e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{"msisdn": p.msisdn, "password": strongPassword,
		"device": map[string]any{"fingerprint": p.fp, "platform": "android"}})
	access, _ := login.Body["access_token"].(string)
	mine := e.do(t, http.MethodGet, "/v1/tickets", access, nil)
	if !strings.Contains(mine.Raw, `"won":true`) || !strings.Contains(mine.Raw, `"entry_ref":"000001"`) {
		t.Fatalf("my tickets: %s", mine.Raw)
	}
}

// Four-draw readiness and the numbering policy (ADR 0062): staff, officials and auditors read them; only an admin sets
// the policy; a player buying under four_distinct while the draws are digital is refused before money moves.
func TestPhysicalAPI_ReadinessAndTheNumberingPolicy(t *testing.T) {
	e := setup(t)
	player := e.signIn(t)
	staffer, admin, auditor, official := e.member(staff.Staff), e.member(staff.Admin), e.member(staff.Auditor), e.member(staff.DrawOfficial)
	for _, path := range []string{"/v1/staff/physical/readiness", "/v1/staff/physical/numbering"} {
		if r := e.do(t, http.MethodGet, path, player.access, nil); r.Code != http.StatusUnauthorized {
			t.Errorf("a player read %s: %d", path, r.Code)
		}
		for name, tok := range map[string]string{"staff": staffer, "an auditor": auditor, "a draw official": official, "an admin": admin} {
			if r := e.do(t, http.MethodGet, path, tok, nil); r.Code != http.StatusOK {
				t.Errorf("%s reading %s: %d %s", name, path, r.Code, r.Raw)
			}
		}
	}
	r := e.do(t, http.MethodGet, "/v1/staff/physical/readiness", staffer, nil)
	if r.Body["state"] != "not_ready" || r.Body["guaranteed"] != false || len(r.Body["draws"].([]any)) != 4 || strings.Contains(r.Raw, "2547") {
		t.Fatalf("readiness %s", r.Raw)
	}
	for name, tok := range map[string]string{"staff": staffer, "an auditor": auditor, "a draw official": official} {
		if r := e.do(t, http.MethodPut, "/v1/staff/physical/numbering", tok, map[string]any{"policy": "four_distinct", "reason": "x"}); r.Code != http.StatusForbidden {
			t.Errorf("%s set the policy: %d", name, r.Code)
		}
	}
	if r := e.do(t, http.MethodPut, "/v1/staff/physical/numbering", admin, map[string]any{"policy": "sometimes", "reason": "x"}); r.Code != http.StatusBadRequest {
		t.Errorf("unknown policy: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPut, "/v1/staff/physical/numbering", admin, map[string]any{"policy": "four_distinct", "reason": "four numbers"}); r.Code != http.StatusOK {
		t.Fatalf("admin set the policy: %d %s", r.Code, r.Raw)
	}
	r = e.do(t, http.MethodGet, "/v1/staff/physical/readiness", staffer, nil)
	if r.Body["policy"] != "four_distinct" || r.Body["sales_open"] != false {
		t.Fatalf("readiness after the policy %s", r.Raw)
	}
	// the draws are digital: a purchase is refused with a stable code and the wallet is untouched
	e.canBuy(t, player, 1000)
	before := e.do(t, http.MethodGet, "/v1/wallet", player.access, nil).Body["balance_kes"]
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", player.access, "four-1", map[string]any{"quantity": 1}); r.Code != http.StatusServiceUnavailable ||
		!hasType(r, "four-draw-physical-not-ready") {
		t.Fatalf("mixed purchase: %d %s", r.Code, r.Raw)
	}
	if after := e.do(t, http.MethodGet, "/v1/wallet", player.access, nil).Body["balance_kes"]; after != before {
		t.Fatalf("balance %v → %v", before, after)
	}
}

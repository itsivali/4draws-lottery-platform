//go:build integration

package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestRaffle_PracticeDrawNowAndTheLiveCeremony(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "r-1", map[string]any{"quantity": 2}); r.Code != http.StatusCreated {
		t.Fatalf("buy: %d %s", r.Code, r.Raw)
	}
	admin, official, second := e.member(staff.Admin), e.member(staff.Staff), e.member(staff.Staff)

	// the board: every ticket in today's daily draw
	b := e.do(t, http.MethodGet, "/v1/staff/raffle/daily", official, nil)
	if b.Code != http.StatusOK || b.Body["tickets"] != float64(2) || b.Body["sandbox"] != true || b.Body["period_start"] != "2026-10-21" {
		t.Fatalf("board: %d %s", b.Code, b.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/raffle/yearly", official, nil); r.Code != http.StatusNotFound {
		t.Fatalf("unknown type: %d", r.Code)
	}

	// a practice draw: admins only; one winning ticket (one player), nothing paid or changed
	if r := e.do(t, http.MethodPost, "/v1/staff/raffle/daily/practice", official, nil); r.Code != http.StatusForbidden {
		t.Fatalf("staff practising: %d", r.Code)
	}
	p := e.do(t, http.MethodPost, "/v1/staff/raffle/daily/practice", admin, nil)
	wins, _ := p.Body["wins"].([]any)
	if p.Code != http.StatusOK || len(wins) != 1 || len(p.Body["key"].(string)) != 64 {
		t.Fatalf("practice: %d %s", p.Code, p.Raw)
	}
	var mine []string
	rows, _ := e.pool.Query(ctx, `SELECT ticket_number FROM tickets.tickets`)
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		mine = append(mine, n)
	}
	rows.Close()
	if n := wins[0].(map[string]any)["entry"].(map[string]any)["ticket_number"].(string); !slices.Contains(mine, n) {
		t.Fatalf("practice winner %s not among %v", n, mine)
	}

	// closing in the ceremony waits for the period's end
	id := b.Body["draw_id"].(string)
	if r := e.do(t, http.MethodPost, "/v1/staff/raffle/draws/"+id+"/close", official, nil); r.Code != http.StatusConflict {
		t.Fatalf("closed early in the ceremony: %d %s", r.Code, r.Raw)
	}
	// draw now (sandbox, admins): the daily draw closes early, with a round ten minutes away
	if r := e.do(t, http.MethodPost, "/v1/staff/raffle/daily/draw-now", official, nil); r.Code != http.StatusForbidden {
		t.Fatalf("staff drawing now: %d", r.Code)
	}
	d := e.do(t, http.MethodPost, "/v1/staff/raffle/daily/draw-now", admin, nil)
	if d.Code != http.StatusOK || d.Body["id"] != id || d.Body["status"] != "frozen" {
		t.Fatalf("draw now: %d %s", d.Code, d.Raw)
	}
	// a ticket bought afterwards enters tomorrow's daily draw, and still four draws
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "r-2", map[string]any{"quantity": 1}); r.Code != http.StatusCreated {
		t.Fatalf("buy after: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/raffle/daily", official, nil); r.Body["period_start"] != "2026-10-22" || r.Body["tickets"] != float64(1) {
		t.Fatalf("tomorrow's board: %s", r.Raw)
	}
	var odd int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM tickets.tickets t WHERE (SELECT count(*) FROM tickets.ticket_draws p WHERE p.ticket_id = t.id) <> 4`).Scan(&odd); err != nil || odd != 0 {
		t.Fatalf("tickets not in four draws: %d %v", odd, err)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/raffle/daily/draw-now", admin, nil); r.Code != http.StatusOK || r.Body["period_start"] != "2026-10-22" {
		t.Fatalf("tomorrow's draw now: %d %s", r.Code, r.Raw)
	}

	// two officials sign; the winners are revealed once the round is out; two approve
	for _, o := range []string{official, second} {
		if r := e.do(t, http.MethodPost, "/v1/staff/draws/"+id+"/sign", o, map[string]any{}); r.Code != http.StatusOK {
			t.Fatalf("sign: %d %s", r.Code, r.Raw)
		}
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/raffle/draws/"+id+"/reveal", official, nil); r.Code != http.StatusConflict || r.Body["type"] == nil {
		t.Fatalf("revealed before the round: %d %s", r.Code, r.Raw)
	}
	e.clk.Advance(11 * time.Minute)
	rv := e.do(t, http.MethodPost, "/v1/staff/raffle/draws/"+id+"/reveal", official, nil)
	results, _ := rv.Body["results"].([]any)
	if rv.Code != http.StatusOK || rv.Body["status"] != "conducted" || len(results) != 1 || !slices.Contains(mine, results[0].(map[string]any)["ticket_number"].(string)) {
		t.Fatalf("reveal: %d %s", rv.Code, rv.Raw)
	}
	for _, o := range []string{official, second} {
		if r := e.do(t, http.MethodPost, "/v1/staff/draws/"+id+"/approve", o, map[string]any{}); r.Code != http.StatusOK {
			t.Fatalf("approve: %d %s", r.Code, r.Raw)
		}
	}
	var audited int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action IN ('raffle.practice','draws.drawn_early','draws.revealed')`).Scan(&audited); err != nil || audited != 4 {
		t.Fatalf("audited %d: %v", audited, err)
	}

	// live mode: no practice and no drawing early
	e.exec(t, `INSERT INTO compliance.live_requests (id, licence_reference, approval_reference, evidence_sha256, evidence_location, reason, requested_by, created_at)
		VALUES ('0192f000-0000-7000-8000-0000000000bb', 'L', 'A', repeat('a', 64), 'x', 'r', 'staff:a', now())`)
	e.exec(t, `INSERT INTO compliance.live_approvals (request_id, approved_by, created_at) VALUES ('0192f000-0000-7000-8000-0000000000bb', 'staff:b', now())`)
	e.exec(t, `INSERT INTO compliance.mode_changes (mode, live_request_id, reason, changed_by, created_at) VALUES ('live', '0192f000-0000-7000-8000-0000000000bb', 'r', 'staff:b', now())`)
	for _, path := range []string{"/v1/staff/raffle/daily/practice", "/v1/staff/raffle/daily/draw-now"} {
		if r := e.do(t, http.MethodPost, path, admin, nil); r.Code != http.StatusConflict {
			t.Fatalf("%s in live mode: %d %s", path, r.Code, r.Raw)
		}
	}
}

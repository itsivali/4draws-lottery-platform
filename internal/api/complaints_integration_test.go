//go:build integration

package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestComplaints_APlayerComplainsStaffAnswerAndThePlayerSeesOnlyWhatIsForThem(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	if r := e.doKey(t, http.MethodPost, "/v1/complaints", s.access, "c-bad", map[string]any{"category": "luck", "subject": "x", "description": "y"}); r.Code != http.StatusBadRequest || !hasType(r, "invalid-complaint") {
		t.Fatalf("a bad complaint: %d %s", r.Code, r.Raw)
	}
	c := e.doKey(t, http.MethodPost, "/v1/complaints", s.access, "c-1", map[string]any{"category": "payment", "subject": "Top-up not credited",
		"description": "I paid KES 50 at 12:54 and nothing arrived", "related": "UJT6YBR9IQ"})
	if c.Code != http.StatusCreated || !strings.HasPrefix(c.Body["reference"].(string), "C-") || c.Body["status"] != "open" || c.Body["answer_by"] == nil {
		t.Fatalf("lodge: %d %s", c.Code, c.Raw)
	}
	id := c.Body["id"].(string)

	op := e.member(staff.Staff)
	queue := e.do(t, http.MethodGet, "/v1/staff/complaints", op, nil)
	if queue.Code != http.StatusOK || len(queue.Body["complaints"].([]any)) != 1 {
		t.Fatalf("queue: %d %s", queue.Code, queue.Raw)
	}
	for _, a := range []map[string]any{
		{"kind": "assign"}, // to oneself
		{"kind": "note", "body": "Statement shows it; no callback came"},
		{"kind": "reply", "body": "Please send the M-Pesa message", "await_player": true},
	} {
		if r := e.do(t, http.MethodPost, "/v1/staff/complaints/"+id+"/actions", op, a); r.Code != http.StatusOK {
			t.Fatalf("%v: %d %s", a["kind"], r.Code, r.Raw)
		}
	}
	mine := e.do(t, http.MethodGet, "/v1/complaints/"+id, s.access, nil)
	if mine.Code != http.StatusOK || mine.Body["status"] != "awaiting_player" || mine.Body["assigned_to"] != nil || strings.Contains(mine.Raw, "no callback came") {
		t.Fatalf("the player's view: %d %s", mine.Code, mine.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/complaints/"+id+"/messages", s.access, "c-msg", map[string]any{"body": "UJT6YBR9IQ Confirmed"}); r.Code != http.StatusOK || r.Body["status"] != "acknowledged" {
		t.Fatalf("player's answer: %d %s", r.Code, r.Raw)
	}
	other := e.signIn(t)
	if r := e.do(t, http.MethodGet, "/v1/complaints/"+id, other.access, nil); r.Code != http.StatusNotFound {
		t.Fatalf("another player: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/complaints/"+id+"/actions", op, map[string]any{"kind": "resolve", "body": "Credited from the statement"}); r.Code != http.StatusBadRequest {
		t.Fatalf("resolve without upheld: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/staff/complaints/"+id+"/actions", op, map[string]any{"kind": "resolve", "body": "Credited from the statement", "upheld": true}); r.Code != http.StatusOK || r.Body["status"] != "resolved" {
		t.Fatalf("resolve: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/complaints/"+id+"/messages", s.access, "c-msg2", map[string]any{"body": "thanks"}); r.Code != http.StatusConflict {
		t.Fatalf("message on a resolved complaint: %d %s", r.Code, r.Raw)
	}
	list := e.do(t, http.MethodGet, "/v1/complaints", s.access, nil)
	if list.Code != http.StatusOK || len(list.Body["complaints"].([]any)) != 1 || len(list.Body["categories"].([]any)) != 8 {
		t.Fatalf("mine: %d %s", list.Code, list.Raw)
	}
	// staff log one that came by email, from someone without an account
	logged := e.do(t, http.MethodPost, "/v1/staff/complaints", op, map[string]any{"contact": "jane@example.com", "channel": "email", "category": "other",
		"subject": "Advert", "description": "An advert on a children's channel"})
	if logged.Code != http.StatusCreated || logged.Body["user_id"] != nil {
		t.Fatalf("logged: %d %s", logged.Code, logged.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/staff/complaints?view=closed", op, nil); len(r.Body["complaints"].([]any)) != 1 {
		t.Fatalf("closed: %s", r.Raw)
	}
}

//go:build integration

package api_test

import (
	"net/http"
	"testing"
)

// ADR 0066: the player lists their notices, marks them read and switches kinds off; another player sees none of them.
func TestNotices_ThePlayerReadsTheirNoticesAndSwitchesKindsOff(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	user := e.userID(t, s)
	for i, kind := range []string{"tickets", "draw_day", "results"} {
		e.exec(t, `INSERT INTO notices.notices (user_id, kind, subject_id, title, body, data, created_at)
			VALUES ($1, $2, platform.uuid_v7(), 'Title', 'Body', '{"numbers":[7]}', now() + make_interval(secs => $3))`, user, kind, i)
	}
	if r := e.do(t, http.MethodGet, "/v1/notices", "", nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", r.Code)
	}
	page := e.do(t, http.MethodGet, "/v1/notices?limit=2", s.access, nil)
	list, _ := page.Body["notices"].([]any)
	if page.Code != http.StatusOK || len(list) != 2 || page.Body["unread"] != float64(3) || page.Body["next_before"] == nil ||
		list[0].(map[string]any)["kind"] != "results" || list[0].(map[string]any)["read_at"] != nil {
		t.Fatalf("first page: %d %s", page.Code, page.Raw)
	}
	rest := e.do(t, http.MethodGet, "/v1/notices?limit=2&before="+page.Body["next_before"].(string), s.access, nil)
	if l, _ := rest.Body["notices"].([]any); rest.Code != http.StatusOK || len(l) != 1 || rest.Body["next_before"] != nil {
		t.Fatalf("second page: %d %s", rest.Code, rest.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/notices?before=nope", s.access, nil); r.Code != http.StatusBadRequest || !hasType(r, "invalid-notice-id") {
		t.Fatalf("bad cursor: %d %s", r.Code, r.Raw)
	}
	other := e.signIn(t)
	if r := e.do(t, http.MethodGet, "/v1/notices", other.access, nil); r.Code != http.StatusOK || len(r.Body["notices"].([]any)) != 0 {
		t.Fatalf("another player: %d %s", r.Code, r.Raw)
	}
	first := list[0].(map[string]any)["id"].(string)
	if r := e.doKey(t, http.MethodPost, "/v1/notices/read", s.access, "n-1", map[string]any{"ids": []string{first}}); r.Code != http.StatusOK || r.Body["marked"] != float64(1) {
		t.Fatalf("mark one: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/notices/read", s.access, "n-2", map[string]any{}); r.Code != http.StatusOK || r.Body["marked"] != float64(2) {
		t.Fatalf("mark all: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/notices", s.access, nil); r.Body["unread"] != float64(0) {
		t.Fatalf("unread after: %s", r.Raw)
	}

	prefs := e.do(t, http.MethodGet, "/v1/notices/preferences", s.access, nil)
	if prefs.Code != http.StatusOK || prefs.Body["tickets"] != true || prefs.Body["draw_day"] != true || prefs.Body["results"] != true {
		t.Fatalf("default preferences: %d %s", prefs.Code, prefs.Raw)
	}
	if r := e.doKey(t, http.MethodPut, "/v1/notices/preferences", s.access, "n-3", map[string]any{"draw_day": false}); r.Code != http.StatusOK ||
		r.Body["draw_day"] != false || r.Body["tickets"] != true {
		t.Fatalf("switch off: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPut, "/v1/notices/preferences", s.access, "n-4", map[string]any{"offers": true}); r.Code != http.StatusBadRequest || !hasType(r, "unknown-notice-kind") {
		t.Fatalf("unknown kind: %d %s", r.Code, r.Raw)
	}
}

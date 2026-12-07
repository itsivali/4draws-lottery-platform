//go:build integration

package api_test

import (
	"net/http"
	"testing"
)

// The status page's health report says one word per part of the service and nothing more.
func TestHealth_OneWordPerComponentAndNothingElse(t *testing.T) {
	e := setup(t)
	r := e.do(t, http.MethodGet, "/v1/health", "", nil)
	if r.Code != http.StatusOK || r.Body["status"] != "degraded" { // no worker runs in the test, so jobs are down
		t.Fatalf("health: %d %s", r.Code, r.Raw)
	}
	got := map[string]string{}
	for _, c := range r.Body["components"].([]any) {
		m := c.(map[string]any)
		if len(m) != 2 {
			t.Fatalf("a component says more than its name and status: %v", m)
		}
		got[m["name"].(string)] = m["status"].(string)
	}
	want := map[string]string{"API": "operational", "Database": "operational", "Cache": "operational", "Background jobs": "down"}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: %q, want %q (%v)", k, got[k], v, got)
		}
	}
	e.exec(t, `INSERT INTO river.river_job (kind, args, state, finalized_at, max_attempts, queue, priority, scheduled_at, created_at)
		VALUES ('draws.schedule', '{}', 'completed', now(), 1, 'default', 1, now(), now())`)
	// cached for ten seconds: still degraded right away
	if r := e.do(t, http.MethodGet, "/v1/health", "", nil); r.Body["status"] != "degraded" {
		t.Fatalf("not cached: %s", r.Raw)
	}
}

// What the status page's checks expect of the endpoints, against the real router.
func TestHealth_TheStatusPageChecksPass(t *testing.T) {
	e := setup(t)
	for path, want := range map[string]int{
		"/healthz": 200, "/readyz": 200, "/v1/status": 200, "/v1/draws?limit=1": 200, "/v1/draws/upcoming": 200,
		"/v1/auth/providers": 200, "/openapi.yaml": 200, "/home.js": 200,
		"/v1/wallet": 401, "/v1/tickets": 401, "/v1/staff/players": 401, "/v1/staff/raffle/daily": 401,
	} {
		if r := e.do(t, http.MethodGet, path, "", nil); r.Code != want {
			t.Errorf("%s: %d, want %d", path, r.Code, want)
		}
	}
}

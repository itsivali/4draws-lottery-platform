//go:build integration

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// ADR 0064 over HTTP: the player's signed-in requests count as active minutes; once a day's minutes reach their own
// play-time limit, buying tickets and starting a top-up are refused (session-limit) while reading their account and
// changing their limits still work; the next Nairobi day they play again.
func TestAPI_ThePlayTimeLimitStopsPlayForTheDay(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	if r := e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"kind": "session", "minutes": 10}); r.Code != http.StatusBadRequest {
		t.Fatalf("10 minutes: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"kind": "session", "minutes": 15}); r.Code != http.StatusOK {
		t.Fatalf("set: %d %s", r.Code, r.Raw)
	}
	// the app refreshes its access token (10 minutes) as it goes
	renew := func() {
		t.Helper()
		r := e.do(t, http.MethodPost, "/v1/auth/refresh", "", map[string]any{"refresh_token": s.refresh, "device_fingerprint": s.fp})
		if r.Code != http.StatusOK {
			t.Fatalf("refresh: %d %s", r.Code, r.Raw)
		}
		s.access, s.refresh = r.Body["access_token"].(string), r.Body["refresh_token"].(string)
	}
	// 15 minutes of use, one request a minute (several in the first)
	for i := range 15 {
		if i%8 == 7 {
			renew()
		}
		for range 2 {
			if r := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); r.Code != http.StatusOK {
				t.Fatalf("wallet: %d", r.Code)
			}
		}
		if i == 13 {
			if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "before-the-limit", map[string]any{"quantity": 1}); r.Code != http.StatusCreated {
				t.Fatalf("within the limit: %d %s", r.Code, r.Raw)
			}
		}
		e.clk.Advance(time.Minute)
	}
	renew()
	r := e.do(t, http.MethodGet, "/v1/rg/limits", s.access, nil)
	sess, _ := r.Body["session"].(map[string]any)
	if sess == nil || sess["active_minutes_today"].(float64) < 15 || sess["current"].(map[string]any)["minutes"] != float64(15) {
		t.Fatalf("limits %s", r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "over-the-limit", map[string]any{"quantity": 1}); r.Code != http.StatusForbidden || !hasType(r, "session-limit") {
		t.Fatalf("buying over the limit: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/payments/topups", s.access, "topup-over", map[string]any{"amount_kes": 100}); r.Code != http.StatusForbidden || !hasType(r, "session-limit") {
		t.Fatalf("topping up over the limit: %d %s", r.Code, r.Raw)
	}
	// the next Nairobi day
	now, err := e.clk.Now(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Set(now.Add(24 * time.Hour))
	renew()
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "next-day", map[string]any{"quantity": 1}); r.Code != http.StatusCreated {
		t.Fatalf("the next day: %d %s", r.Code, r.Raw)
	}
}

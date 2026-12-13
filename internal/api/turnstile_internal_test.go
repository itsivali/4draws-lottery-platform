package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/turnstile"
)

// The bot check in each mode, with Cloudflare answering yes, no, or not at all.
func TestBotCheck_Modes(t *testing.T) {
	cf := func(answer string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.PostForm.Get("response") == "" {
				t.Error("an empty token was sent to Cloudflare")
			}
			_, _ = w.Write([]byte(answer))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	yes, no, down := cf(`{"success":true,"hostname":"4draws.co.ke"}`), cf(`{"success":false,"error-codes":["invalid-input-response"]}`), "http://127.0.0.1:1"
	for name, c := range map[string]struct {
		mode, endpoint, token string
		goOn                  bool
	}{
		"off lets anything through":           {turnstile.Off, no, "", true},
		"record never refuses":                {turnstile.Record, no, "bad", true},
		"require: good token":                 {turnstile.Require, yes, "good", true},
		"require: bad token":                  {turnstile.Require, no, "bad", false},
		"require: no token":                   {turnstile.Require, yes, "", false},
		"require: Cloudflare down fails open": {turnstile.Require, down, "tok", true},
	} {
		t.Run(name, func(t *testing.T) {
			h := &handlers{Deps: Deps{Turnstile: turnstile.New("s", []string{"4draws.co.ke"}, c.endpoint), TurnstileMode: c.mode}}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/auth/login", nil)
			if c.token != "" {
				r.Header.Set(turnstile.Header, c.token)
			}
			w := httptest.NewRecorder()
			if got := h.botCheck(w, r, "login"); got != c.goOn {
				t.Fatalf("go on = %v, want %v", got, c.goOn)
			}
			if !c.goOn && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "bot-check")) {
				t.Fatalf("refusal: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

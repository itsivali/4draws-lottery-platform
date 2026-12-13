package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/api"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

func get(t *testing.T, path, accept string) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("RENDER_GIT_COMMIT", "0123456789abcdef")
	h := httpx.NewRouterWith(nil, api.Mount(api.Deps{}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Opening api.4draws.co.ke in a browser shows what the API is, not a bare 404.
func TestHome_ABrowserGetsAPageAboutTheAPI(t *testing.T) {
	rec := get(t, "/", "text/html,application/xhtml+xml,*/*;q=0.8")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{"4draws API", "https://4draws.co.ke", `href="/openapi.yaml"`, "Idempotency-Key", "Fair by design",
		"payments", "M-Pesa top-ups", "Build 0123456", "Status unavailable", "18+"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not mention %q", want)
		}
	}
	// still locked down: inline styles, one script from this host that may only call this host, never framed
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "style-src 'unsafe-inline'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") || strings.Contains(body, "<script>") {
		t.Fatalf("an inline or eval'd script is allowed: %q", csp)
	}
	for _, want := range []string{"Service status", "Run the checks", "Explore the API", `src="/home.js"`, "/v1/tickets"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// the back office and the M-Pesa hooks are not advertised
	for _, never := range []string{"/v1/staff", "/hooks/", "staffBearer", `data-access="Staff"`} {
		if strings.Contains(body, never) {
			t.Errorf("the page mentions %q", never)
		}
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("the security headers were dropped")
	}
}

// An API client asking for JSON gets the same facts as data.
func TestHome_AClientAskingForJSONGetsTheFactsAsJSON(t *testing.T) {
	rec := get(t, "/", "application/json")
	var got struct {
		Name       string    `json:"name"`
		Contract   string    `json:"contract"`
		BaseURL    string    `json:"base_url"`
		Version    string    `json:"version"`
		Operations int       `json:"operations"`
		Status     *struct{} `json:"status"`
		Sections   []struct {
			Name string `json:"name"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
	}
	if got.Name != "4draws API" || got.Contract != "/openapi.yaml" || got.BaseURL != "/v1" || got.Version != "0123456" ||
		got.Operations < 50 || len(got.Sections) < 8 || got.Status != nil {
		t.Fatalf("%+v", got)
	}
}

// What is served is the public part of the contract (publicspec_test.go checks what that leaves out).
func TestOpenAPI_ThePublicContractIsServed(t *testing.T) {
	rec := get(t, "/openapi.yaml", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/yaml") ||
		!bytes.Equal(rec.Body.Bytes(), api.PublicSpec()) || !bytes.HasPrefix(api.PublicSpec(), []byte("openapi: 3.1")) {
		t.Fatalf("status %d type %q, %d bytes", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}

// The page's script is served from this host, as JavaScript, and calls nothing but this host.
func TestHome_TheScriptIsServedAndCallsOnlyThisHost(t *testing.T) {
	rec := get(t, "/home.js", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	js := rec.Body.String()
	for _, banned := range []string{"http://", "https://", "innerHTML", "eval(", "document.write", "credentials: 'include'"} {
		if strings.Contains(js, banned) {
			t.Errorf("the script contains %q", banned)
		}
	}
}

// Every response carries the hardening headers, and a panicking handler answers a bare 500 with no details.
func TestSecurityHeadersAndPanicsAnswerA500WithoutDetails(t *testing.T) {
	rec := get(t, "/healthz", "")
	for h, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Cross-Origin-Opener-Policy": "same-origin",
		"Cross-Origin-Resource-Policy": "same-site", "Referrer-Policy": "no-referrer"} {
		if rec.Header().Get(h) != want {
			t.Errorf("%s = %q", h, rec.Header().Get(h))
		}
	}
	if !strings.Contains(rec.Header().Get("Permissions-Policy"), "camera=()") {
		t.Errorf("Permissions-Policy %q", rec.Header().Get("Permissions-Policy"))
	}
	h := httpx.NewRouterWith(nil, func(r chi.Router) {
		r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("secret internal state") })
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/boom", nil)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != http.StatusInternalServerError || strings.Contains(out.Body.String(), "secret") || out.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("panic: %d %s", out.Code, out.Body)
	}
}

// /v1 answers are never cached by shared caches unless a handler says so.
func TestV1AnswersAreNotStored(t *testing.T) {
	rec := get(t, "/v1/health", "application/json")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
}

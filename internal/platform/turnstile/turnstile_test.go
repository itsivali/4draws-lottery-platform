package turnstile_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/turnstile"
)

func siteverify(t *testing.T, answer string, seen *map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if seen != nil {
			*seen = map[string]string{"secret": r.PostForm.Get("secret"), "response": r.PostForm.Get("response"), "remoteip": r.PostForm.Get("remoteip")}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestVerify_AGoodTokenOnOurHostnamePasses(t *testing.T) {
	var seen map[string]string
	srv := siteverify(t, `{"success":true,"hostname":"4draws.co.ke"}`, &seen)
	r, err := turnstile.New("s3cret", []string{"4draws.co.ke"}, srv.URL).Verify(context.Background(), "tok", "1.2.3.4")
	if err != nil || !r.OK {
		t.Fatalf("got %+v %v", r, err)
	}
	if seen["secret"] != "s3cret" || seen["response"] != "tok" || seen["remoteip"] != "1.2.3.4" {
		t.Fatalf("sent %v", seen)
	}
}

func TestVerify_ATokenFromAnotherSiteIsRefused(t *testing.T) {
	srv := siteverify(t, `{"success":true,"hostname":"evil.example"}`, nil)
	r, err := turnstile.New("s", []string{"4draws.co.ke"}, srv.URL).Verify(context.Background(), "tok", "")
	if err != nil || r.OK {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestVerify_CloudflareSaysNo(t *testing.T) {
	srv := siteverify(t, `{"success":false,"error-codes":["timeout-or-duplicate"]}`, nil)
	r, err := turnstile.New("s", nil, srv.URL).Verify(context.Background(), "tok", "")
	if err != nil || r.OK || len(r.Codes) != 1 {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestVerify_NoTokenAsksNobody(t *testing.T) {
	r, err := turnstile.New("s", nil, "http://127.0.0.1:1").Verify(context.Background(), "  ", "")
	if err != nil || r.OK {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestVerify_CloudflareUnreachableIsUnavailable(t *testing.T) {
	_, err := turnstile.New("s", nil, "http://127.0.0.1:1").Verify(context.Background(), "tok", "")
	if !errors.Is(err, turnstile.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	srv := siteverify(t, `<html>`, nil)
	if _, err := turnstile.New("s", nil, srv.URL).Verify(context.Background(), "tok", ""); !errors.Is(err, turnstile.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

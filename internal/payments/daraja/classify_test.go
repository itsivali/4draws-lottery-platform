package daraja_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

func queryAnswer(status int, body string, hdr map[string]string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		for k, v := range hdr {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// Every way the status query can fail has its own category, so the payments service decides without reading text.
func TestSTKQuery_ClassifiesEveryFailure(t *testing.T) {
	cases := map[string]struct {
		status     int
		body       string
		hdr        map[string]string
		wantCat    daraja.Category
		wantIs     error
		wantRetry  time.Duration
		wantState  daraja.State // when no error is expected
		wantNotErr bool
	}{
		"429 with Retry-After": {status: 429, body: `{"errorCode":"429.001.01","errorMessage":"Spike arrest violation"}`, hdr: map[string]string{"Retry-After": "7"},
			wantCat: daraja.CatThrottled, wantIs: daraja.ErrThrottled, wantRetry: 7 * time.Second},
		// the outage seen live on 2026-12-07: not a payment failure, not "still processing"
		"500.002.1001 temporarily unavailable": {status: 500, body: `{"requestId":"r","errorCode":"500.002.1001","errorMessage":"Service is temporarily unavailable. Please try again later"}`,
			wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable},
		"500.001.1001 still processing": {status: 500, body: `{"errorCode":"500.001.1001","errorMessage":"The transaction is being processed"}`,
			wantNotErr: true, wantState: daraja.Pending},
		"502":                       {status: 502, wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable},
		"503 with Retry-After":      {status: 503, hdr: map[string]string{"Retry-After": "30"}, wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable, wantRetry: 30 * time.Second},
		"504":                       {status: 504, wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable},
		"400 business rejection":    {status: 400, body: `{"errorCode":"400.002.02","errorMessage":"Bad Request - Invalid CheckoutRequestID"}`, wantCat: daraja.CatRejected, wantIs: daraja.ErrRejected},
		"invalid json":              {status: 200, body: `{not json`, wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable},
		"no result code":            {status: 200, body: `{"ResultDesc":"?"}`, wantCat: daraja.CatUnavailable, wantIs: daraja.ErrUnavailable},
		"sandbox 4999 is pending":   {status: 200, body: `{"ResultCode":"4999","ResultDesc":"still under processing"}`, wantNotErr: true, wantState: daraja.Pending},
		"paid":                      {status: 200, body: `{"ResultCode":"0","ResultDesc":"ok"}`, wantNotErr: true, wantState: daraja.Paid},
		"cancelled is an outcome":   {status: 200, body: `{"ResultCode":"1032","ResultDesc":"Request cancelled by user"}`, wantNotErr: true, wantState: daraja.Failed},
		"huge retry-after is bound": {status: 429, hdr: map[string]string{"Retry-After": "999999"}, wantCat: daraja.CatThrottled, wantIs: daraja.ErrThrottled, wantRetry: 10 * time.Minute},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeDaraja{query: queryAnswer(tc.status, tc.body, tc.hdr)}
			c, _ := newClient(t, f)
			st, err := c.STKQuery(context.Background(), "ws_CO_1")
			if tc.wantNotErr {
				if err != nil || st.State != tc.wantState {
					t.Fatalf("state %v err %v, want %v", st.State, err, tc.wantState)
				}
				return
			}
			if !errors.Is(err, tc.wantIs) || daraja.CategoryOf(err) != tc.wantCat {
				t.Fatalf("err = %v (category %q), want %v / %q", err, daraja.CategoryOf(err), tc.wantIs, tc.wantCat)
			}
			if got := daraja.RetryAfterOf(err); got != tc.wantRetry {
				t.Fatalf("retry after %v, want %v", got, tc.wantRetry)
			}
			if errors.Is(err, daraja.ErrNotSent) {
				t.Fatal("an answered request is reported as not sent")
			}
		})
	}
}

// A push answered with something unreadable may still have been queued: its outcome is unknown, never "not sent".
func TestSTKPush_AnUnreadableAnswerIsAnUnknownOutcome(t *testing.T) {
	for name, body := range map[string]string{"invalid json": `{oops`, "no checkout id": `{"ResponseCode":"0"}`} {
		t.Run(name, func(t *testing.T) {
			f := &fakeDaraja{push: queryAnswer(200, body, nil)}
			c, _ := newClient(t, f)
			_, err := c.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
			if !errors.Is(err, daraja.ErrOutcomeUnknown) || errors.Is(err, daraja.ErrNotSent) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestSTKPush_ARejectedResponseCodeIsARejection(t *testing.T) {
	f := &fakeDaraja{push: queryAnswer(200, `{"ResponseCode":"1","CheckoutRequestID":"x"}`, nil)}
	c, _ := newClient(t, f)
	_, err := c.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
	if !errors.Is(err, daraja.ErrRejected) || daraja.CategoryOf(err) != daraja.CatRejected {
		t.Fatalf("err = %v", err)
	}
}

// A connection that could not be made never reached Daraja: the push may be sent again.
func TestSTKPush_AConnectionThatFailsIsNotSent(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there now
	c, err := daraja.New(testConfig("http://"+addr), &http.Client{Timeout: 2 * time.Second}, clock.NewManual(at))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
	if !errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("err = %v, want not sent", err)
	}
}

// A request that timed out may have reached Daraja: never "not sent".
func TestSTKPush_ATimeoutIsAnUnknownOutcome(t *testing.T) {
	release := make(chan struct{})
	f := &fakeDaraja{push: func(w http.ResponseWriter, _ map[string]any) { <-release }}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(func() { close(release); srv.Close() })
	hc := srv.Client()
	hc.Timeout = 200 * time.Millisecond
	c, err := daraja.New(testConfig(srv.URL), hc, clock.NewManual(at))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
	if !errors.Is(err, daraja.ErrOutcomeUnknown) || errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("err = %v, want outcome unknown", err)
	}
}

// A token revoked early is refreshed once; a second 401 is a credentials problem, and nothing was processed.
func TestCall_A401IsAskedOnceMoreWithAFreshTokenThenIsAuth(t *testing.T) {
	var pushes atomic.Int32
	f := &fakeDaraja{push: func(w http.ResponseWriter, b map[string]any) {
		if pushes.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		accepted(w, b)
	}}
	c, _ := newClient(t, f)
	req := daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"}
	if _, err := c.STKPush(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if f.tokens.Load() != 2 || pushes.Load() != 2 {
		t.Fatalf("tokens %d pushes %d, want 2 and 2", f.tokens.Load(), pushes.Load())
	}

	always := &fakeDaraja{push: queryAnswer(http.StatusUnauthorized, "", nil)}
	c2, _ := newClient(t, always)
	_, err := c2.STKPush(context.Background(), req)
	if !errors.Is(err, daraja.ErrAuth) || !errors.Is(err, daraja.ErrNotSent) || daraja.CategoryOf(err) != daraja.CatAuth {
		t.Fatalf("err = %v, want auth (not sent)", err)
	}
}

func TestCall_RefusedCredentialsAtTheTokenEndpointAreAuthAndNotSent(t *testing.T) {
	var pushes atomic.Int32
	f := &fakeDaraja{push: func(w http.ResponseWriter, b map[string]any) { pushes.Add(1); accepted(w, b) }}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	cfg := testConfig(srv.URL)
	cfg.ConsumerSecret = "wrong"
	c, err := daraja.New(cfg, srv.Client(), clock.NewManual(at))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
	if daraja.CategoryOf(err) != daraja.CatAuth || !errors.Is(err, daraja.ErrNotSent) || pushes.Load() != 0 {
		t.Fatalf("err = %v, pushes %d", err, pushes.Load())
	}
	if strings.Contains(err.Error(), "wrong") || strings.Contains(err.Error(), "ck") {
		t.Fatalf("credentials in the error: %v", err)
	}
}

// Callers that all saw the same token refused fetch one new token between them, not one each.
func TestCall_ConcurrentCallersShareOneTokenRefresh(t *testing.T) {
	var firstToken atomic.Bool
	f := &fakeDaraja{}
	f.query = func(w http.ResponseWriter, _ map[string]any) {
		if auth, _ := f.lastAuth.Load().(string); auth == "Bearer tok-1" {
			firstToken.Store(true)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ResultCode":"0"}`))
	}
	c, _ := newClient(t, f)
	if _, err := c.STKQuery(context.Background(), "warm"); err != nil { // tok-1 refused, tok-2 cached
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.STKQuery(context.Background(), "ws"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if !firstToken.Load() || f.tokens.Load() != 2 {
		t.Fatalf("tokens fetched %d, want 2", f.tokens.Load())
	}
}

type recGuard struct {
	mu       sync.Mutex
	refuse   error
	acquired []daraja.Op
	outcomes []daraja.Outcome
}

func (g *recGuard) Acquire(_ context.Context, op daraja.Op) (func(daraja.Outcome), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refuse != nil {
		return nil, g.refuse
	}
	g.acquired = append(g.acquired, op)
	return func(o daraja.Outcome) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.outcomes = append(g.outcomes, o)
	}, nil
}

type recObserver struct {
	mu  sync.Mutex
	ops []string
}

func (o *recObserver) ObserveDaraja(op daraja.Op, out daraja.Outcome, _ time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ops = append(o.ops, string(op)+":"+string(out.Category))
}

// Every request, the token included, goes through the guard, which hears how it went; a refusal sends nothing.
func TestGuard_EveryRequestIsAcquiredAndARefusalSendsNothing(t *testing.T) {
	f := &fakeDaraja{query: queryAnswer(503, `{"errorCode":"503.001.01"}`, nil)}
	c, _ := newClient(t, f)
	g := &recGuard{}
	obs := &recObserver{}
	c.WithGuard(g).WithObserver(obs)
	if _, err := c.STKQuery(context.Background(), "ws"); !errors.Is(err, daraja.ErrUnavailable) {
		t.Fatal(err)
	}
	if len(g.acquired) != 2 || g.acquired[0] != daraja.OpOAuth || g.acquired[1] != daraja.OpSTKQuery {
		t.Fatalf("acquired %v", g.acquired)
	}
	if len(g.outcomes) != 2 || g.outcomes[0].Category != "" || g.outcomes[1].Category != daraja.CatUnavailable || g.outcomes[1].HTTPStatus != 503 {
		t.Fatalf("outcomes %+v", g.outcomes)
	}
	if strings.Join(obs.ops, ",") != "oauth:,stk_query:unavailable" {
		t.Fatalf("observed %v", obs.ops)
	}

	var pushes atomic.Int32
	f2 := &fakeDaraja{push: func(w http.ResponseWriter, b map[string]any) { pushes.Add(1); accepted(w, b) }}
	c2, _ := newClient(t, f2)
	c2.WithGuard(&recGuard{refuse: daraja.Refused(daraja.OpSTKPush, daraja.CatNotSent, time.Second, "circuit open")})
	_, err := c2.STKPush(context.Background(), daraja.STKPushRequest{MSISDN: "254712345678", AmountKES: 10, AccountRef: "A"})
	if !errors.Is(err, daraja.ErrNotSent) || daraja.RetryAfterOf(err) != time.Second || pushes.Load() != 0 || f2.tokens.Load() != 0 {
		t.Fatalf("err %v pushes %d tokens %d", err, pushes.Load(), f2.tokens.Load())
	}
	cooldown := daraja.Refused(daraja.OpSTKPush, daraja.CatThrottled, 5*time.Second, "cooldown")
	if !errors.Is(cooldown, daraja.ErrThrottled) || !errors.Is(cooldown, daraja.ErrNotSent) {
		t.Fatalf("a cooldown refusal must be throttled and not sent: %v", cooldown)
	}
}

// The STK query's "still processing" 500 shows Daraja working: it must not count towards opening the circuit.
func TestGuard_StillProcessingIsNotAnOutage(t *testing.T) {
	f := &fakeDaraja{query: queryAnswer(500, `{"errorCode":"500.001.1001"}`, nil)}
	c, _ := newClient(t, f)
	g := &recGuard{}
	c.WithGuard(g)
	if st, err := c.STKQuery(context.Background(), "ws"); err != nil || st.State != daraja.Pending {
		t.Fatal(st, err)
	}
	if last := g.outcomes[len(g.outcomes)-1]; last.Category != "" {
		t.Fatalf("outcome %+v", last)
	}
}

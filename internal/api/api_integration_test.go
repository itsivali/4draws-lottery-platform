//go:build integration

package api_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
	"github.com/itsivali/4draws-lottery-platform/internal/aml"
	"github.com/itsivali/4draws-lottery-platform/internal/api"
	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/complaints"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/dataexport"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/finance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/kyc"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/metrics"
	"github.com/itsivali/4draws-lottery-platform/internal/notices"
	"github.com/itsivali/4draws-lottery-platform/internal/oversight"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/paybill"
	"github.com/itsivali/4draws-lottery-platform/internal/payouts"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/challenge"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/config"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/idempotency"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/ratelimit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testvalkey"
	"github.com/itsivali/4draws-lottery-platform/internal/raffle"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
	"github.com/itsivali/4draws-lottery-platform/internal/testcredit"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// payQueue stands in for River for payment jobs: the API tests only check what was enqueued.
type payQueue struct {
	mu   sync.Mutex
	jobs []string
}

func (q *payQueue) EnqueuePush(_ context.Context, _ pgx.Tx, id string) error {
	return q.add("push:" + id)
}
func (q *payQueue) EnqueueVerify(_ context.Context, _ pgx.Tx, id string, src payments.VerifySource) error {
	return q.add("verify:" + string(src) + ":" + id)
}

func (q *payQueue) EnqueueClaimCheck(_ context.Context, _ pgx.Tx, id string) error {
	return q.add("claim:" + id)
}
func (q *payQueue) EnqueueC2B(_ context.Context, _ pgx.Tx, id string, src payments.VerifySource) error {
	return q.add("c2b:" + string(src) + ":" + id)
}

func (q *payQueue) add(s string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, s)
	return nil
}

const callbackPath = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type fakeOIDC struct{}

func (fakeOIDC) VerifyIDToken(_ context.Context, _, token, nonce string) (string, error) {
	sub, ok := strings.CutPrefix(token, "ok:")
	if !ok || nonce != "n1" {
		return "", errors.New("bad token")
	}
	return sub, nil
}

// VerifyIDTokenClaims gives the token's claims: "ok:<sub>", optionally followed by ";email=<address>" (an address
// Google has verified), ";unverified" (it has not) and ";hd=<domain>" (a Google Workspace account).
func (f fakeOIDC) VerifyIDTokenClaims(ctx context.Context, provider, token, nonce string) (jwt.MapClaims, error) {
	parts := strings.Split(token, ";")
	sub, err := f.VerifyIDToken(ctx, provider, parts[0], nonce)
	if err != nil {
		return nil, err
	}
	claims := jwt.MapClaims{"sub": sub}
	for _, p := range parts[1:] {
		switch {
		case strings.HasPrefix(p, "email="):
			claims["email"] = strings.TrimPrefix(p, "email=")
			if _, set := claims["email_verified"]; !set {
				claims["email_verified"] = true
			}
		case p == "unverified":
			claims["email_verified"] = false
		case strings.HasPrefix(p, "hd="):
			claims["hd"] = strings.TrimPrefix(p, "hd=")
		}
	}
	return claims, nil
}

// kycQueue stands in for River: it remembers enqueued checks so a test can run them when it chooses.
type kycQueue struct {
	mu      sync.Mutex
	pending []string
	process func(context.Context, string) error
}

func (q *kycQueue) EnqueueVerify(_ context.Context, _ pgx.Tx, checkID, _ string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, checkID)
	return nil
}

func (q *kycQueue) EnqueueReviewNotice(context.Context, pgx.Tx, string, string) error { return nil }

// drain runs every queued verification job, as the worker would.
func (e *env) drainKYC(t *testing.T) {
	t.Helper()
	e.enq.mu.Lock()
	jobs := e.enq.pending
	e.enq.pending = nil
	e.enq.mu.Unlock()
	for _, id := range jobs {
		if err := e.enq.process(context.Background(), id); err != nil {
			t.Fatalf("kyc job %s: %v", id, err)
		}
	}
}

type env struct {
	pool  *pgxpool.Pool
	clk   *clock.Manual
	kyc   *kyc.Mock
	vk    *testvalkey.Server
	srv   *httptest.Server
	live  *payments.Live
	enq   *kycQueue
	pay   *payQueue
	staff *fakeStaff
	deps  api.Deps
	// mail holds what the data-export service sent (ADR 0038)
	mail *outbox
	keys int
	// header is sent with every request (a test playing the edge, such as Cloudflare's CF-IPCountry)
	header map[string]string
	// darajaCalls counts every request made to the Daraja mock
	darajaCalls *atomic.Int64
}

type apiDeps = api.Deps

func setup(t *testing.T) *env {
	t.Helper()
	return setupWith(t, nil)
}

// setupWith is setup with a chance to change the dependencies before the server starts.
func setupWith(t *testing.T, mutate func(*apiDeps)) *env {
	t.Helper()
	pool := testpg.Pool(t, "app_api")
	vk := testvalkey.Start(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	clk := clock.NewManual(time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC))
	aw := audit.NewWriter()
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	kr, _ := crypto.NewKeyring(1, map[byte][]byte{1: k})
	mock := kyc.NewMock()
	enq := &kycQueue{}
	pay := &payQueue{}
	dmock := darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
		C2BShortCode: "600982", B2CShortCode: "600992", Initiator: "i", SecurityCredential: "c"})
	darajaCalls := &atomic.Int64{}
	dm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { darajaCalls.Add(1); dmock.ServeHTTP(w, r) }))
	t.Cleanup(dm.Close)
	dc, err := daraja.New(daraja.Config{BaseURL: dm.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
		CallbackURL: "http://api/hooks/mpesa/stk/" + callbackPath}, dm.Client(), clk)
	if err != nil {
		t.Fatal(err)
	}
	if dc, err = dc.WithC2B(daraja.C2BConfig{ShortCode: "600982", Initiator: "i", SecurityCredential: "c",
		ResultURL: "http://api/hooks/c2b/" + callbackPath + "/status-result", TimeoutURL: "http://api/hooks/c2b/" + callbackPath + "/status-timeout"}); err != nil {
		t.Fatal(err)
	}
	if dc, err = dc.WithB2C(daraja.B2CConfig{ShortCode: "600992", Initiator: "i", SecurityCredential: "c",
		ResultURL: "http://api/hooks/b2c/" + callbackPath + "/result", TimeoutURL: "http://api/hooks/b2c/" + callbackPath + "/timeout",
		StatusResultURL: "http://api/hooks/b2c/" + callbackPath + "/status-result", StatusTimeoutURL: "http://api/hooks/b2c/" + callbackPath + "/status-timeout"}); err != nil {
		t.Fatal(err)
	}
	ids := identity.NewService(pool, clk, fakeOIDC{}, aw, identity.Config{
		AuthKey: []byte("0123456789abcdef0123456789abcdef"), TokenKey: priv, Issuer: "lottery", Audience: "lottery-api",
		AccessTTL: 10 * time.Minute, RefreshTTL: 30 * 24 * time.Hour, DeviceCap: 2,
	})
	rgs := rg.NewService(pool, clk, aw, rg.Config{CoolingOff: 24 * time.Hour})
	ls := ledger.NewStore()
	listenCfg := pool.Config().ConnConfig.Copy()
	live := payments.NewLive(func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, listenCfg) }, payments.LiveConfig{})
	go live.Run(t.Context())
	// the back office acts through services on a pool with the worker's role, as in production
	staffCfg := pool.Config().Copy()
	staffCfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE app_worker")
		return err
	}
	staffPool, err := pgxpool.NewWithConfig(context.Background(), staffCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(staffPool.Close)
	sIDs := identity.NewService(staffPool, clk, fakeOIDC{}, aw, identity.Config{
		AuthKey: []byte("0123456789abcdef0123456789abcdef"), TokenKey: priv, Issuer: "lottery", Audience: "lottery-api",
		AccessTTL: 10 * time.Minute, RefreshTTL: 30 * 24 * time.Hour, DeviceCap: 2,
	})
	sRG := rg.NewService(staffPool, clk, aw, rg.Config{CoolingOff: 24 * time.Hour})
	// the operating mode as the deployed demo runs it (ADR 0027): sandbox, so every money path asks and is allowed
	gate := compliance.NewGate(pool, clk, aw, compliance.Config{Mode: compliance.Sandbox})
	sGate := compliance.NewGate(staffPool, clk, aw, compliance.Config{Mode: compliance.Sandbox})
	monitor := aml.NewService(pool, clk, aw) // its holds, as the players' services see them (ADR 0033)
	sTickets := tickets.NewService(staffPool, clk, sIDs, sRG, wallet.NewService(ls), ls, aw, wallet.ErrInsufficientFunds).WithGate(sGate).
		WithSpendLimits(tickets.SpendLimitsFrom(sRG, draws.WonSince))
	pTickets := tickets.NewService(pool, clk, ids, rgs, wallet.NewService(ls), ls, aw, wallet.ErrInsufficientFunds).WithGate(gate).
		WithSpendLimits(tickets.SpendLimitsFrom(rgs, draws.WonSince)) // as internal/app wires it
	staffServices := api.StaffServices{
		AML:      aml.NewService(staffPool, clk, aw),
		Identity: sIDs,
		KYC:      kyc.NewService(staffPool, clk, mock, kr, []byte("0123456789abcdef0123456789abcdef"), aw, enq),
		Payments: payments.NewService(staffPool, clk, dc, pay, sIDs, sRG, wallet.NewService(ls), ls, aw, payments.Config{}).WithGate(sGate).
			WithCreditHook(sTickets), // as internal/app wires it: a credited top-up buys the tickets it was ordered for (ADR 0057)
		Draws:    draws.NewService(staffPool, clk, kr, drawBeacon{}, ls),
		Payouts:  payouts.NewService(staffPool, clk, dc, payoutQueue{pay}, sIDs, wallet.NewService(ls), ls, aw, payouts.Config{}, wallet.ErrInsufficientFunds).WithGate(sGate),
		Tickets:  sTickets,
		Jackpots: jackpots.NewService(staffPool, clk, ls, aw),
		Audit:    aw,
		// the chain as the app keys it, on the database's clock as in the app (audit rows are dated by the database)
		AuditChain: audit.NewChain(staffPool, clock.Postgres{}, audit.ChainKey([]byte("0123456789abcdef0123456789abcdef"))),
		Register:   compliance.NewRegister(staffPool, clk, aw),
		Complaints: complaints.NewService(staffPool, clk, aw),
		Regulator:  regulator.NewService(staffPool, clk, aw, nil),
		TestCredit: testcredit.NewService(staffPool, sGate, wallet.NewService(ls), aw),
		Raffle:     raffle.NewService(staffPool, clk, sGate, draws.NewService(staffPool, clk, kr, drawBeacon{}, ls), aw),
		// the paybill's addresses, registered with the Daraja mock (its paybill is 600982)
		Paybill: paybill.New(staffPool, dc, aw, config.Payments{BaseURL: config.SandboxURL, C2BShortCode: "600982",
			CallbackPath: strings.Repeat("h", 24), PublicURL: "https://api.4draws.test"}),
		Gate:      sGate,
		Members:   staff.NewService(staffPool, clk, staffIDTokens{}, aw, []byte("staff-pepper")),
		Metrics:   metrics.NewService(staffPool, clk),
		Finance:   finance.NewService(staffPool, clk, aw),
		Oversight: oversight.NewService(staffPool, clk, oversight.Settings{Daraja: "sandbox", SandboxSettlement: true}),
		RG:        sRG,
		// the alert watch as the worker runs it, without a channel: tests raise alerts through Watch and read them back
		Alerts: alerts.NewService(staffPool, clk, nil, aw, alerts.Config{},
			alerts.TopUpsCheck(staffPool, clk, payments.DefaultExpiry, alerts.DefaultThresholds()),
			alerts.PaybillCheck(staffPool, clk, alerts.DefaultThresholds()),
			alerts.PayoutsCheck(staffPool, clk, alerts.DefaultThresholds()),
			alerts.JobsCheck(staffPool, clk, alerts.DefaultThresholds()),
			alerts.KYCQueueCheck(staffPool, clk, alerts.DefaultThresholds()),
			alerts.ClosuresCheck(staffPool, clk, alerts.DefaultThresholds()),
			alerts.RegisterCheck(staffPool, clk),
			alerts.ComplaintsCheck(staffPool, clk)),
	}
	staffAuth := &fakeStaff{members: map[string]staff.Member{}}
	deps := api.Deps{
		Staff:         staffAuth,
		StaffServices: staffServices,
		Identity:      ids,
		KYC:           kyc.NewService(pool, clk, mock, kr, []byte("0123456789abcdef0123456789abcdef"), aw, enq),
		RG:            rgs,
		Payments: payments.NewService(pool, clk, dc, pay, ids, rgs, wallet.NewService(ls), ls, aw, payments.Config{}).WithC2B(dc, payments.C2BConfig{ShortCode: "600982"}).
			WithGate(gate).WithHolds(monitor).WithCreditHook(pTickets),
		Live:     live,
		Tickets:  pTickets,
		Jackpots: jackpots.NewService(pool, clk, ls, aw),
		Draws:    draws.NewService(pool, clk, kr, drawBeacon{}, ls),
		Payouts: payouts.NewService(pool, clk, dc, payoutQueue{pay}, ids, wallet.NewService(ls), ls, aw, payouts.Config{},
			wallet.ErrInsufficientFunds).WithGate(gate).WithHolds(monitor),
		Gate:         gate,
		Complaints:   complaints.NewService(pool, clk, aw),
		Notices:      notices.NewService(pool, clk),
		Wallet:       wallet.NewReader(pool),
		CallbackPath: callbackPath,
		Challenges:   challenge.NewStore(vk.Client(t), 5*time.Minute),
		Idem:         idempotency.NewStore(pool),
		Limiter:      ratelimit.New(vk.Client(t)),
		Health:       api.NewHealth(pool, ratelimit.New(vk.Client(t))),
	}
	mailbox := &outbox{}
	deps.DataExport = dataexport.NewService(pool, clk, aw, deps.KYC, mailbox)
	if mutate != nil {
		mutate(&deps)
	}
	if deps.GeoCountryHeader != "" && deps.Geo == nil { // a test asking for the location signal gets the live policy (ADR 0031)
		deps.Geo = compliance.NewGeo(pool, clk, true)
	}
	srv := httptest.NewServer(httpx.NewRouterWith(pool, api.Mount(deps)))
	enq.process = func(ctx context.Context, id string) error { return deps.KYC.Process(ctx, id) }
	t.Cleanup(srv.Close)
	t.Cleanup(live.Close) // before srv.Close (cleanups run last-in first-out), so open streams end
	return &env{pool: pool, clk: clk, kyc: mock, vk: vk, srv: srv, live: live, enq: enq, pay: pay, staff: staffAuth, deps: deps, mail: mailbox, darajaCalls: darajaCalls}
}

type resp struct {
	Code   int
	Header http.Header
	Body   map[string]any
	Raw    string
}

func (e *env) do(t *testing.T, method, path, token string, body any) resp {
	t.Helper()
	e.keys++
	return e.doKey(t, method, path, token, fmt.Sprintf("key-%d", e.keys), body)
}

func (e *env) doKey(t *testing.T, method, path, token, key string, body any) resp {
	t.Helper()
	var rd io.Reader = http.NoBody
	if s, ok := body.(string); ok {
		rd = strings.NewReader(s)
	} else if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, e.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range e.header {
		req.Header.Set(k, v)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	raw, _ := io.ReadAll(r.Body)
	out := resp{Code: r.StatusCode, Header: r.Header, Raw: string(raw)}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

var seq int

func (e *env) msisdn() string { seq++; return fmt.Sprintf("07%08d", seq) }

var emailSeq int

func (e *env) email() string { emailSeq++; return fmt.Sprintf("player%d@example.com", emailSeq) }

type session struct{ access, refresh, fp, msisdn, email string }

const strongPassword = "correct horse battery"

func (e *env) signIn(t *testing.T) session {
	t.Helper()
	m := e.msisdn()
	fp := fmt.Sprintf("fp-%d", seq)
	email := e.email()
	r := e.do(t, http.MethodPost, "/v1/auth/signup", "", map[string]any{
		"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true,
		"msisdn": m, "email": email, "password": strongPassword, "device": map[string]any{"fingerprint": fp, "platform": "android"},
	})
	if r.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", r.Code, r.Raw)
	}
	norm, _ := identity.NormalizeMSISDN(m)
	return session{access: r.Body["access_token"].(string), refresh: r.Body["refresh_token"].(string), fp: fp, msisdn: norm, email: email}
}

func TestAPI_SignInRefreshAndLogoutFlow(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	if r := e.do(t, http.MethodGet, "/v1/kyc", s.access, nil); r.Code != http.StatusOK || r.Body["status"] != "none" {
		t.Fatalf("authenticated call: %d %s", r.Code, r.Raw)
	}
	r := e.do(t, http.MethodPost, "/v1/auth/refresh", "", map[string]any{"refresh_token": s.refresh, "device_fingerprint": s.fp})
	if r.Code != http.StatusOK || r.Body["refresh_token"] == s.refresh {
		t.Fatalf("refresh: %d %s", r.Code, r.Raw)
	}
	newAccess := r.Body["access_token"].(string)
	if r := e.do(t, http.MethodPost, "/v1/auth/logout", newAccess, nil); r.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", r.Code)
	}
	if r := e.do(t, http.MethodGet, "/v1/kyc", newAccess, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("token still valid after logout: %d", r.Code)
	}
	// replaying the first refresh token is a reuse and must be refused
	if r := e.do(t, http.MethodPost, "/v1/auth/refresh", "", map[string]any{"refresh_token": s.refresh, "device_fingerprint": s.fp}); r.Code != http.StatusUnauthorized {
		t.Fatalf("reused refresh token: %d", r.Code)
	}
}

type route struct{ method, path string }

var authedRoutes = []route{
	{http.MethodPost, "/v1/auth/sso/google/link"}, {http.MethodPost, "/v1/auth/password/change"}, {http.MethodPost, "/v1/auth/password/set"},
	{http.MethodGet, "/v1/kyc"}, {http.MethodPost, "/v1/kyc"},
	{http.MethodGet, "/v1/rg/limits"}, {http.MethodPut, "/v1/rg/limits"},
	{http.MethodPost, "/v1/rg/timeout"}, {http.MethodPost, "/v1/rg/self-exclusion"},
	{http.MethodPost, "/v1/payments/topups"}, {http.MethodGet, "/v1/payments/0192f000-0000-7000-8000-000000000000"},
	{http.MethodPost, "/v1/tickets"}, {http.MethodGet, "/v1/tickets"}, {http.MethodGet, "/v1/tickets/config"},
	{http.MethodGet, "/v1/tickets/0192f000-0000-7000-8000-000000000000"}, {http.MethodPost, "/v1/plays"},
	{http.MethodGet, "/v1/draws/0192f000-0000-7000-8000-000000000000/entries/mine"},
	{http.MethodPost, "/v1/payouts/withdrawals"}, {http.MethodGet, "/v1/payouts"},
	{http.MethodGet, "/v1/payouts/0192f000-0000-7000-8000-000000000000"},
	{http.MethodGet, "/v1/wallet"}, {http.MethodGet, "/v1/account"}, {http.MethodPost, "/v1/account/closure"}, {http.MethodPut, "/v1/account/email"}, {http.MethodPost, "/v1/account/email/verification"},
	{http.MethodGet, "/v1/payments"},
	{http.MethodPost, "/v1/auth/logout"}, // last: it ends the session used for the valid-token check
}

func TestAPI_EveryAuthenticatedRouteRefusesMissingBadAndRevokedTokens(t *testing.T) {
	e := setup(t)
	good := e.signIn(t)
	loggedOut := e.signIn(t)
	e.do(t, http.MethodPost, "/v1/auth/logout", loggedOut.access, nil)
	other := setup(t).signIn(t) // signed by a different server key

	for _, rt := range authedRoutes {
		for name, tok := range map[string]string{
			"no token": "", "garbage": "abc.def.ghi", "logged-out session": loggedOut.access, "foreign signature": other.access,
		} {
			if r := e.do(t, rt.method, rt.path, tok, `{}`); r.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with %s = %d, want 401", rt.method, rt.path, name, r.Code)
			}
		}
		if r := e.do(t, rt.method, rt.path, good.access, `{}`); r.Code == http.StatusUnauthorized {
			t.Errorf("%s %s rejected a valid token", rt.method, rt.path)
		}
	}
	// the token must be a Bearer credential
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.srv.URL+"/v1/kyc", http.NoBody)
	req.Header.Set("Authorization", good.access)
	req.Header.Set("Idempotency-Key", "x")
	r, _ := http.DefaultClient.Do(req)
	_ = r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Errorf("non-Bearer scheme accepted: %d", r.StatusCode)
	}
}

func TestAPI_EveryWriteRequiresAnIdempotencyKey(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	writes := append([]route{
		{http.MethodPost, "/v1/auth/signup"}, {http.MethodPost, "/v1/auth/login"},
		{http.MethodPost, "/v1/auth/refresh"}, {http.MethodPost, "/v1/auth/sso/google"}, {http.MethodPost, "/v1/auth/sso/google/signup"},
		{http.MethodPost, "/v1/auth/attestation/challenge"}, {http.MethodPost, "/v1/auth/password/forgot"}, {http.MethodPost, "/v1/auth/password/reset"},
		{http.MethodPost, "/v1/auth/email/verify"},
	}, authedRoutes...)
	for _, rt := range writes {
		if rt.method == http.MethodGet {
			continue
		}
		if r := e.doKey(t, rt.method, rt.path, s.access, "", `{}`); r.Code != http.StatusBadRequest {
			t.Errorf("%s %s without key = %d, want 400", rt.method, rt.path, r.Code)
		}
	}
}

func TestAPI_PlayersCannotSeeOrChangeEachOthersData(t *testing.T) {
	e := setup(t)
	e.kyc.Register("12345678", "Jane Wanjiru Kamau", time.Date(1990, 5, 17, 0, 0, 0, 0, time.UTC))
	a, b := e.signIn(t), e.signIn(t)

	if r := e.do(t, http.MethodPost, "/v1/kyc", a.access, map[string]any{"national_id": "12345678", "full_name": "Jane Wanjiru Kamau", "date_of_birth": "1990-05-17"}); r.Code != http.StatusAccepted || r.Body["status"] != "pending" {
		t.Fatalf("A KYC submit: %d %s", r.Code, r.Raw)
	}
	e.drainKYC(t)
	if r := e.do(t, http.MethodGet, "/v1/kyc", a.access, nil); r.Body["status"] != "verified" {
		t.Fatalf("A KYC after the job ran: %s", r.Raw)
	}
	e.do(t, http.MethodPut, "/v1/rg/limits", a.access, map[string]any{"period": "daily", "amount_kes": 500})
	e.do(t, http.MethodPost, "/v1/rg/self-exclusion", a.access, map[string]any{"term": "permanent"})

	if r := e.do(t, http.MethodGet, "/v1/kyc", b.access, nil); r.Body["status"] != "none" {
		t.Errorf("B sees A's KYC status: %s", r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/rg/limits", b.access, nil); strings.Contains(r.Raw, "500") {
		t.Errorf("B sees A's limits: %s", r.Raw)
	}
	// B cannot name A as the target of an action: any user_id in a body is an unknown field
	for _, rt := range []struct {
		path string
		body map[string]any
	}{
		{"/v1/kyc", map[string]any{"national_id": "99999999", "full_name": "Bob Builder", "date_of_birth": "1990-01-01", "user_id": "someone"}},
		{"/v1/rg/limits", map[string]any{"period": "daily", "amount_kes": 1, "user_id": "someone"}},
		{"/v1/rg/timeout", map[string]any{"duration": "24h", "user_id": "someone"}},
		{"/v1/rg/self-exclusion", map[string]any{"term": "6m", "user_id": "someone"}},
	} {
		method := http.MethodPost
		if rt.path == "/v1/rg/limits" {
			method = http.MethodPut
		}
		if r := e.do(t, method, rt.path, b.access, rt.body); r.Code != http.StatusBadRequest {
			t.Errorf("%s with user_id = %d, want 400", rt.path, r.Code)
		}
	}
	var excluded int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM rg.restrictions`).Scan(&excluded)
	if excluded != 1 {
		t.Errorf("%d restrictions exist, want only A's", excluded)
	}
	// a path-embedded id must not exist either
	if r := e.do(t, http.MethodGet, "/v1/kyc/"+"00000000-0000-7000-8000-000000000001", b.access, nil); r.Code != http.StatusNotFound {
		t.Errorf("per-id KYC route exists: %d", r.Code)
	}
}

func TestAPI_ReplayedRequestsReturnTheStoredResponseWithoutRepeatingTheEffect(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	body := map[string]any{"duration": "24h"}
	r1 := e.doKey(t, http.MethodPost, "/v1/rg/timeout", s.access, "same-key", body)
	r2 := e.doKey(t, http.MethodPost, "/v1/rg/timeout", s.access, "same-key", body)
	if r1.Code != http.StatusNoContent || r2.Code != http.StatusNoContent || r2.Header.Get("Idempotent-Replay") != "true" {
		t.Fatalf("codes %d/%d replay=%q", r1.Code, r2.Code, r2.Header.Get("Idempotent-Replay"))
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM rg.restrictions`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d restrictions after a replay, want 1", n)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/rg/timeout", s.access, "same-key", map[string]any{"duration": "7d"}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("same key with a different body = %d, want 422", r.Code)
	}
}

func TestAPI_LoginGuessingIsStoppedPerNumberAndFailsClosedWithoutValkey(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	login := func(pw string) resp {
		return e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{
			"msisdn": s.msisdn, "email": e.email(), "password": pw, "device": map[string]any{"fingerprint": s.fp, "platform": "android"},
		})
	}
	for i := 1; i <= 10; i++ {
		if r := login("not the password " + fmt.Sprint(i)); r.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d = %d, want 401", i, r.Code)
		}
	}
	r := login(strongPassword) // even the right password is refused once the budget for this number is spent
	if r.Code != http.StatusTooManyRequests || r.Header.Get("Retry-After") == "" {
		t.Fatalf("11th attempt: %d retry-after=%q, want 429", r.Code, r.Header.Get("Retry-After"))
	}
	e.vk.Stop()
	if r := e.do(t, http.MethodPost, "/v1/auth/signup", "", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": e.msisdn(), "email": e.email(), "password": strongPassword, "device": map[string]any{"fingerprint": "x", "platform": "android"}}); r.Code != http.StatusServiceUnavailable {
		t.Fatalf("Valkey down: %d, want 503 (fail closed)", r.Code)
	}
}

// A patient guesser who waits out each hour still gets no more than 30 tries a day at one number.
func TestAPI_LoginGuessingIsCappedPerNumberPerDay(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	key, err := identity.NormalizeMSISDN(s.msisdn)
	if err != nil {
		t.Fatal(err)
	}
	vk := e.vk.Client(t)
	hourPassed := func() { // the hourly window lapses; the daily one does not
		if err := vk.Do(context.Background(), vk.B().Del().Key("rl:login:msisdn:"+key).Build()).Error(); err != nil {
			t.Fatal(err)
		}
	}
	login := func(pw string) resp {
		return e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{
			"msisdn": s.msisdn, "email": e.email(), "password": pw, "device": map[string]any{"fingerprint": s.fp, "platform": "android"},
		})
	}
	for i := 1; i <= 30; i++ {
		if r := login("not the password " + fmt.Sprint(i)); r.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d = %d, want 401", i, r.Code)
		}
		if i%10 == 0 {
			hourPassed()
		}
	}
	if r := login(strongPassword); r.Code != http.StatusTooManyRequests {
		t.Fatalf("31st attempt in a day: %d, want 429", r.Code)
	}
}

func TestAPI_SignupIsRateLimitedPerNumber(t *testing.T) {
	e := setup(t)
	m := e.msisdn()
	var last int
	for i := range 6 {
		last = e.do(t, http.MethodPost, "/v1/auth/signup", "", map[string]any{
			"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true,
			"msisdn": m, "email": e.email(), "password": fmt.Sprintf("claim password %d", i), "device": map[string]any{"fingerprint": fmt.Sprintf("claimer-%d", i), "platform": "android"},
		}).Code
		if i < 5 && last != http.StatusCreated {
			t.Fatalf("claim %d = %d, want 201", i, last)
		}
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("6th claim of one number = %d, want 429", last)
	}
}

func TestAPI_LoginAndPasswordChange(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	dev := map[string]any{"fingerprint": s.fp, "platform": "android"}
	r := e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{"msisdn": s.msisdn, "email": e.email(), "password": strongPassword, "device": dev})
	if r.Code != http.StatusOK || r.Body["access_token"] == nil {
		t.Fatalf("login: %d %s", r.Code, r.Raw)
	}
	other := r.Body["access_token"].(string)
	for name, body := range map[string]map[string]any{
		"wrong current": {"current_password": "nope nope nope", "new_password": "a brand new passphrase"},
		"weak new":      {"current_password": strongPassword, "new_password": "password"},
		"unknown field": {"current_password": strongPassword, "new_password": "a brand new passphrase", "user_id": "x"},
	} {
		want := map[string]int{"wrong current": 403, "weak new": 400, "unknown field": 400}[name]
		if got := e.do(t, http.MethodPost, "/v1/auth/password/change", s.access, body); got.Code != want {
			t.Errorf("%s: %d, want %d (%s)", name, got.Code, want, got.Raw)
		}
	}
	if c := e.do(t, http.MethodPost, "/v1/auth/password/change", s.access, map[string]any{"current_password": strongPassword, "new_password": "a brand new passphrase"}); c.Code != 204 {
		t.Fatalf("change: %d %s", c.Code, c.Raw)
	}
	if got := e.do(t, http.MethodGet, "/v1/kyc", other, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("another session survived the password change: %d", got.Code)
	}
	if got := e.do(t, http.MethodGet, "/v1/kyc", s.access, nil); got.Code != http.StatusOK {
		t.Errorf("the session that changed it was ended: %d", got.Code)
	}
	if got := e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{"msisdn": s.msisdn, "email": e.email(), "password": strongPassword, "device": dev}); got.Code != http.StatusUnauthorized {
		t.Errorf("old password still works: %d", got.Code)
	}
}

func TestAPI_ErrorMapping(t *testing.T) {
	e := setup(t)
	cases := []struct {
		name   string
		method string
		path   string
		body   any
		want   int
	}{
		{"invalid number", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "12345", "email": e.email(), "password": strongPassword, "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 400},
		{"weak password", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "0712345678", "email": e.email(), "password": "password", "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 400},
		{"missing device fingerprint", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "0712345678", "email": e.email(), "password": strongPassword, "device": map[string]any{"platform": "android"}}, 400},
		{"unknown field", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "0712345678", "email": e.email(), "password": strongPassword, "admin": true}, 400},
		{"not json", http.MethodPost, "/v1/auth/signup", "hello", 400},
		{"oversized body", http.MethodPost, "/v1/auth/signup", `{"msisdn":"` + strings.Repeat("1", 2<<20) + `"}`, 413},
		{"signup without an email address", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "0712345678", "password": strongPassword, "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 400},
		{"signup with a bad email address", http.MethodPost, "/v1/auth/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": "0712345678", "email": "not an address", "password": strongPassword, "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 400},
		{"forgot without an address", http.MethodPost, "/v1/auth/password/forgot", map[string]any{"email": ""}, 400},
		{"reset with an unknown link", http.MethodPost, "/v1/auth/password/reset", map[string]any{"token": "nope", "new_password": strongPassword}, 410},
		{"unknown account", http.MethodPost, "/v1/auth/login", map[string]any{"msisdn": "0712345678", "email": e.email(), "password": strongPassword, "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 401},
		{"unknown sso provider", http.MethodPost, "/v1/auth/sso/facebook", map[string]any{"id_token": "x", "nonce": "n1"}, 404},
		{"unlinked sso", http.MethodPost, "/v1/auth/sso/google", map[string]any{"id_token": "ok:nobody", "nonce": "n1"}, 409},
		{"sso sign-up with a bad number", http.MethodPost, "/v1/auth/sso/google/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "id_token": "ok:nobody", "nonce": "n1", "msisdn": "12345", "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 400},
		{"sso sign-up with a bad token", http.MethodPost, "/v1/auth/sso/google/signup", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "id_token": "forged", "nonce": "n1", "msisdn": "0712345672", "device": map[string]any{"fingerprint": "f", "platform": "android"}}, 401},
		{"sso sign-up with an unknown provider", http.MethodPost, "/v1/auth/sso/facebook/signup", map[string]any{"id_token": "x", "nonce": "n1", "msisdn": "0712345678"}, 404},
		{"bad refresh token", http.MethodPost, "/v1/auth/refresh", map[string]any{"refresh_token": "nope", "device_fingerprint": "f"}, 401},
	}
	for _, c := range cases {
		r := e.do(t, c.method, c.path, "", c.body)
		if r.Code != c.want {
			t.Errorf("%s: %d, want %d (%s)", c.name, r.Code, c.want, r.Raw)
		}
		if r.Code >= 400 && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/problem+json") {
			t.Errorf("%s: error is not problem+json: %q", c.name, r.Header.Get("Content-Type"))
		}
	}
}

func TestAPI_KYCErrorMapping(t *testing.T) {
	e := setup(t)
	e.kyc.Register("12345678", "Jane Wanjiru Kamau", time.Date(1990, 5, 17, 0, 0, 0, 0, time.UTC))
	a, b := e.signIn(t), e.signIn(t)
	submit := func(tok string, id, name, dob string) resp {
		return e.do(t, http.MethodPost, "/v1/kyc", tok, map[string]any{"national_id": id, "full_name": name, "date_of_birth": dob})
	}
	if r := submit(a.access, "abc", "Jane Doe", "1990-01-01"); r.Code != 400 {
		t.Errorf("invalid input: %d", r.Code)
	}
	if r := submit(a.access, "22222222", "Young Person", "2015-01-01"); r.Code != 403 {
		t.Errorf("underage: %d", r.Code)
	}
	if r := submit(a.access, "12345678", "Jane Wanjiru Kamau", "1990-05-17"); r.Code != 202 || r.Body["status"] != "pending" {
		t.Errorf("accepted for verification: %d %s", r.Code, r.Raw)
	}
	if r := submit(a.access, "12345678", "Jane Wanjiru Kamau", "1990-05-17"); r.Code != 409 {
		t.Errorf("resubmit while pending: %d", r.Code)
	}
	e.drainKYC(t)
	if r := e.do(t, http.MethodGet, "/v1/kyc", a.access, nil); r.Body["status"] != "verified" {
		t.Errorf("after the job: %s", r.Raw)
	}
	if r := submit(a.access, "12345678", "Jane Wanjiru Kamau", "1990-05-17"); r.Code != 409 {
		t.Errorf("already verified: %d", r.Code)
	}
	if r := submit(b.access, "12345678", "Jane Wanjiru Kamau", "1990-05-17"); r.Code != 409 {
		t.Errorf("duplicate id: %d", r.Code)
	}
	// a registry outage never fails the request: the submission stays pending and the queue retries
	e.kyc.FailNext(errors.New("down"))
	if r := submit(b.access, "33333333", "Some Body", "1990-01-01"); r.Code != 202 {
		t.Errorf("submission during an outage: %d", r.Code)
	}
	e.enq.mu.Lock()
	pending := e.enq.pending[0]
	e.enq.mu.Unlock()
	if err := e.enq.process(context.Background(), pending); err == nil {
		t.Error("the job should report the outage so it is retried")
	}
	if r := e.do(t, http.MethodGet, "/v1/kyc", b.access, nil); r.Body["status"] != "pending" {
		t.Errorf("status during the outage: %s", r.Raw)
	}
}

func TestAPI_ResponsibleGamingRoundTrip(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	if r := e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"period": "weekly", "amount_kes": 2000}); r.Code != 200 {
		t.Fatalf("set limit: %d %s", r.Code, r.Raw)
	}
	e.clk.Advance(time.Minute)
	e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"period": "weekly", "amount_kes": 5000})
	r := e.do(t, http.MethodGet, "/v1/rg/limits", s.access, nil)
	weekly := r.Body["limits"].(map[string]any)["weekly"].(map[string]any)
	if weekly["current"].(map[string]any)["amount_kes"] != float64(2000) || weekly["pending"].(map[string]any)["amount_kes"] != float64(5000) {
		t.Fatalf("limits: %s", r.Raw)
	}
	for _, bad := range []struct {
		path string
		body map[string]any
	}{
		{"/v1/rg/timeout", map[string]any{"duration": "1h"}},
		{"/v1/rg/self-exclusion", map[string]any{"term": "2w"}},
	} {
		if r := e.do(t, http.MethodPost, bad.path, s.access, bad.body); r.Code != 400 {
			t.Errorf("%s invalid: %d", bad.path, r.Code)
		}
	}
	if r := e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"period": "hourly", "amount_kes": 5}); r.Code != 400 {
		t.Errorf("invalid period: %d", r.Code)
	}
	if r := e.do(t, http.MethodPost, "/v1/rg/self-exclusion", s.access, map[string]any{"term": "6m"}); r.Code != 204 {
		t.Errorf("self-exclusion: %d", r.Code)
	}
}

func TestAPI_ClientClaimedAttestationIsNeverTrusted(t *testing.T) {
	e := setup(t)
	m := e.msisdn()
	// the attestation verdict is not part of the request contract; sending one is refused
	r := e.do(t, http.MethodPost, "/v1/auth/signup", "", `{"first_name":"Amina","second_name":"Otieno","national_id":"24681357","date_of_birth":"1990-05-17","adult_declaration":true,"msisdn":"`+m+`","email":"`+e.email()+`","password":"`+strongPassword+`","device":{"fingerprint":"fp","platform":"android","attestation":"passed"}}`)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("client attestation claim accepted: %d %s", r.Code, r.Raw)
	}
	// an opaque token is accepted but, with no verifier configured, never yields a pass
	r = e.do(t, http.MethodPost, "/v1/auth/signup", "", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": m, "email": e.email(), "password": strongPassword, "device": map[string]any{"fingerprint": "fp", "platform": "android", "attestation_token": "looks-valid"}})
	if r.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", r.Code, r.Raw)
	}
	var verdict string
	_ = e.pool.QueryRow(context.Background(), `SELECT attestation_verdict FROM identity.devices`).Scan(&verdict)
	if verdict != "none" {
		t.Fatalf("verdict = %q, want none until server-side attestation exists", verdict)
	}
}

func TestAPI_HealthEndpointsStillWork(t *testing.T) {
	e := setup(t)
	for _, p := range []string{"/healthz", "/readyz"} {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.srv.URL+p, http.NoBody)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != 200 {
			t.Errorf("%s = %d", p, r.StatusCode)
		}
	}
}

// verified marks the session's account KYC-verified, as the KYC worker would after a registry match.
func (e *env) verified(t *testing.T, s session) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE identity.users SET kyc_status = 'verified', national_id_hash = $1 WHERE msisdn = $2`,
		[]byte(s.msisdn), s.msisdn); err != nil {
		t.Fatal(err)
	}
}

func TestAPI_TopUpStartsAPushAndOnlyItsOwnerCanSeeIt(t *testing.T) {
	e := setup(t)
	a, b := e.signIn(t), e.signIn(t)
	e.verified(t, a)
	r := e.do(t, http.MethodPost, "/v1/payments/topups", a.access, map[string]any{"amount_kes": 150})
	if r.Code != http.StatusAccepted || r.Body["status"] != "pending" || r.Body["amount_requested_kes"] != float64(150) {
		t.Fatalf("top-up: %d %s", r.Code, r.Raw)
	}
	id, _ := r.Body["id"].(string)
	if len(e.pay.jobs) != 1 || e.pay.jobs[0] != "push:"+id {
		t.Fatalf("jobs = %v", e.pay.jobs)
	}
	if r := e.do(t, http.MethodGet, "/v1/payments/"+id, a.access, nil); r.Code != http.StatusOK || r.Body["id"] != id || r.Body["amount_confirmed_kes"] != nil {
		t.Fatalf("owner get: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/payments/"+id, b.access, nil); r.Code != http.StatusNotFound {
		t.Fatalf("other player's payment: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/payments/nonsense", a.access, nil); r.Code != http.StatusNotFound {
		t.Fatalf("bad id: %d", r.Code)
	}
}

// Reading a top-up is read-only: however often the app asks, Daraja is not asked and no verification starts. The
// answer says where the top-up is, whether to keep asking and when.
func TestAPI_ReadingATopUpNeverCallsDarajaAndSaysWhenToAskAgain(t *testing.T) {
	e := setup(t)
	a := e.signIn(t)
	e.verified(t, a)
	r := e.do(t, http.MethodPost, "/v1/payments/topups", a.access, map[string]any{"amount_kes": 150})
	if r.Code != http.StatusAccepted || r.Body["stage"] != "requested" || r.Body["settled"] != false || r.Body["needs_attention"] != false {
		t.Fatalf("top-up: %d %s", r.Code, r.Raw)
	}
	id, _ := r.Body["id"].(string)
	jobs := len(e.pay.jobs)
	calls := e.darajaCalls.Load()
	for range 25 {
		r = e.do(t, http.MethodGet, "/v1/payments/"+id, a.access, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("get: %d %s", r.Code, r.Raw)
		}
	}
	if n := e.darajaCalls.Load() - calls; n != 0 {
		t.Fatalf("reading a top-up made %d Daraja requests", n)
	}
	if len(e.pay.jobs) != jobs {
		t.Fatalf("reading a top-up enqueued jobs: %v", e.pay.jobs[jobs:])
	}
	if r.Body["next_check_in_s"] != float64(3) || r.Body["expires_at"] == nil || r.Body["status"] != "pending" {
		t.Fatalf("pending top-up: %s", r.Raw)
	}
	if r.Raw != "" && strings.Contains(r.Raw, "checkout") {
		t.Fatalf("the player sees Daraja's identifiers: %s", r.Raw)
	}
	e.clk.Advance(3 * time.Minute)
	if r := e.do(t, http.MethodGet, "/v1/payments/"+id, a.access, nil); r.Body["next_check_in_s"] != float64(15) {
		t.Fatalf("later: %s", r.Raw)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE payments.payments SET status = 'unconfirmed', failure_reason = 'provider_unavailable' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	r = e.do(t, http.MethodGet, "/v1/payments/"+id, a.access, nil)
	if r.Body["status"] != "unconfirmed" || r.Body["settled"] != true || r.Body["needs_attention"] != true ||
		r.Body["reason"] != "mpesa_unavailable" || r.Body["next_check_in_s"] != nil || r.Body["stage"] != "unconfirmed" {
		t.Fatalf("unconfirmed: %s", r.Raw)
	}
}

func TestAPI_TopUpErrorMapping(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.verified(t, s)
	for _, body := range []any{map[string]any{"amount_kes": 1}, map[string]any{"amount_kes": 250001}, `{"amount_kes":"100"}`, `{"amount_kes":100,"msisdn":"254700000000"}`} {
		if r := e.do(t, http.MethodPost, "/v1/payments/topups", s.access, body); r.Code != http.StatusBadRequest {
			t.Errorf("%v: %d %s", body, r.Code, r.Raw)
		}
	}
	if r := e.do(t, http.MethodPut, "/v1/rg/limits", s.access, map[string]any{"period": "daily", "amount_kes": 100}); r.Code != http.StatusOK {
		t.Fatalf("set limit: %d", r.Code)
	}
	r := e.do(t, http.MethodPost, "/v1/payments/topups", s.access, map[string]any{"amount_kes": 101})
	if r.Code != http.StatusForbidden || !strings.HasSuffix(r.Body["type"].(string), "deposit-limit") {
		t.Fatalf("over limit: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/rg/timeout", s.access, map[string]any{"duration": "24h"}); r.Code != http.StatusNoContent {
		t.Fatalf("timeout: %d", r.Code)
	}
	r = e.do(t, http.MethodPost, "/v1/payments/topups", s.access, map[string]any{"amount_kes": 50})
	if r.Code != http.StatusForbidden || !strings.HasSuffix(r.Body["type"].(string), "restricted") {
		t.Fatalf("timed out: %d %s", r.Code, r.Raw)
	}
}

func (e *env) callback(t *testing.T, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.srv.URL+"/hooks/mpesa/stk/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	raw, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(raw)
}

func TestAPI_STKCallbackNeedsTheSecretPathAndIsAcknowledgedWithoutAnIdempotencyKey(t *testing.T) {
	e := setup(t)
	body := `{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_x","ResultCode":1032,"ResultDesc":"cancelled"}}}`
	if code, _ := e.callback(t, "wrong", body); code != http.StatusNotFound {
		t.Fatalf("wrong path: %d", code)
	}
	if code, _ := e.callback(t, callbackPath[:63]+"0", body); code != http.StatusNotFound {
		t.Fatalf("near-miss path: %d", code)
	}
	code, raw := e.callback(t, callbackPath, body)
	if code != http.StatusOK || !strings.Contains(raw, `"ResultCode":0`) {
		t.Fatalf("callback: %d %s", code, raw)
	}
	if code, _ := e.callback(t, callbackPath, `<xml/>`); code != http.StatusBadRequest {
		t.Fatalf("garbage: %d", code)
	}
}

// The callback is the edge of the money: an oversized body, a malformed one or a "paid" one without its amount and
// receipt is refused and stores nothing; a replayed one is acknowledged each time (Safaricom stops resending).
func TestAPI_STKCallbackRefusesWhatCannotBeTrustedAndAcknowledgesReplays(t *testing.T) {
	e := setup(t)
	stored := func() int {
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM payments.stk_orphan_callbacks`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, body := range map[string]string{
		"oversized":            `{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_big","ResultCode":1032,"ResultDesc":"` + strings.Repeat("x", 70<<10) + `"}}}`,
		"not json":             `{"Body":`,
		"no checkout id":       `{"Body":{"stkCallback":{"ResultCode":0}}}`,
		"paid without receipt": `{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_p","ResultCode":0,"CallbackMetadata":{"Item":[{"Name":"Amount","Value":100}]}}}}`,
		"fractional amount":    `{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_f","ResultCode":0,"CallbackMetadata":{"Item":[{"Name":"Amount","Value":10.5},{"Name":"MpesaReceiptNumber","Value":"QJ7XK2M9PL"}]}}}}`,
	} {
		if code, raw := e.callback(t, callbackPath, body); code != http.StatusBadRequest || strings.Contains(raw, callbackPath) {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
	if n := stored(); n != 0 {
		t.Fatalf("%d refused callbacks stored", n)
	}
	body := `{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_replay","ResultCode":1032,"ResultDesc":"cancelled"}}}`
	for range 3 {
		if code, _ := e.callback(t, callbackPath, body); code != http.StatusOK {
			t.Fatalf("replay: %d", code)
		}
	}
	// a callback for no payment of ours is kept for reconciliation (append-only): each delivery is evidence
	if n := stored(); n != 3 {
		t.Fatalf("orphans stored %d, want 3 (append-only evidence of each delivery)", n)
	}
}

func (e *env) hook(t *testing.T, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.srv.URL+url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	raw, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(raw)
}

func TestAPI_PaybillHooksNeedTheSecretPathAndAnswerDaraja(t *testing.T) {
	e := setup(t)
	confirmation := `{"TransactionType":"Pay Bill","TransID":"TJK1AB2CD3","TransTime":"20261024093112","TransAmount":"150.00",
"BusinessShortCode":"600982","BillRefNumber":"0700000000","MSISDN":"254708374149","FirstName":"John"}`
	for _, action := range []string{"validate", "confirm", "status-result", "status-timeout"} {
		if code, _ := e.hook(t, "/hooks/c2b/"+callbackPath[:63]+"0/"+action, confirmation); code != http.StatusNotFound {
			t.Errorf("%s with a wrong secret: %d", action, code)
		}
	}
	base := "/hooks/c2b/" + callbackPath
	if code, raw := e.hook(t, base+"/validate", confirmation); code != http.StatusOK || !strings.Contains(raw, `"ResultCode":"C2B00012"`) ||
		!strings.Contains(raw, `"Rejected"`) {
		t.Fatalf("validate an unknown account: %d %s", code, raw)
	}
	if code, raw := e.hook(t, base+"/confirm", confirmation); code != http.StatusOK || !strings.Contains(raw, `"ResultCode":0`) {
		t.Fatalf("confirm: %d %s", code, raw)
	}
	e.pay.mu.Lock()
	jobs := strings.Join(e.pay.jobs, ",")
	e.pay.mu.Unlock()
	if !strings.Contains(jobs, "c2b:callback:") {
		t.Fatalf("jobs = %s: the confirmation must be verified in the background", jobs)
	}
	if code, _ := e.hook(t, base+"/confirm", `<xml/>`); code != http.StatusBadRequest {
		t.Fatalf("garbage confirmation: %d", code)
	}
	if code, _ := e.hook(t, base+"/status-result", `{}`); code != http.StatusBadRequest {
		t.Fatalf("garbage status result: %d", code)
	}
	if code, raw := e.hook(t, base+"/status-result", `{"Result":{"ResultCode":1,"OriginatorConversationID":"nobody"}}`); code != http.StatusOK ||
		!strings.Contains(raw, `"ResultCode":0`) {
		t.Fatalf("status result: %d %s", code, raw)
	}
	if code, _ := e.hook(t, base+"/status-timeout", `not json`); code != http.StatusOK {
		t.Fatalf("status timeout: %d", code)
	}
}

func TestAPI_GoogleSignsInTheAccountThatHasItsEmailAddress(t *testing.T) {
	e := setup(t)
	s := e.signIn(t) // an account made with a phone number, a password and an email address
	user := e.userID(t, s)
	gmail := "jane.wanjiru.test@gmail.com"
	if _, err := e.pool.Exec(context.Background(), `UPDATE identity.users SET email = $2 WHERE id = $1`, user, gmail); err != nil {
		t.Fatal(err)
	}
	confirm := func(id string) {
		t.Helper()
		if _, err := e.pool.Exec(context.Background(), `UPDATE identity.users SET email_verified_at = now() WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	dev := map[string]any{"fingerprint": "fp-google", "platform": "web"}
	sso := func(token string) resp {
		return e.do(t, http.MethodPost, "/v1/auth/sso/google", "", map[string]any{"id_token": token, "nonce": "n1", "device": dev})
	}
	// an address Google has not verified, one it is not the authority for, and another person's address: no account
	for name, token := range map[string]string{
		"unverified":            "ok:g-1;email=" + gmail + ";unverified",
		"not Google's to vouch": "ok:g-2;email=jane@example.com",
		"another address":       "ok:g-3;email=someone.else@gmail.com",
		"no address":            "ok:g-4",
	} {
		if r := sso(token); r.Code != http.StatusConflict || !hasType(r, "sso-not-linked") {
			t.Fatalf("%s: %d %s", name, r.Code, r.Raw)
		}
	}
	// until the account has confirmed the address it is only what someone typed: Google does not sign it in, links
	// nothing, and says what to do (ADR 0040)
	if r := sso("ok:g-jane;email=" + gmail); r.Code != http.StatusConflict || !hasType(r, "sso-email-unverified") {
		t.Fatalf("an unconfirmed address: %d %s", r.Code, r.Raw)
	}
	confirm(user)
	// the Google account with the account's own address signs it in, in whatever case Google spells it
	r := sso("ok:g-jane;email=Jane.Wanjiru.Test@Gmail.com")
	if r.Code != http.StatusOK || r.Body["access_token"] == nil {
		t.Fatalf("sign in by email: %d %s", r.Code, r.Raw)
	}
	acct := e.do(t, http.MethodGet, "/v1/account", r.Body["access_token"].(string), nil)
	if acct.Code != http.StatusOK || acct.Body["user_id"] != user || acct.Body["msisdn"] != s.msisdn {
		t.Fatalf("signed in to %s, want the existing account %s", acct.Raw, user)
	}
	// linked once, and audited; the next sign-in finds the link and needs no address at all
	var links, audited int
	if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM identity.auth_identities WHERE user_id = $1 AND provider = 'google' AND subject = 'g-jane'),
		(SELECT count(*) FROM audit.audit_log WHERE action = 'sso.linked_by_email' AND entity_id = $1::text)`, user).Scan(&links, &audited); err != nil || links != 1 || audited != 1 {
		t.Fatalf("links %d, audited %d (%v)", links, audited, err)
	}
	if r := sso("ok:g-jane"); r.Code != http.StatusOK {
		t.Fatalf("second sign-in: %d %s", r.Code, r.Raw)
	}
	// a Workspace account is vouched for by its domain
	other := e.signIn(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE identity.users SET email = 'amina@firm.example', email_verified_at = now() WHERE id = $1`, e.userID(t, other)); err != nil {
		t.Fatal(err)
	}
	if r := sso("ok:g-amina;email=amina@firm.example;hd=firm.example"); r.Code != http.StatusOK {
		t.Fatalf("workspace account: %d %s", r.Code, r.Raw)
	}
	// a suspended account is not signed in this way either
	if _, err := e.pool.Exec(context.Background(), `UPDATE identity.users SET status = 'suspended', email = 'held.test@gmail.com', email_verified_at = now() WHERE id = $1`, e.userID(t, e.signIn(t))); err != nil {
		t.Fatal(err)
	}
	if r := sso("ok:g-held;email=held.test@gmail.com"); r.Code == http.StatusOK {
		t.Fatalf("a suspended account signed in: %s", r.Raw)
	}
}

func TestAPI_GoogleOrAppleWithoutAnAccountSignsUpWithAPhoneNumber(t *testing.T) {
	e := setupWith(t, func(d *apiDeps) {
		d.SignIn = api.SignInProviders{GoogleClientID: "web.apps.googleusercontent.com", GoogleIOSClientID: "ios.apps.googleusercontent.com",
			AppleClientID: "ke.co.fourdraws.web", AndroidPackage: "ke.co.fourdraws.app"}
	})
	dev := map[string]any{"fingerprint": "fp-sso", "platform": "android"}

	// the apps learn what to offer from the API
	r := e.do(t, http.MethodGet, "/v1/auth/providers", "", nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Raw, `"ios_client_id":"ios.apps.googleusercontent.com"`) || !strings.Contains(r.Raw, `"apple":{"client_id":"ke.co.fourdraws.web"}`) {
		t.Fatalf("providers: %d %s", r.Code, r.Raw)
	}

	// first time: no account yet, so the app asks for a phone number and signs up with the same token
	if r := e.do(t, http.MethodPost, "/v1/auth/sso/google", "", map[string]any{"id_token": "ok:g-new", "nonce": "n1", "device": dev}); r.Code != http.StatusConflict || !strings.Contains(r.Raw, "sso-not-linked") {
		t.Fatalf("unlinked: %d %s", r.Code, r.Raw)
	}
	r = e.do(t, http.MethodPost, "/v1/auth/sso/google/signup", "", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "id_token": "ok:g-new", "nonce": "n1", "msisdn": "0712 000 111", "device": dev})
	if r.Code != http.StatusCreated || r.Body["access_token"] == nil {
		t.Fatalf("sign-up: %d %s", r.Code, r.Raw)
	}
	access := r.Body["access_token"].(string)
	if r := e.do(t, http.MethodGet, "/v1/account", access, nil); r.Code != http.StatusOK || r.Body["msisdn"] != "254712000111" {
		t.Fatalf("account: %d %s", r.Code, r.Raw)
	}
	// from then on the identity signs straight in; a second sign-up for it is refused
	if r := e.do(t, http.MethodPost, "/v1/auth/sso/google", "", map[string]any{"id_token": "ok:g-new", "nonce": "n1", "device": dev}); r.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/auth/sso/google/signup", "", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "id_token": "ok:g-new", "nonce": "n1", "msisdn": "0712000222", "device": dev}); r.Code != http.StatusConflict || !strings.Contains(r.Raw, "sso-already-linked") {
		t.Fatalf("second sign-up: %d %s", r.Code, r.Raw)
	}

	// Apple's return for the Android app only bounces the browser back into the app, with Apple's fields and no others
	form := url.Values{"code": {"c.0.abc"}, "id_token": {"eyJ.x.y"}, "state": {"s1"}, "evil": {"1"}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.srv.URL+"/auth/apple/android", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	loc := res.Header.Get("Location")
	if res.StatusCode != http.StatusTemporaryRedirect || loc != "intent://callback?code=c.0.abc&id_token=eyJ.x.y&state=s1#Intent;package=ke.co.fourdraws.app;scheme=signinwithapple;end" {
		t.Fatalf("apple return: %d %q", res.StatusCode, loc)
	}
}

func TestAPI_WithoutProviderIdsNothingIsOfferedAndAppleReturnIsClosed(t *testing.T) {
	e := setup(t)
	if r := e.do(t, http.MethodGet, "/v1/auth/providers", "", nil); r.Code != http.StatusOK || strings.TrimSpace(r.Raw) != "{}" {
		t.Fatalf("providers: %d %s", r.Code, r.Raw)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.srv.URL+"/auth/apple/android", strings.NewReader("code=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("apple return without configuration: %d", res.StatusCode)
	}
}

func TestAPI_AForgottenPasswordIsResetThroughAnEmailedLinkOnce(t *testing.T) {
	sent := &outbox{}
	e := setupWith(t, func(d *apiDeps) {
		d.Identity.WithPasswordResets(identity.PasswordResets{Sender: sent, WebAppURL: "https://app.example.com"})
	})
	s := e.signIn(t)
	sent.msgs = nil // sign-up emailed the link that confirms the address (ADR 0040)
	if r := e.do(t, http.MethodGet, "/v1/account", s.access, nil); r.Code != http.StatusOK || r.Body["email"] != s.email || r.Body["has_password"] != true {
		t.Fatalf("account: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/auth/password/forgot", "", map[string]any{"email": "nobody@example.com"}); r.Code != http.StatusAccepted || len(sent.msgs) != 0 {
		t.Fatalf("forgot (unknown): %d %s, sent %d", r.Code, r.Raw, len(sent.msgs))
	}
	if r := e.do(t, http.MethodPost, "/v1/auth/password/forgot", "", map[string]any{"email": " " + strings.ToUpper(s.email) + " "}); r.Code != http.StatusAccepted {
		t.Fatalf("forgot: %d %s", r.Code, r.Raw)
	}
	if len(sent.msgs) != 1 || sent.msgs[0].To[0] != s.email || !strings.Contains(sent.msgs[0].Subject, "reset your password") {
		t.Fatalf("sent %+v", sent.msgs)
	}
	m := regexp.MustCompile(`https://app\.example\.com/reset-password\?token=([A-Za-z0-9_-]+)`).FindStringSubmatch(sent.msgs[0].Text)
	if m == nil {
		t.Fatalf("no link in:\n%s", sent.msgs[0].Text)
	}
	token := m[1]
	if r := e.do(t, http.MethodPost, "/v1/auth/password/reset", "", map[string]any{"token": "not-a-token", "new_password": "a brand new password"}); r.Code != http.StatusGone || !hasType(r, "invalid-token") {
		t.Fatalf("bad token: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/auth/password/reset", "", map[string]any{"token": token, "new_password": "short"}); r.Code != http.StatusBadRequest || !hasType(r, "weak-password") {
		t.Fatalf("weak: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/auth/password/reset", "", map[string]any{"token": token, "new_password": "a brand new password"}); r.Code != http.StatusNoContent {
		t.Fatalf("reset: %d %s", r.Code, r.Raw)
	}
	// the link is spent, the old session is over, the old password is gone and the new one needs no change
	if r := e.do(t, http.MethodPost, "/v1/auth/password/reset", "", map[string]any{"token": token, "new_password": "yet another password"}); r.Code != http.StatusGone {
		t.Fatalf("link reused: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/account", s.access, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("old session survived: %d", r.Code)
	}
	dev := map[string]any{"fingerprint": s.fp, "platform": "android"}
	if r := e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{"msisdn": s.msisdn, "password": strongPassword, "device": dev}); r.Code != http.StatusUnauthorized {
		t.Fatalf("old password still works: %d", r.Code)
	}
	r := e.do(t, http.MethodPost, "/v1/auth/login", "", map[string]any{"msisdn": s.msisdn, "password": "a brand new password", "device": dev})
	if r.Code != http.StatusOK || r.Body["must_change_password"] != nil {
		t.Fatalf("new password: %d %s", r.Code, r.Raw)
	}
	access := r.Body["access_token"].(string)

	// the address is changed with the password in hand, and cannot be one another account has confirmed (ADR 0041)
	other := e.signIn(t)
	e.exec(t, `UPDATE identity.users SET email_verified_at = now() WHERE id = $1`, e.userID(t, other))
	if r := e.do(t, http.MethodPut, "/v1/account/email", access, map[string]any{"email": "new@example.com", "current_password": "wrong"}); r.Code != http.StatusForbidden || !hasType(r, "wrong-password") {
		t.Fatalf("change without the password: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPut, "/v1/account/email", access, map[string]any{"email": other.email, "current_password": "a brand new password"}); r.Code != http.StatusConflict || !hasType(r, "email-registered") {
		t.Fatalf("another account's address: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPut, "/v1/account/email", access, map[string]any{"email": "New@Example.com", "current_password": "a brand new password"}); r.Code != http.StatusNoContent {
		t.Fatalf("change: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/account", access, nil); r.Code != http.StatusOK || r.Body["email"] != "new@example.com" {
		t.Fatalf("account after change: %d %s", r.Code, r.Raw)
	}
	// signing up with an address an account has confirmed is refused
	e.exec(t, `UPDATE identity.users SET email_verified_at = now() WHERE email = 'new@example.com'`)
	if r := e.do(t, http.MethodPost, "/v1/auth/signup", "", map[string]any{"first_name": "Amina", "second_name": "Otieno", "national_id": "24681357", "date_of_birth": "1990-05-17", "adult_declaration": true, "msisdn": e.msisdn(), "email": "new@example.com", "password": strongPassword, "device": map[string]any{"fingerprint": "fp-dup", "platform": "android"}}); r.Code != http.StatusConflict || !hasType(r, "email-registered") {
		t.Fatalf("duplicate address sign-up: %d %s", r.Code, r.Raw)
	}
}

func TestAPI_WithoutAWebAppAddressResetByEmailIsUnavailable(t *testing.T) {
	e := setup(t)
	if r := e.do(t, http.MethodPost, "/v1/auth/password/forgot", "", map[string]any{"email": "jane@example.com"}); r.Code != http.StatusServiceUnavailable {
		t.Fatalf("forgot: %d %s", r.Code, r.Raw)
	}
}

func TestAPI_TheAccountsNameIsTheOneOnItsIdentitySubmission(t *testing.T) {
	e := setup(t)
	e.kyc.Register("12345678", "Willis Ivali Mutia", time.Date(1990, 5, 17, 0, 0, 0, 0, time.UTC))
	s := e.signIn(t)
	// before any submission, the names given at sign-up (owner, 2026-10-30)
	if r := e.do(t, http.MethodGet, "/v1/account", s.access, nil); r.Code != http.StatusOK || r.Body["first_name"] != "Amina" || r.Body["second_name"] != "Otieno" {
		t.Fatalf("before any submission: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodPost, "/v1/kyc", s.access, map[string]any{"national_id": "12345678", "full_name": "Willis Ivali Mutia", "date_of_birth": "1990-05-17"}); r.Code != http.StatusAccepted {
		t.Fatalf("submit: %d %s", r.Code, r.Raw)
	}
	r := e.do(t, http.MethodGet, "/v1/account", s.access, nil)
	if r.Code != http.StatusOK || r.Body["first_name"] != "Willis" || r.Body["second_name"] != "Ivali" {
		t.Fatalf("after the submission: %d %s", r.Code, r.Raw)
	}
}

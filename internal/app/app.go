// Package app builds the running services from configuration. Both cmd/api and cmd/worker use it, so the wiring that
// production runs is the wiring the tests exercise.
package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/valkey-io/valkey-go"
	"go.opentelemetry.io/otel/metric"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
	"github.com/itsivali/4draws-lottery-platform/internal/aml"
	"github.com/itsivali/4draws-lottery-platform/internal/api"
	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/complaints"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/dataexport"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/drand"
	dstore "github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/finance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/identity/attest"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/kyc"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/metrics"
	"github.com/itsivali/4draws-lottery-platform/internal/notices"
	"github.com/itsivali/4draws-lottery-platform/internal/oversight"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajaguard"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/paybill"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/paymetrics"
	"github.com/itsivali/4draws-lottery-platform/internal/payouts"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/challenge"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/config"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/db"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/idempotency"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/mail"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/ratelimit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/turnstile"
	"github.com/itsivali/4draws-lottery-platform/internal/raffle"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
	"github.com/itsivali/4draws-lottery-platform/internal/testcredit"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
	"github.com/itsivali/4draws-lottery-platform/internal/winnotice"
)

const (
	issuer   = "lottery-platform"
	audience = "lottery-api"
)

// App is the assembled application.
type App struct {
	// Mount registers the /v1 routes; it is nil when the API is not configured (health probes only).
	Mount func(chi.Router)

	cfg       config.Config
	pool      *pgxpool.Pool
	staffPool *pgxpool.Pool
	valkey    valkey.Client
	kyc       *kyc.Service
	payments  *payments.Service
	tickets   *tickets.Service
	jackpots  *jackpots.Service
	draws     *draws.Service
	payouts   *payouts.Service
	gate      *compliance.Gate
	aml       *aml.Service
	winNotice *winnotice.Service // nil without a mail server: winners are then told in the app only
	live      *payments.Live
	stopLive  context.CancelFunc
	workers   *river.Client[pgx.Tx]
	guard     *darajaguard.Guard // nil without Daraja configuration
	metrics   *paymetrics.Recorder
}

// Option adjusts how New builds the application.
type Option func(*options)

type options struct{ meters metric.MeterProvider }

// WithMeterProvider records the application's own metrics (payments, Daraja) in mp; without it they are discarded.
func WithMeterProvider(mp metric.MeterProvider) Option { return func(o *options) { o.meters = mp } }

// New builds the application. With the API unconfigured it returns an App that serves nothing beyond the probes.
func New(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, opts ...Option) (*App, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	a := &App{cfg: cfg, pool: pool, metrics: paymetrics.New(o.meters)}
	if !cfg.API.Enabled {
		return a, nil
	}
	c := cfg.API
	hc := &http.Client{Timeout: 20 * time.Second}

	vk, err := newValkey(c.ValkeyAddr)
	if err != nil {
		return nil, fmt.Errorf("app: valkey: %w", err)
	}
	a.valkey = vk

	keyring, err := crypto.NewKeyring(c.DataKeyActive, c.DataKeys)
	if err != nil {
		return nil, err
	}
	aw := audit.NewWriter()
	clk := clock.Postgres{}

	// Anything not configured fails closed instead of pretending to work.
	// No registry by default: identities are reviewed by staff (ADR 0009). A registry gateway can still be plugged in.
	var provider kyc.Provider = kyc.ManualProvider{}
	if c.KYCURL != "" {
		provider = kyc.NewHTTPProvider(c.KYCURL, c.KYCKey, hc)
	}

	insertOnly, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: db.RiverSchema})
	if err != nil {
		return nil, err
	}
	attestor, err := newAttestor(c.Attestation, hc)
	if err != nil {
		return nil, err
	}
	sh := shared{cfg: cfg, clk: clk, hc: hc, keyring: keyring, aw: aw, provider: provider, insertOnly: insertOnly, attestor: attestor, metrics: a.metrics}
	if p := cfg.Payments; p.Enabled {
		if sh.daraja, err = NewDaraja(p); err != nil {
			return nil, err
		}
		// every instance's requests to Daraja share one set of limits, cooldowns and circuits in Valkey (ADR 0054)
		a.guard = darajaguard.New(vk, guardConfig(p, a.metrics))
		sh.daraja.WithGuard(a.guard).WithObserver(a.metrics)
		if err := a.metrics.WatchPayments(pool); err != nil {
			return nil, err
		}
	}
	svc := buildServices(pool, sh)
	idSvc, rgSvc := svc.identity, svc.rg
	a.kyc, a.payments, a.tickets, a.jackpots, a.payouts, a.draws, a.gate, a.aml = svc.kyc, svc.payments, svc.tickets, svc.jackpots, svc.payouts, svc.draws, svc.gate, svc.aml

	if m := cfg.Mail; m.Enabled() { // winners of draw prizes are told by email (ADR 0042)
		a.winNotice = winnotice.NewService(pool, clk, aw, mailer(m), m.WebAppURL)
	}

	staffAuth, staffSvc, err := a.staff(ctx, sh, svc)
	if err != nil {
		return nil, err
	}

	// One connection per instance listens for payment changes and fans them out to the players' streams.
	listenCfg := pool.Config().ConnConfig.Copy()
	a.live = payments.NewLive(func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, listenCfg) }, payments.LiveConfig{})
	liveCtx, stopLive := context.WithCancel(context.WithoutCancel(ctx))
	a.stopLive = stopLive
	go a.live.Run(liveCtx)

	limiter := ratelimit.New(vk)
	a.Mount = api.Mount(api.Deps{
		Health:   api.NewHealth(pool, limiter),
		Identity: idSvc, KYC: a.kyc, RG: rgSvc, Payments: a.payments, Tickets: a.tickets, Jackpots: a.jackpots, Draws: a.draws, Payouts: a.payouts, Live: a.live, CallbackPath: cfg.Payments.CallbackPath,
		Complaints:         complaints.NewService(pool, clk, aw),
		Notices:            notices.NewService(pool, clk),
		Idem:               idempotency.NewStore(pool),
		Limiter:            limiter,
		TrustedProxyHeader: c.TrustedProxyHeader, TrustedProxyHops: c.TrustedProxyHops,
		Wallet:           wallet.NewReader(pool),
		CORSOrigins:      c.CORSOrigins,
		Staff:            staffAuth,
		StaffServices:    staffSvc,
		Challenges:       challenge.NewStore(vk, 5*time.Minute),
		Gate:             svc.gate,
		Geo:              geo(pool, sh.clk, c.GeoCountryHeader, cfg.Operating.Mode),
		GeoCountryHeader: c.GeoCountryHeader,
		DataExport:       dataExport(pool, sh, a.kyc, cfg.Mail),
		AttestationMode:  c.Attestation.Mode,
		AttestationWeb:   c.Attestation.Web,
		Turnstile:        turnstileVerifier(c.Turnstile),
		TurnstileMode:    c.Turnstile.Mode,
		SignIn: api.SignInProviders{GoogleClientID: c.SignIn.GoogleClientID, GoogleIOSClientID: c.SignIn.GoogleIOSClientID,
			AppleClientID: c.SignIn.AppleClientID, AppleBundleID: c.SignIn.AppleBundleID, AndroidPackage: c.SignIn.AndroidPackage},
	})
	if p := cfg.Payments; p.Enabled {
		g := a.guard.Config()
		// what an operator needs to know which Daraja this is and how top-ups settle; never a credential
		slog.InfoContext(ctx, "payments configured", "daraja_environment", p.Environment(), "daraja_base_url", p.BaseURL,
			"stk_settlement", p.STKSettlement(), "sandbox_settle", p.SandboxSettle, "production_allowed", p.AllowProduction,
			"workers_in_process", cfg.WorkersInProcess, "daraja_guard", "valkey", "daraja_global_rate", g.Global.Rate,
			"daraja_max_in_flight", g.MaxInFlight, "daraja_throttle_cooldown", g.ThrottleCooldown.String(),
			"daraja_breaker", strconv.Itoa(g.BreakerFailures)+"/"+g.BreakerWindow.String()+"/"+g.BreakerOpen.String(),
			"verify_after", payments.DefaultVerifyAfter.String(), "payment_expiry", payments.DefaultExpiry.String())
	}
	slog.InfoContext(ctx, "v1 API enabled", "trusted_proxy_header", c.TrustedProxyHeader, "trusted_proxy_hops", c.TrustedProxyHops,
		"kyc_registry", c.KYCURL != "", "google", c.SignIn.Google(), "apple", c.SignIn.Apple(),
		"operating_mode", cfg.Operating.Mode, "payments", cfg.Payments.Enabled, "buy_goods", cfg.Payments.TillNumber != "", "paybill", cfg.Payments.C2BEnabled(), "payouts", cfg.Payments.B2CEnabled(), "daraja", cfg.Payments.BaseURL, "sandbox_settle", cfg.Payments.SandboxSettle, "cors_origins", len(c.CORSOrigins), "staff", c.Staff.Enabled, "staff_pool", c.Staff.DatabaseURL != "",
		"attestation", c.Attestation.Mode, "geo_country_header", c.GeoCountryHeader, "app_attest", c.Attestation.AppID != "", "play_integrity", c.Attestation.PlayPackage != "")
	return a, nil
}

// shared is what every set of services is built from.
type shared struct {
	cfg        config.Config
	clk        clock.Clock
	hc         *http.Client
	keyring    *crypto.Keyring
	aw         *audit.Writer
	provider   kyc.Provider
	insertOnly *river.Client[pgx.Tx]
	daraja     *daraja.Client // nil without Daraja configuration
	attestor   identity.Attestor
	metrics    *paymetrics.Recorder
}

type services struct {
	identity *identity.Service
	kyc      *kyc.Service
	rg       *rg.Service
	payments *payments.Service
	tickets  *tickets.Service
	jackpots *jackpots.Service
	payouts  *payouts.Service
	draws    *draws.Service
	gate     *compliance.Gate
	aml      *aml.Service
}

// buildServices builds the domain services on pool. Anything not configured fails closed instead of pretending to work.
func buildServices(pool *pgxpool.Pool, sh shared) services {
	c, cfg := sh.cfg.API, sh.cfg
	var s services
	s.kyc = kyc.NewService(pool, sh.clk, sh.provider, sh.keyring, c.IdentityKey, sh.aw, kyc.NewRiverEnqueuer(sh.insertOnly, 0))
	if m := cfg.Mail; m.KYCReviewTo != "" {
		s.kyc.WithReviewNotifier(kyc.MailReviewNotifier{Sender: mailer(m), To: m.KYCReviewTo, BackOfficeURL: m.BackOfficeURL})
	}
	s.identity = identity.NewService(pool, sh.clk, oidcVerifier(clock.Wall{}, sh.hc, c), sh.aw, identity.Config{
		AuthKey: c.AuthKey, TokenKey: ed25519.NewKeyFromSeed(c.TokenSeed), Issuer: issuer, Audience: audience,
		AccessTTL: 10 * time.Minute, RefreshTTL: 30 * 24 * time.Hour, DeviceCap: 2,
	}).WithAttestor(sh.attestor)
	if c.Attestation.Mode == "off" {
		s.identity.WithAttestationOff()
	}
	if compliance.Mode(cfg.Operating.Mode) == compliance.Live { // real money: verified ID before money in (ADR 0029)
		s.identity.RequireVerifiedIDFirst()
	}
	if m := cfg.Mail; m.WebAppURL != "" { // emailed links: a forgotten password is reset (ADR 0021), an address is confirmed (ADR 0040)
		s.identity.WithPasswordResets(identity.PasswordResets{Sender: mailer(m), WebAppURL: m.WebAppURL})
	}
	s.rg = rg.NewService(pool, sh.clk, sh.aw, rg.Config{CoolingOff: 24 * time.Hour}).WithSessionEnder(s.identity)
	// every money path asks the operating mode (ADR 0027) inside its own transaction
	s.gate = compliance.NewGate(pool, sh.clk, sh.aw, compliance.Config{Mode: compliance.Mode(cfg.Operating.Mode), LicenceReference: cfg.Operating.LicenceReference})
	// transaction monitoring (ADR 0033): its holds stop top-ups, paybill payments, withdrawals and payouts
	s.aml = aml.NewService(pool, sh.clk, sh.aw)

	// Without Daraja configuration the payments service still answers reads but refuses top-ups (fail closed).
	var dc payments.Daraja
	if sh.daraja != nil {
		dc = sh.daraja
	}
	ls := ledger.NewStore()
	s.payments = payments.NewService(pool, sh.clk, dc, payments.NewRiverEnqueuer(sh.insertOnly), s.identity, s.rg, wallet.NewService(ls), ls, sh.aw,
		payments.Config{MinTopUpKES: cfg.Payments.MinTopUpKES, SandboxSettle: cfg.Payments.SandboxSettle,
			TopUpCooldown: cfg.Payments.TopUpCooldown, ShortCode: cfg.Payments.ShortCode,
			QueryRetryBase: cfg.Payments.QueryRetryBase, QueryRetryMax: cfg.Payments.QueryRetryMax, MaxQueries: cfg.Payments.MaxQueries}).
		WithGate(s.gate).WithHolds(s.aml).WithMetrics(sh.metrics)
	if p := cfg.Payments; p.C2BEnabled() {
		s.payments.WithC2B(sh.daraja, payments.C2BConfig{ShortCode: p.C2BShortCode})
	}
	s.tickets = tickets.NewService(pool, sh.clk, s.identity, s.rg, wallet.NewService(ls), ls, sh.aw, wallet.ErrInsufficientFunds).
		WithGate(s.gate).WithSpendLimits(tickets.SpendLimitsFrom(s.rg, draws.WonSince)) // the player's own spending and loss limits
	s.payments.WithCreditHook(s.tickets) // a top-up that pays for tickets buys them when it is credited (ADR 0057)
	s.jackpots = jackpots.NewService(pool, sh.clk, ls, sh.aw)

	// Payouts need B2C; without it withdrawals are refused (fail closed).
	var pd payouts.Daraja
	if cfg.Payments.B2CEnabled() {
		pd = sh.daraja
	}
	s.payouts = payouts.NewService(pool, sh.clk, pd, payouts.NewRiverEnqueuer(sh.insertOnly), s.identity, wallet.NewService(ls), ls, sh.aw, payouts.Config{},
		wallet.ErrInsufficientFunds).WithGate(s.gate).WithHolds(s.aml)

	// Draws use the League of Entropy's quicknet, verified against the pinned key, through its public relays.
	s.draws = draws.NewService(pool, sh.clk, sh.keyring, drand.New(drand.Quicknet, drand.DefaultRelays, sh.hc), ls).
		WithEnvironment(sandboxed(s.gate)) // physical draws mark sandbox slips and certificates (ADR 0060)
	return s
}

// staff builds the back office's sign-in and the services it acts through. Those run on STAFF_DATABASE_URL (the
// worker's role: the API's role may not change draws or payouts); without it, in single-role mode, they share the
// API's pool. Without staff sign-in configured the /v1/staff routes answer 503.
func (a *App) staff(ctx context.Context, sh shared, base services) (staff.Authenticator, api.StaffServices, error) {
	c := sh.cfg.API.Staff
	if !c.Enabled {
		return nil, api.StaffServices{}, nil
	}
	pool, svc := a.pool, base
	if c.DatabaseURL != "" {
		p, err := db.Open(ctx, c.DatabaseURL)
		if err != nil {
			return nil, api.StaffServices{}, fmt.Errorf("app: staff database: %w", err)
		}
		a.staffPool, pool, svc = p, p, buildServices(p, sh)
	}
	var ids staff.IDTokenVerifier // Google and Apple only when a client id is configured; passwords always work
	if providers := staffProviders(c); len(providers) > 0 {
		ids = identity.NewOIDCVerifier(clock.Wall{}, sh.hc, providers)
	}
	members := staff.NewService(pool, sh.clk, ids, sh.aw, crypto.MAC(sh.cfg.API.AuthKey, "staff-password-pepper")).
		WithTwoStep(sh.keyring) // every staff session passes a code from an authenticator app (ADR 0047)
	if m := sh.cfg.Mail; m.BackOfficeURL != "" {
		members.WithPasswordResets(staff.PasswordResets{Sender: mailer(m), BackOfficeURL: m.BackOfficeURL})
	}
	switch {
	case c.BootstrapReset:
		// the owner's way back in without database access: the bootstrap admin gets the temporary password again
		if _, err := members.EmergencyPassword(ctx, c.BootstrapAdmin, c.BootstrapPassword, true); err != nil {
			return nil, api.StaffServices{}, fmt.Errorf("app: staff bootstrap reset: %w", err)
		}
		slog.Warn("STAFF_BOOTSTRAP_RESET is on: the bootstrap admin's password was reset to STAFF_BOOTSTRAP_PASSWORD and their sessions ended; remove the variable once they have signed in", "admin", c.BootstrapAdmin)
	case c.BootstrapAdmin != "":
		if err := members.Bootstrap(ctx, c.BootstrapAdmin, c.BootstrapPassword); err != nil {
			return nil, api.StaffServices{}, fmt.Errorf("app: staff bootstrap admin: %w", err)
		}
	}
	return members, api.StaffServices{
		Identity: svc.identity, KYC: svc.kyc, Payments: svc.payments, Draws: svc.draws, Payouts: svc.payouts, Tickets: svc.tickets, Jackpots: svc.jackpots, Audit: sh.aw,
		Alerts: a.alertsOn(pool, svc.draws), Members: members, Finance: finance.NewService(pool, sh.clk, sh.aw), Metrics: metrics.NewService(pool, sh.clk),
		Oversight: a.withGuardView(oversight.NewService(pool, sh.clk, oversightSettings(sh.cfg))), Jobs: oversight.NewJobControl(pool, sh.insertOnly, sh.aw), RG: svc.rg, Gate: svc.gate, AML: svc.aml,
		AuditChain: audit.NewChain(pool, sh.clk, audit.ChainKey(sh.cfg.API.AuthKey)),
		Register:   compliance.NewRegister(pool, sh.clk, sh.aw),
		Complaints: complaints.NewService(pool, sh.clk, sh.aw),
		Regulator:  regulator.NewService(pool, sh.clk, sh.aw, nil),
		TestCredit: testcredit.NewService(pool, svc.gate, wallet.NewService(ledger.NewStore()), sh.aw),
		Raffle:     raffle.NewService(pool, sh.clk, svc.gate, svc.draws, sh.aw),
		Paybill:    paybillService(pool, sh),
	}, nil
}

// paybillService registers the paybill's addresses with the API's own Daraja client (through the shared limiter), or
// is nil without a paybill.
func paybillService(pool *pgxpool.Pool, sh shared) *paybill.Service {
	if sh.daraja == nil {
		return nil
	}
	return paybill.New(pool, sh.daraja, sh.aw, sh.cfg.Payments)
}

// started is when this process started, for the back office's System page.
var started = time.Now() //nolint:forbidigo // the process's own start, not business time

// oversightSettings is what the back office's System page says about the configuration: no secrets, only what is on.
func oversightSettings(cfg config.Config) oversight.Settings {
	c, p := cfg.API, cfg.Payments
	daraja := ""
	if p.Enabled {
		switch u, _ := url.Parse(p.BaseURL); {
		case u != nil && u.Hostname() == "api.safaricom.co.ke":
			daraja = "production"
		case strings.TrimRight(p.BaseURL, "/") == config.SandboxURL:
			daraja = "sandbox"
		default:
			daraja = p.BaseURL
		}
	}
	delivery := AlertChannels(cfg)
	workers := "separate worker"
	if cfg.WorkersInProcess {
		workers = "in-process"
	}
	return oversight.Settings{
		Daraja: daraja, SandboxSettlement: p.SandboxSettle, STKSettlement: p.STKSettlement(), TopUpMinKES: p.MinTopUpKES, TopUpCooldownS: int64(p.TopUpCooldown.Seconds()),
		BuyGoods: p.TillNumber != "", Paybill: p.C2BEnabled(), Payouts: p.B2CEnabled(), Email: cfg.Mail.Enabled(),
		GoogleSignIn: c.SignIn.Google(), AppleSignIn: c.SignIn.Apple(), Attestation: c.Attestation.Mode, KYCRegistry: c.KYCURL != "",
		AlertsDelivery: delivery, Heartbeat: cfg.Alerts.HeartbeatURL != "", Workers: workers,
		StartedAt: started.UTC().Format(time.RFC3339), Version: os.Getenv("RENDER_GIT_COMMIT"),
	}
}

// staffProviders are the ID-token issuers staff may sign in with (ADR 0018): the back office's own Google and Apple
// clients, and the local staff realm in development (its password grant carries no nonce).
func staffProviders(c config.Staff) map[string]identity.OIDCProvider {
	p := map[string]identity.OIDCProvider{}
	if c.GoogleClientID != "" {
		p["google"] = identity.OIDCProvider{Issuers: []string{"https://accounts.google.com", "accounts.google.com"},
			Audiences: []string{c.GoogleClientID}, JWKSURL: "https://www.googleapis.com/oauth2/v3/certs"}
	}
	if c.AppleClientID != "" {
		p["apple"] = identity.OIDCProvider{Issuers: []string{"https://appleid.apple.com"}, Audiences: []string{c.AppleClientID},
			JWKSURL: "https://appleid.apple.com/auth/keys", NonceSHA256: true}
	}
	if c.Dev != nil {
		p["dev"] = identity.OIDCProvider{Issuers: []string{c.Dev.Issuer}, Audiences: c.Dev.ClientIDs, JWKSURL: c.Dev.JWKSURL, NonceOptional: true}
	}
	return p
}

// newAttestor builds the device attestation verifiers that are configured (App Attest trusts Apple's root; Play
// Integrity decodes through Google). A platform without one never passes.
func newAttestor(c config.Attestation, hc *http.Client) (identity.Attestor, error) {
	now := func() time.Time { t, _ := clock.Wall{}.Now(context.Background(), nil); return t } // certificate and verdict ages
	var r attest.Router
	if c.AppID != "" {
		r.IOS = attest.NewAppAttest(c.AppID, attest.AppleAppAttestationRoot(), c.AllowDevelopment, now)
	}
	if c.PlayPackage != "" {
		d, err := attest.NewGoogleDecoder(c.PlayServiceAccount, c.PlayPackage, "https://playintegrity.googleapis.com", hc, now)
		if err != nil {
			return nil, err
		}
		r.Android = attest.NewPlayIntegrity(c.PlayPackage, c.PlayCertDigests, d, now)
	}
	if r.IOS == nil && r.Android == nil {
		return identity.UnavailableAttestor{}, nil
	}
	return r, nil
}

// NewDaraja builds the Daraja client from configuration, with the paybill calls when C2B is configured and the payout
// calls when B2C is. lotteryctl
// uses it too, to register the paybill URLs.
func NewDaraja(p config.Payments) (*daraja.Client, error) {
	client, err := daraja.New(daraja.Config{
		BaseURL: p.BaseURL, ConsumerKey: p.ConsumerKey, ConsumerSecret: p.ConsumerSecret, ShortCode: p.ShortCode,
		Passkey: p.Passkey, TillNumber: p.TillNumber, CallbackURL: p.CallbackURL(), AllowProduction: p.AllowProduction,
	}, daraja.NewHTTPClient(), clock.Wall{})
	if err != nil {
		return nil, err
	}
	if p.C2BEnabled() {
		if client, err = client.WithC2B(daraja.C2BConfig{ShortCode: p.C2BShortCode, Initiator: p.Initiator, SecurityCredential: p.SecurityCredential,
			ResultURL: p.C2BURL("status-result"), TimeoutURL: p.C2BURL("status-timeout")}); err != nil {
			return nil, err
		}
	}
	if p.B2CEnabled() {
		if client, err = client.WithB2C(daraja.B2CConfig{ShortCode: p.B2CShortCode, Initiator: p.Initiator, SecurityCredential: p.SecurityCredential,
			ResultURL: p.B2CURL("result"), TimeoutURL: p.B2CURL("timeout"), StatusResultURL: p.B2CURL("status-result"),
			StatusTimeoutURL: p.B2CURL("status-timeout")}); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// guardConfig turns the configuration into the shared limiter's; zero values keep the guard's defaults.
func guardConfig(p config.Payments, rec *paymetrics.Recorder) darajaguard.Config {
	g := p.Guard
	c := darajaguard.Config{Environment: p.Environment(), MaxInFlight: g.MaxInFlight, ThrottleCooldown: g.ThrottleCooldown,
		BreakerFailures: g.BreakerFailures, BreakerWindow: g.BreakerWindow, BreakerOpen: g.BreakerOpen,
		Ops: map[daraja.Op]darajaguard.Limit{}, OnBreaker: rec.Breaker}
	for op, r := range g.Limits {
		l := darajaguard.Limit{Rate: r.PerSecond, Burst: r.Burst}
		if op == "global" {
			c.Global = l
		} else {
			c.Ops[daraja.Op(op)] = l
		}
	}
	return c
}

// withGuardView lets the System page show the shared Daraja limiter.
func (a *App) withGuardView(o *oversight.Service) *oversight.Service {
	if a.guard == nil {
		return o
	}
	return o.WithGuard(func(ctx context.Context) (oversight.GuardView, error) {
		st, err := a.guard.State(ctx)
		if err != nil {
			return oversight.GuardView{}, err
		}
		v := oversight.GuardView{Available: st.Available, CooldownS: st.Cooldown.Seconds(), InFlight: st.InFlight, OpenOps: []string{}}
		for op := range st.OpenOps {
			v.OpenOps = append(v.OpenOps, string(op))
		}
		slices.Sort(v.OpenOps)
		return v, nil
	})
}

// DarajaGuard is the shared limiter in front of Daraja (nil without Daraja configuration), for diagnostics.
func (a *App) DarajaGuard() *darajaguard.Guard { return a.guard }

// StartWorkers starts the background job workers (a no-op when the API is not configured).
func (a *App) StartWorkers(ctx context.Context) error {
	if a.kyc == nil {
		return nil
	}
	workers := river.NewWorkers()
	// the worker side needs the verification service without the enqueuer; it shares provider, keys and pool
	kyc.AddWorkers(workers, a.kyc)
	payments.AddWorkers(workers, a.payments)
	tickets.AddWorkers(workers, a.tickets)
	draws.AddWorkers(workers, a.draws)
	payouts.AddWorkers(workers, a.payouts)
	alerts.AddWorkers(workers, a.alerts())
	aml.AddWorkers(workers, a.aml)
	audit.AddWorkers(workers, audit.NewChain(a.pool, clock.Postgres{}, audit.ChainKey(a.cfg.API.AuthKey)))
	// reports for the regulator (ADR 0051): collected hourly; no adapter sends them until the GRA publishes an interface
	regulator.AddWorkers(workers, regulator.NewService(a.pool, clock.Postgres{}, audit.NewWriter(), nil))
	periodic := slices.Concat(payments.PeriodicJobs(), tickets.PeriodicJobs(), draws.PeriodicJobs(), payouts.PeriodicJobs(), alerts.PeriodicJobs(),
		aml.PeriodicJobs(), audit.PeriodicJobs(), regulator.PeriodicJobs())
	// in-app notices to players (ADR 0066): raffle numbers, draws about to start, results
	notices.AddWorkers(workers, notices.NewService(a.pool, clock.Postgres{}))
	periodic = append(periodic, notices.PeriodicJobs()...)
	if a.winNotice != nil {
		winnotice.AddWorkers(workers, a.winNotice)
		periodic = append(periodic, winnotice.PeriodicJobs()...)
	}
	wc, err := river.NewClient(riverpgxv5.New(a.pool), &river.Config{
		Schema: db.RiverSchema, Workers: workers,
		PeriodicJobs: periodic,
		Queues:       map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 10}},
	})
	if err != nil {
		return err
	}
	if err := wc.Start(ctx); err != nil {
		return err
	}
	a.workers = wc
	return nil
}

// mailer sends through the configured SMTP server, or only logs when there is none.
// dataExport emails players copies of their data (ADR 0038). Without a mail server there is nothing to send with,
// and the route says so (503) instead of pretending.
func dataExport(pool *pgxpool.Pool, sh shared, k *kyc.Service, m config.Mail) *dataexport.Service {
	if !m.Enabled() {
		return nil
	}
	return dataexport.NewService(pool, sh.clk, sh.aw, k, mailer(m)).WithSite(m.WebAppURL)
}

func mailer(m config.Mail) mail.Sender {
	if !m.Enabled() {
		return mail.Log{}
	}
	return mail.SMTP{Host: m.SMTPHost, Port: m.SMTPPort, Username: m.SMTPUsername, Password: m.SMTPPassword, From: m.From}
}

// ReconciliationStaleAfter is how long after its last run a daily reconciliation counts as not running.
const ReconciliationStaleAfter = 26 * time.Hour

// alerts builds the alert watch (ADR 0025): the checks of AlertChecks, sent through every channel of AlertNotifier,
// with ALERT_HEARTBEAT_URL pinged after each complete run.
func (a *App) alerts() *alerts.Service { return a.alertsOn(a.pool, a.draws) }

func (a *App) alertsOn(pool *pgxpool.Pool, ds *draws.Service) *alerts.Service {
	hc := &http.Client{Timeout: 10 * time.Second}
	clk := clock.Postgres{}
	cfg := alerts.Config{}
	if u := a.cfg.Alerts.HeartbeatURL; u != "" {
		cfg.Heartbeat = alerts.Heartbeat(u, hc)
	}
	checks := AlertChecks(pool, clk, ds, a.cfg)
	if a.guard != nil {
		checks = append(checks, alerts.DarajaGuardCheck(func(ctx context.Context) ([]string, error) {
			st, err := a.guard.State(ctx)
			if err != nil {
				return nil, err
			}
			open := make([]string, 0, len(st.OpenOps))
			for op := range st.OpenOps {
				open = append(open, string(op))
			}
			slices.Sort(open)
			return open, nil
		}))
	}
	return alerts.NewService(pool, clk, AlertNotifier(a.cfg, hc), audit.NewWriter(), cfg, checks...)
}

// AlertNotifier is every configured alert channel: Telegram (ALERT_TELEGRAM_BOT_TOKEN and ALERT_TELEGRAM_CHAT_ID, ADR
// 0056), the webhook (ALERT_WEBHOOK_URL), email to ALERT_EMAILS through the
// SMTP server, and the log when there is neither. A channel that fails does not stop the others.
func AlertNotifier(cfg config.Config, hc *http.Client) alerts.Notifier {
	var n alerts.Multi
	if a := cfg.Alerts; a.TelegramToken != "" {
		n = append(n, alerts.Telegram{Token: a.TelegramToken, ChatID: a.TelegramChatID, Client: hc, BackOfficeURL: cfg.Mail.BackOfficeURL})
	}
	if u := cfg.Alerts.WebhookURL; u != "" {
		n = append(n, alerts.Webhook{URL: u, Client: hc, Format: cfg.Alerts.WebhookFormat, Secret: cfg.Alerts.WebhookSecret,
			BackOfficeURL: cfg.Mail.BackOfficeURL})
	}
	if to := cfg.Alerts.Emails; len(to) > 0 {
		n = append(n, alerts.Email{Sender: mailer(cfg.Mail), To: to, BackOfficeURL: cfg.Mail.BackOfficeURL})
	}
	if len(n) == 0 {
		return alerts.LogNotifier{}
	}
	return n
}

// AlertChannels names the channels AlertNotifier sends to, for the System page: "telegram", "webhook", "email", a list
// of them ("telegram, email"), or "log".
func AlertChannels(cfg config.Config) string {
	var names []string
	if cfg.Alerts.TelegramToken != "" {
		names = append(names, "telegram")
	}
	if cfg.Alerts.WebhookURL != "" {
		names = append(names, "webhook")
	}
	if len(cfg.Alerts.Emails) > 0 {
		names = append(names, "email")
	}
	if len(names) == 0 {
		return "log"
	}
	return strings.Join(names, ", ")
}

// AlertChecks are every check the watch runs (docs/runbooks/alerts.md lists what each raises), on pool with the
// thresholds of cfg; lotteryctl alerts watch runs the same ones.
func AlertChecks(pool *pgxpool.Pool, clk clock.Clock, ds *draws.Service, all config.Config) []alerts.Check {
	cfg := all.Alerts
	th := alerts.Thresholds(cfg.Thresholds)
	gate := compliance.NewGate(pool, clk, audit.NewWriter(), compliance.Config{Mode: compliance.Mode(all.Operating.Mode),
		LicenceReference: all.Operating.LicenceReference})
	return []alerts.Check{
		alerts.DrawsOverdue(ds.Overdue),
		alerts.ReconciliationCheck(pool, clk, ReconciliationStaleAfter),
		alerts.RemittanceCheck(pool, clk, cfg.KRARemitWarnAfter, cfg.KRARemitDueAfter),
		alerts.TopUpsCheck(pool, clk, payments.DefaultExpiry, th),
		alerts.PaybillCheck(pool, clk, th),
		alerts.PayoutsCheck(pool, clk, th),
		alerts.B2CFloatCheck(pool, th),
		alerts.StatementCheck(pool, clk, th),
		alerts.JobsCheck(pool, clk, th),
		alerts.KYCQueueCheck(pool, clk, th),
		alerts.ClosuresCheck(pool, clk, th),
		alerts.RegisterCheck(pool, clk),
		alerts.ComplaintsCheck(pool, clk),
		OperatingCheck(gate),
		alerts.PhysicalCheck(pool, clk),
		alerts.NumberingCheck(func(ctx context.Context) (draws.Readiness, error) {
			st, err := gate.Current(ctx)
			if err != nil {
				return draws.Readiness{}, err
			}
			moves, err := gate.Allows(ctx, compliance.OpBuyTickets)
			if err != nil {
				return draws.Readiness{}, err
			}
			return ds.Readiness(ctx, string(st.Mode), moves)
		}),
	}
}

// Alert kinds of the operating mode (ADR 0027).
const (
	KindOperationsStopped = "operations.stopped"
	KindLiveRequest       = "operations.live_request"
	KindAreaPaused        = "operations.area_paused"
)

// OperatingCheck pages while staff have stopped money moving, and warns for each paused area and each live request
// waiting for its second admin. It reads only what is recorded, so the worker and lotteryctl (which may run without OPERATING_MODE) agree.
func OperatingCheck(g *compliance.Gate) alerts.Check {
	return alerts.Check{Name: "operating", Kinds: []string{KindOperationsStopped, KindLiveRequest, KindAreaPaused}, Run: func(ctx context.Context) ([]alerts.Alert, error) {
		st, err := g.Current(ctx)
		if err != nil {
			return nil, err
		}
		var out []alerts.Alert
		if c := st.Latest; c != nil && c.Mode == compliance.Disabled {
			out = append(out, alerts.Alert{Kind: KindOperationsStopped, Subject: "operating_mode", Severity: alerts.Page,
				Summary: "Money operations are stopped (" + c.Reason + "): top-ups, plays and withdrawals are refused until an admin resumes them",
				Details: map[string]any{"reason": c.Reason, "stopped_by": c.ChangedBy, "stopped_at": c.At}})
		}
		switches, err := g.Switches(ctx)
		if err != nil {
			return nil, err
		}
		for _, sw := range switches {
			if sw.Paused {
				out = append(out, alerts.Alert{Kind: KindAreaPaused, Subject: string(sw.Area), Severity: alerts.Warn,
					Summary: "Staff paused " + string(sw.Area) + " (" + sw.Reason + "): they are refused until an admin resumes them",
					Details: map[string]any{"area": string(sw.Area), "reason": sw.Reason, "paused_by": sw.ChangedBy, "paused_at": sw.At}})
			}
		}
		reqs, err := g.OpenLiveRequests(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range reqs {
			out = append(out, alerts.Alert{Kind: KindLiveRequest, Subject: r.ID, Severity: alerts.Warn,
				Summary: "A request to operate live under licence " + r.LicenceReference + " waits for a second admin",
				Details: map[string]any{"request": r.ID, "requested_by": r.RequestedBy, "at": r.At}})
		}
		return out, nil
	}}
}

// StopStreams ends every open payment stream and refuses new ones. The server calls it when shutdown begins, since
// a stream would otherwise hold the shutdown until its client went away.
func (a *App) StopStreams() {
	if a.live != nil {
		a.live.Close()
	}
}

// Close stops the workers and releases clients.
func (a *App) Close(ctx context.Context) {
	a.StopStreams()
	if a.stopLive != nil {
		a.stopLive()
	}
	if a.workers != nil {
		_ = a.workers.Stop(ctx)
	}
	if a.valkey != nil {
		a.valkey.Close()
	}
	if a.staffPool != nil {
		a.staffPool.Close()
	}
}

func newValkey(addr string) (valkey.Client, error) {
	opt := valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true}
	if strings.Contains(addr, "://") {
		parsed, err := valkey.ParseURL(addr)
		if err != nil {
			return nil, err
		}
		parsed.DisableCache = true
		opt = parsed
	}
	return valkey.NewClient(opt)
}

// refusingOIDC rejects every token: SSO stays off until a client id is configured.
type refusingOIDC struct{}

func (refusingOIDC) VerifyIDToken(context.Context, string, string, string) (string, error) {
	return "", errors.New("sso is not configured")
}

// oidcVerifier checks the players' Google and Apple ID tokens (ADR 0020). A token may name any of the app's client
// ids for that provider: the web client (also the phone apps' server client id) or the iOS client for Google; the
// Services ID (web, Android) or the iOS app's bundle id (native) for Apple.
func oidcVerifier(clk clock.Clock, hc *http.Client, c config.API) identity.IDTokenVerifier {
	providers := map[string]identity.OIDCProvider{}
	if c.SignIn.Google() {
		providers["google"] = identity.OIDCProvider{
			Issuers: []string{"https://accounts.google.com", "accounts.google.com"}, Audiences: c.SignIn.GoogleAudiences(),
			JWKSURL: "https://www.googleapis.com/oauth2/v3/certs",
		}
	}
	if c.SignIn.Apple() {
		providers["apple"] = identity.OIDCProvider{
			Issuers: []string{"https://appleid.apple.com"}, Audiences: c.SignIn.AppleAudiences(),
			JWKSURL: "https://appleid.apple.com/auth/keys", NonceSHA256: true,
		}
	}
	if len(providers) == 0 {
		return refusingOIDC{}
	}
	return identity.NewOIDCVerifier(clk, hc, providers)
}

// geo is the location signal (ADR 0031): nothing without the edge's country header; with real money, KE only.
func geo(pool *pgxpool.Pool, clk clock.Clock, header, mode string) *compliance.Geo {
	if header == "" {
		return nil
	}
	return compliance.NewGeo(pool, clk, compliance.Mode(mode) == compliance.Live)
}

// turnstileVerifier is the bot check's verifier, or nil when it is off.
func turnstileVerifier(t config.Turnstile) *turnstile.Verifier {
	if t.Mode == turnstile.Off || t.Secret == "" {
		return nil
	}
	return turnstile.New(t.Secret, t.Hostnames, "")
}

// sandboxed tells physical draws whether the platform moves practice money: sandbox mode, or not yet configured live.
func sandboxed(g *compliance.Gate) draws.Environment {
	return func(ctx context.Context, q dstore.DBTX) (bool, error) {
		st, err := g.Status(ctx, q)
		return st.Mode != compliance.Live, err
	}
}

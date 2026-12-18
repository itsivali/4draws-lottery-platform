// Package api assembles the public HTTP API: handlers over the identity, kyc and rg services, with authentication,
// idempotency and rate limiting applied uniformly. Modules stay free of HTTP; this package is the only place that
// knows routes and JSON shapes (api/openapi.yaml is the contract, and a test keeps the two in step).
package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/complaints"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/dataexport"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/kyc"
	"github.com/itsivali/4draws-lottery-platform/internal/notices"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payouts"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/challenge"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/idempotency"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/ratelimit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/turnstile"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// Deps are the collaborators the API needs.
type Deps struct {
	Identity *identity.Service
	KYC      *kyc.Service
	RG       *rg.Service
	// Payments is nil when Daraja is not configured: the routes then answer 503.
	Payments *payments.Service
	// Tickets sells numbered raffle tickets (ADR 0043); nil answers 503.
	Tickets *tickets.Service
	// Jackpots reads the four jackpots for the public jackpot route; nil answers 503.
	Jackpots *jackpots.Service
	// Draws publishes draws and their results; nil answers 503.
	Draws *draws.Service
	// Payouts sends withdrawals through M-Pesa B2C; nil answers 503.
	Payouts *payouts.Service
	// Complaints keeps players' complaints (ADR 0050); nil answers 503.
	Complaints *complaints.Service
	// Notices are the player's in-app notices (ADR 0066); nil answers 503.
	Notices *notices.Service
	// Staff authenticates back-office sessions (opened with a password, Google or Apple; ADR 0018, 0019); nil closes the /v1/staff routes (503).
	Staff staff.Authenticator
	// StaffServices are what the back office acts through (on the staff database pool).
	StaffServices StaffServices
	// Wallet reads players' balances and transactions; nil answers 503.
	Wallet *wallet.Reader
	// Live streams payment changes to players; nil disables GET /v1/payments/events (503).
	Live *payments.Live
	// CallbackPath is the secret segment of the STK callback URL and of the paybill hook URLs.
	CallbackPath string
	Idem         *idempotency.Store
	Limiter      *ratelimit.Limiter
	// TrustedProxyHeader is the header our load balancer sets with the client address ("" = use the socket address).
	TrustedProxyHeader string
	// TrustedProxyHops is how many trusted proxies appended to X-Forwarded-For (ignored for other headers).
	TrustedProxyHops int
	// CORSOrigins are the browser origins allowed to call /v1 (the player web app); empty turns CORS off.
	CORSOrigins []string
	// Challenges issues the single-use challenges device attestations are made for; nil answers 503.
	Challenges *challenge.Store
	// AttestationMode is ATTESTATION_MODE: off, record, refuse_failed or require ("" behaves as record).
	AttestationMode string
	// AttestationWeb is ATTESTATION_WEB: allow (default) or refuse web sessions on money routes under the strict modes.
	AttestationWeb string
	// SignIn is the players' Google and Apple sign-in (ADR 0020): which to offer, with which client ids.
	SignIn SignInProviders
	// Gate is the operating mode (ADR 0027) GET /v1/status reports; nil answers 503.
	Gate *compliance.Gate
	// Geo records the client's country at sign-up and on money moves and, with real money, refuses outside Kenya
	// (ADR 0031); nil records nothing. GeoCountryHeader is the header the edge sets (GEO_COUNTRY_HEADER).
	Geo              *compliance.Geo
	GeoCountryHeader string
	// DataExport emails a player a copy of their data (ADR 0038); nil (no mail server) answers 503.
	DataExport *dataexport.Service
	// Health is the public health report behind the status page; nil answers 503.
	Health *Health
	// Turnstile checks the bot-check tokens of sign-ups, sign-ins and password resets; TurnstileMode is
	// TURNSTILE_MODE (off, record or require; nil or off checks nothing).
	Turnstile     *turnstile.Verifier
	TurnstileMode string
}

// The limit every client address has on everything this API serves, before any route's own: a flood from one
// address is refused while the rest keep working (the edge absorbs larger floods). Mobile networks put many players
// behind one address, so it is generous; it fails open, as the routes that must fail closed have their own limits.
const (
	clientLimit       = 1200
	clientLimitWindow = time.Minute
)

// perClient applies the client-wide limit (no-op without a limiter, as in unit tests).
func (h *handlers) perClient(next http.Handler) http.Handler {
	if h.Limiter == nil {
		return next
	}
	return ratelimit.Middleware(h.Limiter, ratelimit.Rule{Name: "client", Limit: clientLimit, Window: clientLimitWindow}, h.clientIP)(next)
}

// noStore keeps API answers out of shared caches unless a handler says otherwise (public draws, the contract).
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

func principalFrom(ctx context.Context) (identity.Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(identity.Principal)
	return p, ok
}

// Mount registers the /v1 routes on r.
func Mount(d Deps) func(chi.Router) {
	h := &handlers{Deps: d}
	return func(r chi.Router) {
		// Daraja's callback: outside /v1 because it carries no token and no Idempotency-Key (it is authenticated by
		// its secret path and deduplicated by the payments module).
		r.With(h.perClient).Get("/", h.home)
		r.With(h.perClient).Get("/home.js", h.homeScript)
		r.With(h.perClient).Get("/openapi.yaml", h.openAPI)
		r.Post("/hooks/mpesa/stk/{path}", h.stkCallback)
		// Paybill hooks, under the same secret segment (C2B registration refuses URLs containing "mpesa").
		r.Post("/hooks/c2b/{path}/validate", h.c2bValidate)
		r.Post("/hooks/c2b/{path}/confirm", h.c2bConfirm)
		r.Post("/hooks/c2b/{path}/status-result", h.c2bStatusResult)
		r.Post("/hooks/c2b/{path}/status-timeout", h.c2bStatusTimeout)
		// Payout (B2C) hooks: payment results and the Transaction Status answers about payouts.
		r.Post("/hooks/b2c/{path}/result", h.b2cHook(payouts.CallbackResult))
		r.Post("/hooks/b2c/{path}/timeout", h.b2cHook(payouts.CallbackTimeout))
		r.Post("/hooks/b2c/{path}/status-result", h.b2cHook(payouts.CallbackStatusResult))
		r.Post("/hooks/b2c/{path}/status-timeout", h.b2cHook(payouts.CallbackStatusTimeout))
		// Apple's return URL for the Android app's Sign in with Apple: a form post from the browser, outside /v1 (no
		// token, no Idempotency-Key, no CORS); it only redirects back into the app.
		r.Post("/auth/apple/android", h.appleAndroidReturn)

		r.Route("/v1", func(r chi.Router) {
			r.Use(h.perClient)
			r.Use(noStore)
			r.Use(httpx.CORS(d.CORSOrigins))
			r.Use(h.staffAuth)
			r.Use(h.optionalAuth)
			r.Use(idempotency.Middleware(d.Idem, h.idempotencyPrincipal, idempotency.Options{}))

			// public (no token required)
			r.Post("/auth/signup", h.signup)
			r.Post("/auth/login", h.login)
			r.Post("/auth/refresh", h.refresh)
			r.Post("/auth/password/forgot", h.forgotPassword)
			r.Post("/auth/password/reset", h.resetPasswordWithToken)
			r.Post("/auth/email/verify", h.verifyEmail)
			r.Post("/auth/attestation/challenge", h.attestationChallenge)
			r.Get("/auth/providers", h.signInProviders)
			r.Get("/status", h.status)
			r.Get("/health", h.health)
			r.Post("/auth/sso/{provider}", h.ssoSignIn)
			r.Post("/auth/sso/{provider}/signup", h.ssoSignup)
			r.Get("/draws", h.listDraws)
			r.Get("/draws/upcoming", h.upcomingDraws)
			r.Get("/jackpots", h.publicJackpots)
			r.Get("/draws/{id}", h.getDraw)
			r.Get("/draws/{id}/certificate", h.drawCertificate)

			// back office: staff tokens only (authenticated by staffAuth), each route behind a role
			r.Route("/staff", h.mountStaff)

			// authenticated
			r.Group(func(r chi.Router) {
				r.Use(requireAuth)
				r.Use(h.activeTime)
				r.Post("/auth/logout", h.logout)
				r.Post("/auth/password/change", h.changePassword)
				r.Post("/auth/password/set", h.setPassword)
				r.Post("/auth/sso/{provider}/link", h.ssoLink)
				r.Get("/kyc", h.kycStatus)
				r.Post("/kyc", h.kycSubmit)
				r.Get("/rg/limits", h.rgLimits)
				r.Put("/rg/limits", h.rgSetLimit)
				r.Get("/rg/reality-check", h.rgRealityCheck)
				r.Put("/rg/reality-check", h.rgSetRealityCheck)
				r.Post("/rg/timeout", h.rgTimeout)
				r.Post("/rg/self-exclusion", h.rgSelfExclude)
				r.Get("/notices", h.needs(h.Notices != nil, "Notices", h.myNotices))
				r.Post("/notices/read", h.needs(h.Notices != nil, "Notices", h.readNotices))
				r.Get("/notices/preferences", h.needs(h.Notices != nil, "Notices", h.noticePreferences))
				r.Put("/notices/preferences", h.needs(h.Notices != nil, "Notices", h.setNoticePreferences))
				r.Get("/complaints", h.needs(h.Complaints != nil, "Complaints", h.myComplaints))
				r.Post("/complaints", h.needs(h.Complaints != nil, "Complaints", h.lodgeComplaint))
				r.Get("/complaints/{id}", h.needs(h.Complaints != nil, "Complaints", h.myComplaint))
				r.Post("/complaints/{id}/messages", h.needs(h.Complaints != nil, "Complaints", h.complaintMessage))
				r.Post("/payments/topups", h.startTopUp)
				r.Get("/payments", h.listPayments)
				r.Get("/payments/events", h.paymentEvents)
				r.Get("/payments/{id}", h.getPayment)
				r.Post("/payments/{id}/receipt", h.claimReceipt)
				r.Post("/plays", h.playGone)
				r.Get("/tickets/config", h.ticketConfig)
				r.Post("/tickets", h.buyTickets)
				r.Post("/tickets/mpesa", h.buyTicketsMpesa)
				r.Get("/tickets", h.myTickets)
				r.Get("/tickets/{ticket}", h.myTicket)
				r.Get("/draws/{id}/entries/mine", h.myDrawEntries)
				r.Post("/payouts/withdrawals", h.withdraw)
				r.Get("/payouts", h.listPayouts)
				r.Get("/payouts/{id}", h.getPayout)
				r.Get("/wallet", h.getWallet)
				r.Get("/account", h.getAccount)
				r.Post("/account/closure", h.requestClosure)
				r.Post("/account/data-export", h.requestDataExport)
				r.Put("/account/email", h.setEmail)
				r.Post("/account/email/verification", h.sendEmailVerification)
				r.Post("/account/identity", h.declareIdentity)
				r.Get("/account/sessions", h.listSessions)
				r.Post("/account/sessions/revoke-others", h.revokeOtherSessions)
				r.Get("/account/sign-ins", h.signIns)
			})
		})
	}
}

type handlers struct{ Deps }

// country is the client's country as the edge reports it, or "".
func (h *handlers) country(r *http.Request) string {
	if h.GeoCountryHeader == "" {
		return ""
	}
	return compliance.Country(r.Header.Get(h.GeoCountryHeader))
}

// geo records where an authenticated player's request comes from and writes 451 outside-kenya when it may not go on
// (ADR 0031).
func (h *handlers) geo(w http.ResponseWriter, r *http.Request, userID, action string) bool {
	err := h.Geo.Check(r.Context(), userID, action, h.country(r))
	switch {
	case err == nil:
		return true
	case errors.Is(err, compliance.ErrOutsideKenya):
		outsideKenya(w)
	default:
		internalError(w, err)
	}
	return false
}

func outsideKenya(w http.ResponseWriter) {
	httpx.WriteProblem(w, http.StatusUnavailableForLegalReasons, "outside-kenya", "4draws is only available in Kenya", "")
}

func (h *handlers) clientIP(r *http.Request) string {
	return httpx.ClientIPHops(r, h.TrustedProxyHeader, h.TrustedProxyHops)
}

// optionalAuth attaches the principal when a valid bearer token is present; protected routes enforce it separately.
func (h *handlers) optionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			if p, err := h.Identity.Authenticate(r.Context(), tok); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, p))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.WriteProblem(w, http.StatusUnauthorized, "unauthenticated", "Authentication required", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// idempotencyPrincipal scopes idempotency keys to the authenticated staff member or user, or to the client address
// before sign-in.
func (h *handlers) idempotencyPrincipal(r *http.Request) string {
	if m, ok := staffFrom(r.Context()); ok {
		return "staff:" + m.ID
	}
	if p, ok := principalFrom(r.Context()); ok {
		return "user:" + p.UserID
	}
	return "anon:" + h.clientIP(r)
}

// limit applies a fail-closed sliding-window limit to a key and writes the problem response when exceeded.
func (h *handlers) limit(w http.ResponseWriter, r *http.Request, key string, n int, window time.Duration) bool {
	d, err := h.Limiter.Allow(r.Context(), key, n, window)
	if err != nil {
		httpx.WriteProblemRetry(w, http.StatusServiceUnavailable, "unavailable", "Temporarily unavailable", "", 5)
		return false
	}
	if !d.Allowed {
		secs := int(d.RetryAfter.Seconds()) + 1
		httpx.WriteProblemRetry(w, http.StatusTooManyRequests, "rate-limited", "Too many requests", "", secs)
		return false
	}
	return true
}

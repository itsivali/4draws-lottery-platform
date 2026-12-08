// Package daraja is the client for Safaricom's M-Pesa Daraja API: OAuth, STK Push (Lipa na M-Pesa Online), the STK
// status query and STK callback parsing, paybill (C2B) payments, B2C payouts and the Transaction Status API. It knows nothing about payments, wallets or the database.
//
// Errors fall into two classes so callers can decide between retrying and giving up: ErrUnavailable (network trouble,
// 5xx, throttling, unreadable answers: retry later) and ErrRejected (Daraja understood the request and refused it: do
// not retry). Every failure is an *Error with a Category (errors.go) that says more: whether the request was sent at
// all (ErrNotSent), whether its outcome is unknown (ErrOutcomeUnknown), whether Daraja throttled it and for how long
// (RetryAfterOf). Requests can be coordinated across instances by a Guard (rate limits, a cooldown after a 429, a cap
// on requests in flight, a circuit breaker). Error texts never contain credentials, tokens, phone numbers or bodies.
package daraja

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Errors returned by the client.
var (
	ErrUnavailable = errors.New("daraja: unavailable")
	// ErrThrottled is an ErrUnavailable of the rate-limiting kind (HTTP 429): asking again soon only prolongs it.
	ErrThrottled      = fmt.Errorf("%w: throttled", ErrUnavailable)
	ErrRejected       = errors.New("daraja: rejected")
	ErrInvalidRequest = errors.New("daraja: invalid request")
	ErrBadCallback    = errors.New("daraja: malformed callback")
	// ErrBadAmount marks a malformed callback whose amount is not a positive whole number of shillings within limits.
	ErrBadAmount = errors.New("daraja: amount is not a positive whole number of shillings")
)

// MaxSTKAmountKES is the largest single M-Pesa transaction Safaricom allows.
const MaxSTKAmountKES = 250_000

const (
	requestTimeout = 30 * time.Second
	// refresh a token this long before Daraja says it expires, so it never lapses mid-request
	tokenMargin   = time.Minute
	maxBody       = 1 << 16
	timestampFmt  = "20060102150405"
	processingErr = "500.001.1001" // STK query: "The transaction is being processed"
	// stillProcessing is a result code (answered with HTTP 200) that means only "not finished yet"; treating it as a
	// failure would fail a payment the customer may still complete. Seen live from the sandbox.
	stillProcessing int32 = 4999
)

var (
	msisdnRE = regexp.MustCompile(`^254[17][0-9]{8}$`)
	tillRE   = regexp.MustCompile(`^[0-9]{5,8}$`)
)

// Config is the Daraja app and paybill configuration.
type Config struct {
	BaseURL        string // https://sandbox.safaricom.co.ke, or a local mock
	ConsumerKey    string
	ConsumerSecret string
	ShortCode      string // Lipa na M-Pesa Online shortcode: the paybill, or the store (head office) number of a till
	Passkey        string
	// TillNumber, when set, makes the prompt a Buy Goods payment (CustomerBuyGoodsOnline) into this till; the store
	// number in ShortCode still signs the request. Empty means a paybill payment into ShortCode.
	TillNumber  string
	CallbackURL string // where Daraja posts STK results; Safaricom only calls https
	// AllowProduction must be set to talk to api.safaricom.co.ke. Without it a production base URL is refused, so
	// production credentials cannot be used by accident.
	AllowProduction bool
}

func (c Config) validate() error {
	for name, v := range map[string]string{
		"consumer key": c.ConsumerKey, "consumer secret": c.ConsumerSecret, "shortcode": c.ShortCode,
		"passkey": c.Passkey, "callback url": c.CallbackURL,
	} {
		if v == "" {
			return fmt.Errorf("daraja: %s is required", name)
		}
	}
	if c.TillNumber != "" && !tillRE.MatchString(c.TillNumber) {
		return errors.New("daraja: till number must be 5 to 8 digits")
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return errors.New("daraja: base url must be an absolute http(s) url")
	}
	cb, err := url.Parse(c.CallbackURL)
	if err != nil || cb.Host == "" {
		return errors.New("daraja: callback url must be absolute")
	}
	safaricom := strings.HasSuffix(base.Hostname(), "safaricom.co.ke")
	if safaricom && (base.Scheme != "https" || cb.Scheme != "https") {
		return errors.New("daraja: Safaricom is reached, and calls back, over https only")
	}
	if base.Hostname() == "api.safaricom.co.ke" && !c.AllowProduction {
		return errors.New("daraja: production base url refused (set the explicit production switch)")
	}
	return nil
}

// Client calls Daraja. It is safe for concurrent use.
type Client struct {
	cfg   Config
	c2b   *C2BConfig // nil: paybill calls are not configured
	b2c   *B2CConfig // nil: payout calls are not configured
	hc    *http.Client
	clk   clock.Clock
	guard Guard    // nil: requests are not coordinated (operator commands, tests)
	obs   Observer // nil: nothing is measured

	// mu serialises token fetches: callers that find the token missing or stale wait for one fetch instead of each
	// asking Daraja for its own (a refresh stampede).
	mu      sync.Mutex
	token   string
	expires time.Time
}

// New returns a client. clk supplies the request timestamp and token expiry (a wall clock in production).
func New(cfg Config, hc *http.Client, clk clock.Clock) (*Client, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Client{cfg: cfg, hc: hc, clk: clk}, nil
}

// NewHTTPClient is the HTTP client for Daraja: pooled keep-alive connections, TLS 1.2 or later with the system's
// certificate checks (never skipped), and a timeout for each phase so a stalled Safaricom never holds a worker.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: requestTimeout + 5*time.Second,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: requestTimeout,
			ExpectContinueTimeout: time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
			MaxConnsPerHost:       32,
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		},
	}
}

func (c *Client) timestamp(ctx context.Context) (string, error) {
	t, err := c.clk.Now(ctx, nil)
	if err != nil {
		return "", err
	}
	return clock.InNairobi(t).Format(timestampFmt), nil
}

// accessToken returns the cached token, fetching a new one when none is cached or it is about to expire. A token
// Daraja refused early is passed as stale: it is dropped only if it is still the cached one, so callers that all saw
// the same 401 cause one fetch between them, not one each.
func (c *Client) accessToken(ctx context.Context, stale string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, err := c.clk.Now(ctx, nil)
	if err != nil {
		return "", err
	}
	if stale != "" && c.token == stale {
		c.token = ""
	}
	if c.token != "" && now.Before(c.expires.Add(-tokenMargin)) {
		return c.token, nil
	}
	tok, life, err := c.fetchToken(ctx, now)
	if err != nil {
		return "", err
	}
	c.token, c.expires = tok, now.Add(life)
	return c.token, nil
}

func (c *Client) fetchToken(ctx context.Context, now time.Time) (string, time.Duration, error) {
	const op = OpOAuth
	done, err := c.acquire(ctx, op)
	if err != nil {
		return "", 0, err
	}
	started := time.Now() //nolint:forbidigo // a latency measurement, not business time
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/oauth/v1/generate?grant_type=client_credentials", nil)
	if err != nil {
		done(Outcome{Category: CatNotSent})
		return "", 0, &Error{Op: op, Category: CatNotSent, Detail: "build token request"}
	}
	req.SetBasicAuth(c.cfg.ConsumerKey, c.cfg.ConsumerSecret)
	resp, err := c.hc.Do(req)
	if err != nil {
		e := transportError(op, err)
		c.finish(op, done, Outcome{Category: e.Category}, started)
		return "", 0, e
	}
	defer func() { _ = resp.Body.Close() }()
	r := reply{status: resp.StatusCode, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), now)}
	r.raw, _ = io.ReadAll(io.LimitReader(resp.Body, maxBody))
	c.finish(op, done, outcomeOf(op, r), started)
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", 0, &Error{Op: op, Category: CatThrottled, HTTPStatus: r.status, RetryAfter: r.retryAfter, Detail: "token endpoint"}
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// Daraja answers bad credentials with 400 "Invalid Credentials" (or 401)
		return "", 0, &Error{Op: op, Category: CatAuth, HTTPStatus: r.status, Detail: "token endpoint"}
	case resp.StatusCode != http.StatusOK:
		return "", 0, &Error{Op: op, Category: CatUnavailable, HTTPStatus: r.status, RetryAfter: r.retryAfter, Detail: "token endpoint"}
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   string `json:"expires_in"`
	}
	if err := json.Unmarshal(r.raw, &out); err != nil || out.AccessToken == "" {
		return "", 0, &Error{Op: op, Category: CatUnavailable, HTTPStatus: r.status, Detail: "unreadable token answer"}
	}
	secs, err := strconv.Atoi(out.ExpiresIn)
	if err != nil || secs <= 0 {
		return "", 0, &Error{Op: op, Category: CatUnavailable, HTTPStatus: r.status, Detail: "unreadable token lifetime"}
	}
	return out.AccessToken, time.Duration(secs) * time.Second, nil
}

// apiError is Daraja's error envelope.
type apiError struct {
	RequestID    string `json:"requestId"`
	ErrorCode    string `json:"errorCode"`
	ErrorMessage string `json:"errorMessage"`
}

// reply is one answer Daraja gave.
type reply struct {
	status     int
	raw        []byte
	retryAfter time.Duration
}

// call posts body to path with a bearer token and returns Daraja's answer. A 401 (a token revoked or expired early on
// Daraja's side) is asked once more with a fresh token; a second 401 is CatAuth. Without a token nothing was sent, so
// a token failure is reported as not sent (or throttled, or refused credentials) for the call itself.
func (c *Client) call(ctx context.Context, path string, body any) (reply, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return reply{}, err
	}
	op := opFor(path)
	stale := ""
	for attempt := 0; ; attempt++ {
		tok, err := c.accessToken(ctx, stale)
		if err != nil {
			return reply{}, tokenFailure(op, err)
		}
		r, err := c.post(ctx, op, path, tok, payload)
		if err != nil {
			return reply{}, err
		}
		if r.status == http.StatusUnauthorized {
			if attempt == 0 {
				stale = tok
				continue
			}
			return reply{}, &Error{Op: op, Category: CatAuth, HTTPStatus: r.status, Detail: "token refused twice"}
		}
		return r, nil
	}
}

// tokenFailure restates a failure to get a token as the failure of the call that needed it: the call never left.
func tokenFailure(op Op, err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	out := &Error{Op: op, Category: CatNotSent, RetryAfter: e.RetryAfter, Detail: "no token: " + string(e.Category)}
	switch e.Category {
	case CatThrottled:
		out.Category = CatThrottled // as a local refusal: throttled and not sent
	case CatAuth:
		out.Category = CatAuth
	}
	return out
}

func (c *Client) acquire(ctx context.Context, op Op) (func(Outcome), error) {
	if c.guard == nil {
		return func(Outcome) {}, nil
	}
	done, err := c.guard.Acquire(ctx, op)
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			// a guard that fails in an unexpected way still keeps the request in
			err = &Error{Op: op, Category: CatNotSent, Detail: "held back: limiter error"}
			errors.As(err, &e)
		}
		if c.obs != nil {
			c.obs.ObserveDaraja(op, Outcome{Category: e.Category, RetryAfter: e.RetryAfter}, 0)
		}
		return nil, err
	}
	return done, nil
}

func (c *Client) finish(op Op, done func(Outcome), o Outcome, started time.Time) {
	done(o)
	if c.obs != nil {
		c.obs.ObserveDaraja(op, o, time.Since(started))
	}
}

func (c *Client) post(ctx context.Context, op Op, path, tok string, payload []byte) (reply, error) {
	done, err := c.acquire(ctx, op)
	if err != nil {
		return reply{}, err
	}
	started := time.Now() //nolint:forbidigo // a latency measurement, not business time
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		done(Outcome{Category: CatNotSent})
		return reply{}, &Error{Op: op, Category: CatNotSent, Detail: "build request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.hc.Do(req)
	if err != nil {
		e := transportError(op, err)
		c.finish(op, done, Outcome{Category: e.Category}, started)
		return reply{}, e
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		c.finish(op, done, Outcome{HTTPStatus: resp.StatusCode, Category: CatOutcomeUnknown}, started)
		return reply{}, &Error{Op: op, Category: CatOutcomeUnknown, HTTPStatus: resp.StatusCode, Detail: "answer cut off"}
	}
	now, _ := c.clk.Now(ctx, nil)
	r := reply{status: resp.StatusCode, raw: raw, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), now)}
	c.finish(op, done, outcomeOf(op, r), started)
	return r, nil
}

// outcomeOf tells the guard what an answer says about Daraja's health: a 429 throttles, a 5xx is an outage, anything
// else (including refusals, and the STK query's "still being processed" 500) shows Daraja working.
func outcomeOf(op Op, r reply) Outcome {
	o := Outcome{HTTPStatus: r.status, RetryAfter: r.retryAfter}
	switch {
	case r.status == http.StatusTooManyRequests:
		o.Category = CatThrottled
	case r.status >= 500:
		var e apiError
		if op == OpSTKQuery && json.Unmarshal(r.raw, &e) == nil && e.ErrorCode == processingErr {
			break
		}
		o.Category = CatUnavailable
	}
	return o
}

// transportError classifies a request that got no answer. A failure to resolve or connect means nothing reached
// Daraja; anything after that (a timeout, a reset) may have reached it.
func transportError(op Op, err error) *Error {
	var dns *net.DNSError
	var ne *net.OpError
	switch {
	case errors.As(err, &dns):
		return &Error{Op: op, Category: CatNotSent, Detail: "dns lookup failed"}
	case errors.As(err, &ne) && ne.Op == "dial":
		return &Error{Op: op, Category: CatNotSent, Detail: "connection failed"}
	case errors.Is(err, context.Canceled):
		return &Error{Op: op, Category: CatOutcomeUnknown, Detail: "cancelled"}
	}
	var te interface{ Timeout() bool }
	if errors.As(err, &te) && te.Timeout() {
		return &Error{Op: op, Category: CatOutcomeUnknown, Detail: "timed out"}
	}
	return &Error{Op: op, Category: CatOutcomeUnknown, Detail: "no answer"}
}

// classify turns a non-2xx answer into an error: 429 throttles, 401/403 are credentials, other 4xx are rejections
// (Daraja understood and refused), 5xx are outages (500.002.1001 "temporarily unavailable", 502, 503, 504).
func (c *Client) classify(path string, r reply) error {
	var e apiError
	_ = json.Unmarshal(r.raw, &e)
	out := &Error{Op: opFor(path), HTTPStatus: r.status, Code: e.ErrorCode, Message: c.safeMessage(e.ErrorMessage), RetryAfter: r.retryAfter, Detail: path}
	switch {
	case r.status == http.StatusTooManyRequests:
		out.Category = CatThrottled
	case r.status == http.StatusUnauthorized || r.status == http.StatusForbidden:
		out.Category = CatAuth
	case r.status >= 400 && r.status < 500:
		out.Category = CatRejected
	default:
		out.Category = CatUnavailable
	}
	return out
}

// safeMessage keeps the words of Daraja's error message that say why (for example "Invalid TransactionType"). Daraja
// may echo what it was sent, so any word with a digit (phone numbers, encoded credentials, shortcodes) and any
// configured credential is dropped; the result is bounded and quoted by the caller so it cannot forge a log line.
func (c *Client) safeMessage(m string) string {
	secrets := []string{c.cfg.ConsumerKey, c.cfg.ConsumerSecret, c.cfg.Passkey}
	if c.c2b != nil {
		secrets = append(secrets, c.c2b.Initiator, c.c2b.SecurityCredential)
	}
	if c.b2c != nil {
		secrets = append(secrets, c.b2c.Initiator, c.b2c.SecurityCredential)
	}
	var kept []string
	for _, w := range strings.Fields(m) {
		if strings.ContainsAny(w, "0123456789") || slices.ContainsFunc(secrets, func(s string) bool { return s != "" && strings.Contains(w, s) }) {
			kept = append(kept, "…")
			continue
		}
		kept = append(kept, w)
	}
	out := strings.Join(kept, " ")
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func (c *Client) password(ts string) string {
	return base64.StdEncoding.EncodeToString([]byte(c.cfg.ShortCode + c.cfg.Passkey + ts))
}

// STKPushRequest asks the customer's phone to approve a paybill payment.
type STKPushRequest struct {
	MSISDN      string // 2547XXXXXXXX / 2541XXXXXXXX: the phone that receives the prompt and pays
	AmountKES   int64
	AccountRef  string // shown to the customer; at most 12 characters
	Description string
}

// STKPushResult identifies an accepted push; the outcome arrives later by callback (or the status query).
type STKPushResult struct {
	MerchantRequestID string
	CheckoutRequestID string
}

// STKPush sends the payment prompt. Acceptance means only that the prompt was queued, never that anyone paid.
func (c *Client) STKPush(ctx context.Context, r STKPushRequest) (STKPushResult, error) {
	if r.AmountKES <= 0 || r.AmountKES > MaxSTKAmountKES || !msisdnRE.MatchString(r.MSISDN) ||
		r.AccountRef == "" || len(r.AccountRef) > 12 || len(r.Description) > 13 {
		return STKPushResult{}, ErrInvalidRequest
	}
	ts, err := c.timestamp(ctx)
	if err != nil {
		return STKPushResult{}, err
	}
	const path = "/mpesa/stkpush/v1/processrequest"
	kind, partyB := "CustomerPayBillOnline", c.cfg.ShortCode
	if c.cfg.TillNumber != "" {
		kind, partyB = "CustomerBuyGoodsOnline", c.cfg.TillNumber
	}
	ans, err := c.call(ctx, path, map[string]any{
		"BusinessShortCode": c.cfg.ShortCode, "Password": c.password(ts), "Timestamp": ts,
		"TransactionType": kind, "Amount": r.AmountKES, "PartyA": r.MSISDN, "PartyB": partyB,
		"PhoneNumber": r.MSISDN, "CallBackURL": c.cfg.CallbackURL, "AccountReference": r.AccountRef,
		"TransactionDesc": r.Description,
	})
	if err != nil {
		return STKPushResult{}, err
	}
	if ans.status != http.StatusOK {
		return STKPushResult{}, c.classify(path, ans)
	}
	var out struct {
		MerchantRequestID string `json:"MerchantRequestID"`
		CheckoutRequestID string `json:"CheckoutRequestID"`
		ResponseCode      string `json:"ResponseCode"`
	}
	if err := json.Unmarshal(ans.raw, &out); err != nil {
		// the push may have been queued: its answer was not readable
		return STKPushResult{}, &Error{Op: OpSTKPush, Category: CatOutcomeUnknown, HTTPStatus: ans.status, Detail: "unreadable push answer"}
	}
	if out.ResponseCode != "0" && out.ResponseCode != "" {
		return STKPushResult{}, &Error{Op: OpSTKPush, Category: CatRejected, HTTPStatus: ans.status, Code: out.ResponseCode, Detail: "push response code"}
	}
	if out.ResponseCode == "" || out.CheckoutRequestID == "" {
		return STKPushResult{}, &Error{Op: OpSTKPush, Category: CatOutcomeUnknown, HTTPStatus: ans.status, Detail: "push answer without a checkout id"}
	}
	return STKPushResult{MerchantRequestID: out.MerchantRequestID, CheckoutRequestID: out.CheckoutRequestID}, nil
}

// State is the outcome of an STK request as Daraja reports it.
type State string

// STK outcomes.
const (
	Pending State = "pending" // the customer has not answered yet
	Paid    State = "paid"
	Failed  State = "failed" // cancelled, timed out, insufficient funds, wrong PIN...: no money moved
)

// STKStatus is the answer of the status query.
type STKStatus struct {
	State      State
	ResultCode int32
	ResultDesc string
}

// STKQuery asks Daraja for the outcome of a push. It is the authoritative check behind every callback: a callback
// alone is never trusted to move money.
func (c *Client) STKQuery(ctx context.Context, checkoutRequestID string) (STKStatus, error) {
	ts, err := c.timestamp(ctx)
	if err != nil {
		return STKStatus{}, err
	}
	const path = "/mpesa/stkpushquery/v1/query"
	r, err := c.call(ctx, path, map[string]any{
		"BusinessShortCode": c.cfg.ShortCode, "Password": c.password(ts), "Timestamp": ts,
		"CheckoutRequestID": checkoutRequestID,
	})
	if err != nil {
		return STKStatus{}, err
	}
	if r.status != http.StatusOK {
		// 500.001.1001 "The transaction is being processed" is an answer, not an outage; 500.002.1001 "Service is
		// temporarily unavailable" is an outage (classify)
		var e apiError
		if json.Unmarshal(r.raw, &e) == nil && e.ErrorCode == processingErr {
			return STKStatus{State: Pending}, nil
		}
		return STKStatus{}, c.classify(path, r)
	}
	var out struct {
		ResultCode json.RawMessage `json:"ResultCode"`
		ResultDesc string          `json:"ResultDesc"`
	}
	if err := json.Unmarshal(r.raw, &out); err != nil {
		return STKStatus{}, &Error{Op: OpSTKQuery, Category: CatUnavailable, HTTPStatus: r.status, Detail: "unreadable query answer"}
	}
	code, ok := resultCode(out.ResultCode)
	if !ok {
		return STKStatus{}, &Error{Op: OpSTKQuery, Category: CatUnavailable, HTTPStatus: r.status, Detail: "query answer without a result code"}
	}
	st := STKStatus{State: Failed, ResultCode: code, ResultDesc: out.ResultDesc}
	switch code {
	case 0:
		st.State = Paid
	case stillProcessing:
		st.State = Pending
	}
	return st, nil
}

// resultCode reads a result code Daraja sends either as a number or as a numeric string. Anything outside int32 is
// not a result code.
func resultCode(raw json.RawMessage) (int32, bool) {
	s := strings.Trim(string(raw), `"`)
	if s == "" || s == "null" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return int32(n), err == nil
}

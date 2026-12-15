// Package turnstile checks Cloudflare Turnstile tokens: the proof a sign-up, sign-in or password-reset request comes
// from a person in a browser or in the apps rather than from a script trying passwords or numbers at scale.
//
// Each client shows Cloudflare's widget before the request and sends its token in the X-Turnstile-Token header. The
// API asks Cloudflare (siteverify) whether the token is real, unused, recent and was issued for one of our hostnames.
// A token is good for one check only.
package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Header is the request header the clients put the token in.
const Header = "X-Turnstile-Token"

// SiteverifyURL is Cloudflare's verification endpoint.
const SiteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// Modes of TURNSTILE_MODE.
const (
	Off     = "off"     // never checked
	Record  = "record"  // checked and logged, never refused: for rolling the apps out before requiring it
	Require = "require" // a missing or bad token is refused
)

// ErrUnavailable is returned when Cloudflare could not be asked (network, timeout, a non-JSON answer).
var ErrUnavailable = errors.New("turnstile: siteverify unavailable")

// Verifier asks Cloudflare about tokens.
type Verifier struct {
	secret    string
	hostnames []string
	url       string
	client    *http.Client
}

// New returns a Verifier for secret. hostnames, when not empty, are the only hostnames a token may have been issued
// on (the widget's page); endpoint "" means Cloudflare's.
func New(secret string, hostnames []string, endpoint string) *Verifier {
	if endpoint == "" {
		endpoint = SiteverifyURL
	}
	return &Verifier{secret: secret, hostnames: hostnames, url: endpoint, client: &http.Client{Timeout: 5 * time.Second}}
}

// Result is what Cloudflare said about a token.
type Result struct {
	OK       bool
	Hostname string
	Codes    []string // Cloudflare's error codes, for the logs
}

// Verify reports whether token is a good, unused token issued on one of our hostnames. remoteIP, when known, is the
// client's address (Cloudflare uses it as one more signal). An empty token is not good; no request is made.
func (v *Verifier) Verify(ctx context.Context, token, remoteIP string) (Result, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 2048 { // Cloudflare's tokens are at most 2048 characters
		return Result{Codes: []string{"missing-input-response"}}, nil
	}
	form := url.Values{"secret": {v.secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, strings.NewReader(form.Encode()))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := v.client.Do(req)
	if err != nil {
		return Result{}, errors.Join(ErrUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	var body struct {
		Success  bool     `json:"success"`
		Hostname string   `json:"hostname"`
		Codes    []string `json:"error-codes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&body); err != nil {
		return Result{}, errors.Join(ErrUnavailable, err)
	}
	r := Result{OK: body.Success, Hostname: body.Hostname, Codes: body.Codes}
	if r.OK && len(v.hostnames) > 0 && !slices.Contains(v.hostnames, strings.ToLower(body.Hostname)) {
		r.OK = false
		r.Codes = append(r.Codes, "hostname-not-ours")
	}
	return r, nil
}

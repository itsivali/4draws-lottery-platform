package daraja

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Category says what a failed Daraja call means for the money it was about, so callers decide with errors.Is or
// CategoryOf and never by reading error text.
type Category string

// Categories of failure. Every *Error carries one.
const (
	// CatThrottled: Daraja answered 429 (its spike arrest), or this platform is holding back after one. The request
	// was not processed. Ask again later, no sooner than RetryAfter.
	CatThrottled Category = "throttled"
	// CatUnavailable: Daraja answered 5xx (500.002.1001 "Service is temporarily unavailable", 502, 503, 504). For a
	// request that changes something (a push, a payout) the outcome is unknown; for a query, ask again later.
	CatUnavailable Category = "unavailable"
	// CatNotSent: the request never reached Daraja: the shared limiter refused it, the circuit is open, the limiter
	// could not be reached, the connection or DNS lookup failed, or no token could be had. Nothing was processed and it
	// is safe to send it again later.
	CatNotSent Category = "not_sent"
	// CatOutcomeUnknown: the request may have reached Daraja but no answer was read (a timeout, a reset connection, an
	// unreadable answer). Never repeat a push or payout after this.
	CatOutcomeUnknown Category = "outcome_unknown"
	// CatAuth: Daraja refused the app's credentials (401 even with a fresh token, or the token endpoint refused them).
	// Nothing was processed, so it is a kind of not sent: safe to ask again later, which also rides out the sandbox's
	// occasional spurious "Invalid Credentials". If it lasts, an operator must fix the configuration.
	CatAuth Category = "auth"
	// CatRejected: Daraja understood the request and refused it (4xx, or a non-zero response code). Do not retry.
	CatRejected Category = "rejected"
	// CatInvalid: refused here before sending (a malformed number, an amount out of range).
	CatInvalid Category = "invalid_request"
)

// Sentinels. ErrUnavailable covers everything worth asking again later (throttled, unavailable, not sent, refused
// credentials, outcome unknown); ErrRejected what Daraja understood and refused. ErrNotSent and ErrOutcomeUnknown
// narrow ErrUnavailable down to what a push or payout needs to know: may it be sent again?
var (
	ErrNotSent        = fmt.Errorf("%w: not sent", ErrUnavailable)
	ErrOutcomeUnknown = fmt.Errorf("%w: outcome unknown", ErrUnavailable)
	ErrAuth           = fmt.Errorf("%w: credentials refused", ErrNotSent)
)

// Error is a classified Daraja failure. Its text never holds credentials, tokens, phone numbers or bodies.
type Error struct {
	Op         Op
	Category   Category
	HTTPStatus int           // 0 when no answer was read
	Code       string        // Daraja's errorCode, such as 500.002.1001; "" when none
	Message    string        // Daraja's errorMessage with anything sensitive removed (safeMessage)
	RetryAfter time.Duration // Daraja's Retry-After, or the hold a local refusal asks for; 0 when none
	Detail     string        // what happened, in a few safe words
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.sentinel().Error())
	b.WriteString(": ")
	b.WriteString(string(e.Op))
	if e.Detail != "" {
		b.WriteString(" " + e.Detail)
	}
	if e.HTTPStatus != 0 {
		b.WriteString(" status " + strconv.Itoa(e.HTTPStatus))
	}
	if e.Code != "" {
		b.WriteString(" code " + e.Code)
	}
	if e.Message != "" {
		b.WriteString(" " + strconv.Quote(e.Message))
	}
	return b.String()
}

func (e *Error) sentinel() error {
	switch e.Category {
	case CatThrottled:
		return ErrThrottled
	case CatNotSent:
		return ErrNotSent
	case CatOutcomeUnknown:
		return ErrOutcomeUnknown
	case CatAuth:
		return ErrAuth
	case CatRejected:
		return ErrRejected
	case CatInvalid:
		return ErrInvalidRequest
	}
	return ErrUnavailable
}

// Unwrap lets errors.Is find the category's sentinel. A local refusal after a 429 (the cooldown) is both throttled
// and not sent.
func (e *Error) Unwrap() []error {
	if e.Category == CatThrottled && e.HTTPStatus == 0 {
		return []error{ErrThrottled, ErrNotSent}
	}
	return []error{e.sentinel()}
}

// CategoryOf returns the category of a Daraja error ("" for nil or an error that is not one).
func CategoryOf(err error) Category {
	var e *Error
	if errors.As(err, &e) {
		return e.Category
	}
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrThrottled):
		return CatThrottled
	case errors.Is(err, ErrNotSent):
		return CatNotSent
	case errors.Is(err, ErrOutcomeUnknown):
		return CatOutcomeUnknown
	case errors.Is(err, ErrAuth):
		return CatAuth
	case errors.Is(err, ErrInvalidRequest):
		return CatInvalid
	case errors.Is(err, ErrRejected):
		return CatRejected
	case errors.Is(err, ErrUnavailable):
		return CatUnavailable
	}
	return ""
}

// RetryAfterOf is how long Daraja (or the local limiter) asked callers to wait; 0 when it did not say.
func RetryAfterOf(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// Refused is the error a Guard returns when it does not let a request go out: nothing reaches Daraja. cat is
// CatThrottled (a cooldown after a 429, or the shared rate limit) or CatNotSent (an open circuit, too many requests in
// flight, the limiter unreachable).
func Refused(op Op, cat Category, retryAfter time.Duration, why string) error {
	return &Error{Op: op, Category: cat, RetryAfter: retryAfter, Detail: "held back: " + why}
}

// maxRetryAfter bounds what a Retry-After header can ask for, so a bad header cannot park payments for days.
const maxRetryAfter = 10 * time.Minute

// parseRetryAfter reads a Retry-After header: seconds or an HTTP date. 0 when absent or unreadable.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(v); err == nil {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = t.Sub(now)
	}
	return min(max(d, 0), maxRetryAfter)
}

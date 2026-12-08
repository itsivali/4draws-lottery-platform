package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Delivery retries (ADR 0056): a channel that times out or answers 429/5xx is asked again after attemptWaits, or
// sooner than its Retry-After only if that is longer than maxRetryWait (then the watch tries again in 5 minutes).
var attemptWaits = []time.Duration{time.Second, 3 * time.Second}

const maxRetryWait = 15 * time.Second

// errPermanent marks an answer that asking again will not change (4xx other than 429).
var errPermanent = errors.New("alerts: refused")

// post sends the request build makes, up to len(attemptWaits)+1 times. what names the channel in errors, which never
// carry the URL (it holds the secret); explain reads a refusal's body into a few safe words.
func post(ctx context.Context, c *http.Client, what string, build func() (*http.Request, error), explain func([]byte) string) error {
	var last error
	for attempt := 0; ; attempt++ {
		req, err := build()
		if err != nil {
			return errors.New("alerts: bad " + what + " request")
		}
		wait, err := once(c, req, what, explain)
		if err == nil || errors.Is(err, errPermanent) {
			return err
		}
		last = err
		if attempt >= len(attemptWaits) {
			return last
		}
		wait = max(wait, attemptWaits[attempt])
		if wait > maxRetryWait {
			return last
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return last
		case <-t.C:
		}
	}
}

func once(c *http.Client, req *http.Request, what string, explain func([]byte) string) (time.Duration, error) {
	res, err := c.Do(req) //nolint:gosec // the configured alert endpoint (https, checked by config)
	if err != nil {
		return 0, errors.New("alerts: " + what + " unreachable") // the error would print the secret URL
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode >= 200 && res.StatusCode <= 299 {
		return 0, nil
	}
	msg := "alerts: " + what + " answered " + strconv.Itoa(res.StatusCode)
	if explain != nil {
		if why := explain(body); why != "" {
			msg += ": " + why
		}
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		return retryAfter(res.Header.Get("Retry-After"), body), errors.New(msg)
	}
	return 0, errors.Join(errPermanent, errors.New(msg))
}

// retryAfter reads a Retry-After header, or Telegram's parameters.retry_after.
func retryAfter(h string, body []byte) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	var tg struct {
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(body, &tg) == nil && tg.Parameters.RetryAfter > 0 {
		return time.Duration(tg.Parameters.RetryAfter) * time.Second
	}
	return 0
}

// safeWords keeps a refusal's explanation short and on one line.
func safeWords(s string) string {
	s = oneLine(s)
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// Link is an alert's page in the back office ("" without the back office's address).
func Link(backOffice, id string) string {
	if backOffice == "" {
		return ""
	}
	return strings.TrimRight(backOffice, "/") + "/alerts?alert=" + urlQueryEscape(id)
}

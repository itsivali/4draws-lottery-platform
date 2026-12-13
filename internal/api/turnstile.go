package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/turnstile"
)

// botCheck checks the Cloudflare Turnstile token of a sign-up, sign-in or password-reset request (TURNSTILE_MODE).
// Off, it lets everything through. In record mode it checks and logs but never refuses, so the apps can ship the
// widget before it is required. In require mode a missing or bad token is refused with 403 bot-check; if Cloudflare
// cannot be asked at all the request goes on (logged), so an outage at Cloudflare does not lock every player out
// while the per-number and per-address limits still hold. It answers the refusal itself and reports whether to go on.
// Call it after the route's rate limits, so a flood never turns into a flood of calls to Cloudflare.
func (h *handlers) botCheck(w http.ResponseWriter, r *http.Request, action string) bool {
	if h.Turnstile == nil || h.TurnstileMode == "" || h.TurnstileMode == turnstile.Off {
		return true
	}
	res, err := h.Turnstile.Verify(r.Context(), r.Header.Get(turnstile.Header), h.clientIP(r))
	switch {
	case errors.Is(err, turnstile.ErrUnavailable):
		slog.WarnContext(r.Context(), "turnstile unavailable; request let through", "action", action, "err", err)
		return true
	case err != nil:
		internalError(w, err)
		return false
	case res.OK:
		return true
	}
	slog.InfoContext(r.Context(), "turnstile check failed", "action", action, "mode", h.TurnstileMode, "codes", res.Codes)
	if h.TurnstileMode != turnstile.Require {
		return true
	}
	httpx.WriteProblem(w, http.StatusForbidden, "bot-check", "Confirm you are a person",
		"complete the security check and try again")
	return false
}

package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/qrsvg"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

// allowedBeforeTwoStep is what a session may do before its second step (ADR 0047): see who it is, leave, change a
// temporary password, and set up or pass two-step sign-in.
func allowedBeforeTwoStep(r *http.Request) bool {
	switch {
	case allowedBeforePasswordChange(r),
		r.URL.Path == staffPrefix+"two-step" && r.Method == http.MethodPost,
		r.URL.Path == staffPrefix+"two-step/code" && r.Method == http.MethodPost:
		return true
	}
	return false
}

// staffStartTwoStep gives the signed-in member, who has no authenticator yet, a secret to add to their app: typed in,
// or read from the QR code (an SVG).
func (h *handlers) staffStartTwoStep(w http.ResponseWriter, r *http.Request) {
	m := member(r)
	if !h.limit(w, r, "staff-2step-start:"+m.ID, 10, time.Hour) {
		return
	}
	e, err := h.StaffServices.Members.StartTwoStep(r.Context(), m)
	if err != nil {
		staffError(w, err)
		return
	}
	svg, err := qrsvg.Encode(e.URI)
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"secret": e.Secret, "uri": e.URI, "qr_svg": svg, "issuer": staff.TwoStepIssuer})
}

// staffTwoStepCode takes a code from the member's authenticator: the first confirms a new one, and each completes the
// session's second step. Five tries a minute.
func (h *handlers) staffTwoStepCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	m := member(r)
	// a six-digit code guessed 5 times a minute would fall within weeks; the hourly cap makes that years
	if !h.limit(w, r, "staff-2step-code:"+m.ID, 5, time.Minute) || !h.limit(w, r, "staff-2step-code-hour:"+m.ID, 20, time.Hour) {
		return
	}
	if err := h.StaffServices.Members.CompleteTwoStep(r.Context(), m, in.Code); err != nil {
		staffError(w, err)
		return
	}
	m.TwoStep = staff.TwoStepDone
	httpx.WriteJSON(w, http.StatusOK, memberJSON(m))
}

// staffResetTwoStep is an admin clearing another member's authenticator (a lost phone), with a reason.
func (h *handlers) staffResetTwoStep(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Reason) == "" {
		httpx.WriteProblem(w, http.StatusBadRequest, "reason-required", "Give a reason", "")
		return
	}
	rec, err := h.StaffServices.Members.ResetTwoStep(r.Context(), member(r), chi.URLParam(r, "id"), strings.TrimSpace(in.Reason))
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rec)
}

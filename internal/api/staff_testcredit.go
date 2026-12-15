package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/testcredit"
)

// Test credits (ADR 0052), for admins, in sandbox mode only.
func (h *handlers) mountTestCredit(r chi.Router, admin func(http.Handler) http.Handler) {
	has := h.StaffServices.TestCredit != nil
	r.With(admin).Get("/test-credit", h.needs(has, "Test credits", h.staffTestCreditAllowed))
	r.With(admin).Post("/players/{user}/test-credit", h.needs(has, "Test credits", h.staffTestCredit))
	r.With(admin).Post("/players/{user}/sandbox-phone", h.needs(has, "Test credits", h.staffSandboxPhone))
}

func (h *handlers) staffTestCreditAllowed(w http.ResponseWriter, r *http.Request) {
	ok, err := h.StaffServices.TestCredit.Allowed(r.Context())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"allowed": ok, "max_kes": testcredit.MaxKES})
}

func (h *handlers) staffTestCredit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AmountKES int64  `json:"amount_kes"`
		Reason    string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	balance, err := h.StaffServices.TestCredit.Credit(r.Context(), chi.URLParam(r, "user"), in.AmountKES, in.Reason, member(r).Operator())
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"balance_kes": balance, "amount_kes": in.AmountKES})
	case errors.Is(err, testcredit.ErrNotSandbox):
		httpx.WriteProblem(w, http.StatusConflict, "not-sandbox", "Test credits are only for sandbox mode", "real money is moving: credit only from M-Pesa")
	case errors.Is(err, testcredit.ErrInvalid):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-test-credit", "Give an amount from KES 1 to KES 100,000 and a reason", "")
	case errors.Is(err, testcredit.ErrNoPlayer):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "No such player", "")
	default:
		staffError(w, err)
	}
}

// staffSandboxPhone confirms a test account's phone in sandbox mode (ADR 0052, amended 2026-12-15).
func (h *handlers) staffSandboxPhone(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	err := h.StaffServices.TestCredit.ConfirmPhone(r.Context(), chi.URLParam(r, "user"), in.Reason, member(r).Operator())
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, testcredit.ErrNotSandbox):
		httpx.WriteProblem(w, http.StatusConflict, "not-sandbox", "Only in sandbox mode", "a phone is confirmed by an M-Pesa top-up in real use")
	case errors.Is(err, testcredit.ErrPhoneReason):
		httpx.WriteProblem(w, http.StatusBadRequest, "reason-required", "A reason is required", "")
	case errors.Is(err, testcredit.ErrNoPlayer):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "No such player", "")
	case errors.Is(err, testcredit.ErrPhoneConfirmed):
		httpx.WriteProblem(w, http.StatusConflict, "already-confirmed", "The phone is already confirmed", "")
	case errors.Is(err, testcredit.ErrPhoneTaken):
		httpx.WriteProblem(w, http.StatusConflict, "phone-taken", "Another account has confirmed this number", "")
	default:
		staffError(w, err)
	}
}

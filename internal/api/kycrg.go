package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/kyc"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
)

func internalError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "err", err)
	httpx.WriteProblem(w, http.StatusInternalServerError, "internal", "Internal error", "")
}

func (h *handlers) kycStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	st, err := h.KYC.Status(r.Context(), p.UserID)
	if err != nil {
		internalError(w, err)
		return
	}
	out := map[string]any{"status": string(st), "declared": nil}
	// what the player gave at sign-up, their own data, to start the verification form from
	d, err := h.KYC.Declared(r.Context(), []string{p.UserID})
	if err != nil {
		internalError(w, err)
		return
	}
	if v, ok := d[p.UserID]; ok {
		out["declared"] = declaredJSON{FirstName: v.FirstName, SecondName: v.SecondName, NationalID: v.IDNumber}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *handlers) kycSubmit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NationalID  string `json:"national_id"`
		FullName    string `json:"full_name"`
		DateOfBirth string `json:"date_of_birth"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	// left out, the name and ID number are the ones given at sign-up (owner, 2026-10-30)
	if in.NationalID == "" || in.FullName == "" {
		d, err := h.KYC.Declared(r.Context(), []string{p.UserID})
		if err != nil {
			internalError(w, err)
			return
		}
		if v, ok := d[p.UserID]; ok {
			if in.NationalID == "" {
				in.NationalID = v.IDNumber
			}
			if in.FullName == "" {
				in.FullName = v.Full()
			}
		}
	}
	st, err := h.KYC.Submit(r.Context(), p.UserID, kyc.Submission{IDNumber: in.NationalID, FullName: in.FullName, DateOfBirth: in.DateOfBirth})
	switch {
	case err == nil:
		// verification runs as a background job; the app polls GET /v1/kyc
		httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"status": string(st)})
	case errors.Is(err, kyc.ErrInvalidInput):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-kyc-input", "Invalid identity details", "check the ID number, name and date of birth")
	case errors.Is(err, kyc.ErrUnderage):
		httpx.WriteProblem(w, http.StatusForbidden, "underage", "You must be 18 or older to play", "")
	case errors.Is(err, kyc.ErrIDAlreadyRegistered):
		httpx.WriteProblem(w, http.StatusConflict, "id-already-registered", "This ID cannot be used", "contact support if you believe this is a mistake")
	case errors.Is(err, kyc.ErrAlreadyVerified), errors.Is(err, kyc.ErrInReview):
		httpx.WriteProblem(w, http.StatusConflict, "kyc-state", "Verification already submitted", err.Error())
	default:
		internalError(w, err)
	}
}

type limitJSON struct {
	AmountKES     int64     `json:"amount_kes"`
	EffectiveFrom time.Time `json:"effective_from"`
}

func toLimitJSON(l *rg.Limit) *limitJSON {
	if l == nil {
		return nil
	}
	return &limitJSON{AmountKES: l.AmountKES, EffectiveFrom: l.EffectiveFrom}
}

// rgLimits answers the player's deposit limits under "limits" (as before spending limits existed) and their spending
// limits on tickets under "spend_limits".
func (h *handlers) rgLimits(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	body := map[string]any{}
	for key, kind := range map[string]rg.LimitKind{"limits": rg.Deposit, "spend_limits": rg.Spend} {
		m, err := h.RG.LimitsOf(r.Context(), p.UserID, kind)
		if err != nil {
			internalError(w, err)
			return
		}
		out := map[string]map[string]*limitJSON{}
		for period, st := range m {
			out[string(period)] = map[string]*limitJSON{"current": toLimitJSON(st.Current), "pending": toLimitJSON(st.Pending)}
		}
		body[key] = out
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

func (h *handlers) rgSetLimit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string `json:"kind"` // deposit (the default) or spend
		Period    string `json:"period"`
		AmountKES int64  `json:"amount_kes"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	kind := rg.LimitKind(in.Kind)
	if in.Kind == "" {
		kind = rg.Deposit
	}
	p, _ := principalFrom(r.Context())
	l, err := h.RG.SetLimitOf(r.Context(), p.UserID, kind, rg.Period(in.Period), in.AmountKES)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, toLimitJSON(&l))
	case errors.Is(err, rg.ErrInvalidLimit):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-limit", "Invalid limit", "")
	default:
		internalError(w, err)
	}
}

func (h *handlers) rgTimeout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Duration string `json:"duration"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	h.restrictResult(w, h.RG.Timeout(r.Context(), p.UserID, in.Duration))
}

func (h *handlers) rgSelfExclude(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Term string `json:"term"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	h.restrictResult(w, h.RG.SelfExclude(r.Context(), p.UserID, in.Term))
}

func (h *handlers) restrictResult(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, rg.ErrInvalidDuration):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-duration", "Invalid duration", "")
	default:
		internalError(w, err)
	}
}

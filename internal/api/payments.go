package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/aml"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

type topUpJSON struct {
	ID                 string    `json:"id"`
	Status             string    `json:"status"`
	AmountRequestedKES int64     `json:"amount_requested_kes"`
	AmountConfirmedKES *int64    `json:"amount_confirmed_kes"`
	CreatedAt          time.Time `json:"created_at"`
	// NextTopUpInS, on a new top-up, is how long until the player may ask for another prompt (the cooldown)
	NextTopUpInS int64 `json:"next_top_up_in_s,omitempty"`
	// ReceiptClaim is the receipt the player gave for a top-up that settled uncredited, and what became of it
	ReceiptClaim *claimJSON `json:"receipt_claim,omitempty"`
	// Reason is why a failed or unconfirmed top-up did not credit (payments.PublicReason); absent otherwise
	Reason string `json:"reason,omitempty"`
	// Stage is finer than status: requested, prompt_sent, confirming, credited, failed, cancelled, unconfirmed, reversed
	Stage string `json:"stage"`
	// Settled: the status is final; the app stops polling
	Settled bool `json:"settled"`
	// NeedsAttention: the outcome is unknown and being checked; the player may have paid, so no new top-up is invited
	NeedsAttention bool `json:"needs_attention"`
	// NextCheckInS, while pending, is when the app should ask again: the server sets the pace
	NextCheckInS *int64 `json:"next_check_in_s,omitempty"`
	// ExpiresAt, while pending, is when automatic settlement ends (the top-up is then credited, failed or unconfirmed)
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// TicketOrder, on a top-up that pays for tickets (ADR 0057), is what became of them: waiting, bought (with the
	// tickets) or not_bought (with the reason; the money stayed in the wallet)
	TicketOrder *tickets.MpesaOrder `json:"ticket_order,omitempty"`
}

type claimJSON struct {
	Receipt string `json:"receipt"`
	Status  string `json:"status"` // claimed, checking, confirmed, unverified or rejected
	Note    string `json:"note,omitempty"`
}

func toTopUpJSON(t payments.TopUp) topUpJSON {
	out := topUpJSON{ID: t.ID, Status: t.Status, AmountRequestedKES: t.AmountRequestedKES, AmountConfirmedKES: t.AmountConfirmedKES, CreatedAt: t.CreatedAt,
		Reason: t.Reason, Stage: t.Stage, Settled: t.Settled(), NeedsAttention: t.NeedsAttention()}
	if !t.Settled() {
		secs := max(int64(t.NextCheckIn.Seconds()), 1)
		exp := t.ExpiresAt
		out.NextCheckInS, out.ExpiresAt = &secs, &exp
	}
	if t.Claim != nil {
		out.ReceiptClaim = &claimJSON{Receipt: t.Claim.Receipt, Status: t.Claim.Status, Note: t.Claim.Note}
	}
	return out
}

// topUpJSONs is toTopUpJSON for the player's top-ups, each with the tickets it was ordered for, if any (ADR 0057).
func (h *handlers) topUpJSONs(ctx context.Context, userID string, list ...payments.TopUp) ([]topUpJSON, error) {
	out := make([]topUpJSON, 0, len(list))
	ids := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, toTopUpJSON(t))
		ids = append(ids, t.ID)
	}
	if h.Tickets == nil {
		return out, nil
	}
	orders, err := h.Tickets.MpesaOrders(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	for i, t := range list {
		o, ok := orders[t.ID]
		if !ok {
			continue
		}
		if o.Status == tickets.OrderWaiting {
			// settled without its tickets being bought: credited outside the order's window, or never paid
			switch t.Status {
			case payments.StatusCredited:
				o.Status, o.Reason = tickets.OrderNotBought, "too_late"
			case payments.StatusFailed, "cancelled", "reversed":
				o.Status, o.Reason = tickets.OrderNotBought, "not_paid"
			}
		}
		out[i].TicketOrder = &o
	}
	return out, nil
}

// topUpJSONOf is topUpJSONs for one top-up.
func (h *handlers) topUpJSONOf(ctx context.Context, userID string, t payments.TopUp) (topUpJSON, error) {
	list, err := h.topUpJSONs(ctx, userID, t)
	if err != nil {
		return topUpJSON{}, err
	}
	return list[0], nil
}

// claimReceipt takes the receipt from the player's M-Pesa message for a top-up that settled without being credited
// (owner, 2026-10-31). M-Pesa is asked about it when the platform can; otherwise an operator confirms it. Nothing is
// credited until one of them does.
func (h *handlers) claimReceipt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Receipt string `json:"receipt"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	if !h.limit(w, r, "receipt:user:"+p.UserID, 10, time.Hour) {
		return
	}
	if h.Payments == nil {
		paymentsUnavailable(w)
		return
	}
	c, err := h.Payments.ClaimReceipt(r.Context(), p.UserID, chi.URLParam(r, "id"), in.Receipt)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusAccepted, claimJSON{Receipt: c.Receipt, Status: c.Status, Note: c.Note})
	case errors.Is(err, payments.ErrNotFound):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "Not found", "")
	case errors.Is(err, payments.ErrInvalidReceipt):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-receipt", "Check the receipt", "an M-Pesa receipt is 10 letters and digits, like QJ7XK2M9PL")
	case errors.Is(err, payments.ErrStillSettling):
		httpx.WriteProblem(w, http.StatusConflict, "still-settling", "This top-up is still being confirmed", "wait for it to settle; the receipt is only needed if it is not credited")
	case errors.Is(err, payments.ErrNotClaimable):
		httpx.WriteProblem(w, http.StatusConflict, "not-claimable", "This top-up is already credited", "")
	case errors.Is(err, payments.ErrClaimOpen):
		httpx.WriteProblem(w, http.StatusConflict, "claim-open", "A receipt is already being checked for this top-up", "")
	case errors.Is(err, payments.ErrReceiptUsed):
		httpx.WriteProblem(w, http.StatusConflict, "receipt-used", "This receipt already credited a top-up", "")
	default:
		internalError(w, err)
	}
}

func (h *handlers) startTopUp(w http.ResponseWriter, r *http.Request) {
	if !h.deviceTrusted(w, r) {
		return
	}
	var in struct {
		AmountKES int64 `json:"amount_kes"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	if !h.limit(w, r, "topup:user:"+p.UserID, 20, time.Hour) || !h.geo(w, r, p.UserID, compliance.GeoTopUp) {
		return
	}
	if h.Payments == nil {
		paymentsUnavailable(w)
		return
	}
	t, err := h.Payments.StartTopUp(r.Context(), p.UserID, in.AmountKES, r.Header.Get("Idempotency-Key"))
	if err != nil {
		topUpProblem(w, h.Payments, err)
		return
	}
	// the prompt is sent in the background; the app watches GET /v1/payments/events (or polls GET /v1/payments/{id})
	out := toTopUpJSON(t)
	out.NextTopUpInS = int64(h.Payments.TopUpCooldown().Seconds())
	httpx.WriteJSON(w, http.StatusAccepted, out)
}

// topUpProblem answers the errors of starting a top-up.
func topUpProblem(w http.ResponseWriter, ps *payments.Service, err error) {
	var le *rg.LimitError
	var re *rg.RestrictedError
	var ce *payments.CooldownError
	switch {
	case errors.As(err, &ce):
		// one prompt at a time is what Daraja answers without throttling; the app counts this down
		secs := int64(math.Ceil(ce.Wait.Seconds()))
		mins := (secs + 59) / 60
		unit := " minutes"
		if mins == 1 {
			unit = " minute"
		}
		httpx.WriteProblemRetry(w, http.StatusTooManyRequests, "top-up-cooldown", "Wait a moment before topping up again",
			"you can top up again in "+strconv.FormatInt(mins, 10)+unit, int(secs))
	case errors.Is(err, payments.ErrInvalidAmount):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-amount", "Invalid amount",
			"top-ups are between KES "+strconv.FormatInt(ps.MinTopUpKES(), 10)+" and KES "+strconv.Itoa(daraja.MaxSTKAmountKES))
	case errors.Is(err, compliance.ErrOperationsStopped):
		operationsStopped(w)
	case errors.Is(err, aml.ErrUnderReview):
		underReview(w)
	case errors.Is(err, payments.ErrUnavailable):
		paymentsUnavailable(w)
	case errors.As(err, &le) && le.Kind == rg.Session:
		sessionLimit(w, le)
	case errors.As(err, &le):
		httpx.WriteProblem(w, http.StatusForbidden, "deposit-limit", "This top-up would exceed your "+string(le.Period)+" deposit limit",
			"you can still deposit KES "+strconv.FormatInt(le.Remaining, 10)+" in this period")
	case errors.As(err, &re):
		httpx.WriteProblem(w, http.StatusForbidden, "restricted", "Your account is restricted", "")
	case errors.Is(err, identity.ErrKYCRequired), errors.Is(err, identity.ErrAccountSuspended):
		authError(w, err)
	default:
		internalError(w, err)
	}
}

// underReview refuses a player whose money a monitoring case holds (ADR 0033) without saying why: telling them they
// are being looked into could itself be an offence (tipping off).
func underReview(w http.ResponseWriter) {
	httpx.WriteProblem(w, http.StatusForbidden, "account-unavailable", "This isn't available on your account right now",
		"contact support if you need help")
}

func paymentsUnavailable(w http.ResponseWriter) {
	httpx.WriteProblemRetry(w, http.StatusServiceUnavailable, "payments-unavailable", "Top-ups are temporarily unavailable", "", 60)
}

// getPayment reads one of the player's top-ups from the database. It never calls Daraja nor starts a verification:
// polling it cannot add to what Safaricom is asked.
func (h *handlers) getPayment(w http.ResponseWriter, r *http.Request) {
	if h.Payments == nil {
		paymentsUnavailable(w)
		return
	}
	p, _ := principalFrom(r.Context())
	t, err := h.Payments.Get(r.Context(), p.UserID, chi.URLParam(r, "id"))
	switch {
	case err == nil:
		j, err := h.topUpJSONOf(r.Context(), p.UserID, t)
		if err != nil {
			internalError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, http.StatusOK, j)
	case errors.Is(err, payments.ErrNotFound):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "Not found", "")
	default:
		internalError(w, err)
	}
}

// stkCallback receives Daraja's STK results. The last path segment is a secret only Daraja knows (it is in the
// callback URL we send with each push); anything else is a 404. The callback is stored and verified in the
// background; Daraja gets its acknowledgement at once.
func (h *handlers) stkCallback(w http.ResponseWriter, r *http.Request) {
	path := chi.URLParam(r, "path")
	if h.Payments == nil || h.CallbackPath == "" || subtle.ConstantTimeCompare([]byte(path), []byte(h.CallbackPath)) != 1 {
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "Not found", "")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		httpx.WriteProblem(w, http.StatusBadRequest, "bad-callback", "Unreadable callback", "")
		return
	}
	switch err := h.Payments.HandleCallback(r.Context(), raw); {
	case errors.Is(err, daraja.ErrBadCallback):
		slog.Warn("malformed stk callback", "err", err)
		httpx.WriteProblem(w, http.StatusBadRequest, "bad-callback", "Malformed callback", "")
	case err != nil:
		internalError(w, err)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ResultCode": 0, "ResultDesc": "Accepted"})
	}
}

// c2bHook checks the secret path segment of a paybill hook and reads the body. Without paybill configuration, or
// with a wrong secret, the hooks do not exist (404).
func (h *handlers) c2bHook(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	path := chi.URLParam(r, "path")
	if h.Payments == nil || !h.Payments.C2BEnabled() || h.CallbackPath == "" || subtle.ConstantTimeCompare([]byte(path), []byte(h.CallbackPath)) != 1 {
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "Not found", "")
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		httpx.WriteProblem(w, http.StatusBadRequest, "bad-callback", "Unreadable callback", "")
		return nil, false
	}
	return raw, true
}

func darajaAck(w http.ResponseWriter, code any, desc string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ResultCode": code, "ResultDesc": desc})
}

// c2bValidate answers Daraja's question whether to accept a paybill payment before it happens. Any failure to decide
// refuses the payment (the paybill URLs are registered to cancel when we cannot answer, too).
func (h *handlers) c2bValidate(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.c2bHook(w, r)
	if !ok {
		return
	}
	code, err := h.Payments.ValidateC2B(r.Context(), raw)
	if err != nil {
		slog.ErrorContext(r.Context(), "paybill validation failed; refusing the payment", "err", err)
	}
	desc := "Accepted"
	if code != payments.C2BAccept {
		desc = "Rejected"
	}
	darajaAck(w, code, desc)
}

// c2bConfirm stores a paybill confirmation; it is verified with the Transaction Status API before any money moves.
func (h *handlers) c2bConfirm(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.c2bHook(w, r)
	if !ok {
		return
	}
	switch err := h.Payments.HandleC2BConfirmation(r.Context(), raw); {
	case errors.Is(err, daraja.ErrBadCallback):
		slog.WarnContext(r.Context(), "malformed paybill confirmation", "err", err)
		httpx.WriteProblem(w, http.StatusBadRequest, "bad-callback", "Malformed callback", "")
	case err != nil:
		internalError(w, err)
	default:
		darajaAck(w, 0, "Success")
	}
}

// c2bStatusResult receives Daraja's answer to a Transaction Status request.
func (h *handlers) c2bStatusResult(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.c2bHook(w, r)
	if !ok {
		return
	}
	switch err := h.Payments.HandleC2BStatusResult(r.Context(), raw); {
	case errors.Is(err, daraja.ErrBadCallback):
		slog.WarnContext(r.Context(), "malformed transaction status result", "err", err)
		httpx.WriteProblem(w, http.StatusBadRequest, "bad-callback", "Malformed callback", "")
	case err != nil:
		internalError(w, err)
	default:
		darajaAck(w, 0, "Accepted")
	}
}

// c2bStatusTimeout receives Daraja's notice that a Transaction Status request timed out in its queue.
func (h *handlers) c2bStatusTimeout(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.c2bHook(w, r)
	if !ok {
		return
	}
	h.Payments.HandleC2BStatusTimeout(r.Context(), raw)
	darajaAck(w, 0, "Accepted")
}

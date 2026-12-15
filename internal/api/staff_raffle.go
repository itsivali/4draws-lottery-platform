package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/drand"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/raffle"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

// The raffle page (ADR 0053): the board and the live draw ceremony for any staff member (officials), the practice
// draw and drawing early for admins in sandbox mode.
func (h *handlers) mountRaffle(r chi.Router, anyStaff, admin func(http.Handler) http.Handler) {
	has := h.StaffServices.Raffle != nil
	// draw officials and auditors read the board too (ADR 0060); they see players' numbers masked
	r.With(requireRole(staff.Staff, staff.DrawOfficial, staff.Auditor)).Get("/raffle/{type}", h.needs(has, "The raffle", h.staffRaffleBoard))
	r.With(anyStaff).Post("/raffle/draws/{id}/close", h.needs(has, "The raffle", h.staffRaffleStep("close")))
	r.With(anyStaff).Post("/raffle/draws/{id}/reveal", h.needs(has, "The raffle", h.staffRaffleStep("reveal")))
	r.With(admin).Post("/raffle/{type}/practice", h.needs(has, "The raffle", h.staffRafflePractice))
	r.With(admin).Post("/raffle/daily/draw-now", h.needs(has, "The raffle", h.staffRaffleStep("draw-now")))
}

func raffleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, raffle.ErrNotSandbox):
		httpx.WriteProblem(w, http.StatusConflict, "not-sandbox", "Only in sandbox mode", "practice draws and drawing early are for testing")
	case errors.Is(err, raffle.ErrDrawType):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "No such draw type", "")
	case errors.Is(err, draws.ErrNothingToDraw):
		httpx.WriteProblem(w, http.StatusConflict, "no-tickets", "The draw has no tickets yet", "")
	case errors.Is(err, drand.ErrNotYet), errors.Is(err, drand.ErrUnavailable):
		httpx.WriteProblem(w, http.StatusConflict, "round-not-yet", "The drand round is not out yet", "the winners can be revealed once it is published")
	default:
		staffError(w, err)
	}
}

func (h *handlers) staffRaffleBoard(w http.ResponseWriter, r *http.Request) {
	b, err := h.StaffServices.Raffle.Board(r.Context(), chi.URLParam(r, "type"))
	if err != nil {
		raffleError(w, err)
		return
	}
	if !member(r).Has(staff.Staff) {
		for i := range b.Entries {
			b.Entries[i].MSISDN = draws.MaskMSISDN(b.Entries[i].MSISDN)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, b)
}

func (h *handlers) staffRafflePractice(w http.ResponseWriter, r *http.Request) {
	p, err := h.StaffServices.Raffle.Practice(r.Context(), chi.URLParam(r, "type"), member(r).Operator())
	if err != nil {
		raffleError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, p)
}

func (h *handlers) staffRaffleStep(step string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, op, id := h.StaffServices.Raffle, member(r).Operator(), chi.URLParam(r, "id")
		var d draws.Draw
		var err error
		switch step {
		case "close":
			d, err = svc.Close(r.Context(), id, op)
		case "reveal":
			d, err = svc.Reveal(r.Context(), id, op)
		case "draw-now":
			d, err = svc.DrawNow(r.Context(), op)
		}
		if err != nil {
			raffleError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, toDrawJSON(d))
	}
}

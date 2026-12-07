package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator"
)

// The reports for the regulator (ADR 0051), for admins: what waits, what was submitted, each report as a file, and
// the record of a manual submission.
func (h *handlers) mountRegulator(r chi.Router, admin func(http.Handler) http.Handler) {
	has := h.StaffServices.Regulator != nil
	r.With(admin).Get("/regulator/reports", h.needs(has, "Regulator reports", h.staffRegulatorReports))
	r.With(admin).Get("/regulator/reports/{id}", h.needs(has, "Regulator reports", h.staffRegulatorReport))
	r.With(admin).Get("/regulator/reports/{id}/file", h.needs(has, "Regulator reports", h.staffRegulatorFile))
	r.With(admin).Post("/regulator/reports/{id}/submitted", h.needs(has, "Regulator reports", h.staffRegulatorSubmitted))
}

func regulatorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, regulator.ErrNotFound):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "No such report", "")
	case errors.Is(err, regulator.ErrInvalid):
		httpx.WriteProblem(w, http.StatusBadRequest, "reference-required", "Give the regulator's reference for the submission", "")
	case errors.Is(err, regulator.ErrSubmitted):
		httpx.WriteProblem(w, http.StatusConflict, "already-submitted", "The report was already submitted", "")
	default:
		staffError(w, err)
	}
}

func (h *handlers) staffRegulatorReports(w http.ResponseWriter, r *http.Request) {
	svc := h.StaffServices.Regulator
	list, err := svc.Reports(r.Context(), r.URL.Query().Get("state") == "submitted")
	if err != nil {
		regulatorError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"reports": list, "sending": svc.Sending()})
}

func (h *handlers) staffRegulatorReport(w http.ResponseWriter, r *http.Request) {
	rep, err := h.StaffServices.Regulator.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		regulatorError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rep)
}

// staffRegulatorFile is the report's contents exactly as collected, with their SHA-256, to submit by hand.
func (h *handlers) staffRegulatorFile(w http.ResponseWriter, r *http.Request) {
	rep, err := h.StaffServices.Regulator.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		regulatorError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="4draws-`+rep.Kind+`-`+rep.Subject+`.json"`)
	w.Header().Set("X-File-SHA256", rep.SHA256)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rep.Payload)
}

func (h *handlers) staffRegulatorSubmitted(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reference string `json:"reference"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rep, err := h.StaffServices.Regulator.RecordManualSubmission(r.Context(), chi.URLParam(r, "id"), in.Reference, member(r).Operator())
	if err != nil {
		regulatorError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rep)
}

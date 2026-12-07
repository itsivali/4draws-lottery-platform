package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// The compliance register in the back office (ADR 0049): every member reads it; admins change requirements, add
// evidence and keep the licences, each change with a reason.
func (h *handlers) mountRegister(r chi.Router, anyStaff, admin func(http.Handler) http.Handler) {
	has := h.StaffServices.Register != nil
	r.With(anyStaff).Get("/register/requirements", h.needs(has, "Compliance register", h.staffRequirements))
	r.With(anyStaff).Get("/register/requirements/{id}", h.needs(has, "Compliance register", h.staffRequirement))
	r.With(admin).Patch("/register/requirements/{id}", h.needs(has, "Compliance register", h.staffUpdateRequirement))
	r.With(admin).Post("/register/requirements/{id}/evidence", h.needs(has, "Compliance register", h.staffAddEvidence))
	r.With(anyStaff).Get("/register/licences", h.needs(has, "Compliance register", h.staffLicences))
	r.With(anyStaff).Get("/register/licences/{id}/history", h.needs(has, "Compliance register", h.staffLicenceHistory))
	r.With(admin).Post("/register/licences", h.needs(has, "Compliance register", h.staffSaveLicence(false)))
	r.With(admin).Put("/register/licences/{id}", h.needs(has, "Compliance register", h.staffSaveLicence(true)))
}

func registerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, compliance.ErrInvalid):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid", "Check the fields", "a reason is required; dates are YYYY-MM-DD; a SHA-256 is 64 hex characters")
	case errors.Is(err, compliance.ErrNoRequirement), errors.Is(err, compliance.ErrNoLicence):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "Not in the register", "")
	case errors.Is(err, compliance.ErrNoChange):
		httpx.WriteProblem(w, http.StatusConflict, "no-change", "Nothing changed", "")
	default:
		staffError(w, err)
	}
}

func (h *handlers) staffRequirements(w http.ResponseWriter, r *http.Request) {
	list, err := h.StaffServices.Register.Requirements(r.Context())
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"requirements": list, "statuses": compliance.RequirementStatuses})
}

func (h *handlers) staffRequirement(w http.ResponseWriter, r *http.Request) {
	d, err := h.StaffServices.Register.Requirement(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (h *handlers) staffUpdateRequirement(w http.ResponseWriter, r *http.Request) {
	var in struct {
		compliance.RequirementPatch
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	req, err := h.StaffServices.Register.UpdateRequirement(r.Context(), chi.URLParam(r, "id"), in.RequirementPatch, in.Reason, member(r).Operator())
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, req)
}

func (h *handlers) staffAddEvidence(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title    string  `json:"title"`
		Location string  `json:"location"`
		SHA256   *string `json:"sha256"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	e, err := h.StaffServices.Register.AddEvidence(r.Context(), chi.URLParam(r, "id"),
		compliance.Evidence{Title: in.Title, Location: in.Location, SHA256: in.SHA256}, member(r).Operator())
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, e)
}

func (h *handlers) staffLicences(w http.ResponseWriter, r *http.Request) {
	list, err := h.StaffServices.Register.Licences(r.Context())
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"licences": list, "statuses": compliance.LicenceStatuses})
}

func (h *handlers) staffLicenceHistory(w http.ResponseWriter, r *http.Request) {
	hist, err := h.StaffServices.Register.LicenceHistory(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		registerError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"history": hist})
}

// staffSaveLicence adds a licence (POST) or changes one (PUT, with its id in the path), with a reason.
func (h *handlers) staffSaveLicence(update bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name             string  `json:"name"`
			Issuer           string  `json:"issuer"`
			Reference        string  `json:"reference"`
			Status           string  `json:"status"`
			IssuedOn         *string `json:"issued_on"`
			ExpiresOn        *string `json:"expires_on"`
			DocumentLocation string  `json:"document_location"`
			DocumentSHA256   *string `json:"document_sha256"`
			Notes            string  `json:"notes"`
			Reason           string  `json:"reason"`
		}
		if !httpx.DecodeJSON(w, r, &in) {
			return
		}
		l := compliance.Licence{Name: in.Name, Issuer: in.Issuer, Reference: in.Reference, Status: in.Status, IssuedOn: in.IssuedOn,
			ExpiresOn: in.ExpiresOn, DocumentLocation: in.DocumentLocation, DocumentSHA256: in.DocumentSHA256, Notes: in.Notes}
		if update {
			l.ID = chi.URLParam(r, "id")
		}
		out, err := h.StaffServices.Register.SaveLicence(r.Context(), l, in.Reason, member(r).Operator())
		if err != nil {
			registerError(w, err)
			return
		}
		status := http.StatusOK
		if !update {
			status = http.StatusCreated
		}
		httpx.WriteJSON(w, status, out)
	}
}

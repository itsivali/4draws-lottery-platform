package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/complaints"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// Complaints and disputes (ADR 0050): players lodge them and answer staff from the app; staff work the queue in the
// back office.

func complaintError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, complaints.ErrInvalid):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-complaint", "Check the complaint",
			"a category, a subject (up to 200 characters) and what happened (up to 4,000) are needed")
	case errors.Is(err, complaints.ErrNotFound):
		httpx.WriteProblem(w, http.StatusNotFound, "not-found", "No such complaint", "")
	case errors.Is(err, complaints.ErrState):
		httpx.WriteProblem(w, http.StatusConflict, "complaint-state", "The complaint is not in a state that allows this", "")
	default:
		internalError(w, err)
	}
}

func (h *handlers) lodgeComplaint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Category    string `json:"category"`
		Subject     string `json:"subject"`
		Description string `json:"description"`
		Related     string `json:"related"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	if !h.limit(w, r, "complaint:"+p.UserID, 5, 24*time.Hour) {
		return
	}
	c, err := h.Complaints.Lodge(r.Context(), complaints.Lodging{UserID: &p.UserID, Channel: "app", Category: in.Category, Subject: in.Subject,
		Description: in.Description, Related: in.Related}, p.UserID, audit.Player)
	if err != nil {
		complaintError(w, err)
		return
	}
	mine, err := h.Complaints.ForPlayer(r.Context(), p.UserID, c.ID)
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, mine)
}

func (h *handlers) myComplaints(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	list, err := h.Complaints.Mine(r.Context(), p.UserID)
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"complaints": list, "categories": complaints.Categories})
}

func (h *handlers) myComplaint(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	c, err := h.Complaints.ForPlayer(r.Context(), p.UserID, chi.URLParam(r, "id"))
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (h *handlers) complaintMessage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	c, err := h.Complaints.PlayerMessage(r.Context(), p.UserID, chi.URLParam(r, "id"), in.Body)
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

// mountComplaints is the back office's queue: every staff member works it.
func (h *handlers) mountComplaints(r chi.Router, anyStaff func(http.Handler) http.Handler) {
	has := h.StaffServices.Complaints != nil
	r.With(anyStaff).Get("/complaints", h.needs(has, "Complaints", h.staffComplaints))
	r.With(anyStaff).Post("/complaints", h.needs(has, "Complaints", h.staffLogComplaint))
	r.With(anyStaff).Get("/complaints/{id}", h.needs(has, "Complaints", h.staffComplaint))
	r.With(anyStaff).Post("/complaints/{id}/actions", h.needs(has, "Complaints", h.staffComplaintAction))
}

func (h *handlers) staffComplaints(w http.ResponseWriter, r *http.Request) {
	list, err := h.StaffServices.Complaints.Queue(r.Context(), r.URL.Query().Get("view") == "closed")
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"complaints": list, "categories": complaints.Categories, "channels": complaints.Channels})
}

func (h *handlers) staffComplaint(w http.ResponseWriter, r *http.Request) {
	c, err := h.StaffServices.Complaints.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

// staffLogComplaint records a complaint that came by email or phone, for a player or for a contact without an account.
func (h *handlers) staffLogComplaint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID      *string `json:"user_id"`
		Contact     string  `json:"contact"`
		Channel     string  `json:"channel"`
		Category    string  `json:"category"`
		Subject     string  `json:"subject"`
		Description string  `json:"description"`
		Related     string  `json:"related"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.UserID != nil && *in.UserID == "" {
		in.UserID = nil
	}
	op := member(r).Operator()
	c, err := h.StaffServices.Complaints.Lodge(r.Context(), complaints.Lodging{UserID: in.UserID, Contact: in.Contact, Channel: in.Channel, Category: in.Category,
		Subject: in.Subject, Description: in.Description, Related: in.Related}, op, audit.Staff)
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (h *handlers) staffComplaintAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind        string `json:"kind"`
		Body        string `json:"body"`
		AssignTo    string `json:"assign_to"`
		Upheld      *bool  `json:"upheld"`
		AwaitPlayer bool   `json:"await_player"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	m := member(r)
	if in.Kind == "assign" && in.AssignTo == "" {
		in.AssignTo = m.Operator() // "take it": assign it to oneself
	}
	c, err := h.StaffServices.Complaints.Act(r.Context(), chi.URLParam(r, "id"), complaints.Action{Kind: in.Kind, Body: in.Body, AssignTo: in.AssignTo,
		Upheld: in.Upheld, AwaitPlayer: in.AwaitPlayer}, m.Operator())
	if err != nil {
		complaintError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

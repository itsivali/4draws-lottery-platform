package api

import (
	"errors"
	"net/http"

	"github.com/itsivali/4draws-lottery-platform/internal/notices"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// myNotices lists the player's notices (ADR 0066), newest first, with how many are unread.
func (h *handlers) myNotices(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	list, next, unread, err := h.Notices.List(r.Context(), p.UserID, limit, r.URL.Query().Get("before"))
	if err != nil {
		noticeError(w, err)
		return
	}
	var nextBefore *string
	if next != "" {
		nextBefore = &next
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"notices": list, "unread": unread, "next_before": nextBefore})
}

// readNotices marks notices read: the ids given, or every unread one when ids is empty or absent.
func (h *handlers) readNotices(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if len(in.IDs) > 100 {
		httpx.WriteProblem(w, http.StatusBadRequest, "too-many-ids", "Too many notices", "mark at most 100 at a time, or send no ids for all")
		return
	}
	p, _ := principalFrom(r.Context())
	n, err := h.Notices.MarkRead(r.Context(), p.UserID, in.IDs)
	if err != nil {
		noticeError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"marked": n})
}

// noticePreferences says which kinds of notice the player gets.
func (h *handlers) noticePreferences(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	prefs, err := h.Notices.Preferences(r.Context(), p.UserID)
	if err != nil {
		noticeError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, prefs)
}

// setNoticePreferences switches kinds of notice on or off; kinds not named keep their setting.
func (h *handlers) setNoticePreferences(w http.ResponseWriter, r *http.Request) {
	var in map[string]bool
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	prefs, err := h.Notices.SetPreferences(r.Context(), p.UserID, in)
	if err != nil {
		noticeError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, prefs)
}

func noticeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, notices.ErrKind):
		httpx.WriteProblem(w, http.StatusBadRequest, "unknown-notice-kind", "Unknown kind of notice", "the kinds are tickets, draw_day and results")
	case errors.Is(err, notices.ErrCursor):
		httpx.WriteProblem(w, http.StatusBadRequest, "invalid-notice-id", "Invalid notice id", "use the ids the list returned")
	default:
		internalError(w, err)
	}
}

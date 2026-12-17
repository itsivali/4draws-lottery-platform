package api

import (
	"log/slog"
	"net/http"
)

// activeTime counts the minute of every signed-in player request as active play time (ADR 0064): the server's measure
// for the player's own daily play-time limit (rg.Service.Touch writes at most once a minute). A write that fails is
// logged and the request goes on; the limit itself is checked in the transaction of each purchase and top-up.
func (h *handlers) activeTime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := principalFrom(r.Context()); ok && h.RG != nil && p.UserID != "" {
			if err := h.RG.Touch(r.Context(), p.UserID); err != nil {
				slog.WarnContext(r.Context(), "could not count active play time", "err", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}

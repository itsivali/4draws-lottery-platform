package api

import (
	"net/http"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// staffAuditChain is the latest check of the audit chain (ADR 0048), or null before the first.
func (h *handlers) staffAuditChain(w http.ResponseWriter, r *http.Request) {
	last, err := h.StaffServices.AuditChain.LastCheck(r.Context())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"last_check": last})
}

// staffVerifyAuditChain seals what is waiting and checks the whole chain now, audited (audit.Chain.VerifyBy).
func (h *handlers) staffVerifyAuditChain(w http.ResponseWriter, r *http.Request) {
	m := member(r)
	if !h.limit(w, r, "staff-chain-verify:"+m.ID, 6, time.Hour) {
		return
	}
	rep, err := h.StaffServices.AuditChain.VerifyBy(r.Context(), m.Operator())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rep)
}

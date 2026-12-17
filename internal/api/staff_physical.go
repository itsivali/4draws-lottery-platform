package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

// Physical draws (ADR 0060): draw officials run them; auditors and staff read them; admins choose each draw type's
// method. Every step is checked again by the service and, for the facts that matter, by the database.
func (h *handlers) mountPhysical(r chi.Router, admin func(http.Handler) http.Handler) {
	official := requireRole(staff.DrawOfficial)
	reader := requireRole(staff.Staff, staff.DrawOfficial, staff.Auditor)
	evidence := requireRole(staff.DrawOfficial, staff.Auditor)
	has := h.StaffServices.Draws != nil
	p := func(f http.HandlerFunc) http.HandlerFunc { return h.needs(has, "Physical draws", f) }

	r.With(reader).Get("/physical/methods", p(h.physicalMethods))
	r.With(admin).Put("/physical/methods/{type}", p(h.physicalSetMethod))
	r.With(reader).Get("/physical/readiness", p(h.physicalReadiness))
	r.With(reader).Get("/physical/numbering", p(h.physicalNumbering))
	r.With(admin).Put("/physical/numbering", p(h.physicalSetNumbering))

	r.With(reader).Get("/physical/draws/{id}", p(h.physicalState))
	r.With(reader).Get("/physical/draws/{id}/display", p(h.physicalDisplay))
	r.With(reader).Get("/physical/draws/{id}/register", p(h.physicalRegister))
	r.With(evidence).Get("/physical/draws/{id}/verify", p(h.physicalVerify))
	r.With(evidence).Get("/physical/draws/{id}/manifest", p(h.physicalManifestFile))

	r.With(official).Post("/physical/draws/{id}/manifest/verify", p(h.physicalDrawStep("manifest-verify")))
	r.With(official).Post("/physical/draws/{id}/batches", p(h.physicalGenerate))
	r.With(official).Get("/physical/batches/{id}/pdf", p(h.physicalPDF))
	for _, step := range batchSteps {
		r.With(official).Post("/physical/batches/{id}/"+step, p(h.physicalBatchStep(step)))
	}
	r.With(official).Post("/physical/draws/{id}/prepare", p(h.physicalPrepare))
	for _, step := range drawSteps[1:] {
		r.With(official).Post("/physical/draws/{id}/"+step, p(h.physicalDrawStep(step)))
	}
	r.With(official).Post("/physical/draws/{id}/selections", p(h.physicalRecord))
	r.With(official).Post("/physical/selections/{id}/confirm", p(h.physicalSelectionStep("confirm")))
	r.With(official).Post("/physical/selections/{id}/reject", p(h.physicalSelectionStep("reject")))
	r.With(official).Post("/physical/draws/{id}/exceptions", p(h.physicalRaise))
	r.With(official).Post("/physical/exceptions/{id}/resolve", p(h.physicalResolve))
}

var batchSteps = []string{"printed", "count", "approve", "revoke", "revoke-confirm", "destruction", "destruction-witness"}

func physicalError(w http.ResponseWriter, err error) {
	type m struct {
		status      int
		slug, title string
	}
	for _, k := range []struct {
		err error
		m   m
	}{
		{draws.ErrMethod, m{http.StatusConflict, "wrong-method", "This step is not part of the draw's selection method"}},
		{draws.ErrManifestUnverified, m{http.StatusConflict, "manifest-unverified", "An official must verify the manifest first"}},
		{draws.ErrBatchInUse, m{http.StatusConflict, "batch-in-use", "The draw already has a print batch in use: revoke it first"}},
		{draws.ErrBatchState, m{http.StatusConflict, "batch-state", "The print batch is not in a state that allows this"}},
		{draws.ErrBatchIntegrity, m{http.StatusConflict, "batch-integrity", "The print batch no longer matches its recorded hash: do not print it, investigate"}},
		{draws.ErrSameOfficial, m{http.StatusConflict, "two-person-rule", "A second, different official must do this"}},
		{draws.ErrSlipCount, m{http.StatusConflict, "slip-count", "The slips in the drum must be exactly the approved batch's slips"}},
		{draws.ErrNotReady, m{http.StatusConflict, "not-ready", "The draw is not ready to authorise: see its checklist"}},
		{draws.ErrSession, m{http.StatusConflict, "session-state", "The draw session is not in a state that allows this"}},
		{draws.ErrNoSuchEntry, m{http.StatusUnprocessableEntity, "no-such-entry", "That number is not an entry of this draw"}},
		{draws.ErrAlreadyDrawn, m{http.StatusConflict, "already-drawn", "That entry has already been drawn in this draw"}},
		{draws.ErrPendingSelection, m{http.StatusConflict, "pending-selection", "The last slip drawn awaits confirmation"}},
		{draws.ErrMismatch, m{http.StatusConflict, "mismatch", "The number entered does not match the one recorded"}},
		{draws.ErrKeyReused, m{http.StatusConflict, "key-reused", "That request key was used for another number"}},
		{draws.ErrAllDrawn, m{http.StatusConflict, "all-drawn", "Every prize has been drawn"}},
		{draws.ErrNotAllDrawn, m{http.StatusConflict, "not-all-drawn", "Prizes remain to be drawn"}},
		{draws.ErrEntryNumber, m{http.StatusBadRequest, "invalid-number", "Enter the number exactly as printed, with its leading zeros"}},
		{draws.ErrReason, m{http.StatusBadRequest, "reason-required", "A reason is required"}},
		{draws.ErrFellBack, m{http.StatusConflict, "fell-back", "The draw fell back to the digital pick: it is no longer drawn from the drum"}},
		{draws.ErrNoFallback, m{http.StatusConflict, "no-fallback", "This draw was frozen without a sealed seed and cannot fall back"}},
		{draws.ErrTooLate, m{http.StatusConflict, "too-late", "The fallback's drand round is published: the draw can no longer fall back"}},
		{draws.ErrInput, m{http.StatusBadRequest, "invalid", "Invalid input"}},
		{draws.ErrPolicy, m{http.StatusBadRequest, "invalid-policy", "The numbering policy is four_distinct or mixed_sandbox"}},
		{draws.ErrPolicyLive, m{http.StatusConflict, "policy-live", "Mixed numbering is for the sandbox only: live operation is always four_distinct"}},
		{draws.ErrOpenException, m{http.StatusConflict, "open-exception", "A draw exception is still open"}},
		{draws.ErrManifest, m{http.StatusConflict, "manifest", "The manifest is not consistent: investigate before going on"}},
		{draws.ErrTooMany, m{http.StatusConflict, "too-many", "More entries than an entry number can hold"}},
	} {
		if errors.Is(err, k.err) {
			detail := ""
			if msg := err.Error(); msg != k.err.Error() {
				detail = strings.TrimPrefix(msg, k.err.Error()+" ")
			}
			httpx.WriteProblem(w, k.m.status, k.m.slug, k.m.title, detail)
			return
		}
	}
	staffError(w, err)
}

func (h *handlers) physicalMethods(w http.ResponseWriter, r *http.Request) {
	current, rules, err := h.StaffServices.Draws.MethodsInForce(r.Context())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"current": current, "history": rules})
}

func (h *handlers) physicalSetMethod(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Method string `json:"method"`
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rule, err := h.StaffServices.Draws.SetMethod(r.Context(), chi.URLParam(r, "type"), in.Method, in.Reason, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rule)
}

// physicalReadiness: whether a ticket bought now gets four different raffle numbers, from the persisted draws (ADR 0062).
func (h *handlers) physicalReadiness(w http.ResponseWriter, r *http.Request) {
	mode, moves := "sandbox", true
	if g := h.StaffServices.Gate; g != nil {
		st, err := g.Current(r.Context())
		if err != nil {
			physicalError(w, err)
			return
		}
		if moves, err = g.Allows(r.Context(), compliance.OpBuyTickets); err != nil {
			physicalError(w, err)
			return
		}
		mode = string(st.Mode)
	}
	out, err := h.StaffServices.Draws.Readiness(r.Context(), mode, moves)
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *handlers) physicalNumbering(w http.ResponseWriter, r *http.Request) {
	rules, err := h.StaffServices.Draws.NumberingRules(r.Context())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"history": rules})
}

func (h *handlers) physicalSetNumbering(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Policy string `json:"policy"`
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rule, err := h.StaffServices.Draws.SetNumberingPolicy(r.Context(), in.Policy, in.Reason, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rule)
}

func (h *handlers) physicalState(w http.ResponseWriter, r *http.Request) {
	st, err := h.StaffServices.Draws.PhysicalState(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		physicalError(w, err)
		return
	}
	// staff and auditors read the draw; the players behind confirmed winners are for draw officials only
	if !member(r).Has(staff.DrawOfficial) {
		for i := range st.Selections {
			st.Selections[i].UserID = ""
		}
		for i := range st.Draw.Results {
			st.Draw.Results[i].UserID = ""
		}
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (h *handlers) physicalDisplay(w http.ResponseWriter, r *http.Request) {
	d, err := h.StaffServices.Draws.DisplayOf(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		physicalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (h *handlers) physicalRegister(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, _ := strconv.Atoi(q.Get("after"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := h.StaffServices.Draws.Register(r.Context(), chi.URLParam(r, "id"), draws.RegisterQuery{EntryNo: q.Get("entry_no"),
		TicketNumber: q.Get("ticket_number"), Status: q.Get("status"), After: max(after, 0), Limit: limit})
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (h *handlers) physicalVerify(w http.ResponseWriter, r *http.Request) {
	if !h.limit(w, r, "physical-verify:"+member(r).ID, 30, time.Hour) {
		return
	}
	v, err := h.StaffServices.Draws.VerifyPhysical(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (h *handlers) physicalManifestFile(w http.ResponseWriter, r *http.Request) {
	if !h.limit(w, r, "physical-manifest:"+member(r).ID, 30, time.Hour) {
		return
	}
	raw, name, err := h.StaffServices.Draws.ManifestFile(r.Context(), chi.URLParam(r, "id"), member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (h *handlers) physicalGenerate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SlipsPerPage int `json:"slips_per_page"`
	}
	if !httpx.DecodeJSON(w, r, &in) || !h.limit(w, r, "physical-generate:"+member(r).ID, 20, time.Hour) {
		return
	}
	b, err := h.StaffServices.Draws.GenerateBatch(r.Context(), chi.URLParam(r, "id"), in.SlipsPerPage, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, b)
}

// physicalPDF serves a batch's slips. The URL names the batch by its random id and needs a draw official's session:
// nothing about it is public or guessable. The file is checked against its recorded hash before a byte is sent.
func (h *handlers) physicalPDF(w http.ResponseWriter, r *http.Request) {
	if !h.limit(w, r, "physical-pdf:"+member(r).ID, 20, time.Hour) {
		return
	}
	f, err := h.StaffServices.Draws.OpenBatch(r.Context(), chi.URLParam(r, "id"), member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+f.Filename+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("X-Content-SHA256", f.SHA256)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = f.WriteTo(w)
}

func (h *handlers) physicalBatchStep(step string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			PrintedCount int    `json:"printed_count"`
			Counted      int    `json:"counted"`
			Missing      int    `json:"missing"`
			Damaged      int    `json:"damaged"`
			Extra        int    `json:"extra"`
			Note         string `json:"note"`
			Reason       string `json:"reason"`
		}
		if !httpx.DecodeJSON(w, r, &in) {
			return
		}
		svc, id, op := h.StaffServices.Draws, chi.URLParam(r, "id"), member(r).Operator()
		var b draws.PrintBatch
		var err error
		switch step {
		case "printed":
			b, err = svc.RecordPrinted(r.Context(), id, in.PrintedCount, op)
		case "count":
			b, err = svc.RecordCount(r.Context(), id, in.Counted, in.Missing, in.Damaged, in.Extra, in.Note, op)
		case "approve":
			b, err = svc.ApproveBatch(r.Context(), id, op)
		case "revoke":
			b, err = svc.RequestRevoke(r.Context(), id, in.Reason, op)
		case "revoke-confirm":
			b, err = svc.ConfirmRevoke(r.Context(), id, op)
		case "destruction":
			b, err = svc.RecordDestruction(r.Context(), id, in.Note, op)
		case "destruction-witness":
			b, err = svc.WitnessDestruction(r.Context(), id, op)
		}
		if err != nil {
			physicalError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, b)
	}
}

func (h *handlers) physicalPrepare(w http.ResponseWriter, r *http.Request) {
	var in draws.PrepareInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	s, err := h.StaffServices.Draws.Prepare(r.Context(), chi.URLParam(r, "id"), in, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s)
}

var drawSteps = []string{"manifest-verify", "prepare-witness", "authorise", "start", "pause", "resume", "release", "complete", "approve", "cancel",
	"fallback"}

func (h *handlers) physicalDrawStep(step string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reason string `json:"reason"`
		}
		if !httpx.DecodeJSON(w, r, &in) {
			return
		}
		svc, id, op, ctx := h.StaffServices.Draws, chi.URLParam(r, "id"), member(r).Operator(), r.Context()
		var out any
		var err error
		switch step {
		case "manifest-verify":
			out, err = svc.VerifyManifest(ctx, id, op)
		case "prepare-witness":
			out, err = svc.WitnessPreparation(ctx, id, op)
		case "authorise":
			out, err = svc.Authorise(ctx, id, op)
		case "start":
			out, err = svc.Start(ctx, id, op)
		case "pause":
			out, err = svc.Pause(ctx, id, in.Reason, op)
		case "resume":
			out, err = svc.Resume(ctx, id, op)
		case "release":
			out, err = svc.Release(ctx, id, in.Reason, op)
		case "complete":
			out, err = svc.Complete(ctx, id, op)
		case "approve":
			out, err = svc.ApprovePhysical(ctx, id, op)
		case "cancel":
			out, err = svc.CancelPhysical(ctx, id, in.Reason, op)
		case "fallback": // ADR 0061: the first official asks, a second confirms; then it is drawn digitally
			out, err = svc.Fallback(ctx, id, op, in.Reason)
		}
		if err != nil {
			physicalError(w, err)
			return
		}
		if d, ok := out.(draws.Draw); ok {
			out = toDrawJSON(d)
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

// physicalRecord records the number the presenter announced. The Idempotency-Key header is required: a retry after a
// lost answer returns the original selection rather than recording the slip twice.
func (h *handlers) physicalRecord(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Number string `json:"number"`
	}
	if !httpx.DecodeJSON(w, r, &in) || !h.limit(w, r, "physical-record:"+member(r).ID, 120, time.Hour) {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if strings.TrimSpace(key) == "" {
		httpx.WriteProblem(w, http.StatusBadRequest, "idempotency-key-required", "An Idempotency-Key header is required", "")
		return
	}
	s, err := h.StaffServices.Draws.Record(r.Context(), chi.URLParam(r, "id"), in.Number, key, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	status := http.StatusCreated
	if s.Replayed {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, map[string]any{"selection": s, "confirmation_required": s.Status == "pending"})
}

func (h *handlers) physicalSelectionStep(step string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Number string `json:"number"`
			Reason string `json:"reason"`
		}
		if !httpx.DecodeJSON(w, r, &in) || !h.limit(w, r, "physical-confirm:"+member(r).ID, 120, time.Hour) {
			return
		}
		var s draws.Selection
		var err error
		if step == "confirm" {
			s, err = h.StaffServices.Draws.Confirm(r.Context(), chi.URLParam(r, "id"), in.Number, member(r).Operator())
		} else {
			s, err = h.StaffServices.Draws.Reject(r.Context(), chi.URLParam(r, "id"), in.Reason, member(r).Operator())
		}
		if err != nil {
			physicalError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, s)
	}
}

func (h *handlers) physicalRaise(w http.ResponseWriter, r *http.Request) {
	var in draws.ExceptionInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	x, err := h.StaffServices.Draws.RaiseException(r.Context(), chi.URLParam(r, "id"), in, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, x)
}

func (h *handlers) physicalResolve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Resolution string `json:"resolution"`
		Note       string `json:"note"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	d, err := h.StaffServices.Draws.ResolveException(r.Context(), chi.URLParam(r, "id"), in.Resolution, in.Note, member(r).Operator())
	if err != nil {
		physicalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toDrawJSON(d))
}

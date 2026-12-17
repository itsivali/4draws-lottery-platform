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
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// ticketProblem answers the errors of ticket and jackpot operations; it reports whether it wrote one.
func ticketProblem(w http.ResponseWriter, err error) bool {
	type p struct {
		status      int
		slug, title string
	}
	var re *rg.RestrictedError
	var le *rg.LimitError
	switch {
	case errors.As(err, &re):
		httpx.WriteProblem(w, http.StatusForbidden, "restricted", "Your account is restricted", "")
		return true
	case errors.As(err, &le) && le.Kind == rg.Spend:
		httpx.WriteProblem(w, http.StatusForbidden, "spend-limit", "This purchase would go over your "+string(le.Period)+" spending limit",
			"you can still spend KES "+strconv.FormatInt(le.Remaining, 10)+" on tickets in this period")
		return true
	case errors.As(err, &le) && le.Kind == rg.Session:
		sessionLimit(w, le)
		return true
	case errors.As(err, &le) && le.Kind == rg.Loss:
		httpx.WriteProblem(w, http.StatusForbidden, "loss-limit", "This purchase could take you over your "+string(le.Period)+" loss limit",
			"you can spend KES "+strconv.FormatInt(le.Remaining, 10)+" more on tickets in this period")
		return true
	case errors.Is(err, compliance.ErrOperationsStopped):
		operationsStopped(w)
		return true
	case errors.Is(err, identity.ErrKYCRequired), errors.Is(err, identity.ErrPhoneNotVerified), errors.Is(err, identity.ErrAccountSuspended):
		authError(w, err)
		return true
	}
	for _, k := range []struct {
		err error
		p   p
	}{
		{tickets.ErrIdempotencyKey, p{http.StatusBadRequest, "idempotency-key-required", "An Idempotency-Key header is required"}},
		{tickets.ErrQuantity, p{http.StatusBadRequest, "invalid-quantity", "Invalid number of tickets"}},
		{tickets.ErrDailyCap, p{http.StatusConflict, "daily-limit", "You have reached today's ticket limit"}},
		{tickets.ErrInsufficientFunds, p{http.StatusConflict, "insufficient-funds", "Your balance is below the price of these tickets"}},
		{tickets.ErrInDebt, p{http.StatusForbidden, "in-debt", "Buying is paused while you owe money from a reversed top-up"}},
		{tickets.ErrNoConfig, p{http.StatusServiceUnavailable, "tickets-unavailable", "Tickets are not on sale right now"}},
		{tickets.ErrDrawClosed, p{http.StatusConflict, "draw-closing", "A draw is closing; try again in a few minutes"}},
		{tickets.ErrNumberYear, p{http.StatusServiceUnavailable, "tickets-unavailable", "Tickets are not on sale right now"}},
		{tickets.ErrEntryNumbersExhausted, p{http.StatusServiceUnavailable, "entry-numbers-exhausted", "This period's draw has given out every raffle number it can: no more tickets until the next period"}},
		{tickets.ErrNotFourPhysical, p{http.StatusServiceUnavailable, "four-draw-physical-not-ready", "Tickets are not on sale until all four draws are presenter-led (physical)"}},
		{tickets.ErrBalanceEnough, p{http.StatusConflict, "balance-enough", "Your wallet already holds the price of these tickets; buy them from it"}},
		{tickets.ErrKeyReused, p{http.StatusUnprocessableEntity, "idempotency-key-reused", "This Idempotency-Key was used for a different purchase"}},
		{tickets.ErrNotFound, p{http.StatusNotFound, "not-found", "No such ticket"}},
		{tickets.ErrBadCursor, p{http.StatusBadRequest, "invalid-cursor", "Invalid cursor"}},
		{tickets.ErrNotRefundable, p{http.StatusConflict, "not-refundable", "Only a paid ticket whose four draws are still open can be refunded"}},
		{tickets.ErrReason, p{http.StatusBadRequest, "reason-required", "A reason of 1 to 500 characters is required"}},
		{tickets.ErrConfig, p{http.StatusBadRequest, "invalid-config", err.Error()}},
		{draws.ErrPoolRule, p{http.StatusBadRequest, "invalid-pool-rule", err.Error()}},
		{tickets.ErrPlan, p{http.StatusBadRequest, "invalid-plan", err.Error()}},
		{jackpots.ErrPool, p{http.StatusBadRequest, "invalid-pool", "Pool is daily, weekly, monthly or quarterly"}},
		{jackpots.ErrFundingType, p{http.StatusBadRequest, "invalid-funding-type", "Funding type is opening or additional"}},
		{jackpots.ErrSource, p{http.StatusBadRequest, "invalid-source", "Source is mpesa, bank or other"}},
		{jackpots.ErrAmount, p{http.StatusBadRequest, "invalid-amount", "The amount is a positive whole number of shillings"}},
		{jackpots.ErrFundedOn, p{http.StatusBadRequest, "invalid-date", "The funding date is required and cannot be in the future"}},
		{jackpots.ErrText, p{http.StatusBadRequest, "invalid-text", "Reference at most 100 characters, description at most 500"}},
		{jackpots.ErrReason, p{http.StatusBadRequest, "reason-required", "A reason of 1 to 500 characters is required"}},
		{jackpots.ErrIdempotencyKey, p{http.StatusBadRequest, "idempotency-key-required", "An Idempotency-Key header is required"}},
		{jackpots.ErrOpeningExists, p{http.StatusConflict, "opening-exists", "This pool already has an opening funding"}},
		{jackpots.ErrNotFound, p{http.StatusNotFound, "not-found", "No such funding entry"}},
		{jackpots.ErrReversed, p{http.StatusConflict, "already-reversed", "This funding entry is already reversed"}},
		{jackpots.ErrInsufficient, p{http.StatusConflict, "insufficient-pool", "The pool no longer holds this amount (reserved or paid out)"}},
		{jackpots.ErrJournalNotFound, p{http.StatusNotFound, "not-found", "No such journal"}},
	} {
		if errors.Is(err, k.err) {
			httpx.WriteProblem(w, k.p.status, k.p.slug, k.p.title, "")
			return true
		}
	}
	return false
}

func ticketsUnavailable(w http.ResponseWriter) {
	httpx.WriteProblemRetry(w, http.StatusServiceUnavailable, "tickets-unavailable", "Tickets are temporarily unavailable", "", 60)
}

// GET /v1/tickets/config: the price, the caps and how many the player may still buy today.
func (h *handlers) ticketConfig(w http.ResponseWriter, r *http.Request) {
	if h.Tickets == nil {
		ticketsUnavailable(w)
		return
	}
	p, _ := principalFrom(r.Context())
	cfg, left, err := h.Tickets.Current(r.Context(), p.UserID)
	if err != nil {
		if !ticketProblem(w, err) {
			internalError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"price_kes": cfg.PriceKES, "max_per_purchase": cfg.MaxPerPurchase,
		"max_per_day": cfg.MaxPerDay, "remaining_today": left, "config_version": cfg.Version})
}

// POST /v1/tickets {quantity}: buys tickets (Idempotency-Key required).
func (h *handlers) buyTickets(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Quantity int `json:"quantity"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if !h.deviceTrusted(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	if !h.limit(w, r, "tickets:user:"+p.UserID, 60, time.Hour) || !h.geo(w, r, p.UserID, compliance.GeoTicket) {
		return
	}
	if h.Tickets == nil {
		ticketsUnavailable(w)
		return
	}
	if in.Quantity == 0 {
		in.Quantity = 1
	}
	res, err := h.Tickets.Buy(r.Context(), p.UserID, in.Quantity, r.Header.Get("Idempotency-Key"))
	if err != nil {
		if !ticketProblem(w, err) {
			internalError(w, err)
		}
		return
	}
	status := http.StatusCreated
	if res.Replayed {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, res)
}

// POST /v1/tickets/mpesa {quantity}: buys tickets in one step when the wallet is short (ADR 0057). An M-Pesa prompt
// asks for the difference (at least the smallest top-up); when Safaricom confirms it, the deposit is credited and the
// tickets bought in the same transaction. The answer is the top-up, whose ticket_order says what became of the tickets;
// the app follows it on GET /v1/payments/events. The same Idempotency-Key answers with the same top-up.
func (h *handlers) buyTicketsMpesa(w http.ResponseWriter, r *http.Request) {
	if !h.deviceTrusted(w, r) {
		return
	}
	var in struct {
		Quantity int `json:"quantity"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	if !h.limit(w, r, "topup:user:"+p.UserID, 20, time.Hour) || !h.geo(w, r, p.UserID, compliance.GeoTopUp) ||
		!h.geo(w, r, p.UserID, compliance.GeoTicket) {
		return
	}
	if h.Payments == nil {
		paymentsUnavailable(w)
		return
	}
	if h.Tickets == nil {
		ticketsUnavailable(w)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 200 {
		ticketProblem(w, tickets.ErrIdempotencyKey)
		return
	}
	if in.Quantity == 0 {
		in.Quantity = 1
	}
	ctx := r.Context()
	status := http.StatusOK
	t, err := h.Payments.GetByKey(ctx, p.UserID, key) // a replay: the order was placed, whatever the wallet holds now
	if errors.Is(err, payments.ErrNotFound) {
		var amount int64
		if amount, err = h.Tickets.MpesaQuote(ctx, p.UserID, in.Quantity, h.Payments.MinTopUpKES()); err == nil {
			t, err = h.Payments.StartTopUpWith(ctx, p.UserID, amount, key, h.Tickets.AttachMpesaOrder(p.UserID, in.Quantity))
			status = http.StatusAccepted
		}
	}
	if err != nil {
		if !ticketProblem(w, err) {
			topUpProblem(w, h.Payments, err)
		}
		return
	}
	out, err := h.topUpJSONOf(ctx, p.UserID, t)
	if err != nil {
		internalError(w, err)
		return
	}
	if status == http.StatusAccepted {
		out.NextTopUpInS = int64(h.Payments.TopUpCooldown().Seconds())
	}
	httpx.WriteJSON(w, status, out)
}

// GET /v1/tickets: the player's tickets, newest first.
func (h *handlers) myTickets(w http.ResponseWriter, r *http.Request) {
	if h.Tickets == nil {
		ticketsUnavailable(w)
		return
	}
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := h.Tickets.List(r.Context(), p.UserID, limit, r.URL.Query().Get("before"))
	if err != nil {
		if !ticketProblem(w, err) {
			internalError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tickets": page.Tickets, "next_before": nullable(page.NextBefore)})
}

// GET /v1/tickets/{ticket}: one of the player's tickets, by id or number, with its four draws.
func (h *handlers) myTicket(w http.ResponseWriter, r *http.Request) {
	if h.Tickets == nil {
		ticketsUnavailable(w)
		return
	}
	p, _ := principalFrom(r.Context())
	t, err := h.Tickets.Get(r.Context(), p.UserID, chi.URLParam(r, "ticket"))
	if err != nil {
		if !ticketProblem(w, err) {
			internalError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

// GET /v1/jackpots: the four jackpots as they stand and the current draws (public).
func (h *handlers) publicJackpots(w http.ResponseWriter, r *http.Request) {
	if !h.limit(w, r, "jackpots:ip:"+h.clientIP(r), 120, time.Minute) {
		return
	}
	if h.Jackpots == nil || h.Draws == nil {
		drawsUnavailable(w)
		return
	}
	bal, err := h.Jackpots.Available(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	up, err := h.Draws.Upcoming(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	// What one ticket adds to each jackpot, so players can see how the jackpots grow. Absent only before a ticket
	// configuration exists. (The rest of the split is not published.)
	var cfg *tickets.Config
	if h.Tickets != nil {
		c, _, err := h.Tickets.Current(r.Context(), "")
		if err != nil && !errors.Is(err, tickets.ErrNoConfig) {
			internalError(w, err)
			return
		} else if err == nil {
			cfg = &c
		}
	}
	out := make([]map[string]any, 0, len(up))
	for _, u := range up {
		j := map[string]any{"draw_type": u.DrawType, "jackpot_kes": bal[u.DrawType], "draw_id": nullable(u.DrawID),
			"period_start": u.PeriodStart, "period_end": u.PeriodEnd, "closes_at": u.ClosesAt, "drawn_at": u.DrawnAt, "entries": u.Entries}
		if cfg != nil {
			j["per_ticket_kes"] = cfg.PoolKES(u.DrawType)
		}
		out = append(out, j)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"jackpots": out})
}

// POST /v1/plays: the wheel is gone; old app builds are told to update.
func (h *handlers) playGone(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteProblem(w, http.StatusGone, "replaced-by-tickets", "The wheel has been replaced by numbered tickets",
		"update the app to buy tickets")
}

// ---- staff -------------------------------------------------------------------------------------------------------

// staffTicketJSON is a ticket with its owner, for the back office.
type staffTicketJSON struct {
	tickets.Ticket
	PlayerID string `json:"player_id"`
	// NumberSays is when the ticket's number says it was issued (ADR 0059), and whether that matches its purchase;
	// absent for numbers issued before ADR 0059, and for a ticket bought before every server issued such numbers whose
	// number does not match (an older random number that happens to pass the check is not a fake).
	NumberSays *numberSaysJSON `json:"number_says,omitempty"`
}

type numberSaysJSON struct {
	IssuedAt time.Time `json:"issued_at"` // the start of the hour, Nairobi time
	Matches  bool      `json:"matches"`   // the purchase was made in that hour
}

func toStaffTicket(t tickets.Ticket) staffTicketJSON {
	out := staffTicketJSON{Ticket: t, PlayerID: t.UserID}
	if at, ok := tickets.DecodeNumber(t.Number); ok {
		matches := !t.PurchasedAt.Before(at) && t.PurchasedAt.Before(at.Add(time.Hour))
		if matches || !t.PurchasedAt.Before(tickets.NumbersCarryTimeSince) {
			out.NumberSays = &numberSaysJSON{IssuedAt: at, Matches: matches}
		}
	}
	return out
}

// numberCheckJSON is GET /v1/staff/ticket-numbers/{number}'s answer.
type numberCheckJSON struct {
	Number string `json:"number"`
	Valid  bool   `json:"valid"`
	// Reason, when not valid: format, checksum or date
	Reason   string `json:"reason,omitempty"`
	Format   bool   `json:"format_ok"`
	Checksum bool   `json:"checksum_ok"`
	Date     bool   `json:"date_ok"`
	// IssuedAt is the start of the hour the number names, Nairobi time: not the exact purchase time, which only the
	// ticket's record holds.
	IssuedAt *time.Time         `json:"issued_at,omitempty"`
	Encoded  *encodedNumberJSON `json:"encoded,omitempty"`
}

// encodedNumberJSON is the date and hour a number carries; the weekday is worked out from the date, not stored.
type encodedNumberJSON struct {
	Year    int    `json:"year"`
	Month   int    `json:"month"`
	Day     int    `json:"day"`
	Weekday string `json:"weekday"`
	Hour    int    `json:"hour"`
}

// GET /v1/staff/ticket-numbers/{number}: what a ticket number says (ADR 0059), whether or not such a ticket exists.
// Support reads a number a player gives: when it was issued, or that it cannot be one of ours (a typo, a fake).
func (h *handlers) staffDecodeTicketNumber(w http.ResponseWriter, r *http.Request) {
	c := tickets.InspectNumber(chi.URLParam(r, "number"))
	out := numberCheckJSON{Number: c.Number, Valid: c.Valid(), Reason: c.Reason(), Format: c.Format, Checksum: c.Checksum, Date: c.Date}
	if c.Valid() {
		at := c.Issued
		out.IssuedAt = &at
		out.Encoded = &encodedNumberJSON{Year: at.Year(), Month: int(at.Month()), Day: at.Day(), Weekday: at.Weekday().String(), Hour: at.Hour()}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *handlers) staffTickets(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	qs := r.URL.Query()
	page, err := h.StaffServices.Tickets.Search(r.Context(), qs.Get("number"), qs.Get("player"), qs.Get("status"), limit, qs.Get("before"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	out := make([]staffTicketJSON, 0, len(page.Tickets))
	for _, t := range page.Tickets {
		out = append(out, toStaffTicket(t))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out, "next_before": nullable(page.NextBefore)})
}

func (h *handlers) staffTicket(w http.ResponseWriter, r *http.Request) {
	t, err := h.StaffServices.Tickets.GetAny(r.Context(), chi.URLParam(r, "ticket"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toStaffTicket(t))
}

func (h *handlers) staffRefundTicket(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	t, err := h.StaffServices.Tickets.Refund(r.Context(), chi.URLParam(r, "ticket"), member(r).Operator(), in.Reason)
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toStaffTicket(t))
}

func (h *handlers) staffTicketConfigs(w http.ResponseWriter, r *http.Request) {
	cs, err := h.StaffServices.Tickets.Configs(r.Context())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"configs": cs})
}

func (h *handlers) staffNewTicketConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		tickets.Config
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	c, err := h.StaffServices.Tickets.NewConfig(r.Context(), in.Config, member(r).Operator(), in.Reason)
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (h *handlers) staffPoolRules(w http.ResponseWriter, r *http.Request) {
	rs, err := h.StaffServices.Draws.PoolRules(r.Context())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"rules": rs})
}

func (h *handlers) staffNewPoolRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		draws.PoolRule
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rule, err := h.StaffServices.Draws.NewPoolRule(r.Context(), in.PoolRule, member(r).Operator(), in.Reason, h.StaffServices.Audit)
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rule)
}

// staffSavePlan saves what the split calculator shows: the ticket split and every draw type's pool rule, all taking
// effect from the same instant (now, unless effective_from names a later one).
func (h *handlers) staffSavePlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		tickets.Plan
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	cfg, rules, err := h.StaffServices.Tickets.SavePlan(r.Context(), in.Plan, member(r).Operator(), in.Reason)
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"config": cfg, "rules": rules})
}

func (h *handlers) staffJackpots(w http.ResponseWriter, r *http.Request) {
	os, err := h.StaffServices.Jackpots.Overviews(r.Context())
	if err != nil {
		staffError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"pools": os,
		"funding_notice": "Funding entries are recorded manually by staff and are not independently verified against M-Pesa or bank records."})
}

func (h *handlers) staffJackpotHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	page, err := h.StaffServices.Jackpots.History(r.Context(), chi.URLParam(r, "pool"), r.URL.Query().Get("kind"), limit, r.URL.Query().Get("before"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"entries": page.Entries, "next_before": nullable(page.NextBefore)})
}

func (h *handlers) staffFundings(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	page, err := h.StaffServices.Jackpots.Fundings(r.Context(), r.URL.Query().Get("pool"), limit, r.URL.Query().Get("before"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"fundings": page.Fundings, "next_before": nullable(page.NextBefore)})
}

func operatorOf(r *http.Request) jackpots.Operator {
	m := member(r)
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = m.Email
	}
	return jackpots.Operator{ID: m.Operator(), Name: name}
}

func (h *handlers) staffFund(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Pool        string `json:"pool"`
		FundingType string `json:"funding_type"`
		AmountKES   int64  `json:"amount_kes"`
		Source      string `json:"source"`
		Reference   string `json:"reference"`
		FundedOn    string `json:"funded_on"`
		Description string `json:"description"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	on, err := time.Parse(time.DateOnly, in.FundedOn)
	if err != nil {
		ticketProblem(w, jackpots.ErrFundedOn)
		return
	}
	f, err := h.StaffServices.Jackpots.Fund(r.Context(), jackpots.FundingInput{Pool: in.Pool, FundingType: in.FundingType, AmountKES: in.AmountKES,
		Source: in.Source, Reference: in.Reference, FundedOn: on, Description: in.Description}, operatorOf(r), r.Header.Get("Idempotency-Key"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, f)
}

func (h *handlers) staffReverseFunding(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	f, err := h.StaffServices.Jackpots.Reverse(r.Context(), chi.URLParam(r, "id"), in.Reason, operatorOf(r))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, f)
}

func (h *handlers) staffJournal(w http.ResponseWriter, r *http.Request) {
	j, err := h.StaffServices.Jackpots.Journal(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		if !ticketProblem(w, err) {
			staffError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, j)
}

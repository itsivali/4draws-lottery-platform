package draws

// The four-draw numbering policy and readiness (ADR 0062).
//
// A ticket is in four draws. When all four are physical, every number it holds is taken at payment and PlanEntryNos
// makes the four differ. A digital (drand) draw numbers its entries at its freeze instead, so a ticket in a mix of
// physical and digital draws cannot be promised four different numbers. The policy says which of the two the
// platform sells: four_distinct refuses a purchase unless the four draws a ticket would enter now are all physical
// (their persisted method, not the method rules); mixed_sandbox, possible only outside live mode, also sells mixed
// tickets and never claims the guarantee for them. Readiness reads the persisted draws to say which it is and why.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Numbering policies.
const (
	PolicyFourDistinct = "four_distinct" // every ticket's four draws physical; four different numbers, all at payment
	PolicyMixedSandbox = "mixed_sandbox" // sandbox only: tickets may enter digital draws, numbered at their freeze
)

// Errors of the numbering policy.
var (
	// ErrNotFourPhysical refuses a purchase under four_distinct while the four draws it would enter are not all physical.
	ErrNotFourPhysical = errors.New("draws: the four draws a ticket enters now are not all physical, so four different raffle numbers cannot be guaranteed")
	// ErrPolicyLive refuses mixed_sandbox outside the sandbox.
	ErrPolicyLive = errors.New("draws: mixed numbering is for the sandbox only; live operation is always four_distinct")
	// ErrPolicy is an unknown policy.
	ErrPolicy = errors.New("draws: unknown numbering policy")
)

// lockNumbering takes the policy's lock: shared by purchases, which read the policy, exclusive for a change, so a
// purchase is judged under one policy from start to commit.
func lockNumbering(ctx context.Context, tx pgx.Tx, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.Exec(ctx, "SELECT "+fn+"(hashtext('draws.numbering'))")
	return err
}

// policyOn is the policy in force on q: four_distinct in live mode, or when nothing (or anything unknown) is set.
func policyOn(ctx context.Context, q *store.Queries, live bool) (string, *NumberingRule, error) {
	r, err := q.LatestNumberingRule(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return PolicyFourDistinct, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	rule := toNumberingRule(r)
	if live || r.Policy != PolicyMixedSandbox {
		return PolicyFourDistinct, &rule, nil
	}
	return PolicyMixedSandbox, &rule, nil
}

// NumberingPolicy is the policy a purchase is judged under, read in its transaction under the policy's shared lock.
// live is whether real money moves (compliance mode live): there the policy is four_distinct whatever is set.
func NumberingPolicy(ctx context.Context, tx pgx.Tx, live bool) (string, error) {
	if err := lockNumbering(ctx, tx, false); err != nil {
		return "", err
	}
	p, _, err := policyOn(ctx, store.New(tx), live)
	return p, err
}

// NumberingRule is one setting of the numbering policy.
type NumberingRule struct {
	ID        string    `json:"id"`
	Policy    string    `json:"policy"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func toNumberingRule(r store.DrawsNumberingRule) NumberingRule {
	return NumberingRule{ID: r.ID, Policy: r.Policy, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt}
}

// NumberingRules lists every setting of the policy, newest first.
func (s *Service) NumberingRules(ctx context.Context) ([]NumberingRule, error) {
	rows, err := store.New(s.pool).NumberingRules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NumberingRule, len(rows))
	for i, r := range rows {
		out[i] = toNumberingRule(r)
	}
	return out, nil
}

// SetNumberingPolicy sets the policy for purchases from now on. Tickets already sold keep their numbers and the
// policy they were sold under. mixed_sandbox is refused outside the sandbox. Audited.
func (s *Service) SetNumberingPolicy(ctx context.Context, policy, reason, operator string) (NumberingRule, error) {
	reason, ok := trimmed(reason, 500)
	if !ok {
		return NumberingRule{}, ErrReason
	}
	if err := needOperator(operator); err != nil {
		return NumberingRule{}, err
	}
	if policy != PolicyFourDistinct && policy != PolicyMixedSandbox {
		return NumberingRule{}, ErrPolicy
	}
	var out NumberingRule
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockNumbering(ctx, tx, true); err != nil {
			return err
		}
		sandbox, err := s.sandbox(ctx, tx)
		if err != nil {
			return err
		}
		if policy == PolicyMixedSandbox && !sandbox {
			return ErrPolicyLive
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		q := store.New(tx)
		was, _, err := policyOn(ctx, q, !sandbox)
		if err != nil {
			return err
		}
		r, err := q.InsertNumberingRule(ctx, store.InsertNumberingRuleParams{Policy: policy, Reason: reason, CreatedBy: operator, CreatedAt: now})
		if err != nil {
			return err
		}
		out = toNumberingRule(r)
		return record(ctx, tx, operator, "draws.numbering_set", "numbering_policy", r.ID,
			map[string]any{"policy": policy, "was": was, "reason": reason})
	})
	return out, err
}

// ---------------------------------------------------------------------------------------------------------------
// Readiness

// Readiness states.
const (
	ReadyState        = "ready"        // the four draws a ticket enters now are physical and open: four different numbers
	NotReadyState     = "not_ready"    // at least one is not physical, and the rules in force will not make it so
	TransitionState   = "transition"   // the rules make every type physical; some current draw is not yet
	BlockedState      = "blocked"      // no ticket can be sold now (operations stopped, a draw closed)
	InconsistentState = "inconsistent" // a counter, a number or a database guard is not what it must be: investigate
)

// Blocker is one reason the four-draw guarantee does not hold now, and what resolves it.
type Blocker struct {
	Code     string `json:"code"`
	DrawType string `json:"draw_type,omitempty"`
	Message  string `json:"message"`
	Action   string `json:"action"`
}

// CounterState is a period's entry counter next to the numbers its tickets hold.
type CounterState struct {
	Status         string `json:"status"`  // not_started (nothing handed out), consistent, inconsistent, not_used (digital)
	LastNo         int    `json:"last_no"` // last number handed out (0: none)
	MaxGiven       int    `json:"max_given"`
	Participations int    `json:"participations"`
	Unnumbered     int    `json:"unnumbered"` // participations without a number taken at payment
}

// DrawReadiness is one draw type: the draw a ticket bought now enters, as persisted.
type DrawReadiness struct {
	DrawType    string    `json:"draw_type"`
	DrawID      string    `json:"draw_id,omitempty"`   // empty: the period's draw is not opened yet
	Reference   string    `json:"reference,omitempty"` // empty: not opened
	PeriodStart string    `json:"period_start"`
	PeriodEnd   string    `json:"period_end"`
	Opens       time.Time `json:"opens"`  // 00:00 Nairobi on the period's first day
	Closes      time.Time `json:"closes"` // 00:00 Nairobi the day after it ends
	Opened      bool      `json:"opened"` // the draw exists in the database
	// Method is the persisted selection method (empty when not opened); RuleMethod the method draws of the type opened
	// from now on take. A draw's method never changes once opened.
	Method     string       `json:"method,omitempty"`
	RuleMethod string       `json:"rule_method"`
	Status     string       `json:"status,omitempty"`
	Allocation string       `json:"allocation"` // at_purchase (physical) or at_freeze (digital)
	Counter    CounterState `json:"counter"`
	FellBack   bool         `json:"fell_back"`
	// The next period and the method its draw will take under the rules in force now.
	NextPeriodStart string    `json:"next_period_start"`
	NextOpens       time.Time `json:"next_opens"`
	NextMethod      string    `json:"next_method"`
	Physical        bool      `json:"physical"` // the draw a ticket enters now is persisted as physical and open
	Reason          string    `json:"reason"`
}

// Readiness is whether a ticket bought now gets four different raffle numbers, read from the persisted draws.
type Readiness struct {
	State         string          `json:"state"`
	Guaranteed    bool            `json:"guaranteed"`     // a ticket bought now holds four different numbers
	SalesOpen     bool            `json:"sales_open"`     // the policy and the draws let a ticket be sold now
	Policy        string          `json:"policy"`         // in force (live mode: always four_distinct)
	PolicyRule    *NumberingRule  `json:"policy_rule"`    // the latest setting (nil: never set)
	OperatingMode string          `json:"operating_mode"` // disabled, sandbox or live
	EvaluatedAt   time.Time       `json:"evaluated_at"`
	Draws         []DrawReadiness `json:"draws"`
	Blockers      []Blocker       `json:"blockers"`
	// EligibleFrom is the earliest instant every draw a ticket enters is physical under the rules in force (nil: a
	// rule is not physical, or it holds already).
	EligibleFrom *time.Time `json:"eligible_from"`
	Reason       string     `json:"reason"`
}

// current is the period of drawType a ticket bought on day enters (the daily one after an early draw: the next).
func current(ctx context.Context, q *store.Queries, drawType string, day time.Time) (start, end time.Time, d *store.DrawsDraw, err error) {
	live := func(start time.Time) (*store.DrawsDraw, error) {
		r, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: drawType, PeriodStart: start})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &r, err
	}
	if drawType == "daily" {
		start, end, err = DailyPeriodFrom(day, func(start time.Time) (*time.Time, time.Time, bool, error) {
			r, err := live(start)
			if err != nil || r == nil {
				return nil, time.Time{}, false, err
			}
			return r.FrozenAt, r.PeriodEnd, true, nil
		})
	} else {
		start, end, err = Period(drawType, day)
	}
	if err != nil {
		return start, end, nil, err
	}
	d, err = live(start)
	return start, end, d, err
}

// rulesInForce is each type's method for draws opened from now on (drand when never set).
func rulesInForce(ctx context.Context, q *store.Queries) (map[string]string, error) {
	rows, err := q.MethodRules(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, t := range Types {
		out[t] = MethodDrand
	}
	seen := map[string]bool{}
	for _, r := range rows { // newest first
		if !seen[r.DrawType] {
			out[r.DrawType], seen[r.DrawType] = r.Method, true
		}
	}
	return out, nil
}

// AssertFourPhysical refuses, before any money is asked for, a ticket order that the policy would refuse at purchase
// (the purchase itself checks again, under its locks). It reads the draws without opening them: a period whose draw is
// not opened yet counts with the method it would open with.
func AssertFourPhysical(ctx context.Context, tx pgx.Tx, now time.Time, live bool) error {
	q := store.New(tx)
	policy, _, err := policyOn(ctx, q, live)
	if err != nil || policy != PolicyFourDistinct {
		return err
	}
	rules, err := rulesInForce(ctx, q)
	if err != nil {
		return err
	}
	for _, t := range Types {
		_, _, d, err := current(ctx, q, t, NairobiDate(now))
		if err != nil {
			return err
		}
		method := rules[t]
		if d != nil {
			method = d.SelectionMethod
		}
		if method != MethodPhysical {
			return fmt.Errorf("%w (%s)", ErrNotFourPhysical, t)
		}
	}
	return nil
}

// Readiness reads, in one consistent snapshot, whether a ticket bought now gets four different raffle numbers.
// mode is the effective operating mode (compliance) and moneyMoves whether it lets tickets be sold.
func (s *Service) Readiness(ctx context.Context, mode string, moneyMoves bool) (Readiness, error) {
	var out Readiness
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		out, err = readiness(ctx, tx, now, mode, moneyMoves)
		return err
	})
	return out, err
}

func readiness(ctx context.Context, tx pgx.Tx, now time.Time, mode string, moneyMoves bool) (Readiness, error) {
	q := store.New(tx)
	out := Readiness{OperatingMode: mode, EvaluatedAt: now, Draws: []DrawReadiness{}, Blockers: []Blocker{}}
	var err error
	if out.Policy, out.PolicyRule, err = policyOn(ctx, q, mode == "live"); err != nil {
		return out, err
	}
	rules, err := rulesInForce(ctx, q)
	if err != nil {
		return out, err
	}
	block := func(code, typ, msg, action string) {
		out.Blockers = append(out.Blockers, Blocker{Code: code, DrawType: typ, Message: msg, Action: action})
	}
	inconsistent, closed := false, false

	var guards struct{ unique, trigger, counter bool }
	if err := tx.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = 'tickets' AND indexname = 'ticket_draws_entry_no_key'),
		EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'ticket_draws_entry_no' AND NOT tgisinternal),
		EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'entry_counters_count_up' AND NOT tgisinternal)`).
		Scan(&guards.unique, &guards.trigger, &guards.counter); err != nil {
		return out, err
	}
	if !guards.unique || !guards.trigger || !guards.counter {
		inconsistent = true
		block("database_guard", "", "A database guard of the entry numbers is missing (unique index, entry-number trigger or counter trigger).",
			"Stop sales and have engineering re-apply the migrations before selling again.")
	}

	allPhysical, rulesPhysical := true, true
	var eligible time.Time
	day := NairobiDate(now)
	for _, t := range Types {
		start, end, d, err := current(ctx, q, t, day)
		if err != nil {
			return out, err
		}
		next := end.AddDate(0, 0, 1)
		r := DrawReadiness{DrawType: t, PeriodStart: start.Format(time.DateOnly), PeriodEnd: end.Format(time.DateOnly),
			Opens: at(start, 0), Closes: Cutoff(end), RuleMethod: rules[t], NextPeriodStart: next.Format(time.DateOnly),
			NextOpens: at(next, 0), NextMethod: rules[t]}
		if rules[t] != MethodPhysical {
			rulesPhysical = false
		}
		method := rules[t] // what a draw opened now would take
		if d != nil {
			n, err := q.RerunIndex(ctx, d.ID)
			if err != nil {
				return out, err
			}
			r.DrawID, r.Reference, r.Opened, r.Method, r.Status = d.ID, Reference(t, d.PeriodStart, int(n)), true, d.SelectionMethod, d.Status
			r.FellBack = d.FallbackAt != nil
			method = d.SelectionMethod
		}
		r.Allocation = "at_freeze"
		if method == MethodPhysical {
			r.Allocation = "at_purchase"
		}

		c, err := q.ReadinessCounter(ctx, store.ReadinessCounterParams{DrawType: t, PeriodStart: start})
		if err != nil {
			return out, err
		}
		r.Counter = CounterState{LastNo: max(int(c.LastNo), 0), MaxGiven: int(c.MaxGiven), Participations: int(c.Participations), Unnumbered: int(c.Unnumbered)}
		switch {
		case c.MaxGiven > max(c.LastNo, 0):
			r.Counter.Status = "inconsistent"
		case method == MethodPhysical && c.Unnumbered > 0:
			r.Counter.Status = "inconsistent"
		case method != MethodPhysical:
			r.Counter.Status = "not_used"
		case c.LastNo < 0:
			r.Counter.Status = "not_started"
		default:
			r.Counter.Status = "consistent"
		}

		switch {
		case r.Counter.Status == "inconsistent":
			inconsistent = true
			r.Reason = "The entry counter (" + strconv.Itoa(r.Counter.LastNo) + ") and the numbers given (highest " +
				strconv.Itoa(r.Counter.MaxGiven) + ", " + strconv.Itoa(r.Counter.Unnumbered) + " without a number) disagree."
			block("counter_inconsistent", t, r.Reason, "Stop sales, preserve the database state and open an incident (runbook: physical draws).")
		case d != nil && d.Status != "open":
			closed = true
			r.Reason = "The " + t + " draw for this period is " + d.Status + ": tickets cannot enter it."
			block("draw_not_open", t, r.Reason, "Wait for the scheduler to open the next period's draw, then check again.")
		case d == nil:
			r.Reason = "The draw is not opened yet; it will open as " + method + " at the first purchase or the scheduler's next run."
			if method == MethodPhysical {
				block("draw_not_opened", t, r.Reason, "Wait a few minutes for the scheduler, then check again.")
			}
		case method == MethodPhysical:
			r.Physical = true
			r.Reason = "Physical and open: its numbers are taken at payment."
		default:
			r.Reason = "This period's draw opened as digital (drand): its numbers are given at its freeze. A draw's method never changes."
		}
		if !r.Physical {
			allPhysical = false
			if method != MethodPhysical {
				if rules[t] == MethodPhysical {
					block("current_draw_digital", t, r.Reason,
						"Nothing to do: the next "+t+" draw opens as physical on "+r.NextPeriodStart+".")
					if r.NextOpens.After(eligible) {
						eligible = r.NextOpens
					}
				} else {
					block("rule_not_physical", t, "The "+t+" method rule is "+rules[t]+".",
						"Set the "+t+" method to physical; it applies from the next period ("+r.NextPeriodStart+").")
				}
			}
		}
		out.Draws = append(out.Draws, r)
	}

	out.Guaranteed = allPhysical && !inconsistent && !closed
	salesByPolicy := out.Guaranteed || out.Policy == PolicyMixedSandbox
	out.SalesOpen = moneyMoves && salesByPolicy && !closed && !inconsistent
	if !moneyMoves {
		block("operations_stopped", "", "The operating mode ("+mode+") or a pause does not let tickets be sold.",
			"See Operating mode in the back office; resuming needs an administrator.")
	}
	if !out.Guaranteed && out.Policy == PolicyFourDistinct && !closed && !inconsistent {
		block("sales_refused", "", "The policy is four_distinct and the four draws are not all physical: every purchase is refused.",
			"Wait for the transition, or (sandbox only) set the policy to mixed_sandbox.")
	}
	if !out.Guaranteed && out.Policy == PolicyMixedSandbox {
		block("mixed_sandbox", "", "Sandbox practice: tickets sold now may enter digital draws and are not promised four different numbers.",
			"Set the policy to four_distinct once every draw is physical.")
	}
	if rulesPhysical && !allPhysical && !eligible.IsZero() {
		e := eligible
		out.EligibleFrom = &e
	}

	switch {
	case inconsistent:
		out.State, out.Reason = InconsistentState, "The numbering is inconsistent: stop and investigate before selling."
	case !moneyMoves || closed:
		out.State, out.Reason = BlockedState, "No ticket can be sold now."
	case out.Guaranteed:
		out.State, out.Reason = ReadyState, "All four draws a ticket enters now are physical and open: every ticket gets four different numbers at payment."
	case rulesPhysical:
		out.State = TransitionState
		if out.EligibleFrom != nil {
			out.Reason = "Every draw type is set to physical; the last digital draw ends and four-number tickets begin " +
				clock.InNairobi(*out.EligibleFrom).Format("Mon 2 Jan 2006 15:04") + " Nairobi."
		} else {
			out.Reason = "Every draw type is set to physical; a draw is still to open."
		}
	default:
		out.State, out.Reason = NotReadyState, "At least one draw type is not set to physical."
	}
	return out, nil
}

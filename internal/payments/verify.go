package payments

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/store"
)

// Verification policy (ADR 0054). The payment's deadline (Config.Expiry after it started) outranks every retry: no
// status query is made after it, and the payment settles at it from what is known. Queries back off exponentially with
// jitter (so payments that failed together do not retry together), never sooner than Daraja's Retry-After, and a
// payment gets at most Config.MaxQueries of them.
const (
	DefaultQueryRetryBase = 30 * time.Second
	DefaultQueryRetryMax  = 4 * time.Minute
	DefaultMaxQueries     = 8
	// verifyLease is how long a status query holds the payment against another (longer than a token fetch and a
	// query together); it lapses on its own if its holder dies.
	verifyLease = 2 * time.Minute
	// leaseBusyWait is how long a verification waits when another holds the payment's lease.
	leaseBusyWait = 15 * time.Second
	// pastDeadline puts the run that settles an expired payment just after its deadline.
	pastDeadline = time.Second
	// callbackRecheck is how often a payment waiting for its callback looks at the database again (never Daraja): a
	// callback that arrived before the push recorded its checkout id is kept as an orphan and wakes no job.
	callbackRecheck = 10 * time.Second
)

// What a verification step learnt, as recorded in last_verify_result and counted in metrics. Besides these, a failed
// query records its daraja.Category (throttled, unavailable, not_sent, outcome_unknown, auth, rejected).
const (
	resultPending         = "pending"
	resultPaid            = "paid"
	resultFailed          = "failed"
	resultWaitingCallback = "waiting_callback" // sandbox settlement: only Safaricom's callback decides
	resultBudgetSpent     = "query_budget_spent"
)

// Reasons an expiring top-up settles uncredited, besides those PublicReason already knew.
const (
	reasonNoCallback          = "no_callback"          // sandbox settlement: Safaricom never called back
	reasonCallbackUnverified  = "callback_unverified"  // Safaricom called back but no status query could confirm it
	reasonProviderUnavailable = "provider_unavailable" // Daraja was unavailable or throttling until the deadline
	reasonNotVerified         = "not_verified"         // no status query was answered before the deadline
	reasonPushNotSent         = "push_not_sent"        // the prompt was never sent (refused before it left)
)

// Verify settles a pushed top-up, or says how long until it should be asked again (a positive duration: the job
// snoozes). An error is a fault of this platform (the database) for the job to retry; Daraja's troubles never are.
//
// With Config.SandboxSettle only Safaricom's callback settles a top-up: the status query, which the sandbox throttles
// and often answers 500.002.1001, is never asked. Without a callback by the deadline the top-up is unconfirmed: nothing
// is credited and the record waits for a late callback, a receipt claim or an operator.
//
// Otherwise the status query confirms the callback (ADR 0006): it is not asked before VerifyAfter unless a callback
// came, then backs off until the deadline, after which the top-up settles from what was learnt without asking again.
func (s *Service) Verify(ctx context.Context, paymentID string) (time.Duration, error) {
	p, err := store.New(s.pool).GetPayment(ctx, paymentID)
	if err != nil {
		return 0, err
	}
	if final(p.Status) {
		return 0, nil
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return 0, err
	}
	deadline := p.CreatedAt.Add(s.cfg.Expiry)
	expired := now.After(deadline)
	cb, called, err := s.usableCallback(ctx, p.RawCallback, p.CheckoutRequestID)
	if err != nil {
		return 0, err
	}

	if s.daraja == nil && !expired {
		// the configuration was removed while payments were in flight: fail closed until the deadline, then settle from
		// what is known (nothing below asks Daraja once the deadline has passed)
		return 0, ErrUnavailable
	}
	if p.CheckoutRequestID == nil { // Safaricom never accepted a prompt for it
		if !expired {
			return s.untilDeadline(now, deadline, min(s.cfg.VerifyAfter, callbackRecheck)), nil
		}
		if p.PushAttemptedAt == nil {
			return 0, s.expire(ctx, paymentID, "failed", reasonPushNotSent)
		}
		// the push went out and no answer was read: the prompt may have reached the phone
		return 0, s.expire(ctx, paymentID, "unconfirmed", "push_outcome_unknown")
	}

	if s.cfg.SandboxSettle {
		if called {
			return s.settleFromCallback(ctx, paymentID, cb)
		}
		if !expired {
			wait := s.untilDeadline(now, deadline, min(s.cfg.VerifyAfter, callbackRecheck))
			return wait, s.noteVerify(ctx, paymentID, 0, resultWaitingCallback, now, &wait)
		}
		return 0, s.expire(ctx, paymentID, "unconfirmed", reasonNoCallback)
	}

	if expired {
		return s.settleAtDeadline(ctx, p, cb, called)
	}
	if age := now.Sub(p.CreatedAt); !called && age < s.cfg.VerifyAfter {
		// the customer cannot have answered yet, and Daraja throttles early queries (seen live 2026-10-24); the database
		// is read again meanwhile, for a callback kept as an orphan
		return s.untilDeadline(now, deadline, min(s.cfg.VerifyAfter-age, callbackRecheck)), nil
	}
	// next_verify_at is the payment's own schedule: an extra job (a sweep after a lost one) does not ask early; a
	// callback that came after the last query does
	newCallback := p.CallbackReceivedAt != nil && (p.LastVerifyAt == nil || p.CallbackReceivedAt.After(*p.LastVerifyAt))
	if p.NextVerifyAt != nil && now.Before(*p.NextVerifyAt) && !newCallback {
		return p.NextVerifyAt.Sub(now), nil
	}
	if int(p.VerifyAttempts) >= s.cfg.MaxQueries {
		wait := deadline.Sub(now) + pastDeadline
		s.count(MetricVerification, "result", resultBudgetSpent)
		return wait, s.noteVerify(ctx, paymentID, 0, resultBudgetSpent, now, &wait)
	}
	q := store.New(s.pool)
	if took, err := q.TakeVerifyLease(ctx, store.TakeVerifyLeaseParams{Until: now.Add(verifyLease), ID: paymentID, Now: now,
		Scheduled: true, MaxQueries: int32(s.cfg.MaxQueries)}); err != nil { //nolint:gosec // a small configured number
		return 0, err
	} else if took == 0 {
		s.count(MetricDuplicatePrevented, "kind", "concurrent_query")
		return s.untilDeadline(now, deadline, leaseBusyWait), nil
	}

	started := time.Now() //nolint:forbidigo // a latency measurement, not business time
	st, qerr := s.daraja.STKQuery(ctx, *p.CheckoutRequestID)
	queries := 1
	if errors.Is(qerr, daraja.ErrNotSent) { // held back here, or never reached Daraja: no query was made
		queries = 0
	}
	result := queryResult(st, qerr)
	s.count(MetricVerification, "result", result)
	s.observe(MetricVerificationDuration, time.Since(started), "result", result)

	switch {
	case qerr == nil && st.State == daraja.Failed:
		code := st.ResultCode
		status := "failed"
		if code == 1032 {
			status = "cancelled"
		}
		if err := s.noteVerify(ctx, paymentID, queries, result, now, nil); err != nil {
			return 0, err
		}
		return 0, s.settleTx(ctx, paymentID, status, "", &code)
	case qerr == nil && st.State == daraja.Paid:
		if err := s.noteVerify(ctx, paymentID, queries, result, now, nil); err != nil {
			return 0, err
		}
		retry, err := s.credit(ctx, paymentID, false)
		if err != nil || retry == 0 {
			return 0, err
		}
		// M-Pesa says paid but its callback (the amount and receipt) has not come: it brings this job forward
		wait := s.untilDeadline(now, deadline, retry)
		return wait, s.noteVerify(ctx, paymentID, 0, "", now, &wait)
	}
	attempt := int(p.VerifyAttempts) + queries
	wait := s.backoff(max(attempt, 1), daraja.RetryAfterOf(qerr), now, deadline)
	if qerr != nil {
		s.count(MetricVerificationRetry, "error_category", result)
		slog.WarnContext(ctx, "stk status query failed; asking again later", "operation", "stk_query", "payment_id", paymentID,
			"attempt", attempt, "error_category", result, "retry_delay", wait.String(), "payment_state", p.Status)
	}
	return wait, s.noteVerify(ctx, paymentID, queries, result, now, &wait)
}

// queryResult names what a status query found.
func queryResult(st daraja.STKStatus, err error) string {
	if err != nil {
		if c := daraja.CategoryOf(err); c != "" {
			return string(c)
		}
		return string(daraja.CatUnavailable)
	}
	switch st.State {
	case daraja.Paid:
		return resultPaid
	case daraja.Failed:
		return resultFailed
	}
	return resultPending
}

// backoff is the wait before query attempt+1: QueryRetryBase doubling to QueryRetryMax, with jitter over its upper
// half, at least Daraja's Retry-After, and never past the deadline (the run after it settles the payment).
func (s *Service) backoff(attempt int, retryAfter time.Duration, now, deadline time.Time) time.Duration {
	d := s.cfg.QueryRetryBase
	for i := 1; i < attempt && d < s.cfg.QueryRetryMax; i++ {
		d *= 2
	}
	d = min(d, s.cfg.QueryRetryMax)
	d = s.cfg.Jitter(d)
	return s.untilDeadline(now, deadline, max(d, retryAfter))
}

// untilDeadline caps a wait at the deadline (plus pastDeadline, so the run it schedules finds the payment expired).
func (s *Service) untilDeadline(now, deadline time.Time, d time.Duration) time.Duration {
	limit := deadline.Sub(now) + pastDeadline
	return max(min(d, limit), pastDeadline)
}

// fullJitter spreads d over [d/2, d].
func fullJitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	half := d / 2
	return half + rand.N(d-half+1) //nolint:gosec // jitter, not a secret
}

// noteVerify records a verification step (and releases the payment's query lease).
func (s *Service) noteVerify(ctx context.Context, paymentID string, queries int, result string, now time.Time, wait *time.Duration) error {
	var next *time.Time
	if wait != nil {
		t := now.Add(*wait)
		next = &t
	}
	return store.New(s.pool).NoteVerify(ctx, store.NoteVerifyParams{Queries: int32(queries), At: now, Result: nilIfEmpty(result), Next: next, ID: paymentID}) //nolint:gosec // 0 or 1
}

// usableCallback returns the first stored callback for the payment, or one kept as an orphan because it arrived before
// the push recorded the checkout id, when it can be read.
func (s *Service) usableCallback(ctx context.Context, raw []byte, checkoutID *string) (daraja.STKCallback, bool, error) {
	if raw == nil && checkoutID != nil {
		orphan, err := store.New(s.pool).OrphanCallback(ctx, *checkoutID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return daraja.STKCallback{}, false, err
		}
		raw = orphan
	}
	if raw == nil {
		return daraja.STKCallback{}, false, nil
	}
	cb, err := daraja.ParseSTKCallback(raw)
	if err != nil {
		return daraja.STKCallback{}, false, nil // never stored unreadable (HandleCallback refuses it), but never trusted
	}
	return cb, true, nil
}

// settleFromCallback settles a pushed top-up from Safaricom's callback alone (Config.SandboxSettle): paid credits with
// the callback's receipt when it describes the top-up (credit), 1032 is cancelled, any other code fails.
func (s *Service) settleFromCallback(ctx context.Context, paymentID string, cb daraja.STKCallback) (time.Duration, error) {
	code := cb.ResultCode
	switch {
	case cb.Paid():
		return s.credit(ctx, paymentID, true) // the callback is all there will be: no waiting for another
	case code == 1032:
		return 0, s.settleTx(ctx, paymentID, "cancelled", "", &code)
	default:
		return 0, s.settleTx(ctx, paymentID, "failed", "", &code)
	}
}

// settleAtDeadline settles a top-up whose deadline passed without a confirmed outcome, without asking Daraja again. A
// status query that said paid, with Safaricom's callback carrying the receipt, still credits (the same evidence as
// before the deadline); anything else is unconfirmed, with why, and waits for a late callback, the player's receipt or
// an operator. Nothing is credited, and nothing is declared unpaid, on an outage.
func (s *Service) settleAtDeadline(ctx context.Context, p store.GetPaymentRow, cb daraja.STKCallback, called bool) (time.Duration, error) {
	last := deref(p.LastVerifyResult)
	if last == resultPaid && called && cb.Paid() {
		return s.credit(ctx, p.ID, true)
	}
	reason := reasonNotVerified
	switch {
	case last == resultPaid:
		reason = "paid_without_callback"
	case called:
		reason = reasonCallbackUnverified
	case last == resultPending:
		reason = "still_pending_at_expiry"
	case last == string(daraja.CatRejected):
		reason = "query_rejected"
	case last != "" && last != resultBudgetSpent:
		reason = reasonProviderUnavailable
	}
	return 0, s.expire(ctx, p.ID, "unconfirmed", reason)
}

// expire settles a payment at its deadline (idempotently: a settled payment is left alone).
func (s *Service) expire(ctx context.Context, paymentID, status, reason string) error {
	if err := s.settleTx(ctx, paymentID, status, reason, nil); err != nil {
		return err
	}
	s.count(MetricExpiry, "outcome", status, "reason", reason)
	return nil
}

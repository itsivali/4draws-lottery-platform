// Package payments takes money in through M-Pesa. A top-up is an STK Push to the number the account claims: the
// request path only records the intent and enqueues a job; the job sends the prompt; Daraja's callback is stored and
// triggers verification; verification confirms the outcome with Daraja's status query and only then credits the
// confirmed amount in full (the operator pays the deposit excise), and records that the player proved the phone (ADR 0005). No network call
// ever runs inside a database transaction, and outside the sandbox nothing is credited on a callback alone.
//
// The lifecycle, its states and who may move a payment between them are in docs/architecture/payments-state-machine.md (ADR 0054).
package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/aml"
	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
)

// Errors.
var (
	ErrInvalidAmount = errors.New("payments: invalid amount")
	ErrUnavailable   = errors.New("payments: top-ups are unavailable")
	ErrNotFound      = errors.New("payments: not found")
)

// CooldownError refuses a top-up asked for too soon after the last one (Config.TopUpCooldown).
type CooldownError struct {
	Wait time.Duration // until another top-up may be asked for
}

func (e *CooldownError) Error() string { return "payments: top-up cooldown, wait " + e.Wait.String() }

// Bounds and timings. DefaultMinTopUpKES applies unless Config.MinTopUpKES sets another (TOP_UP_MIN_KES: KES 1 while
// the owner tests with real money).
const (
	DefaultMinTopUpKES int64 = 10
	DefaultVerifyAfter       = 2 * time.Minute  // safety-net verification when no callback has arrived
	DefaultExpiry            = 15 * time.Minute // after this a payment without a usable outcome is settled as unconfirmed/failed
	exciseCode               = "deposit_excise"
	// The operator pays the deposit excise: the player is credited the whole deposit and is taxed only on winnings
	// (owner decision, 2026-10-26, ADR 0016; it replaces deducting it from the deposit, 2026-10-22).
	deductExcise = false
)

// Player-facing states. The internal status set is richer (see the payments_status_check constraint).
const (
	StatusPending  = "pending"
	StatusCredited = "credited"
	StatusFailed   = "failed"
	// StatusUnconfirmed: the payment is no longer being settled automatically but may have been paid (the status
	// query said so, or nothing answered before expiry); an operator credits it from the statement, so the player
	// must not be told to keep waiting on M-Pesa, nor that nothing was taken.
	StatusUnconfirmed = "unconfirmed"
)

// TopUp is what the player sees of a payment.
type TopUp struct {
	ID                 string
	Status             string
	AmountRequestedKES int64
	AmountConfirmedKES *int64
	CreatedAt          time.Time
	// Claim is the receipt the player gave for a top-up that settled uncredited, and what became of it (nil: none).
	Claim *Claim
	// Reason says, for a top-up that failed or settled uncredited, why, in a word the apps explain (PublicReason).
	Reason string
	// Stage is where the top-up is, finer than Status: requested (the prompt is being sent), prompt_sent (waiting for
	// the customer), confirming (M-Pesa answered; it is being confirmed), then credited, failed, cancelled,
	// unconfirmed or reversed.
	Stage string
	// ExpiresAt is when a pending top-up stops being settled automatically (zero once settled).
	ExpiresAt time.Time
	// NextCheckIn is when the apps should ask about a pending top-up again (zero once settled): the server's pace,
	// so polling never outruns what can change.
	NextCheckIn time.Duration
}

// Settled reports whether the top-up has a final state (the apps stop polling).
func (t TopUp) Settled() bool { return t.Status != StatusPending }

// NeedsAttention reports whether the outcome is unknown and is being checked: the player may have paid, so the apps
// do not invite another top-up until it is resolved.
func (t TopUp) NeedsAttention() bool { return t.Status == StatusUnconfirmed }

func stage(status string) string {
	switch status {
	case "initiated":
		return "requested"
	case "stk_sent":
		return "prompt_sent"
	case "callback_received", "verified":
		return "confirming"
	case "expired":
		return "failed"
	}
	return status
}

// view is what the player sees of a payment row.
func (s *Service) view(id, status string, requested int64, confirmed *int64, created time.Time, claim *Claim, failureReason *string, code *int32, now time.Time) TopUp {
	t := TopUp{ID: id, Status: publicStatus(status), AmountRequestedKES: requested, AmountConfirmedKES: confirmed, CreatedAt: created,
		Claim: claim, Reason: PublicReason(status, failureReason, code), Stage: stage(status)}
	if t.Status == StatusPending {
		t.ExpiresAt = created.Add(s.cfg.Expiry)
		t.NextCheckIn = nextCheckIn(now.Sub(created), s.cfg.Expiry)
	}
	return t
}

// nextCheckIn paces the apps: often while the customer is answering the prompt, then less often while M-Pesa is
// being asked, then once more around the deadline.
func nextCheckIn(age, expiry time.Duration) time.Duration {
	switch {
	case age < 30*time.Second:
		return 3 * time.Second
	case age < 2*time.Minute:
		return 5 * time.Second
	case age < expiry:
		return 15 * time.Second
	}
	return 10 * time.Second // past the deadline: it settles at the next check
}

// Reasons a top-up did not credit, as the player is told them. Nothing here names an internal check.
const (
	ReasonCancelled         = "cancelled"          // the player cancelled the prompt (1032)
	ReasonNoAnswer          = "no_answer"          // the prompt timed out on the phone, or never reached it (1037)
	ReasonWrongPIN          = "wrong_pin"          // 2001
	ReasonInsufficientFunds = "insufficient_funds" // 1
	ReasonDeclined          = "declined"           // M-Pesa declined it for another reason
	ReasonMpesaRefused      = "mpesa_refused"      // Safaricom refused to send the prompt
	ReasonMpesaBusy         = "mpesa_busy"         // Safaricom was too busy to send it; nothing was sent
	ReasonMpesaUnreachable  = "mpesa_unreachable"  // Safaricom did not answer whether it sent it
	ReasonNoReply           = "no_reply"           // the prompt went out but M-Pesa never said what happened
	ReasonNotAllowed        = "not_allowed"        // the account could not top up when the prompt was due
	ReasonUnconfirmed       = "unconfirmed"        // M-Pesa's answer could not be confirmed
	ReasonMpesaUnavailable  = "mpesa_unavailable"  // M-Pesa could not be asked what happened (an outage): not a failure
)

// PublicReason is why a top-up did not credit, from its status, the reason the platform recorded and M-Pesa's result
// code; "" for one that credited or is still being settled.
func PublicReason(status string, failureReason *string, resultCode *int32) string {
	reason := ""
	if failureReason != nil {
		reason = *failureReason
	}
	switch status {
	case "credited", "reversed", "initiated", "stk_sent", "callback_received", "verified":
		return ""
	case "cancelled":
		return ReasonCancelled
	}
	if resultCode != nil {
		switch *resultCode {
		case 1032:
			return ReasonCancelled
		case 1037:
			return ReasonNoAnswer
		case 2001:
			return ReasonWrongPIN
		case 1:
			return ReasonInsufficientFunds
		case 0:
		default:
			return ReasonDeclined
		}
	}
	switch reason {
	case "push_rejected":
		return ReasonMpesaRefused
	case "push_throttled", reasonPushNotSent:
		return ReasonMpesaBusy
	case "push_outcome_unknown":
		return ReasonMpesaUnreachable
	case "still_pending_at_expiry", reasonNoCallback:
		return ReasonNoReply
	case reasonProviderUnavailable:
		return ReasonMpesaUnavailable
	case "operations_stopped", "account_ineligible", "account_under_review", "player_restricted", "number_changed":
		return ReasonNotAllowed
	}
	if status == "unconfirmed" {
		return ReasonUnconfirmed
	}
	return ReasonDeclined
}

func claimFields(receipt, status, note *string) *Claim {
	if receipt == nil || status == nil {
		return nil
	}
	c := &Claim{Receipt: *receipt, Status: *status}
	if note != nil {
		c.Note = *note
	}
	return c
}

func publicStatus(s string) string {
	switch s {
	case "credited":
		return StatusCredited
	case "reversed":
		return StatusReversed
	case "failed", "cancelled", "expired":
		return StatusFailed
	case "unconfirmed":
		return StatusUnconfirmed
	default: // initiated, stk_sent, callback_received, verified: still being settled
		return StatusPending
	}
}

func final(s string) bool {
	switch s {
	case "credited", "failed", "cancelled", "expired", "unconfirmed", "reversed":
		return true
	}
	return false
}

// Daraja is the part of the M-Pesa client the service uses.
type Daraja interface {
	STKPush(ctx context.Context, r daraja.STKPushRequest) (daraja.STKPushResult, error)
	STKQuery(ctx context.Context, checkoutRequestID string) (daraja.STKStatus, error)
}

// Enqueuer schedules jobs inside the caller's transaction, so a payment and its job commit together.
type Enqueuer interface {
	EnqueuePush(ctx context.Context, tx pgx.Tx, paymentID string) error
	// EnqueueVerify schedules verification. Jobs with the same payment and source collapse into one, so repeated
	// callbacks or sweeps do not pile up, while a callback is never held back behind a waiting safety-net job.
	EnqueueVerify(ctx context.Context, tx pgx.Tx, paymentID string, source VerifySource) error
	// EnqueueC2B schedules the verification of a paybill confirmation, collapsing duplicates the same way.
	EnqueueC2B(ctx context.Context, tx pgx.Tx, confirmationID string, source VerifySource) error
	// EnqueueClaimCheck asks M-Pesa about the receipt a player claimed for an uncredited top-up (CheckClaim).
	EnqueueClaimCheck(ctx context.Context, tx pgx.Tx, paymentID string) error
}

// VerifySource says what asked for a verification.
type VerifySource string

// Verification sources.
const (
	AfterPush     VerifySource = "push"
	AfterCallback VerifySource = "callback"
	FromSweep     VerifySource = "sweep"
	// AfterStatus is a paybill Transaction Status answer: its own source, so settlement never waits behind the
	// confirmation's job while that one is snoozed waiting for the answer.
	AfterStatus VerifySource = "status"
)

// Identity is what payments needs from the identity module.
type Identity interface {
	AssertCanTopUp(ctx context.Context, tx pgx.Tx, userID string) (string, error)
	// CanTopUp is AssertCanTopUp without holding the account row, for decisions in read-only transactions.
	CanTopUp(ctx context.Context, tx pgx.Tx, userID string) (string, error)
	ProvedPhoneOwner(ctx context.Context, tx pgx.Tx, msisdn string) (string, error)
	MarkPhoneVerified(ctx context.Context, tx pgx.Tx, userID, confirmedMSISDN string) error
}

// RG is what payments needs from responsible gaming.
type RG interface {
	AssertNotRestricted(ctx context.Context, tx pgx.Tx, userID string) error
	AssertDepositAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, deposited func(since time.Time) (int64, error)) error
}

// Wallet applies postings and handles reversals and player debt.
type Wallet interface {
	Apply(ctx context.Context, tx pgx.Tx, p ledger.Posting) (int64, error)
	RecoverDebt(ctx context.Context, tx pgx.Tx, user, paymentID string) (int64, error)
	Debt(ctx context.Context, tx pgx.Tx, user string) (int64, error)
	ReverseDeposit(ctx context.Context, tx pgx.Tx, paymentID, user string, gross, exciseDeducted int64) (ledger.Posting, int64, error)
}

// Ledger returns the tax rule version in force and posts journals that touch no wallet (suspense).
type Ledger interface {
	ActiveRule(ctx context.Context, tx pgx.Tx, code string, on time.Time) (ledger.TaxRule, error)
	Post(ctx context.Context, tx pgx.Tx, j ledger.Journal) (string, error)
}

// DefaultThrottleWaits are the pauses before asking Daraja again to send a prompt it refused with HTTP 429.
var DefaultThrottleWaits = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}

// Config tunes the service; zero values take the defaults.
type Config struct {
	VerifyAfter time.Duration
	Expiry      time.Duration
	MinTopUpKES int64 // 0: DefaultMinTopUpKES
	// TopUpCooldown is the least time between two M-Pesa prompts for one player (owner, 2026-10-30: the app says how
	// long, so prompts are not asked for faster than Daraja answers and get throttled). Zero turns it off.
	TopUpCooldown time.Duration
	// ThrottleWaits are the pauses between push attempts Daraja throttled; nil takes DefaultThrottleWaits.
	ThrottleWaits []time.Duration
	// SandboxSettle settles top-ups from Safaricom's callback without the status query, which the Daraja sandbox
	// throttles (429). Only real outcomes count (owner, 2026-10-30: the sandbox carries real M-Pesa payments, which
	// Safaricom reverses later): a paid callback credits with Safaricom's receipt and proves the number, a cancelled
	// prompt (1032) is cancelled and any other code (1037 timeout, wrong PIN...) fails, as in production. Without a
	// callback the status query decides, as without this setting. Nothing is ever credited without Safaricom's
	// receipt. The configuration refuses it with production Daraja.
	SandboxSettle bool
	// ShortCode is the business the prompts pay into; a receipt the player claims must have been paid to it (or to
	// the paybill) before it credits a top-up.
	ShortCode string
	// QueryRetryBase and QueryRetryMax bound the backoff between status queries; MaxQueries is the most a payment gets
	// (zero values: DefaultQueryRetryBase, DefaultQueryRetryMax, DefaultMaxQueries). The deadline outranks them all.
	QueryRetryBase time.Duration
	QueryRetryMax  time.Duration
	MaxQueries     int
	// Jitter spreads a backoff wait (nil: uniformly over its upper half). Tests make it the identity.
	Jitter func(time.Duration) time.Duration
}

// Service runs top-ups.
type Service struct {
	pool     *pgxpool.Pool
	clk      clock.Clock
	daraja   Daraja // nil: Daraja is not configured and top-ups are refused
	enq      Enqueuer
	ids      Identity
	rg       RG
	wallet   Wallet
	rules    Ledger
	audit    *audit.Writer
	cfg      Config
	c2b      *c2bSetup        // nil: paybill payments are not configured
	gate     *compliance.Gate // the operating mode (ADR 0027); nil allows everything (tests)
	holds    Holds            // transaction monitoring's holds (ADR 0033); nil holds nothing
	metrics  Metrics          // nil: nothing is measured
	onCredit CreditHook       // nil: nothing follows a credit
}

// CreditHook runs in the transaction that credits an M-Pesa prompt's top-up: what the player paid for comes with the
// money (ADR 0057). Neither method may fail for a business reason (the credit stands); an error aborts the credit,
// which is retried.
type CreditHook interface {
	// Crediting runs before the wallet is touched, so the hook can take its own locks in the order its other users
	// take them (a ticket purchase locks the player, then the wallet): the two never wait on each other in a cycle.
	Crediting(ctx context.Context, tx pgx.Tx, userID, paymentID string) error
	// Credited runs after the deposit is posted.
	Credited(ctx context.Context, tx pgx.Tx, userID, paymentID string, now time.Time) error
}

// WithCreditHook makes every credited STK top-up run h in its transaction.
func (s *Service) WithCreditHook(h CreditHook) *Service {
	s.onCredit = h
	return s
}

// Attach runs in the transaction that records a new top-up, with its id: what the top-up is for is kept with it, or
// neither is. It does not run when the idempotency key answers with an earlier top-up.
type Attach func(ctx context.Context, tx pgx.Tx, paymentID string, now time.Time) error

// Holds reports whether an open monitoring case holds a player's money (ADR 0033), in the caller's transaction.
type Holds interface {
	OnHold(ctx context.Context, tx pgx.Tx, userID string) (bool, error)
}

// WithHolds makes top-ups, their prompts and paybill validations refuse a player whose money a monitoring case holds.
func (s *Service) WithHolds(h Holds) *Service {
	s.holds = h
	return s
}

func (s *Service) onHold(ctx context.Context, tx pgx.Tx, userID string) (bool, error) {
	if s.holds == nil {
		return false, nil
	}
	return s.holds.OnHold(ctx, tx, userID)
}

// WithGate makes new top-ups, their prompts and paybill validations ask the operating mode (ADR 0027). Money that has
// already moved (callbacks, verification, confirmations, reconciliation) is never refused by it.
func (s *Service) WithGate(g *compliance.Gate) *Service {
	s.gate = g
	return s
}

// NewService returns a Service. A nil d (an untyped nil, not a nil *daraja.Client) disables top-ups.
func NewService(pool *pgxpool.Pool, clk clock.Clock, d Daraja, enq Enqueuer, ids Identity, r RG, w Wallet, rules Ledger, a *audit.Writer, cfg Config) *Service {
	if cfg.VerifyAfter <= 0 {
		cfg.VerifyAfter = DefaultVerifyAfter
	}
	if cfg.Expiry <= 0 {
		cfg.Expiry = DefaultExpiry
	}
	if cfg.MinTopUpKES <= 0 {
		cfg.MinTopUpKES = DefaultMinTopUpKES
	}
	if cfg.ThrottleWaits == nil {
		cfg.ThrottleWaits = DefaultThrottleWaits
	}
	if cfg.QueryRetryBase <= 0 {
		cfg.QueryRetryBase = DefaultQueryRetryBase
	}
	if cfg.QueryRetryMax < cfg.QueryRetryBase {
		cfg.QueryRetryMax = max(DefaultQueryRetryMax, cfg.QueryRetryBase)
	}
	if cfg.MaxQueries <= 0 {
		cfg.MaxQueries = DefaultMaxQueries
	}
	if cfg.Jitter == nil {
		cfg.Jitter = fullJitter
	}
	return &Service{pool: pool, clk: clk, daraja: d, enq: enq, ids: ids, rg: r, wallet: w, rules: rules, audit: a, cfg: cfg}
}

// MinTopUpKES is the smallest top-up accepted, by STK Push or paybill.
func (s *Service) MinTopUpKES() int64 { return s.cfg.MinTopUpKES }

// StartTopUp records a top-up and enqueues its STK push. key is the client's idempotency key: the same key returns
// the same payment. The prompt always goes to the account's claimed number.
func (s *Service) StartTopUp(ctx context.Context, userID string, amount int64, key string) (TopUp, error) {
	return s.StartTopUpWith(ctx, userID, amount, key, nil)
}

// StartTopUpWith is StartTopUp that runs attach (if not nil) in the new top-up's transaction.
func (s *Service) StartTopUpWith(ctx context.Context, userID string, amount int64, key string, attach Attach) (TopUp, error) {
	if amount < s.cfg.MinTopUpKES || amount > daraja.MaxSTKAmountKES {
		return TopUp{}, ErrInvalidAmount
	}
	if s.daraja == nil {
		return TopUp{}, ErrUnavailable
	}
	var id string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// one top-up decision at a time per player, so limits see every request in flight
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('payments.topup'), hashtext($1))", userID); err != nil {
			return err
		}
		existing, err := q.GetPaymentByKey(ctx, store.GetPaymentByKeyParams{UserID: userID, IdempotencyKey: key})
		if err == nil {
			id = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.gate.Assert(ctx, tx, compliance.OpTopUp); err != nil {
			return err
		}
		msisdn, err := s.ids.AssertCanTopUp(ctx, tx, userID)
		if err != nil {
			return err
		}
		if held, err := s.onHold(ctx, tx, userID); err != nil {
			return err
		} else if held {
			return aml.ErrUnderReview
		}
		if err := s.rg.AssertNotRestricted(ctx, tx, userID); err != nil {
			return err
		}
		// the player's play-time limit (ADR 0064): a top-up the player starts is play; paybill money that arrives is not
		if sr, ok := s.rg.(interface {
			AssertWithinSession(ctx context.Context, tx pgx.Tx, userID string) error
		}); ok {
			if err := sr.AssertWithinSession(ctx, tx, userID); err != nil {
				return err
			}
		}
		if wait, err := s.topUpWait(ctx, q, userID, now); err != nil {
			return err
		} else if wait > 0 {
			return &CooldownError{Wait: wait}
		}
		if _, err := s.rules.ActiveRule(ctx, tx, exciseCode, now); errors.Is(err, ledger.ErrNoTaxRule) {
			return ErrUnavailable
		} else if err != nil {
			return err
		}
		if err := s.rg.AssertDepositAllowed(ctx, tx, userID, amount, func(since time.Time) (int64, error) {
			return q.DepositedSince(ctx, store.DepositedSinceParams{UserID: userID, CreatedAt: since})
		}); err != nil {
			return err
		}
		if id, err = q.InsertTopUp(ctx, store.InsertTopUpParams{UserID: userID, AmountKes: amount, Msisdn: &msisdn, IdempotencyKey: key, At: now}); err != nil {
			return err
		}
		if attach != nil {
			if err := attach(ctx, tx, id, now); err != nil {
				return err
			}
		}
		if err := s.enq.EnqueuePush(ctx, tx, id); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "payment.topup.started",
			EntityType: "payment", EntityID: id, Details: map[string]any{"amount_kes": amount}})
	})
	if err != nil {
		return TopUp{}, err
	}
	return s.Get(ctx, userID, id)
}

// WithTopUpCooldown sets Config.TopUpCooldown and returns s.
func (s *Service) WithTopUpCooldown(d time.Duration) *Service {
	s.cfg.TopUpCooldown = d
	return s
}

// TopUpCooldown is the least time between two M-Pesa prompts for one player (zero: no cooldown).
func (s *Service) TopUpCooldown() time.Duration { return s.cfg.TopUpCooldown }

// TopUpWait is how long the player must wait before asking for another M-Pesa prompt (zero: now).
func (s *Service) TopUpWait(ctx context.Context, userID string) (time.Duration, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return 0, err
	}
	return s.topUpWait(ctx, store.New(s.pool), userID, now)
}

func (s *Service) topUpWait(ctx context.Context, q *store.Queries, userID string, now time.Time) (time.Duration, error) {
	if s.cfg.TopUpCooldown <= 0 {
		return 0, nil
	}
	last, err := q.LastTopUpAt(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	return max(0, last.Add(s.cfg.TopUpCooldown).Sub(now)), nil
}

// Get returns one of the player's payments. Another player's payment is ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, id string) (TopUp, error) {
	p, err := store.New(s.pool).GetPaymentDetail(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") || (err == nil && p.UserID != userID) {
		return TopUp{}, ErrNotFound
	}
	if err != nil {
		return TopUp{}, err
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return TopUp{}, err
	}
	return s.view(p.ID, p.Status, p.AmountRequestedKes, p.AmountConfirmedKes, p.CreatedAt, claimFields(p.ClaimedReceipt, p.ClaimStatus, p.ClaimNote), p.FailureReason, p.ResultCode, now), nil
}

// GetByKey returns the player's top-up started with the idempotency key, or ErrNotFound.
func (s *Service) GetByKey(ctx context.Context, userID, key string) (TopUp, error) {
	id, err := store.New(s.pool).GetPaymentByKey(ctx, store.GetPaymentByKeyParams{UserID: userID, IdempotencyKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return TopUp{}, ErrNotFound
	} else if err != nil {
		return TopUp{}, err
	}
	return s.Get(ctx, userID, id)
}

// List returns the player's top-ups, newest first: the latest, or those before the top-up before (a page cursor from
// an earlier page; one that is not the player's, or malformed, gives an empty page).
func (s *Service) List(ctx context.Context, userID string, limit int, before string) ([]TopUp, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	var rows []store.ListPaymentsRow
	if before == "" {
		rows, err = store.New(s.pool).ListPayments(ctx, store.ListPaymentsParams{UserID: userID, Lim: int32(limit)}) //nolint:gosec // callers pass small limits
	} else {
		var older []store.ListPaymentsBeforeRow
		older, err = store.New(s.pool).ListPaymentsBefore(ctx, store.ListPaymentsBeforeParams{UserID: userID, Before: before, Lim: int32(limit)}) //nolint:gosec // as above
		for _, p := range older {
			rows = append(rows, store.ListPaymentsRow(p))
		}
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "22P02" {
			return []TopUp{}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	out := make([]TopUp, 0, len(rows))
	for _, p := range rows {
		out = append(out, s.view(p.ID, p.Status, p.AmountRequestedKes, p.AmountConfirmedKes, p.CreatedAt, claimFields(p.ClaimedReceipt, p.ClaimStatus, p.ClaimNote), p.FailureReason, p.ResultCode, now))
	}
	return out, nil
}

// RecentWindow is how far back Recent looks for payments that already settled.
const RecentWindow = 15 * time.Minute

// Recent returns the player's payments that are still being settled or changed within RecentWindow, newest first.
// A live stream starts from it, so a top-up that settled between its request and the stream's start is not missed.
func (s *Service) Recent(ctx context.Context, userID string) ([]TopUp, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).RecentPayments(ctx, store.RecentPaymentsParams{UserID: userID, Since: now.Add(-RecentWindow)})
	if err != nil {
		return nil, err
	}
	out := make([]TopUp, 0, len(rows))
	for _, p := range rows {
		out = append(out, s.view(p.ID, p.Status, p.AmountRequestedKes, p.AmountConfirmedKes, p.CreatedAt, claimFields(p.ClaimedReceipt, p.ClaimStatus, p.ClaimNote), p.FailureReason, p.ResultCode, now))
	}
	return out, nil
}

// Push sends the STK prompt for a recorded top-up, once. Before calling Daraja it claims the top-up's one push attempt
// (push_attempted_at), so a retried job, a second worker or a restart never sends a second prompt.
//
// A push that never left (held back by the shared limiter or an open circuit, a connection that failed, credentials
// refused) or that Daraja throttled (HTTP 429, its spike arrest, refused at the gateway before any prompt is sent) is
// asked again after each of ThrottleWaits while the customer waits; then it fails, nothing having been sent. A push
// Daraja refused fails. A push whose outcome is unknown (a timeout, a 5xx, an unreadable answer) is never retried: it
// may have reached the customer, and a second prompt could take a second payment. It is unconfirmed, not failed: the
// money may have been taken, and a late callback, the player's receipt or the statement resolves it.
func (s *Service) Push(ctx context.Context, paymentID string) error {
	if s.daraja == nil {
		return ErrUnavailable
	}
	p, err := store.New(s.pool).GetPayment(ctx, paymentID)
	if err != nil {
		return err
	}
	if p.Status != "initiated" || p.Msisdn == nil || p.PushAttemptedAt != nil {
		return nil
	}
	// operations stopped (ADR 0027) or the player may no longer top up (ADR 0030) since the top-up was recorded: no
	// prompt goes out and the top-up fails
	if stopped, err := s.refuseBeforePush(ctx, p.UserID, paymentID); err != nil || stopped {
		return err
	}
	if claimed, err := s.claimPush(ctx, paymentID); err != nil || !claimed {
		if err == nil {
			s.count(MetricDuplicatePrevented, "kind", "push")
		}
		return err
	}
	// 4draws on the prompt (owner, 2026-10-29, #87). Tested 2026-10-30 (#107): sandbox prompts time out (1037) with
	// the old TOPUP / Wallet top-up text too, so the text is not why they fail.
	req := daraja.STKPushRequest{MSISDN: *p.Msisdn, AmountKES: p.AmountRequestedKes, AccountRef: "4draws", Description: "4draws"}
	started := time.Now() //nolint:forbidigo // a latency measurement, not business time
	res, pushErr := s.daraja.STKPush(ctx, req)
	for _, wait := range s.cfg.ThrottleWaits {
		if !errors.Is(pushErr, daraja.ErrThrottled) && !errors.Is(pushErr, daraja.ErrNotSent) {
			break
		}
		wait = max(wait, min(daraja.RetryAfterOf(pushErr), maxPushWait))
		slog.WarnContext(ctx, "stk push not sent; asking again", "operation", "stk_push", "payment_id", paymentID,
			"error_category", daraja.CategoryOf(pushErr), "retry_delay", wait.String())
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			// shutting down between attempts: the last one was not sent, and the claimed attempt is settled so,
			// in a context that outlives the cancelled one
			return s.settlePush(context.WithoutCancel(ctx), p.UserID, paymentID, res, pushErr, started)
		case <-t.C:
		}
		res, pushErr = s.daraja.STKPush(ctx, req)
	}
	return s.settlePush(ctx, p.UserID, paymentID, res, pushErr, started)
}

// maxPushWait bounds how long a Retry-After may hold a push while the customer waits with the phone in hand.
const maxPushWait = 15 * time.Second

func (s *Service) claimPush(ctx context.Context, paymentID string) (bool, error) {
	var claimed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := store.New(tx).ClaimPush(ctx, store.ClaimPushParams{At: now, ID: paymentID})
		claimed = n == 1
		return err
	})
	return claimed, err
}

// pushReason is what a failed push means for the top-up: the status it settles in and why.
func pushReason(err error) (status, reason, outcome string) {
	switch {
	case errors.Is(err, daraja.ErrRejected) || errors.Is(err, daraja.ErrInvalidRequest):
		return "failed", "push_rejected", "rejected"
	case errors.Is(err, daraja.ErrThrottled): // refused before sending: no prompt went out
		return "failed", "push_throttled", "throttled"
	case errors.Is(err, daraja.ErrNotSent):
		return "failed", reasonPushNotSent, "not_sent"
	}
	return "unconfirmed", "push_outcome_unknown", "outcome_unknown"
}

func (s *Service) settlePush(ctx context.Context, userID, paymentID string, res daraja.STKPushResult, pushErr error, started time.Time) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		q := store.New(tx)
		if pushErr != nil {
			status, reason, _ := pushReason(pushErr)
			slog.WarnContext(ctx, "stk push failed; the top-up settles", "operation", "stk_push", "payment_id", paymentID,
				"payment_state", status, "reason", reason, "error_category", daraja.CategoryOf(pushErr), "err", pushErr)
			return s.settle(ctx, tx, userID, paymentID, status, reason, nil, now)
		}
		if _, err := q.MarkSTKSent(ctx, store.MarkSTKSentParams{MerchantRequestID: &res.MerchantRequestID, CheckoutRequestID: &res.CheckoutRequestID, At: now, ID: paymentID}); err != nil {
			return err
		}
		// the trace that Safaricom accepted the prompt: with no callback after it, the prompt never reached the phone
		slog.InfoContext(ctx, "stk push sent", "operation", "stk_push", "payment_id", paymentID, "checkout", res.CheckoutRequestID)
		return s.enq.EnqueueVerify(ctx, tx, paymentID, AfterPush)
	})
	outcome := "accepted"
	if pushErr != nil {
		_, _, outcome = pushReason(pushErr)
	}
	s.count(MetricPush, "outcome", outcome)
	s.observe(MetricPushDuration, time.Since(started), "outcome", outcome)
	return err
}

// HandleCallback stores a Daraja STK callback and enqueues its verification. It moves no money. A callback for an
// unknown checkout is kept as an orphan. A malformed body returns daraja.ErrBadCallback.
func (s *Service) HandleCallback(ctx context.Context, raw []byte) error {
	cb, err := daraja.ParseSTKCallback(raw)
	if err != nil {
		s.count(MetricCallbackInvalid, "reason", "malformed")
		return err
	}
	// the one trace that M-Pesa answered at all (the amount and receipt stay in the stored callback)
	slog.InfoContext(ctx, "stk callback received", "checkout", cb.CheckoutRequestID, "result_code", cb.ResultCode)
	result := callbackResult(cb)
	match := "pending"
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := q.LockPaymentByCheckout(ctx, &cb.CheckoutRequestID)
		if errors.Is(err, pgx.ErrNoRows) {
			match = "orphan"
			slog.WarnContext(ctx, "stk callback for no payment of ours; kept as an orphan", "checkout", cb.CheckoutRequestID)
			return q.InsertOrphanCallback(ctx, store.InsertOrphanCallbackParams{CheckoutRequestID: cb.CheckoutRequestID, RawPayload: raw})
		}
		if err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if final(p.Status) {
			// a paid callback for a top-up that settled uncredited (the sandbox calls back late, or never; a verify
			// job gave up): M-Pesa is asked to confirm its receipt before anything is credited (ADR 0028)
			match = "settled"
			late, err := s.lateCallback(ctx, tx, settledTopUp{ID: p.ID, UserID: p.UserID, Status: p.Status, Msisdn: p.Msisdn, AmountRequested: p.AmountRequestedKes}, cb, raw, now)
			if late == "" {
				late = "ignored"
			}
			s.count(MetricLateCallback, "outcome", late)
			return err
		}
		if p.RawCallback != nil {
			// Safaricom repeats callbacks; the first is kept and its verification is already scheduled (ADR 0028). One
			// that says something else is not used, and is recorded for an operator.
			match = "duplicate"
			s.count(MetricDuplicatePrevented, "kind", "callback")
			if first, err := daraja.ParseSTKCallback(p.RawCallback); err != nil || first != cb {
				match = "conflicting"
				slog.WarnContext(ctx, "a second, different stk callback; the first is kept", "payment", p.ID)
				return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.System, Action: "payment.topup.callback_ignored", EntityType: "payment",
					EntityID: p.ID, Details: map[string]any{"result_code": cb.ResultCode, "amount_kes": cb.AmountKES, "receipt": cb.Receipt}})
			}
			return nil
		}
		if err := q.RecordCallback(ctx, store.RecordCallbackParams{RawCallback: raw, At: now, ID: p.ID}); err != nil {
			return err
		}
		if d, err := q.GetPaymentDetail(ctx, p.ID); err == nil && d.StkSentAt != nil {
			s.observe(MetricCallbackLatency, now.Sub(*d.StkSentAt), "result", result)
		}
		// in the same transaction: a callback is never stored without the job that settles it
		return s.enq.EnqueueVerify(ctx, tx, p.ID, AfterCallback)
	})
	if err == nil {
		s.count(MetricCallback, "result", result, "match", match)
	}
	return err
}

// callbackResult is a callback's outcome in a word, for metrics.
func callbackResult(cb daraja.STKCallback) string {
	switch {
	case cb.Paid():
		return "paid"
	case cb.ResultCode == 1032:
		return "cancelled"
	}
	return "failed"
}

// callbackProblem says why a paid callback cannot be credited as it stands: a prompt asks for an exact amount, so a
// callback naming another amount, or a receipt that is not an M-Pesa receipt, did not come from that payment.
func callbackProblem(cb daraja.STKCallback, requested int64) string {
	switch {
	case !receiptRE.MatchString(cb.Receipt):
		return "receipt_invalid"
	case cb.AmountKES != requested:
		return "amount_mismatch"
	}
	return ""
}

// credit runs after the status query said the customer paid. The amount and receipt come from the first stored
// callback, which must name the amount the prompt asked for; without one there is nothing safe to credit yet.
func (s *Service) credit(ctx context.Context, paymentID string, expired bool) (time.Duration, error) {
	var retry time.Duration
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := q.LockPayment(ctx, paymentID)
		if err != nil {
			return err
		}
		if final(p.Status) {
			return nil
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		raw := p.RawCallback
		if raw == nil && p.CheckoutRequestID != nil {
			// Daraja may call back before the push job has recorded the checkout id; that callback was kept as an orphan.
			raw, err = q.OrphanCallback(ctx, *p.CheckoutRequestID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		var cb daraja.STKCallback
		if raw != nil {
			cb, err = daraja.ParseSTKCallback(raw)
		}
		if raw == nil || err != nil || !cb.Paid() {
			if !expired {
				retry = s.cfg.VerifyAfter
				return nil
			}
			return s.settle(ctx, tx, p.UserID, paymentID, "unconfirmed", "paid_without_callback", nil, now)
		}
		if reason := callbackProblem(cb, p.AmountRequestedKes); reason != "" {
			// M-Pesa says the prompt was paid, but the callback does not describe it: an operator looks (ADR 0028)
			slog.WarnContext(ctx, "the stk callback does not match the top-up; left for an operator", "payment_id", paymentID, "reason", reason)
			s.count(MetricCallbackInvalid, "reason", reason)
			return s.settle(ctx, tx, p.UserID, paymentID, "unconfirmed", reason, nil, now)
		}
		used, err := q.ReceiptUsedElsewhere(ctx, store.ReceiptUsedElsewhereParams{MpesaReceipt: &cb.Receipt, ID: paymentID})
		if err != nil {
			return err
		}
		if used {
			s.count(MetricDuplicatePrevented, "kind", "receipt")
			return s.settle(ctx, tx, p.UserID, paymentID, "unconfirmed", "receipt_reused", nil, now)
		}
		return s.creditPayment(ctx, tx, creditInput{paymentID: paymentID, user: p.UserID, target: *p.Msisdn, amount: cb.AmountKES,
			receipt: cb.Receipt, payer: cb.MSISDN, now: now, actor: audit.Event{ActorType: audit.System}})
	})
	if err != nil {
		s.count(MetricSettlementFailure, "stage", "credit")
	}
	return retry, err
}

type creditInput struct {
	paymentID, user, target string
	amount                  int64
	receipt, payer          string
	now                     time.Time
	actor                   audit.Event // who credits: the system after a status query, or an operator from a statement
	// channel is "c2b" for a paybill payment, which proves no phone (anyone can pay into any account number);
	// otherwise an STK top-up, whose approved prompt proves the target.
	channel string
	// source says where the receipt came from when not the callback of a pending top-up: late_callback,
	// receipt_claim, statement, operator, recheck; note is the operator's; was is the status the top-up had.
	source, note, was string
}

// creditPayment posts a confirmed top-up: the deposit and the excise the operator owes on it, recovery of any debt the player owes, the payment
// marked credited, the phone proof (STK only) and the audit record, all in the caller's transaction.
func (s *Service) creditPayment(ctx context.Context, tx pgx.Tx, in creditInput) error {
	q := store.New(tx)
	if in.channel != "c2b" && s.onCredit != nil {
		if err := s.onCredit.Crediting(ctx, tx, in.user, in.paymentID); err != nil {
			return err
		}
	}
	rule, err := s.rules.ActiveRule(ctx, tx, exciseCode, in.now)
	if err != nil {
		return fmt.Errorf("payments: excise rule: %w", err)
	}
	posting, err := ledger.Deposit(in.paymentID, in.user, in.amount, rule, deductExcise)
	if err != nil {
		return err
	}
	if _, err := s.wallet.Apply(ctx, tx, posting); err != nil {
		return err
	}
	recovered, err := s.wallet.RecoverDebt(ctx, tx, in.user, in.paymentID)
	if err != nil {
		return err
	}
	if err := q.MarkCredited(ctx, store.MarkCreditedParams{AmountKes: &in.amount, Receipt: &in.receipt, At: in.now, ID: in.paymentID}); err != nil {
		return err
	}
	source := in.source
	if source == "" {
		source = "verification"
	}
	s.count(MetricSettled, "status", "credited", "source", source)
	if p, err := q.GetPayment(ctx, in.paymentID); err == nil {
		s.observe(MetricSettleLatency, in.now.Sub(p.CreatedAt), "status", "credited")
	}
	ev := in.actor
	ev.Action, ev.EntityType, ev.EntityID = "payment.topup.credited", "payment", in.paymentID
	ev.Details = map[string]any{"amount_kes": in.amount, "receipt": in.receipt, "debt_recovered_kes": recovered}
	if in.source != "" {
		ev.Details["source"] = in.source
	}
	if in.note != "" {
		ev.Details["note"] = in.note
	}
	if in.was != "" {
		ev.Details["was"] = in.was
	}
	if in.channel == "c2b" {
		ev.Action = "payment.c2b.credited"
	} else {
		ev.Details["phone_proof"] = s.provePhone(ctx, tx, in.user, in.target, in.payer)
	}
	if err := s.audit.Record(ctx, tx, ev); err != nil {
		return err
	}
	if in.channel != "c2b" && s.onCredit != nil {
		return s.onCredit.Credited(ctx, tx, in.user, in.paymentID, in.now)
	}
	return nil
}

// provePhone records that the player controls the push target: the prompt reached that phone and was approved with
// its M-Pesa PIN. A payer number that Daraja reports and that differs from the target is suspicious, so the phone is
// then not marked proved. Failures here never undo the credit: the money was paid. It runs in a savepoint so a refused
// verification (another account already proved the number) does not abort the transaction.
func (s *Service) provePhone(ctx context.Context, tx pgx.Tx, userID, target, reported string) string {
	if reported != "" && reported != target {
		return "payer_mismatch"
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return "error"
	}
	if err := s.ids.MarkPhoneVerified(ctx, sp, userID, target); err != nil {
		_ = sp.Rollback(ctx)
		switch {
		case errors.Is(err, identity.ErrPhoneTaken):
			return "taken_by_another_account"
		case errors.Is(err, identity.ErrPhoneMismatch):
			return "number_changed"
		}
		return "error"
	}
	if err := sp.Commit(ctx); err != nil {
		return "error"
	}
	return "proved"
}

func (s *Service) settleTx(ctx context.Context, paymentID, status, reason string, code *int32) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := store.New(tx).LockPayment(ctx, paymentID)
		if err != nil {
			return err
		}
		if final(p.Status) {
			return nil
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		return s.settle(ctx, tx, p.UserID, paymentID, status, reason, code, now)
	})
}

func (s *Service) settle(ctx context.Context, tx pgx.Tx, userID, paymentID, status, reason string, code *int32, now time.Time) error {
	var r *string
	if reason != "" {
		r = &reason
	}
	if err := store.New(tx).SetPaymentOutcome(ctx, store.SetPaymentOutcomeParams{Status: status, FailureReason: r, ResultCode: code, At: now, ID: paymentID}); err != nil {
		return err
	}
	s.count(MetricSettled, "status", status)
	return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.System, Action: "payment.topup." + status, EntityType: "payment", EntityID: paymentID,
		Details: map[string]any{"user_id": userID, "reason": reason}})
}

// refuseBeforePush fails a recorded top-up whose prompt has not gone out when it may no longer go out (pushRefusal),
// and reports whether it did.
func (s *Service) refuseBeforePush(ctx context.Context, userID, paymentID string) (bool, error) {
	stopped := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		reason, err := s.pushRefusal(ctx, tx, userID, paymentID)
		if err != nil || reason == "" {
			return err
		}
		p, err := store.New(tx).LockPayment(ctx, paymentID)
		if err != nil || p.Status != "initiated" {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		stopped = true
		slog.WarnContext(ctx, "the top-up's prompt is not sent", "payment", paymentID, "reason", reason)
		return s.settle(ctx, tx, userID, paymentID, "failed", reason, nil, now)
	})
	return stopped, err
}

// pushRefusal decides again, just before the prompt goes out, what StartTopUp decided when the top-up was recorded
// (ADR 0030): operations may have stopped, the account been suspended or closed (or, with real money, its ID not be
// verified), the player have excluded themself or taken a time-out, or another number been proved. It returns why the
// prompt must not be sent, or "".
func (s *Service) pushRefusal(ctx context.Context, tx pgx.Tx, userID, paymentID string) (string, error) {
	if err := s.gate.Assert(ctx, tx, compliance.OpPush); errors.Is(err, compliance.ErrOperationsStopped) {
		return "operations_stopped", nil
	} else if err != nil {
		return "", err
	}
	msisdn, err := s.ids.AssertCanTopUp(ctx, tx, userID)
	switch {
	case errors.Is(err, identity.ErrAccountSuspended), errors.Is(err, identity.ErrKYCRequired):
		return "account_ineligible", nil
	case err != nil:
		return "", err
	}
	if held, err := s.onHold(ctx, tx, userID); err != nil {
		return "", err
	} else if held {
		return "account_under_review", nil
	}
	if err := s.rg.AssertNotRestricted(ctx, tx, userID); err != nil {
		if r := (*rg.RestrictedError)(nil); errors.As(err, &r) {
			return "player_restricted", nil
		}
		return "", err
	}
	p, err := store.New(tx).GetPayment(ctx, paymentID)
	if err != nil {
		return "", err
	}
	if p.Msisdn != nil && *p.Msisdn != msisdn {
		return "number_changed", nil
	}
	return "", nil
}

// claimRetry is how long a receipt claim waits for M-Pesa's answer before the sweep asks again.
const claimRetry = 10 * time.Minute

// Sweep enqueues verification for payments that have been pending longer than the verify delay, and for paybill
// confirmations whose verification has stalled, in case a job or a callback was lost.
func (s *Service) Sweep(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		q := store.New(tx)
		ids, err := q.StalePending(ctx, now.Add(-s.cfg.VerifyAfter))
		if err != nil {
			return err
		}
		if s.c2b != nil {
			// receipts players claimed that M-Pesa has not answered about: ask again
			claims, err := q.ClaimsToCheck(ctx, now.Add(-claimRetry))
			if err != nil {
				return err
			}
			for _, id := range claims {
				if err := s.enq.EnqueueClaimCheck(ctx, tx, id); err != nil {
					return err
				}
			}
		}
		for _, id := range ids {
			if err := s.enq.EnqueueVerify(ctx, tx, id, FromSweep); err != nil {
				return err
			}
		}
		if s.c2b == nil {
			return nil
		}
		before := now.Add(-s.c2b.cfg.StatusWait)
		stale, err := q.StaleC2B(ctx, &before)
		if err != nil {
			return err
		}
		for _, id := range stale {
			if err := s.enq.EnqueueC2B(ctx, tx, id, FromSweep); err != nil {
				return err
			}
		}
		return nil
	})
}

// Unsettled counts the player's top-ups still being settled, in the caller's transaction.
func (s *Service) Unsettled(ctx context.Context, tx pgx.Tx, userID string) (int, error) {
	n, err := store.New(tx).UnsettledPayments(ctx, userID)
	return int(n), err
}

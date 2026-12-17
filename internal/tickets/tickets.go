package tickets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets/store"
)

// Errors.
var (
	ErrIdempotencyKey    = errors.New("tickets: an idempotency key is required")
	ErrQuantity          = errors.New("tickets: quantity out of range")
	ErrDailyCap          = errors.New("tickets: the daily ticket limit is reached")
	ErrInDebt            = errors.New("tickets: the player owes money from a reversed deposit")
	ErrInsufficientFunds = errors.New("tickets: balance below the price of the tickets")
	ErrNoConfig          = errors.New("tickets: no ticket configuration in force")
	ErrDrawClosed        = errors.New("tickets: a draw of this period is already closed; try again in a few minutes")
	// ErrNotFourPhysical: the numbering policy is four_distinct and a draw a ticket would enter now is not physical (ADR 0062).
	ErrNotFourPhysical = fmt.Errorf("tickets: not on sale: %w", draws.ErrNotFourPhysical)
	ErrKeyReused       = errors.New("tickets: this idempotency key was used for a different purchase")
	ErrNotFound        = errors.New("tickets: no such ticket")
	ErrNotRefundable   = errors.New("tickets: only a paid ticket whose four draws are all still open can be refunded")
	ErrReason          = errors.New("tickets: a reason of 1 to 500 characters is required")
	ErrOperator        = errors.New("tickets: the operator is required")
	ErrNumberSpace     = errors.New("tickets: could not draw an unused ticket number")
)

// Identity is what tickets need from identity.
type Identity interface {
	AssertCanPlay(ctx context.Context, tx pgx.Tx, userID string) error
}

// RG is what tickets need from responsible gambling.
type RG interface {
	AssertNotRestricted(ctx context.Context, tx pgx.Tx, userID string) error
}

// SpendLimits enforces a player's own spending and loss limits on a purchase (nil: none configured).
type SpendLimits interface {
	AssertCanSpend(ctx context.Context, tx pgx.Tx, userID string, amountKES int64) error
}

// SpendRules is the responsible-gambling module's spending- and loss-limit checks (rg.Service): it is told what the
// player has spent, or lost, since a window start, which only this module (with the prizes the draws module reports)
// knows.
type SpendRules interface {
	AssertSpendAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, spent func(since time.Time) (int64, error)) error
	AssertLossAllowed(ctx context.Context, tx pgx.Tx, userID string, amount int64, lost func(since time.Time) (int64, error)) error
}

// Winnings reports what a player has won in prizes since an instant, in the caller's transaction (draws.WonSince).
type Winnings func(ctx context.Context, tx pgx.Tx, userID string, since time.Time) (int64, error)

// SpendLimitsFrom enforces the player's own limits on purchases in the purchase's transaction: spending limits count
// what they spent on tickets (net of refunds) in each window, loss limits that less the prizes won in it (ADR 0045,
// 0046).
func SpendLimitsFrom(r SpendRules, won Winnings) SpendLimits { return rgSpend{r, won} }

type rgSpend struct {
	rules SpendRules
	won   Winnings
}

// SessionRules is the play-time limit check (rg.Service.AssertWithinSession, ADR 0064), when the rules have one.
type SessionRules interface {
	AssertWithinSession(ctx context.Context, tx pgx.Tx, userID string) error
}

func (g rgSpend) AssertCanSpend(ctx context.Context, tx pgx.Tx, userID string, amountKES int64) error {
	if sr, ok := g.rules.(SessionRules); ok {
		if err := sr.AssertWithinSession(ctx, tx, userID); err != nil {
			return err
		}
	}
	spent := func(since time.Time) (int64, error) {
		return store.New(tx).SpentSince(ctx, store.SpentSinceParams{UserID: userID, Since: since})
	}
	if err := g.rules.AssertSpendAllowed(ctx, tx, userID, amountKES, spent); err != nil {
		return err
	}
	return g.rules.AssertLossAllowed(ctx, tx, userID, amountKES, func(since time.Time) (int64, error) {
		paid, err := spent(since)
		if err != nil {
			return 0, err
		}
		won, err := g.won(ctx, tx, userID, since)
		if err != nil {
			return 0, err
		}
		return max(paid-won, 0), nil // a player ahead has lost nothing, and winnings do not raise the limit
	})
}

// Wallet debits purchases and reports player debt.
type Wallet interface {
	Apply(ctx context.Context, tx pgx.Tx, p ledger.Posting) (int64, error)
	Balance(ctx context.Context, tx pgx.Tx, user string) (int64, error)
	Debt(ctx context.Context, tx pgx.Tx, user string) (int64, error)
}

// Ledger posts journals that touch no wallet.
type Ledger interface {
	Post(ctx context.Context, tx pgx.Tx, j ledger.Journal) (string, error)
}

// Service sells, shows and refunds tickets.
type Service struct {
	pool       *pgxpool.Pool
	clk        clock.Clock
	ids        Identity
	rg         RG
	spend      SpendLimits
	wallet     Wallet
	ledger     Ledger
	audit      *audit.Writer
	gate       *compliance.Gate                // the operating mode (ADR 0027); nil allows everything (tests)
	lowBalance error                           // the wallet's insufficient-funds error
	numbers    func(time.Time) (string, error) // draws ticket numbers: NewNumberAt, replaced only by tests to force collisions
}

// NewService returns a Service. lowBalance is the wallet's error for a balance below the debit.
func NewService(pool *pgxpool.Pool, clk clock.Clock, ids Identity, r RG, w Wallet, l Ledger, aw *audit.Writer, lowBalance error) *Service {
	return &Service{pool: pool, clk: clk, ids: ids, rg: r, wallet: w, ledger: l, audit: aw, lowBalance: lowBalance, numbers: NewNumberAt}
}

// WithGate makes purchases ask the operating mode (ADR 0027).
func (s *Service) WithGate(g *compliance.Gate) *Service { s.gate = g; return s }

// WithSpendLimits makes purchases respect the player's spending limits.
func (s *Service) WithSpendLimits(l SpendLimits) *Service { s.spend = l; return s }

// Participation is a ticket's place in one of its four draws.
type Participation struct {
	DrawType    string `json:"draw_type"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	DrawID      string `json:"draw_id,omitempty"`
	DrawStatus  string `json:"draw_status"`
	EntryNo     int    `json:"entry_no,omitempty"`
	// EntryRef is the draw-entry number as printed on the slip (zero-padded): a physical draw's from payment, a drand
	// draw's from its freeze. Not the ticket number.
	EntryRef        string `json:"entry_ref,omitempty"`
	SelectionMethod string `json:"selection_method"` // drand, or physical (ADR 0060)
	// FellBack: a physical draw whose ceremony could not go ahead, drawn by the server instead (ADR 0061)
	FellBack  bool  `json:"fell_back,omitempty"`
	Won       bool  `json:"won"`
	PrizeRank int   `json:"prize_rank,omitempty"`
	PrizeKES  int64 `json:"prize_kes,omitempty"`
}

// JackpotContributions is what one ticket gave each of the four jackpots, from the ticket configuration it was sold
// under (never the one in force now, so an old ticket keeps its figures after the split changes). It is the only part of
// the split a player sees: the operator's and charity's shares stay in the back office.
type JackpotContributions struct {
	DailyKES     int64 `json:"daily_kes"`
	WeeklyKES    int64 `json:"weekly_kes"`
	MonthlyKES   int64 `json:"monthly_kes"`
	QuarterlyKES int64 `json:"quarterly_kes"`
}

// EntryCounts is how many entries a set of tickets holds in each kind of draw, counted from their participation
// records (one ticket: one in each, four in all).
type EntryCounts struct {
	Daily     int `json:"daily"`
	Weekly    int `json:"weekly"`
	Monthly   int `json:"monthly"`
	Quarterly int `json:"quarterly"`
	Total     int `json:"total"`
}

// CountEntries counts the participations of the given tickets by draw type.
func CountEntries(ts []Ticket) EntryCounts {
	var c EntryCounts
	for _, t := range ts {
		for _, p := range t.Draws {
			switch p.DrawType {
			case "daily":
				c.Daily++
			case "weekly":
				c.Weekly++
			case "monthly":
				c.Monthly++
			case "quarterly":
				c.Quarterly++
			default:
				continue
			}
			c.Total++
		}
	}
	return c
}

// Ticket is one numbered ticket.
type Ticket struct {
	ID            string `json:"id"`
	Number        string `json:"ticket_number"`
	UserID        string `json:"-"`
	configID      string
	PurchaseID    string          `json:"purchase_id"`
	PriceKES      int64           `json:"price_kes"`
	Status        string          `json:"status"`
	PurchasedAt   time.Time       `json:"purchased_at"`
	PurchaseDate  string          `json:"purchase_date"`
	ConfigVersion int             `json:"config_version"`
	RefundedAt    *time.Time      `json:"refunded_at,omitempty"`
	RefundReason  string          `json:"refund_reason,omitempty"`
	Draws         []Participation `json:"draws"`
	// FourDifferent: the stored participations hold four raffle numbers, one per draw, all different (ADR 0062). The
	// apps claim four different numbers only when it is true.
	FourDifferent bool `json:"four_different"`
	// NumberedAtPurchase: the ticket was sold under the four_distinct policy: all four numbers were given at payment.
	NumberedAtPurchase bool `json:"numbered_at_purchase"`
	// JackpotContributions is what this ticket gave the four jackpots, under its own configuration version.
	JackpotContributions JackpotContributions `json:"jackpot_contributions"`
}

// Purchase is one purchase of one or more tickets.
type Purchase struct {
	ID          string    `json:"id"`
	Quantity    int       `json:"quantity"`
	UnitPrice   int64     `json:"unit_price_kes"`
	TotalKES    int64     `json:"total_kes"`
	PurchasedAt time.Time `json:"purchased_at"`
	Tickets     []Ticket  `json:"tickets"`
	// Entries is how many entries the purchase's tickets hold in each draw, from their participation records.
	Entries    EntryCounts `json:"entries"`
	BalanceKES int64       `json:"balance_kes"`
	Replayed   bool        `json:"replayed"` // the key was used before: nothing new was charged
}

// Config is a ticket configuration version.
type Config struct {
	ID             string    `json:"id"`
	Version        int       `json:"version"`
	PriceKES       int64     `json:"price_kes"`
	DailyKES       int64     `json:"daily_kes"`
	WeeklyKES      int64     `json:"weekly_kes"`
	MonthlyKES     int64     `json:"monthly_kes"`
	QuarterlyKES   int64     `json:"quarterly_kes"`
	OperatorKES    int64     `json:"operator_kes"`
	CharityKES     int64     `json:"charity_kes"` // set aside for charity (ADR 0058)
	MaxPerPurchase int       `json:"max_per_purchase"`
	MaxPerDay      int       `json:"max_per_day"`
	EffectiveFrom  time.Time `json:"effective_from"`
	Reason         string    `json:"reason"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

func toConfig(c store.TicketsTicketConfig) Config {
	return Config{ID: c.ID, Version: int(c.Version), PriceKES: c.PriceKes, DailyKES: c.DailyKes, WeeklyKES: c.WeeklyKes,
		MonthlyKES: c.MonthlyKes, QuarterlyKES: c.QuarterlyKes, OperatorKES: c.OperatorKes, CharityKES: c.CharityKes, MaxPerPurchase: int(c.MaxPerPurchase),
		MaxPerDay: int(c.MaxPerDay), EffectiveFrom: c.EffectiveFrom, Reason: c.Reason, CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt}
}

// Split is the configuration's allocation of the price.
func (c Config) Split() ledger.Split {
	return ledger.Split{Daily: c.DailyKES, Weekly: c.WeeklyKES, Monthly: c.MonthlyKES, Quarterly: c.QuarterlyKES, Operator: c.OperatorKES, Charity: c.CharityKES}
}

// PoolKES is what one ticket adds to a draw type's jackpot (0 for an unknown type).
func (c Config) PoolKES(drawType string) int64 {
	switch drawType {
	case "daily":
		return c.DailyKES
	case "weekly":
		return c.WeeklyKES
	case "monthly":
		return c.MonthlyKES
	case "quarterly":
		return c.QuarterlyKES
	}
	return 0
}

// MaxNumberAttempts is how many numbers a ticket may draw before giving up. Each hour has 2^35 (about 34 billion)
// numbers, so even with ten thousand tickets in one hour a collision is a one-in-three-million event, and eight in a
// row are impossible in practice (ADR 0059).
const MaxNumberAttempts = 8

// Buy sells quantity tickets to the player in one transaction. The same key returns the same tickets.
func (s *Service) Buy(ctx context.Context, userID string, quantity int, key string) (Purchase, error) {
	if key == "" || len(key) > 200 {
		return Purchase{}, ErrIdempotencyKey
	}
	if quantity < 1 || quantity > 100 {
		return Purchase{}, ErrQuantity
	}
	var out Purchase
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		out, err = s.buyTx(ctx, tx, userID, quantity, key, nil)
		return err
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "purchases_user_key" {
		return s.Buy(ctx, userID, quantity, key) // cannot happen under the player lock; answer with the purchase that won
	}
	if err != nil {
		return Purchase{}, err
	}
	return out, nil
}

// lockPlayer serialises a player's purchases (the daily cap and the key) for the rest of tx.
func lockPlayer(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('tickets.player'), hashtext($1))", userID)
	return err
}

// eligible checks everything but the balance that a purchase of quantity tickets needs now, under the player lock,
// and returns the configuration in force. byMpesa is an order paid by an M-Pesa prompt (ADR 0057): an unproved phone
// number passes, because the approved prompt proves it before the tickets are bought.
func (s *Service) eligible(ctx context.Context, tx pgx.Tx, userID string, quantity int, now time.Time, byMpesa bool) (Config, error) {
	q := store.New(tx)
	if err := s.gate.Assert(ctx, tx, compliance.OpBuyTickets); err != nil {
		return Config{}, err
	}
	if err := s.ids.AssertCanPlay(ctx, tx, userID); err != nil && (!byMpesa || !errors.Is(err, identity.ErrPhoneNotVerified)) {
		return Config{}, err
	}
	if err := s.rg.AssertNotRestricted(ctx, tx, userID); err != nil {
		return Config{}, err
	}
	if debt, err := s.wallet.Debt(ctx, tx, userID); err != nil {
		return Config{}, err
	} else if debt > 0 {
		return Config{}, ErrInDebt
	}
	cfgRow, err := q.ConfigAt(ctx, now)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, ErrNoConfig
	} else if err != nil {
		return Config{}, err
	}
	cfg := toConfig(cfgRow)
	if quantity > cfg.MaxPerPurchase {
		return Config{}, ErrQuantity
	}
	bought, err := q.TicketsBoughtOn(ctx, store.TicketsBoughtOnParams{UserID: userID, PurchaseDate: draws.NairobiDate(now)})
	if err != nil {
		return Config{}, err
	}
	if int(bought)+quantity > cfg.MaxPerDay {
		return Config{}, ErrDailyCap
	}
	if s.spend != nil {
		if err := s.spend.AssertCanSpend(ctx, tx, userID, cfg.PriceKES*int64(quantity)); err != nil {
			return Config{}, err
		}
	}
	if byMpesa {
		// refused before the prompt asks for money (the purchase, on payment, checks again under its locks)
		live, err := s.live(ctx, tx)
		if err != nil {
			return Config{}, err
		}
		if err := draws.AssertFourPhysical(ctx, tx, now, live); errors.Is(err, draws.ErrNotFourPhysical) {
			return Config{}, ErrNotFourPhysical
		} else if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

// live reports whether real money moves (compliance mode live): the numbering policy is then always four_distinct.
func (s *Service) live(ctx context.Context, tx pgx.Tx) (bool, error) {
	if s.gate == nil {
		return false, nil
	}
	st, err := s.gate.Status(ctx, tx)
	return st.Mode == compliance.Live, err
}

// buyTx is Buy in the caller's transaction. via, when not nil, is added to the purchase's audit record (how it was
// paid for).
func (s *Service) buyTx(ctx context.Context, tx pgx.Tx, userID string, quantity int, key string, via map[string]any) (Purchase, error) {
	var out Purchase
	err := func() error {
		q := store.New(tx)
		if err := lockPlayer(ctx, tx, userID); err != nil {
			return err
		}
		if p, err := q.PurchaseByKey(ctx, store.PurchaseByKeyParams{UserID: userID, IdempotencyKey: key}); err == nil {
			if int(p.Quantity) != quantity {
				return ErrKeyReused
			}
			out, err = s.loadPurchase(ctx, q, p)
			if err != nil {
				return err
			}
			out.Replayed = true
			out.BalanceKES, err = s.wallet.Balance(ctx, tx, userID)
			return err
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		cfg, err := s.eligible(ctx, tx, userID, quantity, now, false)
		if err != nil {
			return err
		}
		day := draws.NairobiDate(now)
		total := cfg.PriceKES * int64(quantity)
		if bal, err := s.wallet.Balance(ctx, tx, userID); err != nil {
			return err
		} else if bal < total {
			return ErrInsufficientFunds
		}
		// the four periods of today; each draw must still be open, and stays so until this commits
		type period struct {
			typ        string
			start, end time.Time
			physical   bool // the draw is drawn from printed slips: each ticket takes its entry number now (ADR 0060)
		}
		periods := make([]period, 0, len(draws.Types))
		for _, t := range draws.Types {
			start, end, _ := draws.Period(t, day)
			if t == "daily" {
				// after an early daily draw (sandbox, ADR 0053) tickets enter the next day's daily draw
				if start, end, err = draws.DailyPeriodFrom(day, func(start time.Time) (*time.Time, time.Time, bool, error) {
					if err := draws.LockPeriod(ctx, tx, t, start, false); err != nil {
						return nil, time.Time{}, false, err
					}
					d, err := q.LiveDrawStatus(ctx, store.LiveDrawStatusParams{DrawType: t, PeriodStart: start})
					if errors.Is(err, pgx.ErrNoRows) {
						return nil, time.Time{}, false, nil
					}
					return d.FrozenAt, d.PeriodEnd, err == nil, err
				}); err != nil {
					return err
				}
			}
			if err := draws.LockPeriod(ctx, tx, t, start, false); err != nil {
				return err
			}
			if err := q.EnsureOpenDraw(ctx, store.EnsureOpenDrawParams{DrawType: t, PeriodStart: start, PeriodEnd: end, At: now}); err != nil {
				return err
			}
			d, err := q.LiveDrawStatus(ctx, store.LiveDrawStatusParams{DrawType: t, PeriodStart: start})
			if err != nil {
				return err
			}
			if d.Status != "open" {
				return ErrDrawClosed
			}
			periods = append(periods, period{t, start, end, d.SelectionMethod == draws.MethodPhysical})
		}
		// the numbering policy (ADR 0062), judged on the four draws as persisted, which this purchase's period locks keep
		// as they are until it commits (a draw's method never changes once opened)
		live, err := s.live(ctx, tx)
		if err != nil {
			return err
		}
		policy, err := draws.NumberingPolicy(ctx, tx, live)
		if err != nil {
			return err
		}
		sold := draws.PolicyFourDistinct // what the purchase records: the guarantee holds only when all four are physical
		for _, p := range periods {
			if !p.physical {
				if policy == draws.PolicyFourDistinct {
					return fmt.Errorf("%w (%s)", ErrNotFourPhysical, p.typ)
				}
				sold = draws.PolicyMixedSandbox
			}
		}
		purchaseID, err := q.InsertPurchase(ctx, store.InsertPurchaseParams{UserID: userID, IdempotencyKey: key, Quantity: int16(quantity), //nolint:gosec // at most 100
			UnitPriceKes: cfg.PriceKES, TotalKes: total, ConfigID: cfg.ID, CreatedAt: now, NumberingPolicy: sold})
		if err != nil {
			return err
		}
		// a physical draw's entry numbers, taken atomically for the whole purchase: never reused, never reassigned, and
		// the numbers on one ticket all different (PlanEntryNos). Each period's counter is locked (in the fixed order of
		// the draw types) before any is moved, so the plan is made against the numbers this purchase really gets.
		var physical []int
		var last []int32
		for i, p := range periods {
			if !p.physical {
				continue
			}
			if err := q.OpenEntryCounter(ctx, store.OpenEntryCounterParams{DrawType: p.typ, PeriodStart: p.start}); err != nil {
				return err
			}
			l, err := q.LockEntryCounter(ctx, store.LockEntryCounterParams{DrawType: p.typ, PeriodStart: p.start})
			if err != nil {
				return err
			}
			physical, last = append(physical, i), append(last, l)
		}
		plan, newLast, err := PlanEntryNos(last, quantity)
		if err != nil {
			return err
		}
		column := make(map[int]int, len(physical)) // period index → its column in plan
		for j, i := range physical {
			p := periods[i]
			got, err := q.AllocateEntryNos(ctx, store.AllocateEntryNosParams{DrawType: p.typ, PeriodStart: p.start, N: newLast[j] - last[j]})
			if err != nil {
				return err
			}
			if got != newLast[j] { // the row is locked: anything else is a bug, and the purchase rolls back
				return fmt.Errorf("tickets: %s entry counter moved to %d, planned %d", p.typ, got, newLast[j])
			}
			column[i] = j
		}
		numbers := make([]string, 0, quantity)
		for k := range quantity {
			id, number, err := s.issue(ctx, q, store.InsertRaffleTicketParams{UserID: userID, PurchaseID: purchaseID, ConfigID: cfg.ID,
				PriceKes: cfg.PriceKES, PurchaseDate: day, CreatedAt: now})
			if err != nil {
				return err
			}
			numbers = append(numbers, number)
			for i, p := range periods {
				var entryNo pgtype.Int4
				if p.physical {
					entryNo = pgtype.Int4{Int32: plan[k][column[i]], Valid: true}
				}
				if err := q.InsertTicketDraw(ctx, store.InsertTicketDrawParams{TicketID: id, DrawType: p.typ, PeriodStart: p.start, PeriodEnd: p.end,
					EntryNo: entryNo}); err != nil {
					return err
				}
			}
			posting, err := ledger.TicketPurchase(id, userID, cfg.PriceKES)
			if err != nil {
				return err
			}
			if out.BalanceKES, err = s.wallet.Apply(ctx, tx, posting); err != nil {
				if s.lowBalance != nil && errors.Is(err, s.lowBalance) {
					return ErrInsufficientFunds
				}
				return err
			}
			alloc, err := ledger.TicketAllocation(id, cfg.Split())
			if err != nil {
				return err
			}
			if _, err := s.ledger.Post(ctx, tx, alloc); err != nil {
				return err
			}
		}
		details := map[string]any{"quantity": quantity, "unit_price_kes": cfg.PriceKES, "total_kes": total,
			"config_version": cfg.Version, "ticket_numbers": numbers, "numbering_policy": sold}
		for k, v := range via {
			details[k] = v
		}
		if err := s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "ticket.purchase",
			EntityType: "ticket_purchase", EntityID: purchaseID, Details: details}); err != nil {
			return err
		}
		p, err := q.PurchaseByKey(ctx, store.PurchaseByKeyParams{UserID: userID, IdempotencyKey: key})
		if err != nil {
			return err
		}
		balance := out.BalanceKES
		if out, err = s.loadPurchase(ctx, q, p); err != nil {
			return err
		}
		out.BalanceKES = balance
		return nil
	}()
	if err != nil {
		return Purchase{}, err
	}
	return out, nil
}

// issue inserts one ticket under a fresh random number, drawing again in the (vanishingly rare) case of a collision.
func (s *Service) issue(ctx context.Context, q *store.Queries, p store.InsertRaffleTicketParams) (string, string, error) {
	for range MaxNumberAttempts {
		n, err := s.numbers(p.CreatedAt)
		if err != nil {
			return "", "", err
		}
		p.TicketNumber = n
		id, err := q.InsertRaffleTicket(ctx, p)
		if errors.Is(err, pgx.ErrNoRows) {
			slog.WarnContext(ctx, "ticket number collision; drawing another")
			continue
		}
		return id, n, err
	}
	return "", "", ErrNumberSpace
}

func (s *Service) loadPurchase(ctx context.Context, q *store.Queries, p store.TicketsPurchase) (Purchase, error) {
	out := Purchase{ID: p.ID, Quantity: int(p.Quantity), UnitPrice: p.UnitPriceKes, TotalKES: p.TotalKes, PurchasedAt: p.CreatedAt}
	ids, err := q.PurchaseTickets(ctx, p.ID)
	if err != nil {
		return Purchase{}, err
	}
	for _, id := range ids {
		t, err := s.load(ctx, q, id)
		if err != nil {
			return Purchase{}, err
		}
		out.Tickets = append(out.Tickets, t)
	}
	out.Entries = CountEntries(out.Tickets)
	return out, nil
}

func (s *Service) load(ctx context.Context, q *store.Queries, key string) (Ticket, error) {
	r, err := q.TicketRow(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	} else if err != nil {
		return Ticket{}, err
	}
	t := Ticket{ID: r.ID, Number: r.TicketNumber, UserID: r.UserID, PurchaseID: r.PurchaseID, PriceKES: r.PriceKes, Status: r.Status,
		PurchasedAt: r.CreatedAt, PurchaseDate: r.PurchaseDate.Format(time.DateOnly), ConfigVersion: int(r.ConfigVersion),
		RefundedAt: r.RefundedAt, Draws: []Participation{}, configID: r.ConfigID,
		JackpotContributions: JackpotContributions{DailyKES: r.DailyKes, WeeklyKES: r.WeeklyKes, MonthlyKES: r.MonthlyKes, QuarterlyKES: r.QuarterlyKes}}
	if r.RefundReason != nil {
		t.RefundReason = *r.RefundReason
	}
	t.NumberedAtPurchase = r.NumberingPolicy == draws.PolicyFourDistinct
	rows, err := q.TicketParticipation(ctx, r.ID)
	if err != nil {
		return Ticket{}, err
	}
	for _, p := range rows {
		part := Participation{DrawType: p.DrawType, PeriodStart: p.PeriodStart.Format(time.DateOnly),
			PeriodEnd: p.PeriodEnd.Format(time.DateOnly), DrawID: p.DrawID, DrawStatus: p.DrawStatus, EntryNo: int(p.EntryNo),
			SelectionMethod: p.SelectionMethod, FellBack: p.FellBack, Won: p.PrizeRank > 0, PrizeRank: int(p.PrizeRank), PrizeKES: p.PrizeKes}
		if p.EntryNo > 0 {
			width := int(p.NumberWidth)
			if width == 0 {
				width, _ = draws.EntryWidth(int(p.EntryNo))
			}
			part.EntryRef = draws.FormatEntryNo(int(p.EntryNo), width)
		}
		t.Draws = append(t.Draws, part)
	}
	t.FourDifferent = FourDifferent(t.Draws)
	return t, nil
}

// FourDifferent reports whether participations hold one raffle number in each of the four draw types and the four
// numbers differ: what a player may be told about a ticket, read from what is stored, never from the policy alone.
func FourDifferent(ps []Participation) bool {
	types, nos := map[string]bool{}, map[int]bool{}
	for _, p := range ps {
		if p.EntryNo < 1 || types[p.DrawType] || nos[p.EntryNo] {
			return false
		}
		types[p.DrawType], nos[p.EntryNo] = true, true
	}
	return len(types) == len(draws.Types)
}

// key normalises what identifies a ticket: its id, or its number as a person may type it.
func key(idOrNumber string) string {
	if n := NormalizeNumber(idOrNumber); n != "" {
		return n
	}
	return strings.TrimSpace(idOrNumber)
}

// SpentSince is what a player has spent on tickets since an instant, refunds excluded: a reality check's figure.
func (s *Service) SpentSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	return store.New(s.pool).SpentSince(ctx, store.SpentSinceParams{UserID: userID, Since: since})
}

// Get returns one of the player's tickets by id or number. Another player's ticket is not found.
func (s *Service) Get(ctx context.Context, userID, idOrNumber string) (Ticket, error) {
	t, err := s.load(ctx, store.New(s.pool), key(idOrNumber))
	if err != nil {
		return Ticket{}, err
	}
	if t.UserID != userID {
		return Ticket{}, ErrNotFound
	}
	return t, nil
}

// GetAny returns any ticket by id or number, with its owner (staff).
func (s *Service) GetAny(ctx context.Context, idOrNumber string) (Ticket, error) {
	return s.load(ctx, store.New(s.pool), key(idOrNumber))
}

// Page is a page of tickets; NextBefore continues it.
type Page struct {
	Tickets    []Ticket `json:"tickets"`
	NextBefore string   `json:"next_before,omitempty"`
}

func (s *Service) page(ctx context.Context, q *store.Queries, ids []string, limit int) (Page, error) {
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	p := Page{Tickets: make([]Ticket, 0, len(ids))}
	for _, id := range ids {
		t, err := s.load(ctx, q, id)
		if err != nil {
			return Page{}, err
		}
		p.Tickets = append(p.Tickets, t)
	}
	if more {
		p.NextBefore = ids[len(ids)-1]
	}
	return p, nil
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func badCursor(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "22P02"
}

// ErrBadCursor is a page cursor that is not a ticket id.
var ErrBadCursor = errors.New("tickets: bad cursor")

// List returns the player's tickets, newest first.
func (s *Service) List(ctx context.Context, userID string, limit int, before string) (Page, error) {
	q := store.New(s.pool)
	ids, err := q.ListUserTickets(ctx, store.ListUserTicketsParams{UserID: userID, Before: opt(before), MaxRows: int32(limit + 1)}) //nolint:gosec // small
	if badCursor(err) {
		return Page{}, ErrBadCursor
	} else if err != nil {
		return Page{}, err
	}
	return s.page(ctx, q, ids, limit)
}

// Search finds tickets for staff: by number prefix, by player, by status, newest first.
func (s *Service) Search(ctx context.Context, number, userID, status string, limit int, before string) (Page, error) {
	if number != "" {
		number = strings.ToUpper(strings.TrimSpace(number))
	}
	q := store.New(s.pool)
	ids, err := q.SearchTickets(ctx, store.SearchTicketsParams{Number: opt(number), UserID: opt(userID), Status: opt(status),
		Before: opt(before), MaxRows: int32(limit + 1)}) //nolint:gosec // small
	if badCursor(err) {
		return Page{}, ErrBadCursor
	} else if err != nil {
		return Page{}, err
	}
	return s.page(ctx, q, ids, limit)
}

// Refund returns a paid ticket's price to the player's wallet, taking back exactly what it gave the jackpots and the
// operator. It is allowed only while all four of its draws are still open (so no frozen entry list ever changes).
func (s *Service) Refund(ctx context.Context, ticketID, operator, reason string) (Ticket, error) {
	reason = strings.TrimSpace(reason)
	if strings.TrimSpace(operator) == "" {
		return Ticket{}, ErrOperator
	}
	if reason == "" || len([]rune(reason)) > 500 {
		return Ticket{}, ErrReason
	}
	var id string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		t, err := s.load(ctx, q, key(ticketID))
		if err != nil {
			return err
		}
		id = t.ID
		// the periods first, then the ticket: the order the freeze takes them in (its exclusive period lock, then the
		// tickets its entries reference). The other way round, a refund and a freeze deadlock (§9.3, TestRaces_).
		// A ticket's participations never change, so reading them before the locks is safe.
		for _, p := range t.Draws {
			start, _ := time.Parse(time.DateOnly, p.PeriodStart)
			if err := draws.LockPeriod(ctx, tx, p.DrawType, start, false); err != nil {
				return err
			}
			d, err := q.LiveDrawStatus(ctx, store.LiveDrawStatusParams{DrawType: p.DrawType, PeriodStart: start})
			if err != nil || d.Status != "open" {
				return ErrNotRefundable
			}
		}
		if _, err := q.LockTicket(ctx, t.ID); err != nil {
			return err
		}
		if t, err = s.load(ctx, q, t.ID); err != nil { // its status under the lock: a concurrent refund may have won
			return err
		}
		if t.Status != "paid" {
			return ErrNotRefundable
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		cfg, err := q.ConfigByID(ctx, t.configID)
		if err != nil {
			return err
		}
		posting, err := ledger.TicketRefund(t.ID, t.UserID, toConfig(cfg).Split(), reason)
		if err != nil {
			return err
		}
		if _, err := s.wallet.Apply(ctx, tx, posting); err != nil {
			return err
		}
		if err := q.SetRefunded(ctx, store.SetRefundedParams{At: &now, By: &operator, Reason: &reason, ID: t.ID}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator,
			Action: "ticket.refund", EntityType: "ticket", EntityID: t.ID,
			Details: map[string]any{"ticket_number": t.Number, "price_kes": t.PriceKES, "player": t.UserID, "reason": reason}})
	})
	if err != nil {
		return Ticket{}, err
	}
	return s.load(ctx, store.New(s.pool), id)
}

// Current returns the configuration in force now and how many tickets the player may still buy today.
func (s *Service) Current(ctx context.Context, userID string) (Config, int, error) {
	q := store.New(s.pool)
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return Config{}, 0, err
	}
	c, err := q.ConfigAt(ctx, now)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, 0, ErrNoConfig
	} else if err != nil {
		return Config{}, 0, err
	}
	cfg := toConfig(c)
	if userID == "" {
		return cfg, cfg.MaxPerDay, nil
	}
	n, err := q.TicketsBoughtOn(ctx, store.TicketsBoughtOnParams{UserID: userID, PurchaseDate: draws.NairobiDate(now)})
	if err != nil {
		return Config{}, 0, err
	}
	return cfg, max(cfg.MaxPerDay-int(n), 0), nil
}

// Configs lists every configuration version, newest first.
func (s *Service) Configs(ctx context.Context) ([]Config, error) {
	rows, err := store.New(s.pool).ListConfigs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Config, len(rows))
	for i, r := range rows {
		out[i] = toConfig(r)
	}
	return out, nil
}

// ErrConfig is an invalid configuration version.
var ErrConfig = errors.New("tickets: the split must add up to the price, every part at least 0, caps 1 to 100 per purchase and up to 1000 a day, from now on")

// NewConfig adds a configuration version that takes effect at effectiveFrom (not in the past). Issued tickets keep
// their version.
func (s *Service) NewConfig(ctx context.Context, c Config, operator, reason string) (Config, error) {
	if err := c.check(operator, reason); err != nil {
		return Config{}, err
	}
	var out Config
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		out, err = s.insertConfig(ctx, tx, now, c, operator, reason)
		return err
	})
	return out, configError(err)
}

// check validates a ticket configuration before it is written.
func (c Config) check(operator, reason string) error {
	reason = strings.TrimSpace(reason)
	if strings.TrimSpace(operator) == "" {
		return ErrOperator
	}
	if reason == "" || len([]rune(reason)) > 500 {
		return ErrReason
	}
	if c.PriceKES <= 0 || c.Split().Validate() != nil || c.Split().Total() != c.PriceKES || c.MaxPerPurchase < 1 || c.MaxPerPurchase > 100 ||
		c.MaxPerDay < c.MaxPerPurchase || c.MaxPerDay > 1000 {
		return ErrConfig
	}
	return nil
}

func (s *Service) insertConfig(ctx context.Context, tx pgx.Tx, now time.Time, c Config, operator, reason string) (Config, error) {
	reason = strings.TrimSpace(reason)
	if c.EffectiveFrom.Before(now) {
		return Config{}, ErrConfig
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('tickets.config'))"); err != nil {
		return Config{}, err
	}
	row, err := store.New(tx).InsertConfig(ctx, store.InsertConfigParams{PriceKes: c.PriceKES, DailyKes: c.DailyKES, WeeklyKes: c.WeeklyKES,
		MonthlyKes: c.MonthlyKES, QuarterlyKes: c.QuarterlyKES, OperatorKes: c.OperatorKES, CharityKes: c.CharityKES, MaxPerPurchase: int16(c.MaxPerPurchase), //nolint:gosec // checked
		MaxPerDay: int16(c.MaxPerDay), EffectiveFrom: c.EffectiveFrom, Reason: reason, CreatedBy: operator, CreatedAt: now}) //nolint:gosec // checked
	if err != nil {
		return Config{}, err
	}
	out := toConfig(row)
	raw, _ := json.Marshal(out)
	var details map[string]any
	_ = json.Unmarshal(raw, &details)
	return out, s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator,
		Action: "config.tickets", EntityType: "ticket_config", EntityID: out.ID, Details: details})
}

// configError turns a database check failure into ErrConfig with its message.
func configError(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "23514" || pe.Code == "23505") {
		return fmt.Errorf("%w (%s)", ErrConfig, pe.Message)
	}
	return err
}

// Plan is a whole split: the ticket price, what each ticket gives the four jackpots, the operator and charity, and each draw
// type's pool rule. The back office's split calculator saves one (ADR 0043).
type Plan struct {
	Config Config           `json:"config"`
	Rules  []draws.PoolRule `json:"rules"`
	// Assumptions are the calculator's own inputs (tickets a day, running costs, ...). They change nothing; they are
	// kept in the audit record so the reasoning behind a split can be read later.
	Assumptions map[string]any `json:"assumptions,omitempty"`
}

// ErrPlan is a plan without exactly one pool rule for each of the four draw types.
var ErrPlan = errors.New("tickets: a plan needs one pool rule for each of daily, weekly, monthly and quarterly")

// SavePlan writes a new ticket configuration and a new pool rule for every draw type in one transaction, all from the
// same instant: from now when the plan's start is zero, otherwise from that start, which may not be in the past.
// Either everything takes effect or nothing does. New tickets use the split at once; each draw uses the pool rule in
// force when its entries close, so draws still open follow the new rule.
func (s *Service) SavePlan(ctx context.Context, p Plan, operator, reason string) (Config, []draws.PoolRule, error) {
	if len(p.Rules) != len(draws.Types) {
		return Config{}, nil, ErrPlan
	}
	seen := map[string]bool{}
	for _, r := range p.Rules {
		if seen[r.DrawType] {
			return Config{}, nil, ErrPlan
		}
		seen[r.DrawType] = true
	}
	for _, t := range draws.Types {
		if !seen[t] {
			return Config{}, nil, ErrPlan
		}
	}
	if err := p.Config.check(operator, reason); err != nil {
		return Config{}, nil, err
	}
	var cfg Config
	rules := make([]draws.PoolRule, 0, len(p.Rules))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		from := p.Config.EffectiveFrom
		if from.IsZero() {
			from = now
		}
		c := p.Config
		c.EffectiveFrom = from
		if cfg, err = s.insertConfig(ctx, tx, now, c, operator, reason); err != nil {
			return err
		}
		for _, t := range draws.Types {
			for _, r := range p.Rules {
				if r.DrawType != t {
					continue
				}
				r.EffectiveFrom = from
				out, err := draws.InsertPoolRule(ctx, tx, now, r, operator, reason, s.audit)
				if err != nil {
					return err
				}
				rules = append(rules, out)
			}
		}
		ruleIDs := make([]string, len(rules))
		for i, r := range rules {
			ruleIDs[i] = r.ID
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "config.split",
			EntityType: "ticket_config", EntityID: cfg.ID, Details: map[string]any{"ticket_config_version": cfg.Version,
				"pool_rule_ids": ruleIDs, "effective_from": from, "reason": strings.TrimSpace(reason), "assumptions": p.Assumptions}})
	})
	if err != nil {
		return Config{}, nil, configError(err)
	}
	return cfg, rules, nil
}

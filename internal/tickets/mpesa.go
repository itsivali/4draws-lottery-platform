package tickets

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets/store"
)

// Buying tickets with M-Pesa in one step (ADR 0057). A player whose wallet is short of the price asks for tickets and
// pays the difference by an M-Pesa prompt: an order records which tickets the top-up is for. When Safaricom confirms
// the payment the deposit is credited and, in the same transaction, the tickets are bought from the wallet. If they
// cannot be bought then, the money stays in the wallet and the order says why.

// MpesaOrderWindow is how long after the order a confirmed payment still buys its tickets. A payment confirmed later
// (an operator crediting it from the statement, a callback hours late) only tops up the wallet: the player is not
// entered into draws they did not choose when they paid.
const MpesaOrderWindow = 30 * time.Minute

// ErrBalanceEnough refuses an M-Pesa order the wallet could already pay: the tickets are bought from it instead.
var ErrBalanceEnough = errors.New("tickets: the wallet already holds the price; buy from it")

// Order statuses.
const (
	OrderWaiting   = "waiting"
	OrderBought    = "bought"
	OrderNotBought = "not_bought"
)

// MpesaOrder is what an M-Pesa top-up was for, and what became of it.
type MpesaOrder struct {
	PaymentID string `json:"-"`
	Quantity  int    `json:"quantity"`
	// Status is waiting (the payment is not credited yet), bought, or not_bought (the money stayed in the wallet)
	Status string `json:"status"`
	// Reason, when not_bought, says why in a word: daily_limit, spend_limit, loss_limit, restricted, in_debt,
	// low_balance, draw_closing, not_on_sale, too_late, account or error
	Reason  string   `json:"reason,omitempty"`
	Tickets []Ticket `json:"tickets,omitempty"`
	// Entries, once bought, is how many entries the tickets hold in each draw.
	Entries *EntryCounts `json:"entries,omitempty"`
}

// MpesaQuote is what an M-Pesa order of quantity tickets asks the player to pay now: the price of the tickets less the
// wallet's balance, raised to the smallest top-up. It checks that the tickets could be bought now (limits, account,
// draws on sale), so a player is never asked to pay for tickets they would be refused. minTopUp is the payments
// service's smallest top-up.
func (s *Service) MpesaQuote(ctx context.Context, userID string, quantity int, minTopUp int64) (int64, error) {
	if quantity < 1 || quantity > 100 {
		return 0, ErrQuantity
	}
	var amount int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		amount, err = s.mpesaAmount(ctx, tx, userID, quantity, minTopUp)
		return err
	})
	return amount, err
}

func (s *Service) mpesaAmount(ctx context.Context, tx pgx.Tx, userID string, quantity int, minTopUp int64) (int64, error) {
	if err := lockPlayer(ctx, tx, userID); err != nil {
		return 0, err
	}
	now, err := s.clk.Now(ctx, tx)
	if err != nil {
		return 0, err
	}
	cfg, err := s.eligible(ctx, tx, userID, quantity, now, true)
	if err != nil {
		return 0, err
	}
	bal, err := s.wallet.Balance(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	short := cfg.PriceKES*int64(quantity) - bal
	if short <= 0 {
		return 0, ErrBalanceEnough
	}
	return max(short, minTopUp), nil
}

// AttachMpesaOrder returns what records the order of quantity tickets in a new top-up's transaction
// (payments.Attach). The purchase is checked again there, under the player lock.
func (s *Service) AttachMpesaOrder(userID string, quantity int) func(ctx context.Context, tx pgx.Tx, paymentID string, now time.Time) error {
	return func(ctx context.Context, tx pgx.Tx, paymentID string, now time.Time) error {
		if err := lockPlayer(ctx, tx, userID); err != nil {
			return err
		}
		cfg, err := s.eligible(ctx, tx, userID, quantity, now, true)
		if err != nil {
			return err
		}
		if err := store.New(tx).InsertMpesaOrder(ctx, store.InsertMpesaOrderParams{PaymentID: paymentID, UserID: userID,
			Quantity: int16(quantity), UnitPriceKes: cfg.PriceKES, CreatedAt: now}); err != nil { //nolint:gosec // at most 100
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "ticket.mpesa_order",
			EntityType: "payment", EntityID: paymentID, Details: map[string]any{"quantity": quantity, "unit_price_kes": cfg.PriceKES}})
	}
}

// Crediting takes the player's purchase lock before the credit touches the wallet, when the top-up pays for tickets
// (payments.CreditHook). A purchase from the wallet takes the same two locks in the same order (player, then wallet),
// so the credit and a purchase at the same moment wait for each other instead of deadlocking.
func (s *Service) Crediting(ctx context.Context, tx pgx.Tx, userID, paymentID string) error {
	if _, err := store.New(tx).LockWaitingMpesaOrder(ctx, paymentID); errors.Is(err, pgx.ErrNoRows) {
		return nil // a plain top-up: no purchase follows, no lock needed
	} else if err != nil {
		return err
	}
	return lockPlayer(ctx, tx, userID)
}

// Credited buys the tickets a just-credited top-up was ordered for (payments.CreditHook), in the credit's transaction.
// A purchase that cannot be made leaves the money in the wallet and settles the order not_bought: the credit stands.
func (s *Service) Credited(ctx context.Context, tx pgx.Tx, userID, paymentID string, now time.Time) error {
	q := store.New(tx)
	o, err := q.LockWaitingMpesaOrder(ctx, paymentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // a plain top-up
	} else if err != nil {
		return err
	}
	var reason string
	var purchaseID *string
	if now.Sub(o.CreatedAt) > MpesaOrderWindow {
		reason = "too_late"
	} else {
		// a savepoint: a refused purchase is undone alone, the deposit stays
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		p, err := s.buyTx(ctx, sp, userID, int(o.Quantity), "mpesa:"+paymentID, map[string]any{"paid_by": "mpesa", "payment_id": paymentID})
		if err != nil {
			if rbErr := sp.Rollback(ctx); rbErr != nil {
				return rbErr
			}
			reason = orderReason(err)
			slog.WarnContext(ctx, "an M-Pesa ticket order was not bought; the money stays in the wallet", "payment_id", paymentID,
				"reason", reason, "error", err)
		} else {
			if err := sp.Commit(ctx); err != nil {
				return err
			}
			purchaseID = &p.ID
		}
	}
	status := OrderBought
	var r *string
	if purchaseID == nil {
		status, r = OrderNotBought, &reason
	}
	if err := q.SettleMpesaOrder(ctx, store.SettleMpesaOrderParams{Status: status, Reason: r, PurchaseID: purchaseID, At: now, PaymentID: paymentID}); err != nil {
		return err
	}
	if purchaseID != nil {
		return nil // the purchase has its own audit record, naming the payment
	}
	return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.System, Action: "ticket.mpesa_order.not_bought", EntityType: "payment",
		EntityID: paymentID, Details: map[string]any{"user_id": userID, "quantity": o.Quantity, "reason": reason}})
}

// orderReason names why a paid order's tickets were not bought, in a word the apps explain.
func orderReason(err error) string {
	var re *rg.RestrictedError
	var le *rg.LimitError
	switch {
	case errors.Is(err, ErrDailyCap):
		return "daily_limit"
	case errors.As(err, &le) && le.Kind == rg.Spend:
		return "spend_limit"
	case errors.As(err, &le) && le.Kind == rg.Loss:
		return "loss_limit"
	case errors.As(err, &le) && le.Kind == rg.Session:
		return "session_limit"
	case errors.As(err, &re):
		return "restricted"
	case errors.Is(err, ErrInDebt):
		return "in_debt"
	case errors.Is(err, ErrInsufficientFunds):
		return "low_balance"
	case errors.Is(err, ErrDrawClosed):
		return "draw_closing"
	case errors.Is(err, ErrNotFourPhysical), errors.Is(err, ErrEntryNumbersExhausted):
		return "not_on_sale"
	case errors.Is(err, ErrNoConfig), errors.Is(err, compliance.ErrOperationsStopped), errors.Is(err, ErrQuantity):
		return "not_on_sale"
	case errors.Is(err, identity.ErrKYCRequired), errors.Is(err, identity.ErrPhoneNotVerified), errors.Is(err, identity.ErrAccountSuspended):
		return "account"
	}
	return "error"
}

// MpesaOrders returns the player's orders for the given top-ups, by payment id, with the tickets of those bought.
func (s *Service) MpesaOrders(ctx context.Context, userID string, paymentIDs []string) (map[string]MpesaOrder, error) {
	out := map[string]MpesaOrder{}
	if len(paymentIDs) == 0 {
		return out, nil
	}
	q := store.New(s.pool)
	rows, err := q.MpesaOrders(ctx, store.MpesaOrdersParams{UserID: userID, PaymentIds: paymentIDs})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		o := MpesaOrder{PaymentID: r.PaymentID, Quantity: int(r.Quantity), Status: r.Status}
		if r.Reason != nil {
			o.Reason = *r.Reason
		}
		if r.PurchaseID != nil {
			ids, err := q.PurchaseTickets(ctx, *r.PurchaseID)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				t, err := s.load(ctx, q, id)
				if err != nil {
					return nil, err
				}
				o.Tickets = append(o.Tickets, t)
			}
			c := CountEntries(o.Tickets)
			o.Entries = &c
		}
		out[r.PaymentID] = o
	}
	return out, nil
}

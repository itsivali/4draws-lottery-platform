package tickets

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
)

// Every way a paid order's purchase can be refused has its own word, which the apps and the back office explain; one
// wrapped by another layer keeps it.
func TestOrderReason_NamesEachRefusal(t *testing.T) {
	for err, want := range map[error]string{
		ErrDailyCap:                          "daily_limit",
		&rg.LimitError{Kind: rg.Spend}:       "spend_limit",
		&rg.LimitError{Kind: rg.Loss}:        "loss_limit",
		&rg.LimitError{Kind: rg.Session}:     "session_limit",
		&rg.RestrictedError{Kind: "timeout"}: "restricted",
		ErrInDebt:                            "in_debt",
		ErrInsufficientFunds:                 "low_balance",
		ErrDrawClosed:                        "draw_closing",
		ErrNotFourPhysical:                   "not_on_sale",
		ErrEntryNumbersExhausted:             "not_on_sale",
		ErrNoConfig:                          "not_on_sale",
		compliance.ErrOperationsStopped:      "not_on_sale",
		ErrQuantity:                          "not_on_sale",
		identity.ErrKYCRequired:              "account",
		identity.ErrPhoneNotVerified:         "account",
		identity.ErrAccountSuspended:         "account",
		errors.New("connection reset"):       "error",
	} {
		if got := orderReason(fmt.Errorf("buying: %w", err)); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}

// Quantities out of range are refused before the database is asked, and asking about no top-ups reads nothing.
func TestMpesa_RefusesBadQuantitiesAndReadsNothingForNoTopUps(t *testing.T) {
	s := &Service{} // no pool: anything that reached the database would panic
	for _, q := range []int{0, -1, 101} {
		if _, err := s.MpesaQuote(context.Background(), "u", q, 50); !errors.Is(err, ErrQuantity) {
			t.Errorf("quantity %d: %v", q, err)
		}
	}
	if got, err := s.MpesaOrders(context.Background(), "u", nil); err != nil || len(got) != 0 {
		t.Fatalf("no top-ups: %v %v", got, err)
	}
}

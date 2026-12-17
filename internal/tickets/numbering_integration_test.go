//go:build integration

package tickets

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets/store"
)

func setPolicy(t *testing.T, s *Service, policy string) {
	t.Helper()
	if _, err := s.pool.Exec(context.Background(), `INSERT INTO draws.numbering_rules (policy, reason, created_by)
		VALUES ($1, 'test', 'staff:admin')`, policy); err != nil {
		t.Fatal(err)
	}
}

// AT-13, AT-34: a purchase made under mixed_sandbox replays unchanged after the policy becomes four_distinct (its
// tickets keep the numbers and draws they were sold with), while a new purchase into the same digital draws is refused
// with no money taken; the purchase records the policy each was sold under.
func TestNumbering_FourDistinctRefusesMixedSalesAndKeepsWhatWasSold(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	first, err := svc.Buy(ctx, user, 2, "mixed") // no method rule: four drand draws, numbered at their freeze
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range first.Tickets {
		if tk.FourDifferent || tk.NumberedAtPurchase {
			t.Fatalf("a mixed ticket claims four different numbers: %+v", tk)
		}
		for _, p := range tk.Draws {
			if p.SelectionMethod != draws.MethodDrand || p.EntryNo != 0 || p.EntryRef != "" {
				t.Fatalf("a digital participation shows a number before its freeze: %+v", p)
			}
		}
	}
	var sold string
	if err := svc.pool.QueryRow(ctx, `SELECT numbering_policy FROM tickets.purchases WHERE id = $1`, first.ID).Scan(&sold); err != nil || sold != draws.PolicyMixedSandbox {
		t.Fatalf("recorded %q %v", sold, err)
	}

	setPolicy(t, svc, draws.PolicyFourDistinct)
	allPhysical(t, svc) // the rules turn physical; this period's draws were opened as drand and stay so
	again, err := svc.Buy(ctx, user, 2, "mixed")
	if err != nil || !again.Replayed || again.ID != first.ID || len(again.Tickets) != 2 || again.Tickets[0].Number != first.Tickets[0].Number {
		t.Fatalf("replay %+v %v", again, err)
	}
	before := again.BalanceKES
	if _, err := svc.Buy(ctx, user, 1, "new"); !errors.Is(err, ErrNotFourPhysical) || !strings.Contains(err.Error(), "daily") {
		t.Fatalf("new mixed purchase: %v", err)
	}
	if _, err := svc.MpesaQuote(ctx, user, 9, 10); !errors.Is(err, ErrNotFourPhysical) { // refused before any prompt
		t.Fatalf("M-Pesa quote: %v", err)
	}
	var purchases int
	var bal int64
	if err := svc.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM tickets.purchases), (SELECT count(*) FROM draws.entry_counters)`).Scan(&purchases, &bal); err != nil {
		t.Fatal(err)
	}
	if purchases != 1 || bal != 0 {
		t.Fatalf("a refused purchase left %d purchases, %d counters", purchases, bal)
	}
	if p, err := svc.Buy(ctx, user, 2, "mixed"); err != nil || p.BalanceKES != before {
		t.Fatalf("balance moved: %+v %v", p, err)
	}

	// the next quarter: every period new, every draw physical, and four different numbers
	svc.clk.(interface{ Set(time.Time) }).Set(time.Date(2030, 4, 1, 9, 0, 0, 0, time.UTC))
	p, err := svc.Buy(ctx, user, 1, "four")
	if err != nil {
		t.Fatal(err)
	}
	fourOf(t, p.Tickets[0])
	if !p.Tickets[0].FourDifferent || !p.Tickets[0].NumberedAtPurchase {
		t.Fatalf("a four_distinct ticket: %+v", p.Tickets[0])
	}
	if err := svc.pool.QueryRow(ctx, `SELECT numbering_policy FROM tickets.purchases WHERE id = $1`, p.ID).Scan(&sold); err != nil || sold != draws.PolicyFourDistinct {
		t.Fatalf("recorded %q %v", sold, err)
	}
}

// The database itself refuses a participation that breaks the numbering, whatever the code above it does: a number
// the period's counter never handed out, a number the same ticket already holds, a four_distinct ticket without one.
func TestNumbering_TheDatabaseHoldsTheGuarantee(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	allPhysical(t, svc)
	if _, err := svc.Buy(ctx, user, 1, "one"); err != nil { // counters daily=1 weekly=2 monthly=3 quarterly=4
		t.Fatal(err)
	}
	day := time.Date(2030, 1, 8, 0, 0, 0, 0, time.UTC)
	week := time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC)
	err := pgx.BeginFunc(ctx, svc.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var cfg string
		if err := tx.QueryRow(ctx, `SELECT config_id::text FROM tickets.purchases LIMIT 1`).Scan(&cfg); err != nil {
			return err
		}
		purchase, err := q.InsertPurchase(ctx, store.InsertPurchaseParams{UserID: user, IdempotencyKey: "forged", Quantity: 1, UnitPriceKes: 50,
			TotalKes: 50, ConfigID: cfg, CreatedAt: day, NumberingPolicy: draws.PolicyFourDistinct})
		if err != nil {
			return err
		}
		id, _, err := svc.issue(ctx, q, store.InsertRaffleTicketParams{UserID: user, PurchaseID: purchase, ConfigID: cfg, PriceKes: 50,
			PurchaseDate: day, CreatedAt: day.Add(9 * time.Hour)})
		if err != nil {
			return err
		}
		for _, c := range []struct {
			name, typ string
			start     time.Time
			no        pgtype.Int4
			want      string
		}{
			{"no number", "daily", day, pgtype.Int4{}, "takes its daily number at payment"},
			{"never handed out", "daily", day, pgtype.Int4{Int32: 2, Valid: true}, "was not handed out"},
			{"another ticket's", "daily", day, pgtype.Int4{Int32: 1, Valid: true}, "ticket_draws_entry_no_key"},
		} {
			if _, err := tx.Exec(ctx, "SAVEPOINT s"); err != nil {
				return err
			}
			err := q.InsertTicketDraw(ctx, store.InsertTicketDrawParams{TicketID: id, DrawType: c.typ, PeriodStart: c.start, PeriodEnd: c.start, EntryNo: c.no})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v", c.name, err)
			}
			if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT s"); err != nil {
				return err
			}
		}
		// the same number in two of the ticket's draws, both handed out by their counters
		if _, err := q.AllocateEntryNos(ctx, store.AllocateEntryNosParams{DrawType: "daily", PeriodStart: day, N: 2}); err != nil {
			return err
		}
		if _, err := q.AllocateEntryNos(ctx, store.AllocateEntryNosParams{DrawType: "weekly", PeriodStart: week, N: 2}); err != nil {
			return err
		}
		if err := q.InsertTicketDraw(ctx, store.InsertTicketDrawParams{TicketID: id, DrawType: "daily", PeriodStart: day, PeriodEnd: day,
			EntryNo: pgtype.Int4{Int32: 3, Valid: true}}); err != nil {
			return err
		}
		err = q.InsertTicketDraw(ctx, store.InsertTicketDrawParams{TicketID: id, DrawType: "weekly", PeriodStart: week, PeriodEnd: week.AddDate(0, 0, 6),
			EntryNo: pgtype.Int4{Int32: 3, Valid: true}})
		if err == nil || !strings.Contains(err.Error(), "already one of its numbers") {
			t.Errorf("same number twice on a ticket: %v", err)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatal(err)
	}
}

// AT-33: a period that has handed out its last number refuses the purchase whole: no ticket, no money, no counter moved
// (in that period or the other three), and the period's last number is still sold to a purchase that fits.
func TestNumbering_AnExhaustedPeriodRefusesThePurchaseWhole(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	allPhysical(t, svc)
	day := time.Date(2030, 1, 8, 0, 0, 0, 0, time.UTC)
	if _, err := svc.pool.Exec(ctx, `INSERT INTO draws.entry_counters (draw_type, period_start, last_no) VALUES ('daily', $1, $2)`,
		day, MaxEntryNo-1); err != nil {
		t.Fatal(err)
	}
	before := svc.counters(t)
	if _, err := svc.Buy(ctx, user, 2, "too-many"); !errors.Is(err, ErrEntryNumbersExhausted) {
		t.Fatalf("got %v", err)
	}
	var purchases, tickets int
	if err := svc.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM tickets.purchases), (SELECT count(*) FROM tickets.tickets)`).Scan(&purchases, &tickets); err != nil {
		t.Fatal(err)
	}
	if after := svc.counters(t); purchases != 0 || tickets != 0 || after != before {
		t.Fatalf("a refused purchase left %d purchases, %d tickets, counters %s → %s", purchases, tickets, before, after)
	}
	p, err := svc.Buy(ctx, user, 1, "the-last")
	if err != nil || p.BalanceKES != 450 {
		t.Fatalf("the last number: %+v %v", p, err)
	}
	if got := fourOf(t, p.Tickets[0]); got[0] != "99999999" {
		t.Fatalf("daily number %v", got)
	}
	if _, err := svc.Buy(ctx, user, 1, "after-the-last"); !errors.Is(err, ErrEntryNumbersExhausted) {
		t.Fatalf("after the last: %v", err)
	}
}

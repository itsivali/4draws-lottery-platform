//go:build integration

package tickets

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

// allPhysical makes every draw type physical from now on (the draws open on the first purchase, so they take it).
func allPhysical(t *testing.T, s *Service) {
	t.Helper()
	for _, typ := range []string{"daily", "weekly", "monthly", "quarterly"} {
		if _, err := s.pool.Exec(context.Background(), `INSERT INTO draws.method_rules (draw_type, method, reason, created_by)
			VALUES ($1, 'physical', 'presenter-led draws', 'staff:admin')`, typ); err != nil {
			t.Fatal(err)
		}
	}
}

// fourOf is a ticket's four draw-entry numbers in draw-type order, checking that each participation is the draw type
// it claims and that the four numbers differ.
func fourOf(t *testing.T, tk Ticket) [4]string {
	t.Helper()
	var out [4]string
	seen := map[int]bool{}
	for i, typ := range []string{"daily", "weekly", "monthly", "quarterly"} {
		var found bool
		for _, p := range tk.Draws {
			if p.DrawType != typ {
				continue
			}
			if found {
				t.Fatalf("ticket %s has two %s participations", tk.Number, typ)
			}
			found = true
			if p.SelectionMethod != "physical" || p.EntryNo == 0 || p.EntryRef != fmt.Sprintf("%06d", p.EntryNo) {
				t.Fatalf("ticket %s %s participation %+v", tk.Number, typ, p)
			}
			if seen[p.EntryNo] {
				t.Fatalf("ticket %s holds %d in two draws: %+v", tk.Number, p.EntryNo, tk.Draws)
			}
			seen[p.EntryNo] = true
			out[i] = p.EntryRef
		}
		if !found {
			t.Fatalf("ticket %s has no %s participation", tk.Number, typ)
		}
	}
	return out
}

func (s *Service) counters(t *testing.T) string {
	t.Helper()
	rows, err := s.pool.Query(context.Background(), `SELECT draw_type, last_no FROM draws.entry_counters
		ORDER BY array_position(ARRAY['daily','weekly','monthly','quarterly'], draw_type)`)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%s=%d ", typ, n)
	}
	return out
}

func TestFourNumbers_EveryTicketHoldsFourDifferentNumbersOneInEachDraw(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	allPhysical(t, svc)

	// a failed purchase takes no number: it fails after the counters were moved, and all of it rolls back
	taken := make([]string, MaxNumberAttempts+1)
	for i := range taken {
		taken[i] = "AAAA-AAAA-AAAA"
	}
	svc.numbers = scripted(taken...)
	if _, err := svc.Buy(ctx, user, 1, "first"); err != nil { // takes AAAA-AAAA-AAAA
		t.Fatal(err)
	}
	before := svc.counters(t)
	if _, err := svc.Buy(ctx, user, 2, "doomed"); !errors.Is(err, ErrNumberSpace) {
		t.Fatalf("got %v", err)
	}
	if after := svc.counters(t); after != before {
		t.Fatalf("a failed purchase moved the counters: %s → %s", before, after)
	}
	svc.numbers = NewNumberAt

	// the first ticket: fresh counters would have given it 1 in every draw
	first, err := svc.Buy(ctx, user, 1, "first")
	if err != nil || !first.Replayed {
		t.Fatalf("replay %+v %v", first, err)
	}
	if got := fourOf(t, first.Tickets[0]); got != [4]string{"000001", "000002", "000003", "000004"} {
		t.Fatalf("first ticket %v", got)
	}

	// three at once: each ticket its own four, in purchase order within each draw
	p, err := svc.Buy(ctx, user, 3, "three")
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]string{{"000002", "000003", "000004", "000005"}, {"000003", "000004", "000005", "000006"},
		{"000004", "000005", "000006", "000007"}}
	for i, tk := range p.Tickets {
		if got := fourOf(t, tk); got != want[i] {
			t.Fatalf("ticket %d: %v, want %v", i, got, want[i])
		}
	}
	if p.Entries != (EntryCounts{Daily: 3, Weekly: 3, Monthly: 3, Quarterly: 3, Total: 12}) {
		t.Fatalf("entries %+v", p.Entries)
	}
	// weekly 1, monthly 1–2 and quarterly 1–3 were skipped for the first ticket and stay unused
	if c := svc.counters(t); c != "daily=4 weekly=5 monthly=6 quarterly=7 " {
		t.Fatalf("counters %s", c)
	}
	var unused int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM tickets.ticket_draws WHERE (draw_type = 'weekly' AND entry_no = 1)
		OR (draw_type = 'monthly' AND entry_no IN (1, 2)) OR (draw_type = 'quarterly' AND entry_no IN (1, 2, 3))`).Scan(&unused); err != nil || unused != 0 {
		t.Fatalf("a skipped number was handed out: %d %v", unused, err)
	}

	// a retried purchase returns the very same tickets and numbers and takes none
	again, err := svc.Buy(ctx, user, 3, "three")
	if err != nil || !again.Replayed {
		t.Fatalf("%+v %v", again, err)
	}
	for i := range p.Tickets {
		if again.Tickets[i].Number != p.Tickets[i].Number || fourOf(t, again.Tickets[i]) != want[i] {
			t.Fatalf("the replay changed ticket %d", i)
		}
	}
	if c := svc.counters(t); c != "daily=4 weekly=5 monthly=6 quarterly=7 " {
		t.Fatalf("a replay moved the counters: %s", c)
	}

	// a refunded ticket keeps its numbers, unused; the next ticket never gets them
	if _, err := svc.Refund(ctx, p.Tickets[2].ID, "staff:support", "bought by mistake"); err != nil {
		t.Fatal(err)
	}
	next, err := svc.Buy(ctx, user, 1, "after-refund")
	if err != nil {
		t.Fatal(err)
	}
	if got := fourOf(t, next.Tickets[0]); got != [4]string{"000005", "000006", "000007", "000008"} {
		t.Fatalf("after the refund %v", got)
	}

	// what the ticket endpoints serve is what was stored
	one, err := svc.Get(ctx, user, next.Tickets[0].Number)
	if err != nil || fourOf(t, one) != fourOf(t, next.Tickets[0]) {
		t.Fatalf("%+v %v", one, err)
	}
}

func TestFourNumbers_ARepeatedMpesaCreditBuysOnceAndKeepsItsNumbers(t *testing.T) {
	ctx := context.Background()
	svc, user := numbersSetup(t)
	allPhysical(t, svc)
	now := time.Date(2030, 1, 8, 9, 0, 0, 0, time.UTC)
	var payment string
	if err := svc.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, amount_requested_kes, msisdn, idempotency_key, created_at, updated_at)
		VALUES ($1, 'stk', 100, '254799000001', 'mpesa-four', $2, $2) RETURNING id::text`, user, now).Scan(&payment); err != nil {
		t.Fatal(err)
	}
	in := func(f func(pgx.Tx) error) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, svc.pool, f); err != nil {
			t.Fatal(err)
		}
	}
	in(func(tx pgx.Tx) error { return svc.AttachMpesaOrder(user, 2)(ctx, tx, payment, now) })
	// the callback arrives three times; only the first buys
	for range 3 {
		in(func(tx pgx.Tx) error { return svc.Credited(ctx, tx, user, payment, now) })
	}
	var tickets, entries int
	if err := svc.pool.QueryRow(ctx, `SELECT count(DISTINCT t.id), count(d.*) FROM tickets.tickets t
		JOIN tickets.ticket_draws d ON d.ticket_id = t.id WHERE t.user_id = $1`, user).Scan(&tickets, &entries); err != nil {
		t.Fatal(err)
	}
	if tickets != 2 || entries != 8 {
		t.Fatalf("%d tickets, %d entries", tickets, entries)
	}
	if c := svc.counters(t); c != "daily=2 weekly=3 monthly=4 quarterly=5 " {
		t.Fatalf("counters %s", c)
	}
	orders, err := svc.MpesaOrders(ctx, user, []string{payment})
	o := orders[payment]
	if err != nil || o.Status != OrderBought || len(o.Tickets) != 2 {
		t.Fatalf("order %+v %v", o, err)
	}
	for _, tk := range o.Tickets {
		fourOf(t, tk)
	}
}

func TestFourNumbers_ConcurrentPurchasesNeverShareANumber(t *testing.T) {
	ctx := context.Background()
	svc, _ := numbersSetup(t)
	allPhysical(t, svc)
	const buyers = 10
	users := make([]string, buyers)
	for i := range users {
		if err := svc.pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash, msisdn_verified_at)
			VALUES ($1, 'verified', $2, 'x', now()) RETURNING id::text`, fmt.Sprintf("2547990%05d", 100+i), fmt.Sprint("c", i)).Scan(&users[i]); err != nil {
			t.Fatal(err)
		}
		p, err := ledger.Deposit(fmt.Sprintf("00000000-0000-7000-8000-%012d", 100+i), users[i], 500, ledger.TaxRule{Rate: ledger.RateFromE5(0), Rounding: ledger.HalfUp}, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, svc.pool, func(tx pgx.Tx) error { _, err := svc.wallet.Apply(ctx, tx, p); return err }); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	got := make(chan Purchase, buyers)
	errs := make(chan error, buyers)
	for i, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := svc.Buy(ctx, u, 1+i%3, "c")
			if err != nil {
				errs <- err
				return
			}
			got <- p
		}()
	}
	wg.Wait()
	close(errs)
	close(got)
	for err := range errs {
		t.Fatal(err)
	}
	perDraw := map[string]map[string]string{} // draw type → number → ticket
	var n int
	for p := range got {
		for _, tk := range p.Tickets {
			n++
			four := fourOf(t, tk)
			for i, typ := range []string{"daily", "weekly", "monthly", "quarterly"} {
				if perDraw[typ] == nil {
					perDraw[typ] = map[string]string{}
				}
				if other, dup := perDraw[typ][four[i]]; dup {
					t.Fatalf("%s %s given to %s and %s", typ, four[i], other, tk.Number)
				}
				perDraw[typ][four[i]] = tk.Number
			}
		}
	}
	for typ, m := range perDraw {
		if len(m) != n {
			t.Fatalf("%s: %d numbers for %d tickets", typ, len(m), n)
		}
	}
	// the database agrees: one number per participation, unique within each period
	var dup int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM tickets.ticket_draws GROUP BY draw_type, period_start, entry_no
		HAVING count(*) > 1) x`).Scan(&dup); err != nil || dup != 0 {
		t.Fatalf("%d duplicated numbers %v", dup, err)
	}
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM tickets.ticket_draws GROUP BY ticket_id, entry_no
		HAVING count(*) > 1) x`).Scan(&dup); err != nil || dup != 0 {
		t.Fatalf("%d tickets hold a number twice %v", dup, err)
	}
}

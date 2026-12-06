//go:build integration

package draws_test

import (
	"context"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
)

// approvedDraw runs a daily draw of three players' tickets (on a funded jackpot) through to approval.
func (e *env) approvedDraw(t *testing.T) draws.Draw {
	t.Helper()
	e.fund(t, "daily", 2_000)
	for _, n := range []int{2, 3, 1} {
		e.buy(t, e.player(t, 500), n)
	}
	e.schedule(t)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	return e.signConductApprove(t, e.draw(t, "daily", "2026-10-24", "frozen"), nairobi(2026, 10, 25, 9, 1))
}

// tamper changes rows as the database owner with triggers off, the way only an attacker with superuser could.
func (e *env) tamper(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	c, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if _, err := c.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, "SET session_replication_role = replica"); err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, sql, args...)
	_, _ = c.Exec(ctx, "SET session_replication_role = origin")
	_, _ = c.Exec(ctx, "SET ROLE app_worker")
	if err != nil {
		t.Fatal(err)
	}
}

func TestReconcile_CleanAtEveryStepOfTheLifecycle(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.reconcileOK(t) // nothing yet
	e.fund(t, "daily", 100)
	e.buy(t, e.player(t, 500), 2)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	e.reconcileOK(t) // frozen
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	for _, o := range []string{"operator:a", "operator:b"} {
		if _, err := e.svc.Sign(ctx, d.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	e.reconcileOK(t) // signed
	e.clk.Set(nairobi(2026, 10, 25, 9, 1))
	e.schedule(t)
	e.reconcileOK(t) // conducted
	for _, o := range []string{"operator:c", "operator:d"} {
		if _, err := e.svc.Approve(ctx, d.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	// approved: a 128 base gives a fund of 102 and the company 25, leaving 1; one player can win only the first prize
	// (75 of the 150 weight: 51), so the other 51 returns to the jackpot beside that 1
	r := e.reconcileOK(t)
	if r.Totals["draws_checked"] != 1 || r.Totals["entries_checked"] != 2 || r.Totals["PRIZES_PAYABLE_DAILY"] != 51 || r.Totals["PRIZE_POOL_DAILY"] != 52 {
		t.Fatalf("totals %+v", r.Totals)
	}
}

func TestReconcile_CatchesEveryKindOfTampering(t *testing.T) {
	for name, tc := range map[string]struct {
		sql  string
		want string
	}{
		"entry renumbered":   {`UPDATE draws.draw_entries SET entry_no = entry_no + 100 WHERE draw_id = $1 AND entry_no = 1`, "entry_numbering"},
		"ticket renumbered":  {`UPDATE tickets.tickets SET ticket_number = '0000-0000-0000' WHERE id = (SELECT ticket_id FROM draws.draw_entries WHERE draw_id = $1 AND entry_no = 1)`, "entry_list_hash_mismatch"},
		"prize inflated":     {`UPDATE draws.draw_results SET amount_kes = amount_kes + 1 WHERE draw_id = $1 AND prize_rank = 1`, "results_vs_certificate"},
		"fund shaved":        {`UPDATE draws.draws SET prize_fund_kes = prize_fund_kes - 1 WHERE id = $1`, "pool_figures"},
		"company changed":    {`UPDATE draws.draws SET company_share_kes = company_share_kes - 5 WHERE id = $1`, "pool_figures"},
		"award journal gone": {`DELETE FROM ledger.ledger_entries WHERE journal_id = (SELECT id FROM ledger.ledger_journals WHERE kind = 'prize_award' AND reference_id = $1)`, "journal_mismatch"},
		"certificate edited": {`UPDATE draws.draws SET certificate_json = replace(certificate_json::text, '"entries":6', '"entries":7')::json WHERE id = $1`, "certificate_hash_mismatch"},
		"seed swapped":       {`UPDATE draws.draws SET revealed_seed = repeat('0', 64) WHERE id = $1`, "certificate_vs_draw"},
		"certificate broken": {`UPDATE draws.draws SET certificate_json = '"not a certificate"'::jsonb WHERE id = $1`, "certificate_unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, nairobi(2026, 10, 24, 12, 0))
			d := e.approvedDraw(t)
			e.reconcileOK(t)
			e.tamper(t, tc.sql, d.ID)
			r, err := e.svc.Reconcile(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if r.OK || len(r.Mismatches[tc.want]) == 0 {
				t.Fatalf("want %s, got %+v", tc.want, r.Mismatches)
			}
		})
	}
}

func TestReconcile_ReservedAndOwedAccountsMatchTheDraws(t *testing.T) {
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	d := e.approvedDraw(t)
	// a journal moving money between a jackpot's accounts with no draw behind it is caught
	e.tamper(t, `INSERT INTO ledger.ledger_journals (kind, reference_type, reference_id) VALUES ('prize_award', 'draw', platform.uuid_v7())`)
	e.tamper(t, `INSERT INTO ledger.ledger_entries (journal_id, account_id, direction, amount_kes)
		SELECT j.id, a.id, x.dir, 10 FROM ledger.ledger_journals j CROSS JOIN ledger.ledger_accounts a
		JOIN (VALUES ('PRIZE_POOL_DAILY', 'D'), ('PRIZES_PAYABLE_DAILY', 'C')) AS x(code, dir) ON x.code = a.code
		WHERE j.kind = 'prize_award' AND j.reference_id <> $1`, d.ID)
	r, err := e.svc.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || len(r.Mismatches["journal_without_draw"]) == 0 || len(r.Mismatches["jackpot_balance_mismatch"]) == 0 {
		t.Fatalf("mismatches %+v", r.Mismatches)
	}
}

func TestViews_EntryListCertificateAndOwnEntries(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	d := e.approvedDraw(t)
	raw, sum, err := e.svc.CertificateOf(ctx, d.ID)
	if err != nil || sum != d.CertificateHash || !strings.Contains(string(raw), `"prize_fund_kes"`) {
		t.Fatalf("certificate %s %s %v", raw, sum, err)
	}
	list, err := e.svc.EntryList(ctx, d.ID)
	if err != nil || len(list) != 6 || list[0].TicketNumber == "" {
		t.Fatalf("entry list %+v %v", list, err)
	}
	winner := d.Results[0].UserID
	mine, err := e.svc.EntriesOf(ctx, d.ID, winner)
	if err != nil || len(mine.Prizes) != 1 || mine.Prizes[0].Rank != 1 {
		t.Fatalf("own entries %+v %v", mine, err)
	}
}

//go:build integration

package draws_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/drand"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/regulator"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// fakeBeacon answers any published round with deterministic randomness; verifying real beacons is drand's own test.
type fakeBeacon struct {
	down   atomic.Bool
	forged atomic.Bool // the relays serve only beacons that do not verify
	calls  atomic.Int32
}

func (*fakeBeacon) Chain() drand.Chain { return drand.Quicknet }

// Verify accepts exactly what Fetch serves.
func (*fakeBeacon) Verify(b drand.Beacon) error {
	var r [8]byte
	binary.BigEndian.PutUint64(r[:], b.Round)
	if sum := sha256.Sum256(r[:]); b.Signature != "00" || b.Randomness != hex.EncodeToString(sum[:]) {
		return drand.ErrInvalid
	}
	return nil
}

func (f *fakeBeacon) Fetch(_ context.Context, now time.Time, round uint64) (drand.Beacon, error) {
	f.calls.Add(1)
	if now.Before(drand.Quicknet.TimeOf(round)) {
		return drand.Beacon{}, drand.ErrNotYet
	}
	if f.down.Load() {
		return drand.Beacon{}, drand.ErrUnavailable
	}
	if f.forged.Load() { // as drand.Client does: a beacon that does not verify is never returned, whichever relay sent it
		return drand.Beacon{}, drand.ErrInvalid
	}
	var r [8]byte
	binary.BigEndian.PutUint64(r[:], round)
	sum := sha256.Sum256(r[:])
	return drand.Beacon{Round: round, Randomness: hex.EncodeToString(sum[:]), Signature: "00"}, nil
}

// allow lets every player buy (identity and responsible gambling have their own tests).
type allow struct{}

func (allow) AssertCanPlay(context.Context, pgx.Tx, string) error       { return nil }
func (allow) AssertNotRestricted(context.Context, pgx.Tx, string) error { return nil }

type env struct {
	pool     *pgxpool.Pool
	clk      *clock.Manual
	beacon   *fakeBeacon
	svc      *draws.Service
	tickets  *tickets.Service
	jackpots *jackpots.Service
	wallet   *wallet.Service
}

// nairobi is a wall-clock time in Nairobi.
func nairobi(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, clock.Nairobi).UTC()
}

func setup(t *testing.T, at time.Time) *env {
	t.Helper()
	pool := testpg.Pool(t, "app_worker")
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	kr, err := crypto.NewKeyring(1, map[byte][]byte{1: k})
	if err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	e := &env{pool: pool, clk: clock.NewManual(at), beacon: &fakeBeacon{}, wallet: wallet.NewService(ls)}
	e.svc = draws.NewService(pool, e.clk, kr, e.beacon, ls)
	e.tickets = tickets.NewService(pool, e.clk, allow{}, allow{}, e.wallet, ls, audit.NewWriter(), wallet.ErrInsufficientFunds)
	e.jackpots = jackpots.NewService(pool, e.clk, ls, audit.NewWriter())
	return e
}

var seq atomic.Int64

// player is a new verified player with balance KES in their wallet.
func (e *env) player(t *testing.T, balance int64) string {
	t.Helper()
	ctx := context.Background()
	n := seq.Add(1)
	var user string
	if err := e.pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash, msisdn_verified_at)
		VALUES ($1, 'verified', $2, 'x', now()) RETURNING id::text`, fmt.Sprintf("2547%08d", 50_000_000+n), []byte(fmt.Sprint("draw-id-", n))).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if balance > 0 {
		p, err := ledger.Deposit(fmt.Sprintf("00000000-0000-7000-8000-%012d", n), user, balance, ledger.TaxRule{Rate: ledger.RateFromE5(0), Rounding: ledger.HalfUp}, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error { _, err := e.wallet.Apply(ctx, tx, p); return err }); err != nil {
			t.Fatal(err)
		}
	}
	return user
}

// buy buys n tickets for user now.
func (e *env) buy(t *testing.T, user string, n int) []tickets.Ticket {
	t.Helper()
	p, err := e.tickets.Buy(context.Background(), user, n, fmt.Sprint("buy-", seq.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	return p.Tickets
}

// fund records manual funding of a jackpot now.
func (e *env) fund(t *testing.T, pool string, kes int64) {
	t.Helper()
	if _, err := e.jackpots.Fund(context.Background(), jackpots.FundingInput{Pool: pool, FundingType: ledger.FundingAdditional, AmountKES: kes,
		Source: "bank", FundedOn: draws.NairobiDate(e.now(t))}, jackpots.Operator{ID: "staff:jm", Name: "Jackpot Manager"},
		fmt.Sprint("fund-", seq.Add(1))); err != nil {
		t.Fatal(err)
	}
}

func (e *env) now(t *testing.T) time.Time {
	t.Helper()
	n, err := e.clk.Now(context.Background(), e.pool)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) draw(t *testing.T, typ, start, status string) draws.Draw {
	t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM draws.draws WHERE draw_type = $1 AND period_start = $2 AND status = $3
		ORDER BY created_at DESC LIMIT 1`, typ, start, status).Scan(&id); err != nil {
		t.Fatalf("no %s %s draw %s: %v", status, typ, start, err)
	}
	d, err := e.svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *env) schedule(t *testing.T) {
	t.Helper()
	if err := e.svc.Schedule(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (e *env) account(t *testing.T, code string) int64 {
	t.Helper()
	var b int64
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce(sum(CASE e.direction WHEN 'C' THEN e.amount_kes ELSE -e.amount_kes END), 0)
		FROM ledger.ledger_entries e JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = $1`, code).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// signConductApprove has two officials sign a frozen draw, waits for its round, conducts it and has two other
// officials approve it.
func (e *env) signConductApprove(t *testing.T, d draws.Draw, roundAt time.Time) draws.Draw {
	t.Helper()
	ctx := context.Background()
	for _, official := range []string{"operator:alice", "operator:bob"} {
		if _, err := e.svc.Sign(ctx, d.ID, official); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.Set(roundAt)
	e.schedule(t)
	e.draw(t, d.Type, d.PeriodStart, "conducted")
	for _, official := range []string{"operator:carol", "operator:dave"} {
		if _, err := e.svc.Approve(ctx, d.ID, official); err != nil {
			t.Fatal(err)
		}
	}
	return e.draw(t, d.Type, d.PeriodStart, "approved")
}

func (e *env) reconcileOK(t *testing.T) draws.Report {
	t.Helper()
	r, err := e.svc.Reconcile(context.Background())
	if err != nil || !r.OK {
		t.Fatalf("reconciliation %+v %v", r, err)
	}
	return r
}

func TestDraw_FullLifecycleFromTicketsToAnApprovedResult(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 10, 0)) // a Saturday
	e.fund(t, "daily", 10_000)
	e.clk.Set(nairobi(2026, 10, 24, 12, 0))
	a, b, c := e.player(t, 500), e.player(t, 500), e.player(t, 500)
	for u, n := range map[string]int{a: 3, b: 1, c: 2} {
		for _, tk := range e.buy(t, u, n) {
			if len(tk.Draws) != 4 || tk.Draws[0].DrawType != "daily" || tk.Draws[0].DrawStatus != "open" || tk.Draws[1].PeriodStart != "2026-10-19" ||
				tk.Draws[2].PeriodStart != "2026-10-01" || tk.Draws[3].PeriodEnd != "2026-12-31" {
				t.Fatalf("ticket draws %+v", tk.Draws)
			}
		}
	}
	// six tickets of KES 50: 14, 11, 8 and 7 to the jackpots, 10 to the operator, each counted once
	if e.account(t, "PRIZE_POOL_DAILY") != 10_084 || e.account(t, "PRIZE_POOL_WEEKLY") != 66 || e.account(t, "PRIZE_POOL_MONTHLY") != 48 ||
		e.account(t, "PRIZE_POOL_QUARTERLY") != 42 || e.account(t, "TICKET_REVENUE") != 60 || e.account(t, "TICKET_SALES_CLEARING") != 0 {
		t.Fatal("ticket proceeds not allocated exactly once")
	}

	e.clk.Set(nairobi(2026, 10, 25, 0, 6)) // after 00:05: the day's draw freezes
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if d.Entries != 6 || len(d.SeedCommit) != 64 || d.RoundAt == nil || *d.PoolBaseKES != 10_084 || *d.PrizeFundKES != 8_067 || *d.CompanyShareKES != 2_016 {
		t.Fatalf("frozen: %+v", d)
	}
	// 10,084 x 80% = 8,067.2 and x 20% = 2,016.8 round down: the odd shilling stays in the jackpot
	if e.account(t, "PRIZE_POOL_DAILY") != 1 || e.account(t, "PRIZE_RESERVED_DAILY") != 10_083 {
		t.Fatal("the reservation did not move the jackpot")
	}
	if want := drand.Quicknet.RoundAt(nairobi(2026, 10, 25, 9, 0)); d.BeaconRound != int64(want) { //nolint:gosec // test round
		t.Fatalf("round %d, want the first at or after 09:00 (%d)", d.BeaconRound, want)
	}
	// the entry list hash is reproducible from the entries: one entry per ticket
	list, err := e.svc.EntryList(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	perUser := map[string]int{}
	for _, en := range list {
		perUser[en.UserID]++
		_, _ = fmt.Fprintf(h, "%d|%s|%s|%s\n", en.EntryNo, en.TicketNumber, en.TicketID, en.UserID)
	}
	if hex.EncodeToString(h.Sum(nil)) != d.EntryListHash || perUser[a] != 3 || perUser[b] != 1 || perUser[c] != 2 {
		t.Fatalf("entries %v, hash %s", perUser, d.EntryListHash)
	}
	// a frozen list and its figures cannot be changed through the application's role
	if _, err := e.pool.Exec(ctx, `UPDATE draws.draws SET prize_fund_kes = prize_fund_kes + 1 WHERE id = $1`, d.ID); err == nil {
		t.Fatal("a frozen draw's prize fund changed")
	}

	if d, err = e.svc.Sign(ctx, d.ID, "operator:alice"); err != nil || d.Status != "frozen" {
		t.Fatalf("first signature: %v %v", d.Status, err)
	}
	if _, err := e.svc.Sign(ctx, d.ID, "operator:alice"); !errors.Is(err, draws.ErrAlreadySigned) {
		t.Fatalf("same official twice: %v", err)
	}
	if d, err = e.svc.Sign(ctx, d.ID, "operator:bob"); err != nil || d.Status != "signed" {
		t.Fatalf("second signature: %v %v", d.Status, err)
	}
	e.clk.Set(nairobi(2026, 10, 25, 9, 1))
	e.schedule(t)
	d = e.draw(t, "daily", "2026-10-24", "conducted")
	// three different players win; 8,067 split 75/50/25 is 4,033.5, 2,689 and 1,344.5: ranks 1 and 3 tie for the spare
	// shilling and the better rank gets it
	winners := map[string]bool{}
	var awarded int64
	want := []int64{4_034, 2_689, 1_344}
	for i, r := range d.Results {
		if r.AmountKES != want[i] || winners[r.UserID] || r.TicketNumber == "" {
			t.Fatalf("results %+v", d.Results)
		}
		winners[r.UserID] = true
		awarded += r.AmountKES
	}
	if len(d.Results) != 3 || awarded != 8_067 {
		t.Fatalf("results %+v", d.Results)
	}
	var cert draws.Certificate
	if err := json.Unmarshal(d.Certificate, &cert); err != nil || cert.PrizeFundKES != 8_067 || cert.PoolBaseKES != 10_084 ||
		len(cert.Weights) != 3 || cert.Prizes[0].TicketNumber != d.Results[0].TicketNumber || strings.Contains(string(d.Certificate), `"user_id":`) {
		t.Fatalf("certificate %s %v", d.Certificate, err)
	}
	if e.account(t, "PRIZES_PAYABLE_DAILY") != 0 {
		t.Fatal("prizes owed before approval")
	}
	won := func(user string, since time.Time) int64 {
		t.Helper()
		v, err := e.svc.WonSince(ctx, user, since)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if won(d.Results[0].UserID, time.Time{}) != 0 { // a conducted draw's results are not yet prizes (a loss limit, ADR 0046)
		t.Fatal("won before approval")
	}
	for _, official := range []string{"operator:carol", "operator:dave"} {
		if _, err := e.svc.Approve(ctx, d.ID, official); err != nil {
			t.Fatal(err)
		}
	}
	e.draw(t, "daily", "2026-10-24", "approved")
	if won(d.Results[0].UserID, nairobi(2026, 10, 25, 0, 0)) != 4_034 || won(d.Results[2].UserID, nairobi(2026, 10, 25, 9, 1)) != 1_344 ||
		won(d.Results[0].UserID, nairobi(2026, 10, 25, 9, 2)) != 0 {
		t.Fatal("prizes won since an instant")
	}
	// the approved draw is reported to the regulator once, with its certificate (ADR 0051)
	reg := regulator.NewService(e.pool, e.clk, audit.NewWriter(), nil)
	if _, err := reg.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	reports, err := reg.Reports(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var drawReport *regulator.Report
	for i := range reports {
		if reports[i].Kind == regulator.KindDrawResult {
			if drawReport != nil {
				t.Fatal("two draw reports for one approved draw")
			}
			drawReport = &reports[i]
		}
	}
	var dr struct {
		Draw              string          `json:"draw"`
		CertificateSHA256 string          `json:"certificate_sha256"`
		Certificate       json.RawMessage `json:"certificate"`
	}
	if drawReport == nil || drawReport.Subject != d.ID || json.Unmarshal(drawReport.Payload, &dr) != nil || dr.CertificateSHA256 == "" || len(dr.Certificate) < 10 {
		t.Fatalf("draw report %+v", drawReport)
	}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		v, err := draws.WonSince(ctx, tx, d.Results[1].UserID, time.Time{})
		if err == nil && v != 2_689 {
			err = fmt.Errorf("won in a transaction: %d", v)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if e.account(t, "PRIZES_PAYABLE_DAILY") != 8_067 || e.account(t, "JACKPOT_COMPANY_SHARE") != 2_016 || e.account(t, "PRIZE_RESERVED_DAILY") != 0 ||
		e.account(t, "PRIZE_POOL_DAILY") != 1 {
		t.Fatal("approval did not award the prizes and the company's share")
	}
	e.reconcileOK(t)

	// a daily winner is still in the weekly draw: the week of 19-25 October freezes on Monday 00:05 with all six tickets
	e.clk.Set(nairobi(2026, 10, 26, 0, 6))
	e.schedule(t)
	w := e.draw(t, "weekly", "2026-10-19", "frozen")
	if w.Entries != 6 || *w.PoolBaseKES != 66 || *w.PrizeFundKES != 52 || *w.CompanyShareKES != 13 {
		t.Fatalf("weekly %+v", w)
	}
	if e.account(t, "PRIZE_POOL_WEEKLY") != 1 { // 66 - 52 - 13: carried forward to next week
		t.Fatalf("weekly jackpot %d", e.account(t, "PRIZE_POOL_WEEKLY"))
	}
	e.draw(t, "daily", "2026-10-25", "voided") // nobody bought on Sunday: no entries, nothing reserved
	e.reconcileOK(t)
}

func TestDraw_FewerPlayersThanPrizesCarryTheRestForward(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.fund(t, "daily", 1_000)
	a, b := e.player(t, 500), e.player(t, 500)
	e.buy(t, a, 2)
	e.buy(t, b, 1)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if *d.PoolBaseKES != 1_042 || *d.PrizeFundKES != 833 || *d.CompanyShareKES != 208 {
		t.Fatalf("figures %+v", d)
	}
	d = e.signConductApprove(t, d, nairobi(2026, 10, 25, 9, 1))
	// 833 by 75/50/25 = 416, 278, 139 (416.5, 277.67, 138.83: the two spare shillings go to the largest remainders);
	// only two players, so the third prize returns to the jackpot
	if len(d.Results) != 2 || d.Results[0].AmountKES != 416 || d.Results[1].AmountKES != 278 || d.Results[0].UserID == d.Results[1].UserID {
		t.Fatalf("results %+v", d.Results)
	}
	// 1 shilling left at the freeze (1,042 - 833 - 208) and the unawarded 139
	if e.account(t, "PRIZE_POOL_DAILY") != 140 || e.account(t, "PRIZES_PAYABLE_DAILY") != 694 || e.account(t, "JACKPOT_COMPANY_SHARE") != 208 {
		t.Fatal("the unawarded prize was not carried forward")
	}
	if n := e.count(t, `SELECT count(*)::int FROM ledger.ledger_journals WHERE kind = 'jackpot_carry_forward' AND reference_id = $1`, d.ID); n != 1 {
		t.Fatalf("%d carry-forward journals", n)
	}
	mine, err := e.svc.EntriesOf(ctx, d.ID, a)
	if err != nil || len(mine.Entries) != 2 || mine.Entries[0].TicketNumber == "" {
		t.Fatalf("own entries %+v %v", mine, err)
	}
	e.reconcileOK(t)
}

func TestDraw_PeriodsAreSharedCalendarPeriodsInNairobi(t *testing.T) {
	e := setup(t, nairobi(2026, 12, 31, 23, 59)) // Thursday, the last minute of the year
	u := e.player(t, 1_000)
	before := e.buy(t, u, 1)[0]
	e.clk.Set(nairobi(2027, 1, 1, 0, 0))
	after := e.buy(t, u, 1)[0]
	for i, want := range []struct{ before, after string }{
		{"2026-12-31", "2027-01-01"}, // daily
		{"2026-12-28", "2026-12-28"}, // the same Monday-to-Sunday week
		{"2026-12-01", "2027-01-01"}, // monthly
		{"2026-10-01", "2027-01-01"}, // quarterly
	} {
		if before.Draws[i].PeriodStart != want.before || after.Draws[i].PeriodStart != want.after {
			t.Errorf("%s: %s / %s, want %s / %s", before.Draws[i].DrawType, before.Draws[i].PeriodStart, after.Draws[i].PeriodStart, want.before, want.after)
		}
	}
	if before.PurchaseDate != "2026-12-31" || after.PurchaseDate != "2027-01-01" {
		t.Fatalf("purchase dates %s %s", before.PurchaseDate, after.PurchaseDate)
	}
	// a draw cannot be frozen before its period's cut-off
	d := e.draw(t, "daily", "2027-01-01", "open")
	if _, err := e.svc.Freeze(context.Background(), d.ID); !errors.Is(err, draws.ErrTooEarly) {
		t.Fatalf("early freeze: %v", err)
	}
}

func TestDraw_ARefundedTicketIsNotEnteredAndFrozenTicketsCannotBeRefunded(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	a := e.player(t, 500)
	ts := e.buy(t, a, 2)
	refunded, err := e.tickets.Refund(ctx, ts[0].ID, "staff:x", "bought twice by mistake")
	if err != nil || refunded.Status != "refunded" {
		t.Fatalf("refund %+v %v", refunded, err)
	}
	if e.account(t, "PRIZE_POOL_DAILY") != 14 || e.account(t, "TICKET_REVENUE") != 10 {
		t.Fatal("the refund did not take back the allocation")
	}
	if _, err := e.tickets.Refund(ctx, ts[0].ID, "staff:x", "again"); !errors.Is(err, tickets.ErrNotRefundable) {
		t.Fatalf("second refund: %v", err)
	}
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	if d := e.draw(t, "daily", "2026-10-24", "frozen"); d.Entries != 1 {
		t.Fatalf("entries %d", d.Entries)
	}
	if _, err := e.tickets.Refund(ctx, ts[1].ID, "staff:x", "too late"); !errors.Is(err, tickets.ErrNotRefundable) {
		t.Fatalf("refund after the freeze: %v", err)
	}
	e.reconcileOK(t)
}

func TestDraw_NotSignedBeforeTheRoundIsVoidedAndRerunWithItsReservationReleased(t *testing.T) {
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.fund(t, "daily", 500)
	e.buy(t, e.player(t, 500), 1)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	first := e.draw(t, "daily", "2026-10-24", "frozen")
	e.clk.Set(nairobi(2026, 10, 25, 9, 1)) // nobody signed
	e.schedule(t)
	voided := e.draw(t, "daily", "2026-10-24", "voided")
	rerun := e.draw(t, "daily", "2026-10-24", "frozen")
	if voided.ID != first.ID || rerun.RerunOf != first.ID || rerun.SeedCommit == first.SeedCommit || rerun.BeaconRound <= first.BeaconRound ||
		*rerun.PoolBaseKES != *first.PoolBaseKES {
		t.Fatalf("rerun %+v of %+v", rerun, first)
	}
	if e.account(t, "PRIZE_RESERVED_DAILY") != *rerun.PrizeFundKES+*rerun.CompanyShareKES {
		t.Fatal("reserved twice or not at all")
	}
	e.reconcileOK(t)
}

func TestDraw_TheDatabaseRefusesSkippedOrBackwardTransitions(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.buy(t, e.player(t, 500), 1)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	for _, sql := range []string{
		`UPDATE draws.draws SET status = 'approved' WHERE id = $1`,
		`UPDATE draws.draws SET status = 'open' WHERE id = $1`,
		`UPDATE draws.draws SET entry_list_hash = repeat('0', 64) WHERE id = $1`,
		`UPDATE draws.draws SET beacon_round = beacon_round + 1 WHERE id = $1`,
		`UPDATE draws.draws SET pool_base_kes = 0 WHERE id = $1`,
		`UPDATE draws.draws SET period_end = period_end + 1 WHERE id = $1`,
		`DELETE FROM draws.draw_entries WHERE draw_id = $1`,
	} {
		if _, err := e.pool.Exec(ctx, sql, d.ID); err == nil {
			t.Errorf("allowed: %s", sql)
		}
	}
	if _, err := e.svc.Get(ctx, "not-a-uuid"); !errors.Is(err, draws.ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
	if page, err := e.svc.List(ctx, 10, "", "daily"); err != nil || len(page.Draws) == 0 {
		t.Fatalf("list: %+v %v", page, err)
	}
}

func TestDraw_StepsRefuseTheWrongStateAndUnknownDraws(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.buy(t, e.player(t, 500), 1)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	unknown := "0192f000-0000-7000-8000-000000000000"
	if _, err := e.svc.Freeze(ctx, unknown); !errors.Is(err, draws.ErrNotFound) {
		t.Errorf("freeze unknown: %v", err)
	}
	if _, err := e.svc.Conduct(ctx, unknown); !errors.Is(err, draws.ErrNotFound) {
		t.Errorf("conduct unknown: %v", err)
	}
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if _, err := e.svc.Freeze(ctx, d.ID); !errors.Is(err, draws.ErrState) {
		t.Errorf("freeze twice: %v", err)
	}
	if _, err := e.svc.Conduct(ctx, d.ID); !errors.Is(err, draws.ErrState) {
		t.Errorf("conduct unsigned: %v", err)
	}
	if _, err := e.svc.Approve(ctx, d.ID, "operator:a"); !errors.Is(err, draws.ErrState) {
		t.Errorf("approve unconducted: %v", err)
	}
	for _, f := range []func() error{
		func() error { _, err := e.svc.Sign(ctx, d.ID, " "); return err },
		func() error { _, err := e.svc.Approve(ctx, d.ID, ""); return err },
		func() error { _, err := e.svc.Void(ctx, d.ID, "operator:a", ""); return err },
	} {
		if err := f(); !errors.Is(err, draws.ErrOfficial) {
			t.Errorf("missing official or reason: %v", err)
		}
	}
	for _, off := range []string{"operator:a", "operator:b"} {
		if _, err := e.svc.Sign(ctx, d.ID, off); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.Conduct(ctx, d.ID); !errors.Is(err, drand.ErrNotYet) {
		t.Errorf("conduct before the round: %v", err)
	}
	if _, err := e.svc.Void(ctx, d.ID, "operator:c", "a mistake"); err != nil { // an official may void before the round
		t.Fatalf("void before the round: %v", err)
	}
	rerun := e.draw(t, "daily", "2026-10-24", "frozen")
	for _, off := range []string{"operator:a", "operator:b"} {
		if _, err := e.svc.Sign(ctx, rerun.ID, off); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.Set(drand.Quicknet.TimeOf(uint64(rerun.BeaconRound)).Add(time.Minute)) //nolint:gosec // test round
	if _, err := e.svc.Void(ctx, rerun.ID, "operator:c", "too late"); !errors.Is(err, draws.ErrTooLate) {
		t.Errorf("void after the round: %v", err)
	}
	if _, err := e.svc.Conduct(ctx, rerun.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, rerun.ID, "operator:a"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(ctx, rerun.ID, "operator:a"); !errors.Is(err, draws.ErrAlreadySigned) {
		t.Errorf("same official approving twice: %v", err)
	}
	e.reconcileOK(t)
}

func TestDraw_UpcomingShowsTheFourCurrentPeriods(t *testing.T) {
	e := setup(t, nairobi(2026, 11, 18, 12, 0)) // a Wednesday in Q4
	e.buy(t, e.player(t, 500), 2)
	up, err := e.svc.Upcoming(context.Background())
	if err != nil || len(up) != 4 {
		t.Fatalf("%+v %v", up, err)
	}
	for i, want := range []struct{ start, end string }{{"2026-11-18", "2026-11-18"}, {"2026-11-16", "2026-11-22"},
		{"2026-11-01", "2026-11-30"}, {"2026-10-01", "2026-12-31"}} {
		end, _ := time.Parse(time.DateOnly, want.end)
		if up[i].PeriodStart != want.start || up[i].PeriodEnd != want.end || up[i].Entries != 2 || up[i].DrawID == "" ||
			!up[i].ClosesAt.Equal(draws.Cutoff(end)) || !up[i].DrawnAt.After(up[i].ClosesAt) {
			t.Errorf("%s: %+v", up[i].DrawType, up[i])
		}
	}
}

func TestDraw_TicketsAndFundingAfterTheCutOffStayForTheNextDraw(t *testing.T) {
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	u := e.player(t, 1_000)
	e.buy(t, u, 1)                         // 14 to the daily jackpot on the 24th
	e.clk.Set(nairobi(2026, 10, 25, 0, 1)) // after midnight, before the 00:05 freeze
	e.buy(t, u, 2)                         // 28 more: the 25th's
	e.fund(t, "daily", 1_000)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if d.Entries != 1 || *d.PoolBaseKES != 14 || *d.PrizeFundKES != 11 || *d.CompanyShareKES != 2 {
		t.Fatalf("frozen %+v", d)
	}
	if e.account(t, "PRIZE_POOL_DAILY") != 1_029 { // 1 left from the 24th's draw, 28 from tickets and 1,000 of funding
		t.Fatalf("the next day's jackpot holds %d", e.account(t, "PRIZE_POOL_DAILY"))
	}
	e.reconcileOK(t)
}

func TestOverdue_EveryLateStepIsReported(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.buy(t, e.player(t, 500), 1)
	late := func(want string) draws.Late {
		t.Helper()
		ls, err := e.svc.Overdue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			if l.DrawType == "daily" && l.PeriodStart == "2026-10-24" {
				if want == "" || !strings.Contains(l.Problem, want) {
					t.Fatalf("want %q, got %+v", want, l)
				}
				return l
			}
		}
		if want != "" {
			t.Fatalf("want %q, got nothing late in %+v", want, ls)
		}
		return draws.Late{}
	}
	late("") // nothing is due yet

	e.clk.Set(nairobi(2026, 10, 25, 0, 40)) // 35 minutes past the freeze and the worker has not run
	late("not frozen after its freeze time")

	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	e.clk.Set(nairobi(2026, 10, 25, 8, 30)) // half an hour before the round, nobody has signed
	if l := late("0 of 2 officials have signed"); l.Status != "frozen" {
		t.Fatalf("status %s", l.Status)
	}

	for _, o := range []string{"operator:a", "operator:b"} {
		if _, err := e.svc.Sign(ctx, d.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.Set(nairobi(2026, 10, 25, 9, 40)) // the round is out and the draw was not conducted
	late("has not been conducted")

	e.schedule(t)
	e.draw(t, "daily", "2026-10-24", "conducted")
	e.clk.Set(nairobi(2026, 10, 26, 9, 30)) // a day after the round, still unapproved
	late("awaits approval by two officials")
}

func TestSchedule_ADrandOutageOrAForgedBeaconConductsNothing(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.buy(t, e.player(t, 500), 1)
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	for _, o := range []string{"operator:a", "operator:b"} {
		if _, err := e.svc.Sign(ctx, d.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	// drand is down when the round is due: the schedule waits and tries again, it does not fail or void
	e.beacon.down.Store(true)
	e.clk.Set(nairobi(2026, 10, 25, 9, 1))
	e.schedule(t)
	e.draw(t, "daily", "2026-10-24", "signed")

	// a beacon that does not verify is refused: the step fails, loudly, and nothing is conducted
	e.beacon.down.Store(false)
	e.beacon.forged.Store(true)
	if err := e.svc.Schedule(ctx); err == nil || !strings.Contains(err.Error(), d.ID) {
		t.Fatalf("a forged beacon was accepted: %v", err)
	}
	e.draw(t, "daily", "2026-10-24", "signed")

	// once drand answers honestly the draw is conducted from the round fixed at freeze
	e.beacon.forged.Store(false)
	e.schedule(t)
	if c := e.draw(t, "daily", "2026-10-24", "conducted"); c.BeaconRound != d.BeaconRound || len(c.Results) != 1 {
		t.Fatalf("conducted %+v", c)
	}
	e.reconcileOK(t)
}

func TestSignAndApprove_OnlyAtTheirOwnStepAndInTime(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	e.buy(t, e.player(t, 500), 1)
	open := e.draw(t, "daily", "2026-10-24", "open")
	if _, err := e.svc.Sign(ctx, open.ID, "operator:a"); !errors.Is(err, draws.ErrState) {
		t.Fatalf("an open draw was signed: %v", err)
	}
	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if _, err := e.svc.Approve(ctx, d.ID, "operator:c"); !errors.Is(err, draws.ErrState) {
		t.Fatalf("a draw with no result was approved: %v", err)
	}
	// once the round is out it is too late to sign: the randomness is public
	e.clk.Set(nairobi(2026, 10, 25, 9, 0))
	if _, err := e.svc.Sign(ctx, d.ID, "operator:a"); !errors.Is(err, draws.ErrTooLate) {
		t.Fatalf("signed after the round: %v", err)
	}
}

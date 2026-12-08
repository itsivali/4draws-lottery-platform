//go:build integration

package payments_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// queue records the jobs the service enqueues so a test can run them when it chooses.
type queue struct {
	mu   sync.Mutex
	jobs []job
}

type job struct{ kind, paymentID string }

func (q *queue) EnqueuePush(_ context.Context, _ pgx.Tx, id string) error { return q.add("push", id) }
func (q *queue) EnqueueVerify(_ context.Context, _ pgx.Tx, id string, _ payments.VerifySource) error {
	return q.add("verify", id)
}
func (q *queue) EnqueueC2B(_ context.Context, _ pgx.Tx, id string, _ payments.VerifySource) error {
	return q.add("c2b", id)
}
func (q *queue) EnqueueClaimCheck(_ context.Context, _ pgx.Tx, id string) error {
	return q.add("claim", id)
}

func (q *queue) add(kind, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, job{kind, id})
	return nil
}

func (q *queue) take() []job {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.jobs
	q.jobs = nil
	return j
}

type env struct {
	pool *pgxpool.Pool
	clk  *clock.Manual
	mock *darajamock.Server
	q    *queue
	svc  *payments.Service
	ids  *identity.Service
	rg   *rg.Service
	// retries collects the snooze delays Verify asked for
	retries []time.Duration
	hooks   string // base URL of the stand-in API hooks
	sandbox bool   // Config.SandboxSettle
	client  *daraja.Client
}

var start = time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)

func setup(t *testing.T) *env {
	t.Helper()
	return setupWith(t, true)
}

func setupWith(t *testing.T, withDaraja bool, cfg ...payments.Config) *env {
	t.Helper()
	pool := testpg.Pool(t, "app_api")
	e := &env{pool: pool, clk: clock.NewManual(start), q: &queue{}}
	aw := audit.NewWriter()
	e.ids = identity.NewService(pool, e.clk, nil, aw, identity.Config{AuthKey: []byte("0123456789abcdef0123456789abcdef")})
	e.rg = rg.NewService(pool, e.clk, aw, rg.Config{CoolingOff: 24 * time.Hour})
	ls := ledger.NewStore()

	if withDaraja {
		var svc *payments.Service
		// plays the API's hooks: the STK callback at the root, the paybill hooks at their own paths
		cb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var err error
			switch r.URL.Path {
			case "/validate":
				var code string
				code, err = svc.ValidateC2B(r.Context(), raw)
				_, _ = w.Write([]byte(`{"ResultCode":"` + code + `"}`))
			case "/confirm":
				err = svc.HandleC2BConfirmation(r.Context(), raw)
			case "/status-result":
				err = svc.HandleC2BStatusResult(r.Context(), raw)
			case "/status-timeout":
				svc.HandleC2BStatusTimeout(r.Context(), raw)
			default:
				err = svc.HandleCallback(r.Context(), raw)
			}
			if err != nil {
				t.Errorf("%s: %v", r.URL.Path, err)
			}
		}))
		t.Cleanup(cb.Close)
		e.hooks = cb.URL
		e.mock = darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
			C2BShortCode: "600982", Initiator: "testapi", SecurityCredential: "cred", HTTPClient: cb.Client()})
		ms := httptest.NewServer(e.mock)
		t.Cleanup(ms.Close)
		c, err := daraja.New(daraja.Config{BaseURL: ms.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", CallbackURL: cb.URL},
			ms.Client(), e.clk)
		if err != nil {
			t.Fatal(err)
		}
		if c, err = c.WithC2B(daraja.C2BConfig{ShortCode: "600982", Initiator: "testapi", SecurityCredential: "cred",
			ResultURL: cb.URL + "/status-result", TimeoutURL: cb.URL + "/status-timeout"}); err != nil {
			t.Fatal(err)
		}
		if err := c.RegisterC2BURLs(context.Background(), cb.URL+"/validate", cb.URL+"/confirm", daraja.C2BCancelOnTimeout); err != nil {
			t.Fatal(err)
		}
		c0 := append(cfg, payments.Config{})[0]
		if c0.ShortCode == "" {
			c0.ShortCode = "174379" // the business the prompts pay into, as the app wires it
		}
		if c0.Jitter == nil {
			c0.Jitter = func(d time.Duration) time.Duration { return d } // waits the tests can predict
		}
		e.sandbox = c0.SandboxSettle
		e.client = c
		svc = payments.NewService(pool, e.clk, c, e.q, e.ids, e.rg, wallet.NewService(ls), ls, aw, c0).
			WithC2B(c, payments.C2BConfig{ShortCode: "600982", MaxStatusRequests: 3})
		e.svc = svc
		return e
	}
	e.svc = payments.NewService(pool, e.clk, nil, e.q, e.ids, e.rg, wallet.NewService(ls), ls, aw, payments.Config{})
	return e
}

var seq atomic.Int64

// player creates a KYC-verified account (phone not yet proved) and returns its id and claimed number.
func (e *env) player(t *testing.T) (string, string) {
	t.Helper()
	n := seq.Add(1)
	msisdn := fmt.Sprintf("2547%08d", n)
	var id string
	if err := e.pool.QueryRow(context.Background(),
		`INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash) VALUES ($1, 'verified', $2, 'x') RETURNING id::text`,
		msisdn, []byte(fmt.Sprint("id-", n))).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id, msisdn
}

// run executes queued jobs until none are left, as the workers would. Verify snoozes are recorded, not repeated.
func (e *env) run(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for range 10 {
		jobs := e.q.take()
		if len(jobs) == 0 {
			return
		}
		for _, j := range jobs {
			switch j.kind {
			case "push":
				if err := e.svc.Push(ctx, j.paymentID); err != nil {
					t.Fatalf("push job: %v", err)
				}
			case "verify":
				d, err := e.svc.Verify(ctx, j.paymentID)
				if err != nil {
					t.Fatalf("verify job: %v", err)
				}
				if d > 0 {
					e.retries = append(e.retries, d)
				}
			case "c2b":
				d, err := e.svc.VerifyC2B(ctx, j.paymentID)
				if err != nil {
					t.Fatalf("c2b job: %v", err)
				}
				if d > 0 {
					e.retries = append(e.retries, d)
				}
			case "claim":
				d, err := e.svc.CheckClaim(ctx, j.paymentID)
				if err != nil {
					t.Fatalf("claim job: %v", err)
				}
				if d > 0 {
					e.retries = append(e.retries, d)
				}
			}
		}
		if e.mock != nil {
			e.mock.Flush() // Daraja's asynchronous answers may enqueue more work
		}
	}
	t.Fatal("jobs keep enqueueing jobs")
}

func (e *env) topUp(t *testing.T, user string, amount int64) payments.TopUp {
	t.Helper()
	tu, err := e.svc.StartTopUp(context.Background(), user, amount, fmt.Sprint("key-", seq.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	return tu
}

// pushAndComplete runs the push job, lets the customer answer the prompt and runs whatever that enqueues.
func (e *env) pushAndComplete(t *testing.T) {
	t.Helper()
	e.run(t)
	p := e.mock.Pushes()
	if err := e.mock.Complete(context.Background(), p[len(p)-1].CheckoutRequestID); err != nil {
		t.Fatal(err)
	}
	e.run(t)
}

func (e *env) get(t *testing.T, user, id string) payments.TopUp {
	t.Helper()
	tu, err := e.svc.Get(context.Background(), user, id)
	if err != nil {
		t.Fatal(err)
	}
	return tu
}

func (e *env) balance(t *testing.T, user string) int64 {
	t.Helper()
	var b int64
	err := e.pool.QueryRow(context.Background(), `SELECT coalesce((SELECT balance_kes FROM wallet.wallets WHERE user_id = $1), 0)`, user).Scan(&b)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *env) phoneVerified(t *testing.T, user string) bool {
	t.Helper()
	var v bool
	if err := e.pool.QueryRow(context.Background(), `SELECT msisdn_verified_at IS NOT NULL FROM identity.users WHERE id = $1`, user).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *env) status(t *testing.T, id string) (status string, reason *string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT status, failure_reason FROM payments.payments WHERE id = $1`, id).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	return status, reason
}

func TestTopUp_ConfirmedPaymentIsCreditedInFullAndProvesThePhone(t *testing.T) {
	e := setup(t)
	user, msisdn := e.player(t)
	tu := e.topUp(t, user, 100)
	if tu.Status != payments.StatusPending || tu.AmountRequestedKES != 100 {
		t.Fatalf("started = %+v", tu)
	}
	e.pushAndComplete(t)

	p := e.mock.Pushes()
	if len(p) != 1 || p[0].MSISDN != msisdn || p[0].AmountKES != 100 {
		t.Fatalf("pushes = %+v (the prompt must go to the claimed number)", p)
	}
	got := e.get(t, user, tu.ID)
	if got.Status != payments.StatusCredited || got.AmountConfirmedKES == nil || *got.AmountConfirmedKES != 100 {
		t.Fatalf("payment = %+v", got)
	}
	if b := e.balance(t, user); b != 100 { // the operator pays the excise, owner decision 2026-10-26
		t.Fatalf("balance = %d, want 100", b)
	}
	rows, err := e.pool.Query(context.Background(), `SELECT kind, amount_kes FROM wallet.wallet_transactions WHERE user_id = $1 ORDER BY amount_kes DESC`, user)
	if err != nil {
		t.Fatal(err)
	}
	type wtx struct {
		kind string
		amt  int64
	}
	txs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (wtx, error) {
		var w wtx
		return w, r.Scan(&w.kind, &w.amt)
	})
	if err != nil || len(txs) != 1 || txs[0] != (wtx{"deposit", 100}) {
		t.Fatalf("wallet transactions = %+v %v (no excise line: the player is not charged it)", txs, err)
	}
	if exp, payable := e.account(t, ledger.ExciseExpense), e.account(t, ledger.ExcisePayable); exp != 5 || payable != 5 {
		t.Fatalf("excise expense %d, payable %d: want 5 each (5%% of 100, owed to KRA by the operator)", exp, payable)
	}
	if !e.phoneVerified(t, user) {
		t.Fatal("approving the prompt did not prove the phone")
	}
}

func TestTopUp_IsRefusedUpFrontWhenTheAccountOrAmountDoesNotQualify(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)

	for _, amt := range []int64{0, -1, payments.DefaultMinTopUpKES - 1, daraja.MaxSTKAmountKES + 1} {
		if _, err := e.svc.StartTopUp(ctx, user, amt, fmt.Sprint("amt-", amt)); !errors.Is(err, payments.ErrInvalidAmount) {
			t.Errorf("amount %d: err = %v", amt, err)
		}
	}

	unverified, _ := e.player(t)
	if _, err := e.pool.Exec(ctx, `UPDATE identity.users SET kyc_status = 'pending', national_id_hash = NULL WHERE id = $1`, unverified); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartTopUp(ctx, unverified, 100, "k1"); err != nil { // identity is checked at withdrawal (ADR 0022)
		t.Errorf("unverified: err = %v", err)
	}

	excluded, _ := e.player(t)
	if err := e.rg.SelfExclude(ctx, excluded, "6m"); err != nil {
		t.Fatal(err)
	}
	var re *rg.RestrictedError
	if _, err := e.svc.StartTopUp(ctx, excluded, 100, "k2"); !errors.As(err, &re) {
		t.Errorf("self-excluded: err = %v", err)
	}

	// a limit counts top-ups still in flight, so parallel requests cannot slip past it
	limited, _ := e.player(t)
	if _, err := e.rg.SetLimit(ctx, limited, rg.Daily, 150); err != nil {
		t.Fatal(err)
	}
	e.topUp(t, limited, 100)
	var le *rg.LimitError
	if _, err := e.svc.StartTopUp(ctx, limited, 60, "k3"); !errors.As(err, &le) || le.Remaining != 50 {
		t.Errorf("over the limit: err = %v %+v", err, le)
	}

	if n := len(e.q.take()); n != 2 {
		t.Fatalf("%d jobs enqueued, want only the two accepted top-ups' (the unverified player's and the limited one's)", n)
	}
}

func TestTopUp_TheMinimumIsConfigurableDownToOneShilling(t *testing.T) {
	if got := setup(t).svc.MinTopUpKES(); got != payments.DefaultMinTopUpKES {
		t.Fatalf("default minimum = %d", got)
	}
	e := setupWith(t, true, payments.Config{MinTopUpKES: 1})
	user, _ := e.player(t)
	if _, err := e.svc.StartTopUp(context.Background(), user, 0, "zero"); !errors.Is(err, payments.ErrInvalidAmount) {
		t.Fatalf("KES 0: %v", err)
	}
	tu := e.topUp(t, user, 1)
	e.pushAndComplete(t)
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusCredited || e.balance(t, user) != 1 {
		t.Fatalf("KES 1 top-up: %+v balance %d", got, e.balance(t, user))
	}
	if e.svc.MinTopUpKES() != 1 {
		t.Fatalf("minimum = %d", e.svc.MinTopUpKES())
	}
}

func TestTopUp_IsUnavailableWithoutDarajaOrWithoutAnExciseRule(t *testing.T) {
	ctx := context.Background()
	off := setupWith(t, false)
	user, _ := off.player(t)
	if _, err := off.svc.StartTopUp(ctx, user, 100, "k"); !errors.Is(err, payments.ErrUnavailable) {
		t.Fatalf("without daraja: err = %v", err)
	}

	e := setup(t)
	user, _ = e.player(t)
	e.clk.Set(time.Date(2025, 6, 30, 12, 0, 0, 0, time.UTC)) // before the first deposit_excise version
	if _, err := e.svc.StartTopUp(ctx, user, 100, "k"); !errors.Is(err, payments.ErrUnavailable) {
		t.Fatalf("without an excise rule: err = %v", err)
	}
}

func TestTopUp_TheSameKeyReturnsTheSamePayment(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	a, err := e.svc.StartTopUp(context.Background(), user, 100, "same")
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.StartTopUp(context.Background(), user, 100, "same")
	if err != nil || a.ID != b.ID {
		t.Fatalf("a=%v b=%v err=%v", a.ID, b.ID, err)
	}
	if n := len(e.q.take()); n != 1 {
		t.Fatalf("%d push jobs, want 1", n)
	}
}

func TestTopUp_ACancelledPromptFailsAndCreditsNothing(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{ResultCode: 1032})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusFailed || got.Reason != payments.ReasonCancelled {
		t.Fatalf("payment = %+v", got)
	}
	// the list and the recent top-ups say why too
	if list, err := e.svc.List(context.Background(), user, 5, ""); err != nil || len(list) != 1 || list[0].Reason != payments.ReasonCancelled {
		t.Fatalf("list %+v %v", list, err)
	}
	if recent, err := e.svc.Recent(context.Background(), user); err != nil || len(recent) != 1 || recent[0].Reason != payments.ReasonCancelled {
		t.Fatalf("recent %+v %v", recent, err)
	}
	if st, _ := e.status(t, tu.ID); st != "cancelled" {
		t.Fatalf("status = %s", st)
	}
	if e.balance(t, user) != 0 || e.phoneVerified(t, user) {
		t.Fatal("a cancelled prompt moved money or proved the phone")
	}
}

func TestTopUp_DuplicateCallbacksAndRacingVerificationsCreditOnce(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DuplicateCallback: true})
	tu := e.topUp(t, user, 200)
	e.pushAndComplete(t)

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.Verify(context.Background(), tu.ID); err != nil {
				t.Errorf("verify: %v", err)
			}
		}()
	}
	wg.Wait()
	if b := e.balance(t, user); b != 200 {
		t.Fatalf("balance = %d, want 200 (credited once)", b)
	}
}

func TestTopUp_ACallbackIsNotTrustedUntilTheStatusQueryConfirmsIt(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	e.run(t) // push sent; the customer has not answered

	forged, _ := json.Marshal(map[string]any{"Body": map[string]any{"stkCallback": map[string]any{
		"MerchantRequestID": "x", "CheckoutRequestID": e.mock.Pushes()[0].CheckoutRequestID, "ResultCode": 0, "ResultDesc": "ok",
		"CallbackMetadata": map[string]any{"Item": []map[string]any{{"Name": "Amount", "Value": 100}, {"Name": "MpesaReceiptNumber", "Value": "FORGED0001"}}},
	}}})
	if err := e.svc.HandleCallback(context.Background(), forged); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if b := e.balance(t, user); b != 0 {
		t.Fatalf("a forged callback was credited: balance %d", b)
	}
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusPending || len(e.retries) == 0 {
		t.Fatalf("payment = %+v retries = %v (should wait for the query to settle)", got, e.retries)
	}
}

func TestTopUp_APaidPromptWhoseCallbackIsLostBecomesUnconfirmedNotCredited(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)

	// the safety-net verification finds the payment paid but has no receipt yet: it waits
	if d, err := e.svc.Verify(context.Background(), tu.ID); err != nil || d == 0 {
		t.Fatalf("early verify: retry %v err %v", d, err)
	}
	e.clk.Advance(payments.DefaultExpiry + time.Second)
	if d, err := e.svc.Verify(context.Background(), tu.ID); err != nil || d != 0 {
		t.Fatalf("late verify: retry %v err %v", d, err)
	}
	if st, _ := e.status(t, tu.ID); st != "unconfirmed" {
		t.Fatalf("status = %s, want unconfirmed", st)
	}
	// the player is told it is unconfirmed, not that M-Pesa is still being waited for (2026-10-30: a KES 1 sandbox
	// payment sat on "pending" after the SMS arrived)
	if shown, err := e.svc.Get(context.Background(), user, tu.ID); err != nil || shown.Status != payments.StatusUnconfirmed {
		t.Fatalf("shown to the player: %+v %v, want %s", shown, err, payments.StatusUnconfirmed)
	}
	if e.balance(t, user) != 0 {
		t.Fatal("credited without a receipt")
	}
}

// ADR 0028 (replaces "the amount credited is the amount paid"): a prompt asks for an exact amount and the customer
// cannot change it, so a callback naming another amount did not come from that payment. It is not credited.
func TestTopUp_ACallbackNamingAnotherAmountIsLeftForAnOperatorNotCredited(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{PaidAmountKES: 40})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if st, reason := e.status(t, tu.ID); st != "unconfirmed" || reason == nil || *reason != "amount_mismatch" {
		t.Fatalf("status = %s/%v, want unconfirmed/amount_mismatch", st, reason)
	}
	if e.balance(t, user) != 0 {
		t.Fatalf("credited %d from a callback that does not match the prompt", e.balance(t, user))
	}
}

func TestTopUp_TheFirstCallbackIsKeptAndALaterDifferentOneIsIgnored(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, msisdn := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	checkout := e.mock.Pushes()[0].CheckoutRequestID
	if err := e.svc.HandleCallback(ctx, stkCallback(checkout, 100, "REALRCPT01", msisdn)); err != nil {
		t.Fatal(err)
	}
	// someone holding the hook secret sends a second callback before verification runs: it changes nothing
	if err := e.svc.HandleCallback(ctx, stkCallback(checkout, 100000, "FORGED0001", msisdn)); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if e.balance(t, user) != 100 || e.receipt(t, tu.ID) != "REALRCPT01" {
		t.Fatalf("balance %d receipt %q: the first callback should have been credited", e.balance(t, user), e.receipt(t, tu.ID))
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action = 'payment.topup.callback_ignored' AND entity_id = $1`, tu.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("callback_ignored audit rows = %d (%v), want 1", n, err)
	}
	// a repeat of the same callback (Safaricom retries) is not worth an audit row
	if err := e.svc.HandleCallback(ctx, stkCallback(checkout, 100, "REALRCPT01", msisdn)); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action = 'payment.topup.callback_ignored' AND entity_id = $1`, tu.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("callback_ignored audit rows = %d (%v), want still 1", n, err)
	}
}

func TestTopUp_AReceiptThatIsNotAnMpesaReceiptIsNotCredited(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, msisdn := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if err := e.svc.HandleCallback(ctx, stkCallback(e.mock.Pushes()[0].CheckoutRequestID, 100, "x'; --", msisdn)); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if st, reason := e.status(t, tu.ID); st != "unconfirmed" || reason == nil || *reason != "receipt_invalid" || e.balance(t, user) != 0 {
		t.Fatalf("status = %s/%v balance %d", st, reason, e.balance(t, user))
	}
}

func TestTopUp_AMaskedPayerNumberStillProvesThePushTarget(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{MaskPhone: true})
	e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if !e.phoneVerified(t, user) || e.balance(t, user) != 100 {
		t.Fatalf("verified=%v balance=%d", e.phoneVerified(t, user), e.balance(t, user))
	}
}

func TestTopUp_ANumberAnotherAccountAlreadyProvedIsCreditedButNotVerified(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner, msisdn := e.player(t)
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error { return e.ids.MarkPhoneVerified(ctx, tx, owner, msisdn) }); err != nil {
		t.Fatal(err)
	}
	squatter, _ := e.player(t)
	if _, err := e.pool.Exec(ctx, `UPDATE identity.users SET msisdn = $1 WHERE id = $2`, msisdn, squatter); err != nil {
		t.Fatal(err)
	}
	e.topUp(t, squatter, 100)
	e.pushAndComplete(t)
	if e.balance(t, squatter) != 100 {
		t.Fatalf("the money was paid and must be credited: balance %d", e.balance(t, squatter))
	}
	if e.phoneVerified(t, squatter) {
		t.Fatal("a second account proved an already-proved number")
	}
}

// A push Daraja answered with a 5xx may still have reached the phone: the money may have been taken, so the top-up is
// unconfirmed (for a late callback, the player's receipt or the statement), never failed and never pushed again.
func TestTopUp_APushWhoseOutcomeIsUnknownIsUnconfirmedAndNeverRetried(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{PushStatus: http.StatusInternalServerError})
	tu := e.topUp(t, user, 100)
	e.run(t)
	st, reason := e.status(t, tu.ID)
	if st != "unconfirmed" || reason == nil || *reason != "push_outcome_unknown" {
		t.Fatalf("status = %s %v", st, reason)
	}
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusUnconfirmed || got.Reason != payments.ReasonMpesaUnreachable || e.balance(t, user) != 0 {
		t.Fatalf("player sees %+v, balance %d", got, e.balance(t, user))
	}
	if err := e.svc.Push(context.Background(), tu.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(e.mock.Pushes()); n != 0 {
		t.Fatalf("%d prompts reached the customer after an unknown outcome", n)
	}
}

func TestTopUp_AReceiptAlreadyCreditedOnAnotherPaymentIsRefused(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)
	e.topUp(t, user, 100)
	e.pushAndComplete(t)
	var receipt string
	if err := e.pool.QueryRow(ctx, `SELECT mpesa_receipt FROM payments.payments WHERE user_id = $1`, user).Scan(&receipt); err != nil {
		t.Fatal(err)
	}

	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	second := e.topUp(t, user, 100)
	e.pushAndComplete(t) // paid at M-Pesa, but its own callback is lost...
	replay, _ := json.Marshal(map[string]any{"Body": map[string]any{"stkCallback": map[string]any{
		"CheckoutRequestID": e.mock.Pushes()[1].CheckoutRequestID, "ResultCode": 0, "ResultDesc": "ok",
		"CallbackMetadata": map[string]any{"Item": []map[string]any{{"Name": "Amount", "Value": 100}, {"Name": "MpesaReceiptNumber", "Value": receipt}}},
	}}})
	if err := e.svc.HandleCallback(ctx, replay); err != nil { // ...and someone replays the first one's receipt
		t.Fatal(err)
	}
	e.run(t)
	if st, reason := e.status(t, second.ID); st != "unconfirmed" || reason == nil || *reason != "receipt_reused" {
		t.Fatalf("status = %s %v", st, reason)
	}
	if b := e.balance(t, user); b != 100 {
		t.Fatalf("balance = %d, want only the first deposit", b)
	}
}

func TestCallback_ForAnUnknownCheckoutIsKeptForReconciliation(t *testing.T) {
	e := setup(t)
	body := []byte(`{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_unknown","ResultCode":1032,"ResultDesc":"cancelled"}}}`)
	if err := e.svc.HandleCallback(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM payments.stk_orphan_callbacks WHERE checkout_request_id = 'ws_CO_unknown'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("orphans = %d %v", n, err)
	}
	if err := e.svc.HandleCallback(context.Background(), []byte(`<html>`)); !errors.Is(err, daraja.ErrBadCallback) {
		t.Fatalf("garbage: %v", err)
	}
}

func TestSweep_VerifiesPaymentsThatHaveBeenPendingTooLong(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.run(t)
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if jobs := e.q.take(); len(jobs) != 0 {
		t.Fatalf("swept a fresh payment: %v", jobs)
	}
	e.clk.Advance(payments.DefaultVerifyAfter + time.Second)
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if jobs := e.q.take(); len(jobs) != 1 || jobs[0] != (job{"verify", tu.ID}) {
		t.Fatalf("jobs = %v", jobs)
	}
}

func TestGet_AnotherPlayersPaymentIsNotFound(t *testing.T) {
	e := setup(t)
	a, _ := e.player(t)
	b, _ := e.player(t)
	tu := e.topUp(t, a, 100)
	if _, err := e.svc.Get(context.Background(), b, tu.ID); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := e.svc.Get(context.Background(), a, "not-a-uuid"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("bad id err = %v", err)
	}
}

func TestTopUp_ACallbackThatBeatThePushBookkeepingIsStillUsed(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, msisdn := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	// Daraja called back before the push job had recorded the checkout id, so the callback was kept as an orphan.
	checkout := e.mock.Pushes()[0].CheckoutRequestID
	raw, _ := json.Marshal(map[string]any{"Body": map[string]any{"stkCallback": map[string]any{
		"CheckoutRequestID": checkout, "ResultCode": 0, "ResultDesc": "ok",
		"CallbackMetadata": map[string]any{"Item": []map[string]any{{"Name": "Amount", "Value": 100}, {"Name": "MpesaReceiptNumber", "Value": "EARLY00001"},
			{"Name": "PhoneNumber", "Value": json.Number(msisdn)}}},
	}}})
	if _, err := e.pool.Exec(ctx, `INSERT INTO payments.stk_orphan_callbacks (checkout_request_id, raw_payload) VALUES ($1, $2)`, checkout, raw); err != nil {
		t.Fatal(err)
	}
	if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != 0 {
		t.Fatalf("verify: retry %v err %v", d, err)
	}
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusCredited || e.balance(t, user) != 100 {
		t.Fatalf("payment = %+v balance = %d", got, e.balance(t, user))
	}
}

func TestTopUp_APayerNumberThatDiffersFromThePushTargetIsCreditedButProvesNothing(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	raw, _ := json.Marshal(map[string]any{"Body": map[string]any{"stkCallback": map[string]any{
		"CheckoutRequestID": e.mock.Pushes()[0].CheckoutRequestID, "ResultCode": 0, "ResultDesc": "ok",
		"CallbackMetadata": map[string]any{"Item": []map[string]any{{"Name": "Amount", "Value": 100}, {"Name": "MpesaReceiptNumber", "Value": "OTHER00001"},
			{"Name": "PhoneNumber", "Value": json.Number("254799999999")}}},
	}}})
	if err := e.svc.HandleCallback(ctx, raw); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusCredited || e.balance(t, user) != 100 {
		t.Fatalf("payment = %+v balance = %d", got, e.balance(t, user))
	}
	if e.phoneVerified(t, user) {
		t.Fatal("a payment reported from another number proved the account's phone")
	}
}

// startPushed starts a top-up and runs only its push job, leaving the prompt unanswered.
func (e *env) startPushed(t *testing.T, f darajamock.Fault) (string, payments.TopUp) {
	t.Helper()
	user, _ := e.player(t)
	e.mock.SetNextFault(f)
	tu := e.topUp(t, user, 100)
	e.q.take()
	if err := e.svc.Push(context.Background(), tu.ID); err != nil {
		t.Fatal(err)
	}
	e.q.take()
	return user, tu
}

// At its deadline a payment settles from what was learnt before it, without asking Daraja again: nothing is credited
// on an unknown outcome and nothing is declared unpaid on an outage.
func TestVerify_SettlesWhatItCannotConfirmAtTheDeadlineWithoutAskingAgain(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		fault      darajamock.Fault
		push       bool
		attempted  bool // the push job claimed its attempt but recorded no answer (it died mid-request)
		wantStatus string
		wantReason string
		wantPublic string
	}{
		"push never ran":          {wantStatus: "failed", wantReason: "push_not_sent", wantPublic: payments.ReasonMpesaBusy},
		"push died mid-request":   {attempted: true, wantStatus: "unconfirmed", wantReason: "push_outcome_unknown", wantPublic: payments.ReasonMpesaUnreachable},
		"query keeps refusing":    {push: true, fault: darajamock.Fault{QueryStatus: http.StatusBadRequest}, wantStatus: "unconfirmed", wantReason: "query_rejected", wantPublic: payments.ReasonUnconfirmed},
		"prompt never answered":   {push: true, wantStatus: "unconfirmed", wantReason: "still_pending_at_expiry", wantPublic: payments.ReasonNoReply},
		"daraja down throughout":  {push: true, fault: darajamock.Fault{QueryStatus: http.StatusServiceUnavailable}, wantStatus: "unconfirmed", wantReason: "provider_unavailable", wantPublic: payments.ReasonMpesaUnavailable},
		"daraja throttles to end": {push: true, fault: darajamock.Fault{QueryStatus: http.StatusTooManyRequests}, wantStatus: "unconfirmed", wantReason: "provider_unavailable", wantPublic: payments.ReasonMpesaUnavailable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			var tu payments.TopUp
			var user string
			if tc.push {
				user, tu = e.startPushed(t, tc.fault)
			} else {
				user, _ = e.player(t)
				tu = e.topUp(t, user, 100)
				e.q.take() // the push job never ran
				if tc.attempted {
					if _, err := e.pool.Exec(ctx, `UPDATE payments.payments SET push_attempted_at = created_at WHERE id = $1`, tu.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != 10*time.Second {
				t.Fatalf("before the customer could answer: retry %v err %v, want a database re-read in 10 s", d, err)
			}
			if tc.push { // one query once the customer could have answered
				e.clk.Advance(payments.DefaultVerifyAfter)
				if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d <= 0 {
					t.Fatalf("first query: retry %v err %v", d, err)
				}
			}
			queries := e.mock.Queries()
			e.clk.Advance(payments.DefaultExpiry + time.Second)
			if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != 0 {
				t.Fatalf("after expiry: retry %v err %v", d, err)
			}
			if st, reason := e.status(t, tu.ID); st != tc.wantStatus || reason == nil || *reason != tc.wantReason {
				t.Fatalf("status = %s %v, want %s %s", st, deref(reason), tc.wantStatus, tc.wantReason)
			}
			if n := e.mock.Queries(); n != queries {
				t.Fatalf("%d status queries after the deadline", n-queries)
			}
			if got := e.get(t, user, tu.ID); got.Reason != tc.wantPublic || e.balance(t, user) != 0 {
				t.Fatalf("player sees %+v, balance %d", got, e.balance(t, user))
			}
			if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != 0 { // settled payments are left alone
				t.Fatalf("again: %v %v", d, err)
			}
		})
	}
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestVerify_DoesNotAskBeforeTheCustomerCouldHaveAnsweredUnlessACallbackCame(t *testing.T) {
	e := setup(t)
	_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: http.StatusTooManyRequests})
	e.clk.Advance(30 * time.Second)
	if d, err := e.svc.Verify(context.Background(), tu.ID); err != nil || d != 10*time.Second {
		t.Fatalf("early verify: wait %v err %v (the database is read again every 10 s; Daraja is not asked)", d, err)
	}
	if n := e.mock.Queries(); n != 0 {
		t.Fatalf("%d queries before the customer could answer", n)
	}
}

// Transient failures back off exponentially from QueryRetryBase to QueryRetryMax, never sooner than Daraja's
// Retry-After, and never past the deadline; each wait is recorded as the payment's next check.
func TestVerify_TransientFailuresBackOffUntilTheDeadline(t *testing.T) {
	ctx := context.Background()
	for name, status := range map[string]int{"429": http.StatusTooManyRequests, "500": http.StatusInternalServerError,
		"502": http.StatusBadGateway, "503": http.StatusServiceUnavailable, "504": http.StatusGatewayTimeout} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: status})
			e.clk.Advance(payments.DefaultVerifyAfter)
			var waits []time.Duration
			for range 20 {
				d, err := e.svc.Verify(ctx, tu.ID)
				if err != nil {
					t.Fatalf("an upstream %d became a job error: %v", status, err)
				}
				if d == 0 {
					break
				}
				waits = append(waits, d)
				e.clk.Advance(d)
			}
			want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 4 * time.Minute}
			for i, w := range want {
				if i >= len(waits) || waits[i] != w {
					t.Fatalf("waits %v, want %v then capped at the deadline", waits, want)
				}
			}
			if last := waits[len(waits)-1]; last > 4*time.Minute {
				t.Fatalf("waits %v exceed the cap", waits)
			}
			if st, reason := e.status(t, tu.ID); st != "unconfirmed" || deref(reason) != "provider_unavailable" {
				t.Fatalf("status = %s %s", st, deref(reason))
			}
			if n := e.mock.Queries(); n != len(waits) {
				t.Fatalf("%d queries for %d checks", n, len(waits))
			}
		})
	}
}

// Daraja's Retry-After is honoured when it asks for longer than the backoff.
func TestVerify_HonoursRetryAfter(t *testing.T) {
	e := setup(t)
	_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: http.StatusTooManyRequests, RetryAfterS: 200})
	e.clk.Advance(payments.DefaultVerifyAfter)
	if d, err := e.svc.Verify(context.Background(), tu.ID); err != nil || d != 200*time.Second {
		t.Fatalf("wait %v err %v, want Daraja's 200s", d, err)
	}
}

// A payment gets at most MaxQueries status queries; then it waits for its deadline without asking.
func TestVerify_StopsQueryingWhenTheBudgetIsSpent(t *testing.T) {
	e := setupWith(t, true, payments.Config{MaxQueries: 2, QueryRetryBase: time.Second, QueryRetryMax: time.Second})
	_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: http.StatusServiceUnavailable})
	e.clk.Advance(payments.DefaultVerifyAfter)
	ctx := context.Background()
	for range 2 {
		d, err := e.svc.Verify(ctx, tu.ID)
		if err != nil || d != time.Second {
			t.Fatalf("wait %v err %v", d, err)
		}
		e.clk.Advance(d)
	}
	d, err := e.svc.Verify(ctx, tu.ID)
	if err != nil || d < 10*time.Minute {
		t.Fatalf("after the budget: wait %v err %v, want until the deadline", d, err)
	}
	if n := e.mock.Queries(); n != 2 {
		t.Fatalf("%d queries, want 2", n)
	}
}

// An extra verify job (a sweep after a lost job) does not ask early: the payment's next check is its own schedule.
// A callback that came after the last query brings the check forward.
func TestVerify_KeepsThePaymentsScheduleUnlessACallbackCame(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: http.StatusServiceUnavailable})
	e.clk.Advance(payments.DefaultVerifyAfter)
	if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != payments.DefaultQueryRetryBase {
		t.Fatal(d, err)
	}
	e.clk.Advance(10 * time.Second)
	if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != payments.DefaultQueryRetryBase-10*time.Second {
		t.Fatalf("an early extra run: wait %v err %v", d, err)
	}
	if n := e.mock.Queries(); n != 1 {
		t.Fatalf("%d queries, want 1", n)
	}
}

// Two workers verifying one payment at once make one query between them (the payment's lease).
func TestVerify_ConcurrentWorkersMakeOneQuery(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, tu := e.startPushed(t, darajamock.Fault{QueryStatus: http.StatusServiceUnavailable})
	e.clk.Advance(payments.DefaultVerifyAfter)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := e.svc.Verify(ctx, tu.ID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := e.mock.Queries(); n != 1 {
		t.Fatalf("%d concurrent queries for one payment, want 1", n)
	}
}

func TestJobs_FailClosedWhenDarajaIsNotConfigured(t *testing.T) {
	e := setupWith(t, false)
	ctx := context.Background()
	user, msisdn := e.player(t)
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, amount_requested_kes, msisdn, idempotency_key, created_at)
		VALUES ($1, 'stk', 100, $2, 'k', $3) RETURNING id::text`, user, msisdn, start).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Push(ctx, id); !errors.Is(err, payments.ErrUnavailable) {
		t.Fatalf("push: %v", err)
	}
	if _, err := e.svc.Verify(ctx, id); !errors.Is(err, payments.ErrUnavailable) {
		t.Fatalf("verify: %v", err)
	}
	// but not for ever: at the deadline it settles without a provider (never sent, so failed)
	e.clk.Advance(payments.DefaultExpiry + time.Second)
	if d, err := e.svc.Verify(ctx, id); err != nil || d != 0 {
		t.Fatalf("verify after the deadline: %v %v", d, err)
	}
	if st, reason := e.status(t, id); st != "failed" || deref(reason) != "push_not_sent" {
		t.Fatalf("status = %s/%s", st, deref(reason))
	}
}

// spend takes amount out of the player's wallet the way a ticket purchase does, so reversals can find it spent.
func (e *env) spend(t *testing.T, user string, amount int64) {
	t.Helper()
	p, err := ledger.TicketPurchase(fmt.Sprintf("00000000-0000-7000-8000-%012d", seq.Add(1)), user, amount)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(context.Background(), e.pool, func(tx pgx.Tx) error {
		_, err := wallet.NewService(ledger.NewStore()).Apply(context.Background(), tx, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) debt(t *testing.T, user string) int64 {
	t.Helper()
	var d int64
	if err := pgx.BeginFunc(context.Background(), e.pool, func(tx pgx.Tx) error {
		var err error
		d, err = wallet.NewService(ledger.NewStore()).Debt(context.Background(), tx, user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *env) receipt(t *testing.T, id string) string {
	t.Helper()
	var r string
	if err := e.pool.QueryRow(context.Background(), `SELECT mpesa_receipt FROM payments.payments WHERE id = $1`, id).Scan(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReverse_TakesBackWhatThePlayerReceivedBooksTheRestAsDebtAndTheNextTopUpRecoversIt(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)
	first := e.topUp(t, user, 100)
	e.pushAndComplete(t) // credited 100
	e.spend(t, user, 60) // 40 left

	res, err := e.svc.Reverse(ctx, e.receipt(t, first.ID), "customer dispute upheld by Safaricom", "operator:test")
	if err != nil {
		t.Fatal(err)
	}
	if res.PaymentID != first.ID || res.UserID != user || res.TakenKES != 40 || res.DebtKES != 60 {
		t.Fatalf("reversal = %+v, want 40 taken and 60 owed", res)
	}
	if st, _ := e.status(t, first.ID); st != "reversed" || e.balance(t, user) != 0 || e.debt(t, user) != 60 {
		t.Fatalf("after reversal: status %s balance %d debt %d", st, e.balance(t, user), e.debt(t, user))
	}
	if got := e.get(t, user, first.ID); got.Status != payments.StatusReversed {
		t.Fatalf("player sees %q", got.Status)
	}

	e.topUp(t, user, 100) // credited 100, of which 60 repays the debt
	e.pushAndComplete(t)
	if b, d := e.balance(t, user), e.debt(t, user); b != 40 || d != 0 {
		t.Fatalf("after the next top-up: balance %d debt %d, want 40 and 0", b, d)
	}
}

func TestReverse_IsRefusedForUnknownUncreditedOrAlreadyReversedPayments(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Reverse(ctx, "NOSUCHRCPT", "x", "operator:test"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("unknown receipt: %v", err)
	}
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	r := e.receipt(t, tu.ID)
	if _, err := e.svc.Reverse(ctx, r, "", "operator:test"); !errors.Is(err, payments.ErrReasonRequired) {
		t.Fatalf("no reason: %v", err)
	}
	if _, err := e.svc.Reverse(ctx, r, "dispute", "operator:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Reverse(ctx, r, "dispute", "operator:test"); !errors.Is(err, payments.ErrNotReversible) {
		t.Fatalf("second reversal: %v", err)
	}
	var audits int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE action = 'payment.topup.reversed' AND actor_type = 'staff' AND actor_id = 'operator:test'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit rows = %d %v", audits, err)
	}
}

func TestResolveUnconfirmed_CreditsFromTheStatementReceiptExactlyOnce(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	e.clk.Advance(payments.DefaultExpiry + time.Second)
	if _, err := e.svc.Verify(ctx, tu.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.status(t, tu.ID); st != "unconfirmed" {
		t.Fatalf("status = %s", st)
	}

	for _, amt := range []int64{0, -5, daraja.MaxSTKAmountKES + 1} {
		if err := e.svc.ResolveUnconfirmed(ctx, tu.ID, "STMT000001", amt, "operator:test"); !errors.Is(err, payments.ErrInvalidAmount) {
			t.Fatalf("amount %d: %v", amt, err)
		}
	}
	if err := e.svc.ResolveUnconfirmed(ctx, tu.ID, "STMT000001", 100, "operator:test"); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, user, tu.ID); got.Status != payments.StatusCredited || e.balance(t, user) != 100 || !e.phoneVerified(t, user) {
		t.Fatalf("payment %+v balance %d phone %v", got, e.balance(t, user), e.phoneVerified(t, user))
	}
	if err := e.svc.ResolveUnconfirmed(ctx, tu.ID, "STMT000001", 100, "operator:test"); !errors.Is(err, payments.ErrNotResolvable) {
		t.Fatalf("second resolve: %v", err)
	}

	// a receipt that already credited a payment cannot credit another
	other, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu2 := e.topUp(t, other, 100)
	e.pushAndComplete(t)
	e.clk.Advance(payments.DefaultExpiry + time.Second)
	if _, err := e.svc.Verify(ctx, tu2.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ResolveUnconfirmed(ctx, tu2.ID, "STMT000001", 100, "operator:test"); !errors.Is(err, payments.ErrReceiptUsed) {
		t.Fatalf("reused receipt: %v", err)
	}
	if err := e.svc.ResolveUnconfirmed(ctx, "0192f000-0000-7000-8000-000000000000", "STMT000002", 100, "operator:test"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatalf("unknown payment: %v", err)
	}
}

func (e *env) reconcile(t *testing.T) payments.Report {
	t.Helper()
	r, err := e.svc.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReconcile_IsCleanAfterNormalTrafficAndListsWhatNeedsAnOperator(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if r := e.reconcile(t); !r.OK || len(r.Mismatches) != 0 {
		t.Fatalf("empty database: %+v", r)
	}
	a, _ := e.player(t)
	paid := e.topUp(t, a, 100)
	e.pushAndComplete(t)
	e.spend(t, a, 90)
	if _, err := e.svc.Reverse(ctx, e.receipt(t, paid.ID), "dispute", "operator:test"); err != nil { // leaves debt
		t.Fatal(err)
	}
	b, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{DropCallback: true})
	lost := e.topUp(t, b, 50)
	e.pushAndComplete(t)
	e.clk.Advance(payments.DefaultExpiry + time.Second)
	if _, err := e.svc.Verify(ctx, lost.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.HandleCallback(ctx, []byte(`{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_orphan","ResultCode":1032,"ResultDesc":"x"}}}`)); err != nil {
		t.Fatal(err)
	}

	r := e.reconcile(t)
	if !r.OK || len(r.Mismatches) != 0 {
		t.Fatalf("normal traffic produced mismatches: %+v", r.Mismatches)
	}
	if got := r.Attention["unconfirmed"]; len(got) != 1 || got[0] != lost.ID {
		t.Fatalf("unconfirmed = %v", got)
	}
	if got := r.Attention["orphan_callbacks"]; len(got) != 1 || got[0] != "ws_CO_orphan" {
		t.Fatalf("orphans = %v", got)
	}
	if got := r.Attention["players_in_debt"]; len(got) != 1 || got[0] != a {
		t.Fatalf("debtors = %v", got)
	}
	if r.Totals["clearing_kes"] != 0 || r.Totals["credited_kes"] != 0 || r.Totals["debt_kes"] != 90 {
		t.Fatalf("totals = %v (the only credited top-up was reversed: 95 received, 90 spent, 5 taken back, 90 owed)", r.Totals)
	}
}

func TestReconcile_FindsACreditedPaymentTheLedgerNeverSaw(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, msisdn := e.player(t)
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, amount_confirmed_kes,
		msisdn, mpesa_receipt, idempotency_key) VALUES ($1, 'stk', 'credited', 100, 100, $2, 'GHOST1', 'k') RETURNING id::text`, user, msisdn).Scan(&id); err != nil {
		t.Fatal(err)
	}
	r := e.reconcile(t)
	if r.OK {
		t.Fatal("a credit without a deposit journal passed reconciliation")
	}
	if got := r.Mismatches["credited_without_deposit"]; len(got) != 1 || got[0] != id {
		t.Fatalf("credited_without_deposit = %v", got)
	}
	if got := r.Mismatches["clearing_vs_credited"]; len(got) != 1 {
		t.Fatalf("clearing_vs_credited = %v", got)
	}
	var stored int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM payments.reconciliation_runs WHERE NOT ok`).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored failing runs = %d %v", stored, err)
	}
}

// Every payments operation must report a failed database call as an error, never as success or "nothing to do".
func TestPayments_DatabaseFailuresAreReportedNotSwallowed(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	cbBody := []byte(`{"Body":{"stkCallback":{"CheckoutRequestID":"ws_CO_x","ResultCode":1032,"ResultDesc":"x"}}}`)
	for name, op := range map[string]func() error{
		"start":     func() error { _, err := e.svc.StartTopUp(dead, user, 100, "dead-key"); return err },
		"get":       func() error { _, err := e.svc.Get(dead, user, tu.ID); return err },
		"push":      func() error { return e.svc.Push(dead, tu.ID) },
		"callback":  func() error { return e.svc.HandleCallback(dead, cbBody) },
		"verify":    func() error { _, err := e.svc.Verify(dead, tu.ID); return err },
		"sweep":     func() error { return e.svc.Sweep(dead) },
		"reconcile": func() error { _, err := e.svc.Reconcile(dead); return err },
		"reverse":   func() error { _, err := e.svc.Reverse(dead, "R1", "x", "operator:t"); return err },
		"resolve":   func() error { return e.svc.ResolveUnconfirmed(dead, tu.ID, "R1", 100, "operator:t") },
	} {
		if err := op(); err == nil {
			t.Errorf("%s: a failed database call was reported as success", name)
		}
	}
}

// account returns the total posted to a ledger account on the side that increases it (debits for an expense, credits
// otherwise).
func (e *env) account(t *testing.T, code string) int64 {
	t.Helper()
	side := "C"
	if code == ledger.ExciseExpense {
		side = "D"
	}
	var n int64
	if err := e.pool.QueryRow(context.Background(), `SELECT COALESCE(sum(e.amount_kes), 0) FROM ledger.ledger_entries e
		JOIN ledger.ledger_accounts a ON a.id = e.account_id WHERE a.code = $1 AND e.direction = $2`, code, side).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// sandbox settles from the callback alone and retries throttled pushes without pausing.
func sandbox(t *testing.T) *env {
	t.Helper()
	return setupWith(t, true, payments.Config{SandboxSettle: true, ThrottleWaits: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}})
}

func TestSandboxSettle_CreditsOnlyRealPaymentsFromTheCallbackAndNeverAsksTheStatusQuery(t *testing.T) {
	cases := map[string]struct {
		fault       darajamock.Fault
		wantStatus  string
		wantBalance int64
		wantProved  bool
	}{
		// a real sandbox payment (2026-10-29: Daisy Irungu's, receipt UJT6YBR9IQ) credits with Safaricom's receipt
		"paid": {wantStatus: "credited", wantBalance: 100, wantProved: true},
		// owner, 2026-10-30: only real payments are credited; a prompt that timed out moved no money
		"timeout callback":   {fault: darajamock.Fault{ResultCode: 1037}, wantStatus: "failed"},
		"wrong pin":          {fault: darajamock.Fault{ResultCode: 2001}, wantStatus: "failed"},
		"cancelled by payer": {fault: darajamock.Fault{ResultCode: 1032}, wantStatus: "cancelled"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := sandbox(t)
			user, _ := e.player(t)
			e.mock.SetNextFault(tc.fault)
			tu := e.topUp(t, user, 100)
			e.pushAndComplete(t)
			if st, _ := e.status(t, tu.ID); st != tc.wantStatus {
				t.Fatalf("status = %s, want %s", st, tc.wantStatus)
			}
			if b := e.balance(t, user); b != tc.wantBalance {
				t.Fatalf("balance = %d, want %d", b, tc.wantBalance)
			}
			if tc.wantStatus == "credited" && strings.HasPrefix(e.receipt(t, tu.ID), "SANDBOX-") {
				t.Fatalf("receipt %q is not Safaricom's", e.receipt(t, tu.ID))
			}
			if e.phoneVerified(t, user) != tc.wantProved {
				t.Fatalf("phone proved = %v, want %v", !tc.wantProved, tc.wantProved)
			}
			if n := e.mock.Queries(); n != 0 {
				t.Fatalf("%d status queries in sandbox settlement", n)
			}
		})
	}
}

// With sandbox settlement the status query is never asked (DARAJA_SANDBOX_SETTLE=true): the sandbox throttles it and
// answers 500.002.1001. Without a callback the top-up waits, checking the database only, and at its deadline is
// unconfirmed: nothing credited, the record kept for a late callback, the player's receipt or an operator.
func TestSandboxSettle_WithoutACallbackNoQueryIsAskedAndTheTopUpIsUnconfirmedAtTheDeadline(t *testing.T) {
	e := sandbox(t)
	ctx := context.Background()
	user, tu := e.startPushed(t, darajamock.Fault{DropCallback: true})
	if err := e.mock.Complete(ctx, e.mock.Pushes()[0].CheckoutRequestID); err != nil { // paid, but no callback comes
		t.Fatal(err)
	}
	var waited time.Duration
	for range 200 { // a database re-read every 10 s for 15 minutes
		d, err := e.svc.Verify(ctx, tu.ID)
		if err != nil {
			t.Fatal(err)
		}
		if d == 0 {
			break
		}
		if d > payments.DefaultVerifyAfter {
			t.Fatalf("waited %v between checks", d)
		}
		if st, _ := e.status(t, tu.ID); waited <= payments.DefaultExpiry && st != "stk_sent" {
			t.Fatalf("settled %s before the deadline", st)
		}
		waited += d
		e.clk.Advance(d)
	}
	if n := e.mock.Queries(); n != 0 {
		t.Fatalf("%d status queries in sandbox settlement", n)
	}
	if st, reason := e.status(t, tu.ID); st != "unconfirmed" || deref(reason) != "no_callback" || e.balance(t, user) != 0 {
		t.Fatalf("status = %s/%s, balance %d: want unconfirmed/no_callback and nothing credited", st, deref(reason), e.balance(t, user))
	}
	if waited < payments.DefaultExpiry {
		t.Fatalf("settled after %v, before the deadline", waited)
	}
	// running the expiry again changes nothing
	for range 3 {
		if d, err := e.svc.Verify(ctx, tu.ID); err != nil || d != 0 {
			t.Fatal(d, err)
		}
	}
	if st, _ := e.status(t, tu.ID); st != "unconfirmed" || e.balance(t, user) != 0 {
		t.Fatal("a repeated expiry changed the outcome")
	}
	// Safaricom's late callback still settles it, with its own receipt
	cp := e.mock.Pushes()[0]
	if err := e.svc.HandleCallback(ctx, stkCallback(cp.CheckoutRequestID, 100, e.mock.ReceiptOf(cp.CheckoutRequestID), cp.MSISDN)); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.status(t, tu.ID); st != "credited" || e.balance(t, user) != 100 {
		t.Fatalf("late callback: status %s balance %d", st, e.balance(t, user))
	}
	if n := e.mock.Queries(); n != 0 {
		t.Fatalf("%d status queries", n)
	}
}

// Sandbox settlement validates the callback against the top-up: a different amount, an invalid receipt or a receipt
// already used credits nothing; a duplicate callback credits once.
func TestSandboxSettle_OnlyACallbackThatDescribesTheTopUpCredits(t *testing.T) {
	ctx := context.Background()
	e := sandbox(t)
	user, tu := e.startPushed(t, darajamock.Fault{DropCallback: true})
	checkout := e.mock.Pushes()[0].CheckoutRequestID
	msisdn := e.mock.Pushes()[0].MSISDN
	for name, body := range map[string][]byte{
		"amount mismatch": stkCallback(checkout, 99, "QJ7XK2M9PL", msisdn),
	} {
		if err := e.svc.HandleCallback(ctx, body); err != nil {
			t.Fatal(name, err)
		}
	}
	e.run(t)
	if st, reason := e.status(t, tu.ID); st != "unconfirmed" || deref(reason) != "amount_mismatch" || e.balance(t, user) != 0 {
		t.Fatalf("status = %s/%s balance %d", st, deref(reason), e.balance(t, user))
	}

	e2 := sandbox(t)
	user2, tu2 := e2.startPushed(t, darajamock.Fault{DropCallback: true})
	c2 := e2.mock.Pushes()[0]
	if err := e2.svc.HandleCallback(ctx, stkCallback(c2.CheckoutRequestID, 100, "not-a-receipt", c2.MSISDN)); err != nil {
		t.Fatal(err)
	}
	e2.run(t)
	if st, reason := e2.status(t, tu2.ID); st != "unconfirmed" || deref(reason) != "receipt_invalid" || e2.balance(t, user2) != 0 {
		t.Fatalf("invalid receipt: status = %s/%s balance %d", st, deref(reason), e2.balance(t, user2))
	}

	e3 := sandbox(t)
	user3, _ := e3.player(t)
	e3.mock.SetNextFault(darajamock.Fault{DuplicateCallback: true})
	tu3 := e3.topUp(t, user3, 100)
	e3.pushAndComplete(t)
	for range 3 { // Safaricom repeats itself, and jobs run again
		cp := e3.mock.Pushes()[0]
		if err := e3.svc.HandleCallback(ctx, stkCallback(cp.CheckoutRequestID, 100, e3.mock.ReceiptOf(cp.CheckoutRequestID), cp.MSISDN)); err != nil {
			t.Fatal(err)
		}
		if _, err := e3.svc.Verify(ctx, tu3.ID); err != nil {
			t.Fatal(err)
		}
	}
	e3.run(t)
	if st, _ := e3.status(t, tu3.ID); st != "credited" || e3.balance(t, user3) != 100 {
		t.Fatalf("duplicates: status %s balance %d, want credited once", st, e3.balance(t, user3))
	}
	if n := e3.mock.Queries(); n != 0 {
		t.Fatalf("%d queries", n)
	}
}

func TestSandboxSettle_IsOffByDefault(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{ResultCode: 1037})
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if st, _ := e.status(t, tu.ID); st != "failed" || e.balance(t, user) != 0 {
		t.Fatalf("a timed-out prompt was settled %s with balance %d", st, e.balance(t, user))
	}
}

func TestPush_AThrottledPushIsAskedAgainBecauseNoPromptWasSent(t *testing.T) {
	e := sandbox(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{ThrottlePushes: 2})
	tu := e.topUp(t, user, 100)
	e.run(t)
	if st, _ := e.status(t, tu.ID); st != "stk_sent" {
		t.Fatalf("status = %s", st)
	}
	if n := len(e.mock.Pushes()); n != 1 {
		t.Fatalf("%d prompts sent, want 1", n)
	}
}

func TestPush_APushThrottledEveryTimeFailsWithoutAPrompt(t *testing.T) {
	e := sandbox(t)
	user, _ := e.player(t)
	e.mock.SetNextFault(darajamock.Fault{ThrottlePushes: 10})
	tu := e.topUp(t, user, 100)
	e.run(t)
	if st, reason := e.status(t, tu.ID); st != "failed" || reason == nil || *reason != "push_throttled" {
		t.Fatalf("status = %s %v", st, reason)
	}
	if n := len(e.mock.Pushes()); n != 0 {
		t.Fatalf("%d prompts sent", n)
	}
}

func TestTopUp_ANewPromptWaitsOutTheCooldownAndSaysHowLong(t *testing.T) {
	e := setupWith(t, true, payments.Config{TopUpCooldown: 2 * time.Minute})
	ctx := context.Background()
	user, _ := e.player(t)
	if w, err := e.svc.TopUpWait(ctx, user); err != nil || w != 0 {
		t.Fatalf("before any top-up: wait %v err %v", w, err)
	}
	e.topUp(t, user, 100)
	e.clk.Advance(30 * time.Second)
	if w, err := e.svc.TopUpWait(ctx, user); err != nil || w != 90*time.Second {
		t.Fatalf("30 s later: wait %v err %v, want 1m30s", w, err)
	}
	_, err := e.svc.StartTopUp(ctx, user, 100, "too-soon")
	var ce *payments.CooldownError
	if !errors.As(err, &ce) || ce.Wait != 90*time.Second {
		t.Fatalf("err = %v, want a cooldown of 1m30s", err)
	}
	other, _ := e.player(t) // another player is not held back
	e.topUp(t, other, 100)
	e.clk.Advance(90 * time.Second)
	if w, _ := e.svc.TopUpWait(ctx, user); w != 0 {
		t.Fatalf("after the cooldown: wait %v", w)
	}
	e.topUp(t, user, 100)
}

// SEC-04 / ADR 0028: the database refuses what the code must never do, whoever runs the statement.
func TestPayments_TheDatabaseRefusesIllegalTransitionsAndRewritesOfWhatMpesaSaid(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	e.pushAndComplete(t)
	if st, _ := e.status(t, tu.ID); st != "credited" {
		t.Fatalf("status = %s", st)
	}
	refused := func(sql string, args ...any) {
		t.Helper()
		_, err := e.pool.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		// restrict_violation from the trigger; a DELETE is refused earlier by the grants (insufficient_privilege)
		if !errors.As(err, &pgErr) || (pgErr.Code != "23001" && pgErr.Code != "42501") {
			t.Errorf("%s: err = %v, want restrict_violation", sql, err)
		}
	}
	refused(`UPDATE payments.payments SET status = 'failed' WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET status = 'stk_sent' WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET amount_confirmed_kes = 100000 WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET mpesa_receipt = 'OTHER00001' WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET raw_callback = '{}' WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET amount_requested_kes = 5 WHERE id = $1`, tu.ID)
	refused(`UPDATE payments.payments SET checkout_request_id = 'ws_CO_other' WHERE id = $1`, tu.ID)
	refused(`DELETE FROM payments.payments WHERE id = $1`, tu.ID)

	// a failed top-up can still be credited when M-Pesa shows it was paid, but never be pushed again
	tu2 := e.topUp(t, user, 50)
	if _, err := e.pool.Exec(ctx, `UPDATE payments.payments SET status = 'failed' WHERE id = $1`, tu2.ID); err != nil {
		t.Fatal(err)
	}
	refused(`UPDATE payments.payments SET status = 'initiated' WHERE id = $1`, tu2.ID)
	refused(`UPDATE payments.payments SET status = 'reversed', reversed_at = now(), reversal_reason = 'x' WHERE id = $1`, tu2.ID)
	if _, err := e.pool.Exec(ctx, `UPDATE payments.payments SET status = 'unconfirmed' WHERE id = $1`, tu2.ID); err != nil {
		t.Fatalf("an uncredited top-up may be corrected: %v", err)
	}
}

// pushGuard holds STK pushes back the first refuse times (as the shared limiter or an open circuit does).
type pushGuard struct{ refuse atomic.Int32 }

func (g *pushGuard) Acquire(_ context.Context, op daraja.Op) (func(daraja.Outcome), error) {
	if op == daraja.OpSTKPush && g.refuse.Add(-1) >= 0 {
		return nil, daraja.Refused(op, daraja.CatNotSent, time.Millisecond, "circuit open")
	}
	return func(daraja.Outcome) {}, nil
}

// A push the limiter holds back never left: it is asked again while the customer waits, and if it still cannot go it
// fails as never sent (nothing could have been taken). One let out in time goes out once.
func TestPush_APushHeldBackHereIsAskedAgainThenFailsAsNeverSent(t *testing.T) {
	e := sandbox(t)
	g := &pushGuard{}
	g.refuse.Store(100)
	e.client.WithGuard(g)
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	e.run(t)
	if st, reason := e.status(t, tu.ID); st != "failed" || deref(reason) != "push_not_sent" || len(e.mock.Pushes()) != 0 {
		t.Fatalf("status = %s/%s, %d prompts", st, deref(reason), len(e.mock.Pushes()))
	}
	if got := e.get(t, user, tu.ID); got.Reason != payments.ReasonMpesaBusy {
		t.Fatalf("player sees %q", got.Reason)
	}

	g.refuse.Store(2) // held back twice, then let out
	e.clk.Advance(time.Hour)
	tu2 := e.topUp(t, user, 100)
	e.run(t)
	if st, _ := e.status(t, tu2.ID); st != "stk_sent" || len(e.mock.Pushes()) != 1 {
		t.Fatalf("status = %s, %d prompts, want stk_sent and 1", st, len(e.mock.Pushes()))
	}
}

// However many push jobs run for one top-up, and however often, one prompt reaches the phone.
func TestPush_ConcurrentAndRepeatedPushJobsSendOnePrompt(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	tu := e.topUp(t, user, 100)
	e.q.take()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := e.svc.Push(context.Background(), tu.ID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := e.svc.Push(context.Background(), tu.ID); err != nil { // a job retried by hand afterwards
		t.Fatal(err)
	}
	if n := len(e.mock.Pushes()); n != 1 {
		t.Fatalf("%d prompts, want 1", n)
	}
}

// Identical requests racing with one idempotency key make one payment and one push job.
func TestTopUp_ConcurrentRequestsWithOneKeyMakeOnePayment(t *testing.T) {
	e := setup(t)
	user, _ := e.player(t)
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			tu, err := e.svc.StartTopUp(context.Background(), user, 100, "race")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- tu.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("%d payments for one key", len(seen))
	}
	if n := len(e.q.take()); n != 1 {
		t.Fatalf("%d push jobs, want 1", n)
	}
}

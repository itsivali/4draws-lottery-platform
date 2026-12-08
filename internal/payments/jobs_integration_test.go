//go:build integration

package payments_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/db"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/rg"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second) //nolint:forbidigo // test polling deadline
	for !ok() {
		if time.Now().After(deadline) { //nolint:forbidigo // test polling deadline
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond) //nolint:forbidigo // polling helper
	}
}

// The job wiring end to end: real River workers push, verify on the callback and credit; the reconcile and sweep
// jobs run from the queue.
func TestJobs_ATopUpIsSettledByTheQueueAlone(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_worker")
	clk := clock.Postgres{}
	aw := audit.NewWriter()

	var svc *payments.Service
	cb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := svc.HandleCallback(r.Context(), raw); err != nil {
			t.Errorf("callback: %v", err)
		}
	}))
	t.Cleanup(cb.Close)
	mock := darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", HTTPClient: cb.Client()})
	mock.AutoComplete(ctx, 0)
	ms := httptest.NewServer(mock)
	t.Cleanup(ms.Close)
	dc, err := daraja.New(daraja.Config{BaseURL: ms.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", CallbackURL: cb.URL},
		ms.Client(), clock.Wall{})
	if err != nil {
		t.Fatal(err)
	}

	insertOnly, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: db.RiverSchema})
	if err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	ids := identity.NewService(pool, clk, nil, aw, identity.Config{AuthKey: []byte("0123456789abcdef0123456789abcdef")})
	svc = payments.NewService(pool, clk, dc, payments.NewRiverEnqueuer(insertOnly), ids,
		rg.NewService(pool, clk, aw, rg.Config{CoolingOff: 24 * time.Hour}), wallet.NewService(ls), ls, aw, payments.Config{})

	workers := river.NewWorkers()
	payments.AddWorkers(workers, svc)
	wc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: db.RiverSchema, Workers: workers, PeriodicJobs: payments.PeriodicJobs(),
		// no jittered start-up for the scheduler and periodic jobs, and quick polling: under -race on a busy runner the
		// defaults could use up the whole wait (a scheduled verify job waits for the leader's scheduler)
		TestOnly: true, FetchPollInterval: 100 * time.Millisecond,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wc.Stop(context.Background()) })

	user, msisdn := "", "254700000999"
	if err := pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash)
		VALUES ($1, 'verified', 'jobs-test', 'x') RETURNING id::text`, msisdn).Scan(&user); err != nil {
		t.Fatal(err)
	}
	tu, err := svc.StartTopUp(ctx, user, 200, "jobs-key")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the top-up to be credited by the workers", func() bool {
		got, err := svc.Get(ctx, user, tu.ID)
		return err == nil && got.Status == payments.StatusCredited
	})

	runs := func() int {
		var n int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM payments.reconciliation_runs WHERE ok`).Scan(&n)
		return n
	}
	waitFor(t, "the reconcile job that runs on start", func() bool { return runs() >= 1 })
	before := runs()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := insertOnly.InsertTx(ctx, tx, payments.ReconcileArgs{}, nil); err != nil {
			return err
		}
		_, err := insertOnly.InsertTx(ctx, tx, payments.SweepArgs{}, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an enqueued reconcile job", func() bool { return runs() > before })
	var swept int
	waitFor(t, "the sweep job", func() bool {
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM river.river_job WHERE kind = 'payments.sweep' AND state = 'completed'`).Scan(&swept)
		return swept >= 1
	})
}

// One verify job per payment, whatever asked for it; a callback brings the waiting one forward (2026-10-30: three
// chains per payment tripled the status queries Daraja throttles).
func TestJobs_APaymentHasOneVerifyJobAndACallbackBringsItForward(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_worker")
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: db.RiverSchema})
	if err != nil {
		t.Fatal(err)
	}
	enq := payments.NewRiverEnqueuer(rc)
	const id = "01a19000-0000-7000-8000-000000000001"
	in := func(f func(tx pgx.Tx) error) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, f); err != nil {
			t.Fatal(err)
		}
	}
	// the verify job after the push, snoozed until the customer could have answered
	in(func(tx pgx.Tx) error {
		_, err := rc.InsertTx(ctx, tx, payments.VerifyArgs{PaymentID: id, Source: payments.AfterPush},
			&river.InsertOpts{ScheduledAt: time.Now().Add(time.Hour), UniqueOpts: river.UniqueOpts{ByArgs: true}}) //nolint:forbidigo // river schedules by wall time
		return err
	})
	in(func(tx pgx.Tx) error { return enq.EnqueueVerify(ctx, tx, id, payments.FromSweep) })
	in(func(tx pgx.Tx) error { return enq.EnqueueVerify(ctx, tx, id, payments.AfterCallback) })
	var n int
	var due bool
	if err := pool.QueryRow(ctx, `SELECT count(*), bool_and(scheduled_at <= now()) FROM river.river_job
		WHERE kind = 'payments.stk_verify' AND args->>'payment_id' = $1`, id).Scan(&n, &due); err != nil {
		t.Fatal(err)
	}
	if n != 1 || !due {
		t.Fatalf("%d verify jobs, due now = %v; want one, brought forward by the callback", n, due)
	}
}

// The receipt-claim journey on the real queue (owner, 2026-10-31): a top-up the customer paid whose callback never
// came settles unconfirmed; the receipt the player types in is checked by the claim job through Transaction Status
// and credited only on M-Pesa's answer. A claim met by an M-Pesa outage stays open and its job is snoozed, not
// dropped: the queue asks again.
func TestJobs_AClaimedReceiptIsCheckedByTheQueue(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_worker")
	clk := clock.Postgres{}
	aw := audit.NewWriter()

	var svc *payments.Service
	cb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var err error
		switch r.URL.Path {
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
	mock := darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
		C2BShortCode: "600982", Initiator: "testapi", SecurityCredential: "cred", HTTPClient: cb.Client()})
	mock.AutoComplete(ctx, 0)
	ms := httptest.NewServer(mock)
	t.Cleanup(ms.Close)
	dc, err := daraja.New(daraja.Config{BaseURL: ms.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", CallbackURL: cb.URL},
		ms.Client(), clock.Wall{})
	if err != nil {
		t.Fatal(err)
	}
	if dc, err = dc.WithC2B(daraja.C2BConfig{ShortCode: "600982", Initiator: "testapi", SecurityCredential: "cred",
		ResultURL: cb.URL + "/status-result", TimeoutURL: cb.URL + "/status-timeout"}); err != nil {
		t.Fatal(err)
	}
	if err := dc.RegisterC2BURLs(ctx, cb.URL+"/validate", cb.URL+"/confirm", daraja.C2BCancelOnTimeout); err != nil {
		t.Fatal(err)
	}

	insertOnly, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: db.RiverSchema})
	if err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	ids := identity.NewService(pool, clk, nil, aw, identity.Config{AuthKey: []byte("0123456789abcdef0123456789abcdef")})
	// short waits so the prompt settles unconfirmed within the test
	cfg := payments.Config{ShortCode: "174379", VerifyAfter: 200 * time.Millisecond, Expiry: time.Second}
	svc = payments.NewService(pool, clk, dc, payments.NewRiverEnqueuer(insertOnly), ids,
		rg.NewService(pool, clk, aw, rg.Config{CoolingOff: 24 * time.Hour}), wallet.NewService(ls), ls, aw, cfg).
		WithC2B(dc, payments.C2BConfig{ShortCode: "600982", MaxStatusRequests: 3})

	workers := river.NewWorkers()
	payments.AddWorkers(workers, svc)
	wc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: db.RiverSchema, Workers: workers, Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
		// no jittered start-up for the scheduler and periodic jobs, and quick polling: under -race on a busy runner the
		// defaults could use up the whole wait (a scheduled verify job waits for the leader's scheduler)
		TestOnly: true, FetchPollInterval: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wc.Stop(context.Background()) })

	user, msisdn := "", "254700000998"
	if err := pool.QueryRow(ctx, `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash)
		VALUES ($1, 'verified', 'jobs-claim-test', 'x') RETURNING id::text`, msisdn).Scan(&user); err != nil {
		t.Fatal(err)
	}
	balance := func() int64 {
		var b int64
		_ = pool.QueryRow(ctx, `SELECT coalesce((SELECT balance_kes FROM wallet.wallets WHERE user_id = $1), 0)`, user).Scan(&b)
		return b
	}
	unconfirmed := func(key string) payments.TopUp {
		t.Helper()
		before := balance()
		mock.SetNextFault(darajamock.Fault{DropCallback: true})
		tu, err := svc.StartTopUp(ctx, user, 100, key)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the uncalled-back top-up to settle unconfirmed", func() bool {
			got, err := svc.Get(ctx, user, tu.ID)
			return err == nil && got.Status != payments.StatusPending
		})
		if got, _ := svc.Get(ctx, user, tu.ID); got.Status != payments.StatusUnconfirmed || balance() != before {
			t.Fatalf("top-up %+v, balance %d: credited without a callback", got, balance())
		}
		return tu
	}

	tu := unconfirmed("claim-key-1")
	pushes := mock.Pushes()
	receipt := mock.ReceiptOf(pushes[len(pushes)-1].CheckoutRequestID)
	if _, err := svc.ClaimReceipt(ctx, user, tu.ID, receipt); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the claim job to credit the confirmed receipt", func() bool {
		got, err := svc.Get(ctx, user, tu.ID)
		return err == nil && got.Status == payments.StatusCredited
	})
	if got, _ := svc.Get(ctx, user, tu.ID); got.Claim == nil || got.Claim.Status != payments.ClaimConfirmed || balance() != 100 {
		t.Fatalf("claim %+v balance %d", got.Claim, balance())
	}

	// M-Pesa down for the second claim: the job snoozes and the queue asks again; nothing is credited meanwhile
	tu2 := unconfirmed("claim-key-2")
	mock.SetNextC2BFault(darajamock.C2BFault{DropConfirmation: true, StatusHTTP: http.StatusServiceUnavailable})
	down, err := mock.Pay(ctx, 100, msisdn, msisdn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ClaimReceipt(ctx, user, tu2.ID, down); err != nil {
		t.Fatal(err)
	}
	asked := func() int {
		n := 0
		for _, r := range mock.StatusRequests() {
			if r == down {
				n++
			}
		}
		return n
	}
	waitFor(t, "the snoozed claim job to ask M-Pesa again", func() bool { return asked() >= 2 })
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM river.river_job WHERE kind = 'payments.claim_check' AND args->>'payment_id' = $1`, tu2.ID).Scan(&state); err != nil ||
		(state != "scheduled" && state != "running" && state != "available") {
		t.Fatalf("claim job state %q (%v): an outage must not end the job", state, err)
	}
	if got, _ := svc.Get(ctx, user, tu2.ID); got.Status == payments.StatusCredited || got.Claim == nil || got.Claim.Status != payments.ClaimClaimed || balance() != 100 {
		t.Fatalf("second top-up %+v claim %+v balance %d", got, got.Claim, balance())
	}
}

// queueEnv runs top-ups through real River workers against the mock, on the wall clock, with short deadlines.
func queueEnv(t *testing.T, cfg payments.Config) (*payments.Service, *darajamock.Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool := testpg.Pool(t, "app_worker")
	clk := clock.Postgres{}
	aw := audit.NewWriter()
	var svc *payments.Service
	cb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := svc.HandleCallback(r.Context(), raw); err != nil {
			t.Errorf("callback: %v", err)
		}
	}))
	t.Cleanup(cb.Close)
	mock := darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", HTTPClient: cb.Client()})
	ms := httptest.NewServer(mock)
	t.Cleanup(ms.Close)
	dc, err := daraja.New(daraja.Config{BaseURL: ms.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk", CallbackURL: cb.URL},
		ms.Client(), clock.Wall{})
	if err != nil {
		t.Fatal(err)
	}
	insertOnly, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: db.RiverSchema})
	if err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	ids := identity.NewService(pool, clk, nil, aw, identity.Config{AuthKey: []byte("0123456789abcdef0123456789abcdef")})
	svc = payments.NewService(pool, clk, dc, payments.NewRiverEnqueuer(insertOnly), ids,
		rg.NewService(pool, clk, aw, rg.Config{CoolingOff: 24 * time.Hour}), wallet.NewService(ls), ls, aw, cfg)
	workers := river.NewWorkers()
	payments.AddWorkers(workers, svc)
	wc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: db.RiverSchema, Workers: workers, TestOnly: true, FetchPollInterval: 100 * time.Millisecond,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wc.Stop(context.Background()) })
	return svc, mock, pool
}

func queuePlayer(t *testing.T, pool *pgxpool.Pool, msisdn string) string {
	t.Helper()
	var user string
	if err := pool.QueryRow(context.Background(), `INSERT INTO identity.users (msisdn, kyc_status, national_id_hash, password_hash)
		VALUES ($1, 'verified', $2, 'x') RETURNING id::text`, msisdn, []byte("q-"+msisdn)).Scan(&user); err != nil {
		t.Fatal(err)
	}
	return user
}

// verifyJob is the payment's verify job: its state and the errors River recorded on it.
func verifyJob(t *testing.T, pool *pgxpool.Pool, paymentID string) (state string, errs int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `SELECT state::text, coalesce(array_length(errors, 1), 0) FROM river.river_job
		WHERE kind = 'payments.stk_verify' AND args->>'payment_id' = $1`, paymentID).Scan(&state, &errs); err != nil {
		t.Fatal(err)
	}
	return state, errs
}

// The incident of 2026-12-07: Daraja answers every status query with 500.002.1001. The verify job backs off, stops
// asking at the payment's deadline, settles it unconfirmed and completes: it does not retry for hours, and no query
// follows the deadline.
func TestJobs_AVerifyJobEndsAtTheDeadlineWhileDarajaIsDown(t *testing.T) {
	svc, mock, pool := queueEnv(t, payments.Config{VerifyAfter: 300 * time.Millisecond, Expiry: 3 * time.Second,
		QueryRetryBase: 200 * time.Millisecond, QueryRetryMax: 400 * time.Millisecond, MaxQueries: 100})
	ctx := context.Background()
	user := queuePlayer(t, pool, "254700000771")
	mock.SetNextFault(darajamock.Fault{QueryStatus: http.StatusInternalServerError})
	tu, err := svc.StartTopUp(ctx, user, 100, "outage")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the top-up to settle at its deadline", func() bool {
		got, err := svc.Get(ctx, user, tu.ID)
		return err == nil && got.Status != payments.StatusPending
	})
	got, _ := svc.Get(ctx, user, tu.ID)
	if got.Status != payments.StatusUnconfirmed || got.Reason != payments.ReasonMpesaUnavailable || got.AmountConfirmedKES != nil {
		t.Fatalf("payment = %+v, want unconfirmed (M-Pesa unavailable) and nothing credited", got)
	}
	waitFor(t, "the verify job to complete", func() bool { st, _ := verifyJob(t, pool, tu.ID); return st == "completed" })
	if _, errs := verifyJob(t, pool, tu.ID); errs != 0 {
		t.Fatalf("the verify job failed %d times: an outage is a snooze, not a job error", errs)
	}
	queries := mock.Queries()
	if queries == 0 {
		t.Fatal("no status query was asked before the deadline")
	}
	time.Sleep(time.Second)
	if n := mock.Queries(); n != queries {
		t.Fatalf("%d status queries after the payment settled", n-queries)
	}
}

// Sandbox settlement through the queue: no callback, no status query, unconfirmed at the deadline, the job completed.
func TestJobs_SandboxSettlementNeverQueriesAndEndsAtTheDeadline(t *testing.T) {
	svc, mock, pool := queueEnv(t, payments.Config{SandboxSettle: true, VerifyAfter: 300 * time.Millisecond, Expiry: 2 * time.Second})
	ctx := context.Background()
	user := queuePlayer(t, pool, "254700000772")
	mock.SetNextFault(darajamock.Fault{DropCallback: true})
	tu, err := svc.StartTopUp(ctx, user, 100, "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the top-up to settle at its deadline", func() bool {
		got, err := svc.Get(ctx, user, tu.ID)
		return err == nil && got.Status != payments.StatusPending
	})
	if got, _ := svc.Get(ctx, user, tu.ID); got.Status != payments.StatusUnconfirmed || got.Reason != payments.ReasonNoReply {
		t.Fatalf("payment = %+v", got)
	}
	waitFor(t, "the verify job to complete", func() bool { st, _ := verifyJob(t, pool, tu.ID); return st == "completed" })
	if n := mock.Queries(); n != 0 {
		t.Fatalf("%d status queries in sandbox settlement", n)
	}
}

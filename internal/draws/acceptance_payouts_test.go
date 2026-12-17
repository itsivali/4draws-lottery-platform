//go:build integration

package draws_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/identity"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajamock"
	"github.com/itsivali/4draws-lottery-platform/internal/payouts"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// prizePayer pays approved prizes through the payout service against Daraja's B2C mock, as the worker does: the
// acceptance run's last step (AT-30). Callbacks arrive through the API's database role, as in production.
type prizePayer struct {
	svc, hooks *payouts.Service
	mock       *darajamock.Server
	q          *payoutQueue
	pool       *pgxpool.Pool
	clk        interface {
		Advance(time.Duration)
	}
}

type payoutQueue struct {
	mu   sync.Mutex
	jobs [][2]string
}

func (q *payoutQueue) EnqueueSend(_ context.Context, _ pgx.Tx, id string) error {
	return q.add("send", id)
}
func (q *payoutQueue) EnqueueVerify(_ context.Context, _ pgx.Tx, id string, _ payouts.Source) error {
	return q.add("verify", id)
}
func (q *payoutQueue) add(kind, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, [2]string{kind, id})
	return nil
}
func (q *payoutQueue) take() [][2]string {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.jobs
	q.jobs = nil
	return j
}

func newPrizePayer(t *testing.T, e *env) *prizePayer {
	t.Helper()
	apiCfg := e.pool.Config().Copy()
	apiCfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE app_api")
		return err
	}
	api, err := pgxpool.NewWithConfig(context.Background(), apiCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	p := &prizePayer{q: &payoutQueue{}, pool: e.pool, clk: e.clk}
	aw, ls := audit.NewWriter(), ledger.NewStore()
	build := func(pool *pgxpool.Pool, d payouts.Daraja) *payouts.Service {
		ids := identity.NewService(pool, e.clk, nil, aw, identity.Config{AuthKey: []byte("0123456789abcdef0123456789abcdef")})
		return payouts.NewService(pool, e.clk, d, p.q, ids, wallet.NewService(ls), ls, aw, payouts.Config{MaxStatusRequests: 3}, wallet.ErrInsufficientFunds)
	}
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		kind := map[string]string{"/result": payouts.CallbackResult, "/timeout": payouts.CallbackTimeout,
			"/status-result": payouts.CallbackStatusResult, "/status-timeout": payouts.CallbackStatusTimeout}[r.URL.Path]
		if err := p.hooks.HandleCallback(r.Context(), kind, raw); err != nil {
			t.Errorf("%s: %v", r.URL.Path, err)
		}
	}))
	t.Cleanup(hooks.Close)
	p.mock = darajamock.New(darajamock.Options{ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
		Initiator: "testapi", SecurityCredential: "cred", B2CShortCode: "600992", HTTPClient: hooks.Client()})
	ms := httptest.NewServer(p.mock)
	t.Cleanup(ms.Close)
	c, err := daraja.New(daraja.Config{BaseURL: ms.URL, ConsumerKey: "ck", ConsumerSecret: "cs", ShortCode: "174379", Passkey: "pk",
		CallbackURL: hooks.URL + "/stk"}, ms.Client(), e.clk)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = c.WithB2C(daraja.B2CConfig{ShortCode: "600992", Initiator: "testapi", SecurityCredential: "cred", ResultURL: hooks.URL + "/result",
		TimeoutURL: hooks.URL + "/timeout", StatusResultURL: hooks.URL + "/status-result", StatusTimeoutURL: hooks.URL + "/status-timeout"}); err != nil {
		t.Fatal(err)
	}
	p.svc, p.hooks = build(e.pool, c), build(api, c)
	return p
}

// settle runs the queued sends and verifications until every prize payout of the draw has an outcome; it returns the
// outcomes by payout id.
func (p *prizePayer) settle(t *testing.T, drawID string) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	for range 60 {
		p.mock.Flush()
		for _, j := range p.q.take() {
			var err error
			if j[0] == "send" {
				err = p.svc.Send(ctx, j[1])
			} else {
				_, err = p.svc.Verify(ctx, j[1])
			}
			if err != nil {
				t.Fatalf("%s %s: %v", j[0], j[1], err)
			}
		}
		p.mock.Flush()
		rows, err := p.pool.Query(ctx, `SELECT p.id::text, p.status FROM payouts.payouts p JOIN draws.draw_results r ON r.id = p.draw_result_id
			WHERE r.draw_id = $1`, drawID)
		if err != nil {
			t.Fatal(err)
		}
		open := false
		for rows.Next() {
			var id, st string
			if err := rows.Scan(&id, &st); err != nil {
				t.Fatal(err)
			}
			out[id] = st
			switch st {
			case "succeeded", "failed", "manual", "held":
			default:
				open = true
				if _, err := p.svc.Verify(ctx, id); err != nil {
					t.Fatalf("verify %s: %v", id, err)
				}
			}
		}
		rows.Close()
		if !open && len(out) > 0 {
			return out
		}
		p.clk.Advance(payouts.DefaultResultWait + time.Second)
	}
	t.Fatalf("prize payouts of %s never settled: %v", drawID, out)
	return nil
}

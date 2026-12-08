//go:build integration

package darajaguard_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/darajaguard"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testvalkey"
)

func fast() darajaguard.Config {
	return darajaguard.Config{
		Global:           darajaguard.Limit{Rate: 1000, Burst: 1000},
		Ops:              map[daraja.Op]darajaguard.Limit{daraja.OpSTKQuery: {Rate: 1000, Burst: 1000}, daraja.OpSTKPush: {Rate: 1000, Burst: 1000}},
		MaxInFlight:      100,
		ThrottleCooldown: 300 * time.Millisecond,
		BreakerFailures:  3,
		BreakerWindow:    10 * time.Second,
		BreakerOpen:      300 * time.Millisecond,
	}
}

// Two instances sharing Valkey share one budget: together they let out no more than the bucket holds.
func TestGuard_InstancesShareOneRateLimit(t *testing.T) {
	srv := testvalkey.Start(t)
	cfg := fast()
	cfg.Ops = map[daraja.Op]darajaguard.Limit{daraja.OpSTKQuery: {Rate: 0.01, Burst: 5}}
	a, b := darajaguard.New(srv.Client(t), cfg), darajaguard.New(srv.Client(t), cfg)
	var allowed, throttled atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		g := a
		if i%2 == 1 {
			g = b
		}
		wg.Go(func() {
			done, err := g.Acquire(context.Background(), daraja.OpSTKQuery)
			switch {
			case err == nil:
				allowed.Add(1)
				done(daraja.Outcome{HTTPStatus: 200})
			case errors.Is(err, daraja.ErrThrottled) && errors.Is(err, daraja.ErrNotSent) && daraja.RetryAfterOf(err) > 0:
				throttled.Add(1)
			default:
				t.Errorf("err = %v", err)
			}
		})
	}
	wg.Wait()
	if allowed.Load() != 5 || throttled.Load() != 35 {
		t.Fatalf("allowed %d throttled %d, want 5 and 35", allowed.Load(), throttled.Load())
	}
	// another operation has its own bucket (only the global one is shared)
	if done, err := a.Acquire(context.Background(), daraja.OpSTKPush); err != nil {
		t.Fatalf("push held back by the query's bucket: %v", err)
	} else {
		done(daraja.Outcome{HTTPStatus: 200})
	}
}

// A 429 holds every operation back, on every instance, for the cooldown (or Daraja's Retry-After when longer).
func TestGuard_A429HoldsEveryoneBackThenLetsThemGo(t *testing.T) {
	srv := testvalkey.Start(t)
	a, b := darajaguard.New(srv.Client(t), fast()), darajaguard.New(srv.Client(t), fast())
	done, err := a.Acquire(context.Background(), daraja.OpSTKQuery)
	if err != nil {
		t.Fatal(err)
	}
	done(daraja.Outcome{HTTPStatus: 429, Category: daraja.CatThrottled, RetryAfter: 600 * time.Millisecond})
	_, err = b.Acquire(context.Background(), daraja.OpSTKPush)
	if !errors.Is(err, daraja.ErrThrottled) || !errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("during the cooldown: %v", err)
	}
	if ra := daraja.RetryAfterOf(err); ra <= 300*time.Millisecond || ra > 600*time.Millisecond {
		t.Fatalf("retry after %v: Daraja's Retry-After (600ms) outlasts the configured cooldown", ra)
	}
	time.Sleep(650 * time.Millisecond)
	if done, err := b.Acquire(context.Background(), daraja.OpSTKPush); err != nil {
		t.Fatalf("after the cooldown: %v", err)
	} else {
		done(daraja.Outcome{HTTPStatus: 200})
	}
}

// Repeated outages open the operation's circuit; after the hold one probe at a time goes out, and a success closes it.
func TestGuard_CircuitOpensAfterOutagesProbesThenCloses(t *testing.T) {
	srv := testvalkey.Start(t)
	var changes []string
	var mu sync.Mutex
	cfg := fast()
	cfg.OnBreaker = func(op daraja.Op, state string) {
		mu.Lock()
		changes = append(changes, string(op)+":"+state)
		mu.Unlock()
	}
	g := darajaguard.New(srv.Client(t), cfg)
	ctx := context.Background()
	for range 3 {
		done, err := g.Acquire(ctx, daraja.OpSTKQuery)
		if err != nil {
			t.Fatal(err)
		}
		done(daraja.Outcome{HTTPStatus: 500, Category: daraja.CatUnavailable})
	}
	if _, err := g.Acquire(ctx, daraja.OpSTKQuery); !errors.Is(err, daraja.ErrNotSent) || errors.Is(err, daraja.ErrThrottled) {
		t.Fatalf("open circuit: %v", err)
	}
	if done, err := g.Acquire(ctx, daraja.OpSTKPush); err != nil { // other operations are not held back
		t.Fatalf("push: %v", err)
	} else {
		done(daraja.Outcome{HTTPStatus: 200})
	}
	if st, err := g.State(ctx); err != nil || !st.Available || !st.OpenOps[daraja.OpSTKQuery] || st.OpenOps[daraja.OpSTKPush] {
		t.Fatalf("state %+v %v", st, err)
	}

	time.Sleep(350 * time.Millisecond)
	probe, err := g.Acquire(ctx, daraja.OpSTKQuery)
	if err != nil {
		t.Fatalf("half open: the probe was refused: %v", err)
	}
	if _, err := g.Acquire(ctx, daraja.OpSTKQuery); !errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("a second request went out beside the probe: %v", err)
	}
	probe(daraja.Outcome{HTTPStatus: 500, Category: daraja.CatUnavailable}) // the probe fails: open again
	if _, err := g.Acquire(ctx, daraja.OpSTKQuery); !errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("after a failed probe: %v", err)
	}
	time.Sleep(350 * time.Millisecond)
	probe, err = g.Acquire(ctx, daraja.OpSTKQuery)
	if err != nil {
		t.Fatal(err)
	}
	probe(daraja.Outcome{HTTPStatus: 200})
	for range 5 {
		done, err := g.Acquire(ctx, daraja.OpSTKQuery)
		if err != nil {
			t.Fatalf("closed again: %v", err)
		}
		done(daraja.Outcome{HTTPStatus: 200})
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"stk_query:opened", "stk_query:opened", "stk_query:closed"}; len(changes) != 3 || changes[0] != want[0] || changes[1] != want[1] || changes[2] != want[2] {
		t.Fatalf("breaker changes %v, want %v", changes, want)
	}
}

// Requests in flight are capped across instances; a slot whose outcome is never reported is freed by its lease.
func TestGuard_CapsRequestsInFlightAndLeasesExpire(t *testing.T) {
	srv := testvalkey.Start(t)
	cfg := fast()
	cfg.MaxInFlight = 2
	cfg.Lease = 300 * time.Millisecond
	a, b := darajaguard.New(srv.Client(t), cfg), darajaguard.New(srv.Client(t), cfg)
	ctx := context.Background()
	if _, err := a.Acquire(ctx, daraja.OpSTKPush); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Acquire(ctx, daraja.OpSTKPush); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Acquire(ctx, daraja.OpSTKQuery); !errors.Is(err, daraja.ErrNotSent) {
		t.Fatalf("a third request in flight: %v", err)
	}
	time.Sleep(350 * time.Millisecond) // both instances "died" without reporting
	if done, err := b.Acquire(ctx, daraja.OpSTKQuery); err != nil {
		t.Fatalf("after the leases ran out: %v", err)
	} else {
		done(daraja.Outcome{HTTPStatus: 200})
	}
}

// Without Valkey nothing goes out: the guard refuses rather than letting requests through unchecked.
func TestGuard_RefusesWhenValkeyIsLost(t *testing.T) {
	srv := testvalkey.Start(t)
	g := darajaguard.New(srv.Client(t), fast())
	srv.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := g.Acquire(ctx, daraja.OpSTKPush)
	if !errors.Is(err, daraja.ErrNotSent) || daraja.RetryAfterOf(err) <= 0 {
		t.Fatalf("err = %v, want a not-sent refusal with a hold", err)
	}
	if st, err := g.State(ctx); err == nil || st.Available {
		t.Fatalf("state %+v %v, want unavailable", st, err)
	}
}

// Sandbox and production never share limits or circuits.
func TestGuard_EnvironmentsAreSeparate(t *testing.T) {
	srv := testvalkey.Start(t)
	cfg := fast()
	cfg.Environment = "sandbox"
	sb := darajaguard.New(srv.Client(t), cfg)
	cfg.Environment = "production"
	prod := darajaguard.New(srv.Client(t), cfg)
	done, err := sb.Acquire(context.Background(), daraja.OpSTKPush)
	if err != nil {
		t.Fatal(err)
	}
	done(daraja.Outcome{HTTPStatus: 429, Category: daraja.CatThrottled})
	if done, err := prod.Acquire(context.Background(), daraja.OpSTKPush); err != nil {
		t.Fatalf("the sandbox's cooldown held production back: %v", err)
	} else {
		done(daraja.Outcome{HTTPStatus: 200})
	}
}

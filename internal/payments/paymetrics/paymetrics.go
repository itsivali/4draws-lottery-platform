// Package paymetrics records the payment lifecycle and every Daraja request as OpenTelemetry metrics, exposed in
// Prometheus format on the internal metrics listener (ADR 0054). Labels are a few fixed words (operation, outcome,
// status class, result, reason): never a payment, phone, checkout id, receipt or token.
package paymetrics

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
)

// Recorder implements payments.Metrics and daraja.Observer. The zero value is not usable; use New.
type Recorder struct {
	meter metric.Meter

	mu       sync.Mutex
	counters map[string]metric.Int64Counter
	hists    map[string]metric.Float64Histogram
}

// New returns a recorder on mp (nil: a no-op provider, for tests and tools).
func New(mp metric.MeterProvider) *Recorder {
	if mp == nil {
		mp = noop.NewMeterProvider()
	}
	return &Recorder{meter: mp.Meter("github.com/itsivali/4draws-lottery-platform/internal/payments"),
		counters: map[string]metric.Int64Counter{}, hists: map[string]metric.Float64Histogram{}}
}

// latencyBuckets suit Daraja requests and a payment's life: from 50 ms to the 15-minute deadline.
var latencyBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 900, 1800}

func (r *Recorder) counter(name string) metric.Int64Counter {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.counters[name]
	if !ok {
		c, _ = r.meter.Int64Counter(name) // exported as <name>_total
		r.counters[name] = c
	}
	return c
}

func (r *Recorder) hist(name string) metric.Float64Histogram {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.hists[name]
	if !ok {
		h, _ = r.meter.Float64Histogram(name, metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(latencyBuckets...)) // <name>_seconds
		r.hists[name] = h
	}
	return h
}

func attrs(labels []string) metric.MeasurementOption {
	kv := make([]attribute.KeyValue, 0, len(labels)/2)
	for i := 0; i+1 < len(labels); i += 2 {
		kv = append(kv, attribute.String(labels[i], labels[i+1]))
	}
	return metric.WithAttributes(kv...)
}

// Count implements payments.Metrics.
func (r *Recorder) Count(name string, labels ...string) {
	r.counter(name).Add(context.Background(), 1, attrs(labels))
}

// Observe implements payments.Metrics.
func (r *Recorder) Observe(name string, d time.Duration, labels ...string) {
	r.hist(name).Record(context.Background(), d.Seconds(), attrs(labels))
}

// ObserveDaraja implements daraja.Observer: every request Daraja answered (or that got no answer), and every request
// held back before it left.
func (r *Recorder) ObserveDaraja(op daraja.Op, o daraja.Outcome, elapsed time.Duration) {
	outcome := string(o.Category)
	if outcome == "" {
		outcome = "ok"
	}
	if o.HTTPStatus == 0 && elapsed == 0 { // held back by the guard: nothing reached Daraja
		r.Count("daraja_requests_held_back", "operation", string(op), "outcome", outcome)
		return
	}
	class := "none"
	if o.HTTPStatus > 0 {
		class = strconv.Itoa(o.HTTPStatus/100) + "xx"
	}
	r.Count("daraja_requests", "operation", string(op), "outcome", outcome, "status_class", class)
	if o.Category != "" {
		r.Count("daraja_requests_failed", "operation", string(op), "outcome", outcome)
	}
	switch {
	case o.HTTPStatus == 429:
		r.Count("daraja_http_429", "operation", string(op))
	case o.HTTPStatus >= 500:
		r.Count("daraja_http_500", "operation", string(op), "status", strconv.Itoa(o.HTTPStatus))
	}
	r.Observe("daraja_request_duration", elapsed, "operation", string(op), "outcome", outcome)
}

// Breaker records a circuit opening or closing (darajaguard.Config.OnBreaker).
func (r *Recorder) Breaker(op daraja.Op, state string) {
	r.Count("daraja_circuit_transitions", "operation", string(op), "state", state)
}

// WatchPayments reports how many STK top-ups are pending and unconfirmed, read from the database at each scrape (a
// count over a partial index), bounded so a slow database never stalls a scrape.
func (r *Recorder) WatchPayments(pool *pgxpool.Pool) error {
	pending, err := r.meter.Int64ObservableGauge("stk_payments_pending", metric.WithDescription("STK top-ups still being settled"))
	if err != nil {
		return err
	}
	unconfirmed, err := r.meter.Int64ObservableGauge("stk_payments_unconfirmed", metric.WithDescription("STK top-ups waiting for an operator"))
	if err != nil {
		return err
	}
	overdue, err := r.meter.Int64ObservableGauge("stk_payments_overdue", metric.WithDescription("STK top-ups pending past their next check by more than five minutes"))
	if err != nil {
		return err
	}
	_, err = r.meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var p, u, late int64
		if err := pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE status IN ('initiated','stk_sent','callback_received')),
			count(*) FILTER (WHERE status = 'unconfirmed'),
			count(*) FILTER (WHERE status IN ('initiated','stk_sent','callback_received') AND next_verify_at < now() - interval '5 minutes')
			FROM payments.payments WHERE channel = 'stk' AND status IN ('initiated','stk_sent','callback_received','unconfirmed')`).Scan(&p, &u, &late); err != nil {
			return err
		}
		o.ObserveInt64(pending, p)
		o.ObserveInt64(unconfirmed, u)
		o.ObserveInt64(overdue, late)
		return nil
	}, pending, unconfirmed, overdue)
	return err
}

package paymetrics_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/itsivali/4draws-lottery-platform/internal/payments"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/paymetrics"
)

func scrape(t *testing.T, reg *prometheus.Registry) string {
	t.Helper()
	srv := httptest.NewServer(promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// The names operators alert on, with low-cardinality labels only.
func TestRecorder_ExportsTheDocumentedNames(t *testing.T) {
	reg := prometheus.NewRegistry()
	exp, err := otelprom.New(otelprom.WithRegisterer(reg), otelprom.WithoutScopeInfo(), otelprom.WithoutTargetInfo())
	if err != nil {
		t.Fatal(err)
	}
	r := paymetrics.New(sdkmetric.NewMeterProvider(sdkmetric.WithReader(exp)))
	r.ObserveDaraja(daraja.OpSTKQuery, daraja.Outcome{HTTPStatus: 500, Category: daraja.CatUnavailable}, 200*time.Millisecond)
	r.ObserveDaraja(daraja.OpSTKQuery, daraja.Outcome{HTTPStatus: 429, Category: daraja.CatThrottled}, 100*time.Millisecond)
	r.ObserveDaraja(daraja.OpSTKPush, daraja.Outcome{HTTPStatus: 200}, 300*time.Millisecond)
	r.ObserveDaraja(daraja.OpSTKPush, daraja.Outcome{Category: daraja.CatNotSent}, 0)
	r.Breaker(daraja.OpSTKQuery, "opened")
	r.Count(payments.MetricVerificationRetry, "error_category", "unavailable")
	r.Count(payments.MetricExpiry, "outcome", "unconfirmed", "reason", "provider_unavailable")
	r.Observe(payments.MetricSettleLatency, 40*time.Second, "status", "credited")
	out := scrape(t, reg)
	for _, want := range []string{
		`daraja_requests_total{operation="stk_query",outcome="unavailable",status_class="5xx"} 1`,
		`daraja_requests_failed_total{operation="stk_query",outcome="throttled"} 1`,
		`daraja_http_429_total{operation="stk_query"} 1`,
		`daraja_http_500_total{operation="stk_query",status="500"} 1`,
		`daraja_requests_held_back_total{operation="stk_push",outcome="not_sent"} 1`,
		`daraja_request_duration_seconds_bucket{operation="stk_push",outcome="ok",le="0.5"} 1`,
		`daraja_circuit_transitions_total{operation="stk_query",state="opened"} 1`,
		`stk_verification_retry_total{error_category="unavailable"} 1`,
		`payment_expiry_total{outcome="unconfirmed",reason="provider_unavailable"} 1`,
		`stk_settlement_latency_seconds_count{status="credited"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(out, "ws_CO") || strings.Contains(out, "2547") {
		t.Fatal("an identifier leaked into a label")
	}
}

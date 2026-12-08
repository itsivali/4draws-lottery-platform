package payments

import "time"

// Metrics receives measurements of the payment lifecycle (paymetrics records them with OpenTelemetry). Labels are
// alternating names and values drawn from a few fixed words: never a payment, phone, checkout id or receipt.
type Metrics interface {
	Count(name string, labels ...string)
	Observe(name string, d time.Duration, labels ...string)
}

// Metric names. Counters are exported with a _total suffix, durations in seconds.
const (
	MetricPush                 = "stk_push"                       // outcome: accepted, rejected, throttled, not_sent, outcome_unknown, refused
	MetricPushDuration         = "stk_push_duration"              // Safaricom's answer to a push
	MetricCallback             = "stk_callback_received"          // result: paid, cancelled, failed; match: pending, settled, orphan, duplicate, conflicting
	MetricCallbackInvalid      = "stk_callback_validation_failed" // reason
	MetricCallbackLatency      = "stk_callback_delay"             // from the prompt's acceptance to Safaricom's callback
	MetricVerification         = "stk_verification"               // result
	MetricVerificationRetry    = "stk_verification_retry"         // error_category
	MetricVerificationDuration = "stk_verification_duration"
	MetricSettled              = "stk_payment_settled"    // status, source
	MetricSettleLatency        = "stk_settlement_latency" // from the top-up's start to its settlement
	MetricExpiry               = "payment_expiry"         // outcome, reason
	MetricLateCallback         = "payment_late_callback"  // outcome
	MetricDuplicatePrevented   = "payment_duplicate_prevented"
	MetricSettlementFailure    = "payment_settlement_failure"
	MetricJobRetry             = "payment_job_retry" // kind
	MetricJobDead              = "payment_job_dead"  // kind
	MetricJobDuration          = "payment_job_duration"
)

// WithMetrics records the payment lifecycle in m and returns s.
func (s *Service) WithMetrics(m Metrics) *Service {
	s.metrics = m
	return s
}

func (s *Service) count(name string, labels ...string) {
	if s.metrics != nil {
		s.metrics.Count(name, labels...)
	}
}

func (s *Service) observe(name string, d time.Duration, labels ...string) {
	if s.metrics != nil {
		s.metrics.Observe(name, d, labels...)
	}
}

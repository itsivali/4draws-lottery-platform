package payments

import (
	"testing"
	"time"
)

func TestPublicReason_ExplainsEveryWayATopUpFails(t *testing.T) {
	s := func(v string) *string { return &v }
	c := func(v int32) *int32 { return &v }
	for _, tc := range []struct {
		status string
		reason *string
		code   *int32
		want   string
	}{
		{"credited", nil, c(0), ""},
		{"stk_sent", nil, nil, ""},
		{"reversed", nil, nil, ""},
		{"cancelled", nil, c(1032), ReasonCancelled},
		{"failed", nil, c(1032), ReasonCancelled},
		{"failed", nil, c(1037), ReasonNoAnswer},
		{"failed", nil, c(2001), ReasonWrongPIN},
		{"failed", nil, c(1), ReasonInsufficientFunds},
		{"failed", nil, c(17), ReasonDeclined},
		{"failed", s("push_rejected"), nil, ReasonMpesaRefused},
		{"failed", s("push_throttled"), nil, ReasonMpesaBusy},
		{"failed", s("push_outcome_unknown"), nil, ReasonMpesaUnreachable},
		{"failed", s("operations_stopped"), nil, ReasonNotAllowed},
		{"failed", s("number_changed"), nil, ReasonNotAllowed},
		{"unconfirmed", s("still_pending_at_expiry"), nil, ReasonNoReply},
		{"unconfirmed", s("query_rejected"), nil, ReasonUnconfirmed},
		{"unconfirmed", s("receipt_reused"), c(0), ReasonUnconfirmed},
		{"expired", nil, nil, ReasonDeclined},
		{"failed", s("push_not_sent"), nil, ReasonMpesaBusy},
		{"unconfirmed", s("push_outcome_unknown"), nil, ReasonMpesaUnreachable},
		{"unconfirmed", s("no_callback"), nil, ReasonNoReply},
		{"unconfirmed", s("provider_unavailable"), nil, ReasonMpesaUnavailable},
		{"unconfirmed", s("callback_unverified"), nil, ReasonUnconfirmed},
		{"unconfirmed", s("not_verified"), nil, ReasonUnconfirmed},
	} {
		if got := PublicReason(tc.status, tc.reason, tc.code); got != tc.want {
			t.Errorf("%s %v %v: %q, want %q", tc.status, tc.reason, tc.code, got, tc.want)
		}
	}
}

func TestFullJitter_SpreadsOverTheUpperHalf(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 1000 {
		d := fullJitter(10 * time.Second)
		if d < 5*time.Second || d > 10*time.Second {
			t.Fatalf("jitter %v outside [5s, 10s]", d)
		}
		seen[d] = true
	}
	if len(seen) < 100 {
		t.Fatalf("only %d distinct waits: payments that failed together would retry together", len(seen))
	}
}

func TestBackoff_DoublesToTheCapHonoursRetryAfterAndStopsAtTheDeadline(t *testing.T) {
	s := &Service{cfg: Config{QueryRetryBase: 30 * time.Second, QueryRetryMax: 4 * time.Minute, Jitter: func(d time.Duration) time.Duration { return d }}}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	far := now.Add(time.Hour)
	for attempt, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 4: 4 * time.Minute, 9: 4 * time.Minute} {
		if got := s.backoff(attempt, 0, now, far); got != want {
			t.Errorf("attempt %d: %v, want %v", attempt, got, want)
		}
	}
	if got := s.backoff(1, 3*time.Minute, now, far); got != 3*time.Minute {
		t.Errorf("Retry-After 3m: %v", got)
	}
	if got := s.backoff(4, 0, now, now.Add(10*time.Second)); got != 11*time.Second {
		t.Errorf("near the deadline: %v, want just past it", got)
	}
	if got := s.backoff(4, 0, now, now.Add(-time.Minute)); got != pastDeadline {
		t.Errorf("past the deadline: %v, want %v", got, pastDeadline)
	}
}

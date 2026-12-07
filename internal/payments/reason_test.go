package payments

import "testing"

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
	} {
		if got := PublicReason(tc.status, tc.reason, tc.code); got != tc.want {
			t.Errorf("%s %v %v: %q, want %q", tc.status, tc.reason, tc.code, got, tc.want)
		}
	}
}

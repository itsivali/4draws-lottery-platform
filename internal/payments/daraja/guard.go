package daraja

import (
	"context"
	"strings"
	"time"
)

// Op names a Daraja operation that has its own limits. Ops are metric labels: there are few, and they never carry a
// payment, phone or checkout id.
type Op string

// Operations.
const (
	OpOAuth             Op = "oauth"
	OpSTKPush           Op = "stk_push"
	OpSTKQuery          Op = "stk_query"
	OpC2B               Op = "c2b"                // paybill URL registration and simulation
	OpTransactionStatus Op = "transaction_status" // receipt checks for paybill payments and claims
	OpB2C               Op = "b2c"                // payouts and their status requests
)

// Ops lists every operation.
var Ops = []Op{OpOAuth, OpSTKPush, OpSTKQuery, OpC2B, OpTransactionStatus, OpB2C}

func opFor(path string) Op {
	switch {
	case strings.HasPrefix(path, "/oauth/"):
		return OpOAuth
	case strings.HasPrefix(path, "/mpesa/stkpushquery/"):
		return OpSTKQuery
	case strings.HasPrefix(path, "/mpesa/stkpush/"):
		return OpSTKPush
	case strings.HasPrefix(path, "/mpesa/transactionstatus/"):
		return OpTransactionStatus
	case strings.HasPrefix(path, "/mpesa/b2c/"):
		return OpB2C
	}
	return OpC2B
}

// Outcome is what came of one request that a Guard let out. Category is "" when Daraja answered in a way that shows
// it is working (a 2xx, a 4xx refusal, an STK query's "still processing").
type Outcome struct {
	HTTPStatus int
	Category   Category
	RetryAfter time.Duration
}

// Guard coordinates the requests every instance sends to Daraja (rate limits, a cooldown after throttling, a cap on
// requests in flight, a circuit breaker). Acquire returns an error made by Refused when the request must not go out;
// otherwise the caller sends it and calls done once with its outcome. A Guard that cannot reach its shared state
// refuses: it never lets requests through unchecked.
type Guard interface {
	Acquire(ctx context.Context, op Op) (done func(Outcome), err error)
}

// Observer is told about every request the client made or was refused (metrics). It must not block.
type Observer interface {
	ObserveDaraja(op Op, o Outcome, elapsed time.Duration)
}

// WithGuard sends the client's requests through g (nil: none, as for one-off operator commands) and returns c. Call it
// before the client is used.
func (c *Client) WithGuard(g Guard) *Client {
	c.guard = g
	return c
}

// WithObserver reports every request to o and returns c. Call it before the client is used.
func (c *Client) WithObserver(o Observer) *Client {
	c.obs = o
	return c
}

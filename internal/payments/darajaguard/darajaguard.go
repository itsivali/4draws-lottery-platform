// Package darajaguard coordinates every request the platform sends to Safaricom's Daraja API across all instances,
// through Valkey (ADR 0054). It implements daraja.Guard:
//
//   - a token bucket per operation (OAuth, STK Push, STK query, C2B, Transaction Status, B2C) and one for Daraja as a
//     whole, so instances together never exceed the configured pace;
//   - a cooldown for every operation after Daraja throttles any of them (HTTP 429), as long as its Retry-After asks
//     or Config.ThrottleCooldown;
//   - a cap on requests in flight, each held under a lease so a crashed instance cannot hold a slot for ever;
//   - a circuit breaker per operation: after Config.BreakerFailures outages (5xx, timeouts, unreachable) within
//     Config.BreakerWindow the operation is held back for Config.BreakerOpen, then one probe request at a time is let
//     out until one succeeds.
//
// The limits are this platform's operating choices, not Safaricom quotas (Safaricom publishes none); they are set by
// DARAJA_LIMITS. Valkey holds only counters: losing it never loses a payment. It does stop requests: when Valkey
// cannot be reached the guard refuses (daraja.CatNotSent), so nothing goes out uncontrolled; the payments service
// treats that like any refusal and asks again later.
package darajaguard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
)

// Limit is a token bucket: Rate requests a second on average, up to Burst at once.
type Limit struct {
	Rate  float64
	Burst int
}

// Config tunes the guard; zero values take the defaults (DefaultConfig).
type Config struct {
	// Environment separates the keys of sandbox and production ("sandbox", "production"), so the two never share
	// limits, cooldowns or circuits even on one Valkey.
	Environment string
	Global      Limit
	Ops         map[daraja.Op]Limit
	MaxInFlight int
	// Lease is how long a request in flight holds its slot if its outcome is never reported (the instance died).
	Lease            time.Duration
	ThrottleCooldown time.Duration
	BreakerFailures  int
	BreakerWindow    time.Duration
	BreakerOpen      time.Duration
	// OnBreaker is told when an operation's circuit opens or closes (logs, metrics, alerts). It must not block.
	OnBreaker func(op daraja.Op, state string)
}

// Breaker states reported to Config.OnBreaker.
const (
	BreakerOpened = "opened"
	BreakerClosed = "closed"
)

// DefaultConfig is conservative: a sandbox app and a small production paybill both stay well inside it.
func DefaultConfig() Config {
	return Config{
		Global: Limit{Rate: 5, Burst: 10},
		Ops: map[daraja.Op]Limit{
			daraja.OpOAuth:             {Rate: 0.5, Burst: 2},
			daraja.OpSTKPush:           {Rate: 2, Burst: 5},
			daraja.OpSTKQuery:          {Rate: 1, Burst: 3},
			daraja.OpC2B:               {Rate: 1, Burst: 2},
			daraja.OpTransactionStatus: {Rate: 1, Burst: 3},
			daraja.OpB2C:               {Rate: 1, Burst: 3},
		},
		MaxInFlight:      8,
		Lease:            45 * time.Second,
		ThrottleCooldown: 5 * time.Second,
		BreakerFailures:  5,
		BreakerWindow:    time.Minute,
		BreakerOpen:      30 * time.Second,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.Environment == "" {
		c.Environment = "sandbox"
	}
	if c.Global.Rate <= 0 || c.Global.Burst <= 0 {
		c.Global = d.Global
	}
	ops := map[daraja.Op]Limit{}
	for op, l := range d.Ops {
		ops[op] = l
	}
	for op, l := range c.Ops {
		if l.Rate > 0 && l.Burst > 0 {
			ops[op] = l
		}
	}
	c.Ops = ops
	if c.MaxInFlight <= 0 {
		c.MaxInFlight = d.MaxInFlight
	}
	if c.Lease <= 0 {
		c.Lease = d.Lease
	}
	if c.ThrottleCooldown <= 0 {
		c.ThrottleCooldown = d.ThrottleCooldown
	}
	if c.BreakerFailures <= 0 {
		c.BreakerFailures = d.BreakerFailures
	}
	if c.BreakerWindow <= 0 {
		c.BreakerWindow = d.BreakerWindow
	}
	if c.BreakerOpen <= 0 {
		c.BreakerOpen = d.BreakerOpen
	}
	return c
}

// Guard is the Valkey-backed daraja.Guard.
type Guard struct {
	vk  valkey.Client
	cfg Config
}

// New returns a guard on vk.
func New(vk valkey.Client, cfg Config) *Guard {
	return &Guard{vk: vk, cfg: cfg.withDefaults()}
}

// Config is the configuration in force, defaults applied.
func (g *Guard) Config() Config { return g.cfg }

// One hash tag for every key, so the scripts' keys live together even on a Valkey cluster.
func (g *Guard) key(parts ...string) string {
	k := "{daraja:" + g.cfg.Environment + "}"
	for _, p := range parts {
		k += ":" + p
	}
	return k
}

// acquireScript decides whether one request may go out and, if so, takes its tokens and in-flight slot. It uses
// Valkey's clock so every instance agrees, and runs atomically. Nothing is written unless the request is let out.
var acquireScript = valkey.NewLuaScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local g_rate, g_burst = tonumber(ARGV[1]), tonumber(ARGV[2])
local o_rate, o_burst = tonumber(ARGV[3]), tonumber(ARGV[4])
local max_inflight, lease_ms, member, probe_ms = tonumber(ARGV[5]), tonumber(ARGV[6]), ARGV[7], tonumber(ARGV[8])

local cd = redis.call('PTTL', KEYS[3])
if cd > 0 then return {0, 'cooldown', cd} end

local open_until = tonumber(redis.call('HGET', KEYS[4], 'open_until') or '0')
if open_until > 0 and now < open_until then return {0, 'circuit_open', open_until - now} end

redis.call('ZREMRANGEBYSCORE', KEYS[5], '-inf', now)
if redis.call('ZCARD', KEYS[5]) >= max_inflight then return {0, 'busy', 250} end

local function level(key, rate, burst)
  local h = redis.call('HMGET', key, 'tokens', 'ts')
  local tokens, ts = tonumber(h[1]), tonumber(h[2])
  if tokens == nil or ts == nil then return burst end
  return math.min(burst, tokens + math.max(0, now - ts) * rate / 1000)
end
local g = level(KEYS[1], g_rate, g_burst)
if g < 1 then return {0, 'rate', math.ceil((1 - g) * 1000 / g_rate)} end
local o = level(KEYS[2], o_rate, o_burst)
if o < 1 then return {0, 'rate', math.ceil((1 - o) * 1000 / o_rate)} end

local probe = 0
if open_until > 0 then
  -- half open: one probe at a time decides whether the circuit closes
  if not redis.call('SET', KEYS[6], member, 'NX', 'PX', probe_ms) then return {0, 'circuit_open', 1000} end
  probe = 1
end

redis.call('HSET', KEYS[1], 'tokens', g - 1, 'ts', now)
redis.call('PEXPIRE', KEYS[1], math.ceil(g_burst * 1000 / g_rate) + 1000)
redis.call('HSET', KEYS[2], 'tokens', o - 1, 'ts', now)
redis.call('PEXPIRE', KEYS[2], math.ceil(o_burst * 1000 / o_rate) + 1000)
redis.call('ZADD', KEYS[5], now + lease_ms, member)
redis.call('PEXPIRE', KEYS[5], lease_ms * 2)
return {1, 'ok', probe}
`)

// releaseScript frees the slot and records what the request found: a 429 starts the cooldown, an outage counts
// towards opening the circuit (or reopens it after a failed probe), a success closes it. It returns the circuit's
// change, if any.
var releaseScript = valkey.NewLuaScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local member, outcome, cooldown_ms = ARGV[1], ARGV[2], tonumber(ARGV[3])
local threshold, window_ms, open_ms, probe = tonumber(ARGV[4]), tonumber(ARGV[5]), tonumber(ARGV[6]), tonumber(ARGV[7])

redis.call('ZREM', KEYS[1], member)
if probe == 1 then redis.call('DEL', KEYS[4]) end
local change = ''
if outcome == 'throttled' then
  redis.call('SET', KEYS[2], '1', 'PX', cooldown_ms)
elseif outcome == 'failure' then
  if probe == 1 then
    redis.call('HSET', KEYS[3], 'open_until', now + open_ms, 'failures', 0, 'since', 0)
    change = 'opened'
  else
    local since = tonumber(redis.call('HGET', KEYS[3], 'since') or '0')
    local n
    if since == 0 or now - since > window_ms then
      redis.call('HSET', KEYS[3], 'since', now, 'failures', 1)
      n = 1
    else
      n = redis.call('HINCRBY', KEYS[3], 'failures', 1)
    end
    if n >= threshold then
      redis.call('HSET', KEYS[3], 'open_until', now + open_ms, 'failures', 0, 'since', 0)
      change = 'opened'
    end
  end
  redis.call('PEXPIRE', KEYS[3], open_ms + window_ms + 60000)
elseif outcome == 'ok' then
  local open_until = tonumber(redis.call('HGET', KEYS[3], 'open_until') or '0')
  redis.call('DEL', KEYS[3])
  if open_until > 0 then change = 'closed' end
end
return change
`)

// unavailableHold is how long callers are asked to wait when the limiter itself cannot be reached.
const unavailableHold = 5 * time.Second

// Acquire implements daraja.Guard.
func (g *Guard) Acquire(ctx context.Context, op daraja.Op) (func(daraja.Outcome), error) {
	ol, ok := g.cfg.Ops[op]
	if !ok {
		ol = g.cfg.Global
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, daraja.Refused(op, daraja.CatNotSent, unavailableHold, "no randomness")
	}
	member := hex.EncodeToString(b[:])
	keys := []string{g.key("bucket", "global"), g.key("bucket", string(op)), g.key("cooldown"), g.key("breaker", string(op)),
		g.key("inflight"), g.key("probe", string(op))}
	args := []string{ftoa(g.cfg.Global.Rate), strconv.Itoa(g.cfg.Global.Burst), ftoa(ol.Rate), strconv.Itoa(ol.Burst),
		strconv.Itoa(g.cfg.MaxInFlight), ms(g.cfg.Lease), member, ms(g.cfg.Lease)}
	arr, err := acquireScript.Exec(ctx, g.vk, keys, args).ToArray()
	if err != nil || len(arr) != 3 {
		slog.WarnContext(ctx, "daraja limiter unavailable; holding the request back", "operation", op, "error_category", "limiter_unavailable")
		return nil, daraja.Refused(op, daraja.CatNotSent, unavailableHold, "limiter unavailable")
	}
	allowed, _ := arr[0].AsInt64()
	why, _ := arr[1].ToString()
	n, _ := arr[2].AsInt64()
	if allowed != 1 {
		wait := time.Duration(n) * time.Millisecond
		cat := daraja.CatNotSent
		if why == "cooldown" || why == "rate" {
			cat = daraja.CatThrottled
		}
		return nil, daraja.Refused(op, cat, wait, why)
	}
	probe := n == 1
	var once sync.Once
	return func(o daraja.Outcome) {
		once.Do(func() { g.release(ctx, op, member, o, probe) })
	}, nil
}

func (g *Guard) release(ctx context.Context, op daraja.Op, member string, o daraja.Outcome, probe bool) {
	outcome := "ok"
	switch o.Category {
	case daraja.CatThrottled:
		outcome = "throttled"
	case daraja.CatUnavailable, daraja.CatNotSent, daraja.CatOutcomeUnknown:
		outcome = "failure"
	}
	cooldown := g.cfg.ThrottleCooldown
	if o.RetryAfter > cooldown {
		cooldown = o.RetryAfter
	}
	p := "0"
	if probe {
		p = "1"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	keys := []string{g.key("inflight"), g.key("cooldown"), g.key("breaker", string(op)), g.key("probe", string(op))}
	args := []string{member, outcome, ms(cooldown), strconv.Itoa(g.cfg.BreakerFailures), ms(g.cfg.BreakerWindow), ms(g.cfg.BreakerOpen), p}
	change, err := releaseScript.Exec(ctx, g.vk, keys, args).ToString()
	if err != nil && !valkey.IsValkeyNil(err) {
		// the slot's lease runs out on its own; the outcome is lost, which only delays a cooldown or the circuit
		slog.WarnContext(ctx, "daraja limiter: could not record a request's outcome", "operation", op, "error_category", "limiter_unavailable")
		return
	}
	if outcome == "throttled" {
		slog.WarnContext(ctx, "daraja throttled a request; every operation holds back", "operation", op, "retry_delay", cooldown.String())
	}
	if change != "" {
		slog.WarnContext(ctx, "daraja circuit "+change, "operation", op, "open_for", g.cfg.BreakerOpen.String())
		if g.cfg.OnBreaker != nil {
			g.cfg.OnBreaker(op, change)
		}
	}
}

// State is what the guard holds now, for diagnostics (staff only: it names no payment).
type State struct {
	Available bool               `json:"available"` // Valkey answered
	Cooldown  time.Duration      `json:"cooldown"`  // left of the hold after a 429; 0 none
	InFlight  int64              `json:"in_flight"`
	OpenOps   map[daraja.Op]bool `json:"open_ops"` // operations whose circuit is open or half open
}

// State reads the guard's shared state.
func (g *Guard) State(ctx context.Context) (State, error) {
	st := State{OpenOps: map[daraja.Op]bool{}}
	cd, err := g.vk.Do(ctx, g.vk.B().Pttl().Key(g.key("cooldown")).Build()).AsInt64()
	if err != nil {
		return st, fmt.Errorf("darajaguard: %w", err)
	}
	st.Available = true
	if cd > 0 {
		st.Cooldown = time.Duration(cd) * time.Millisecond
	}
	if st.InFlight, err = g.vk.Do(ctx, g.vk.B().Zcard().Key(g.key("inflight")).Build()).AsInt64(); err != nil {
		return st, fmt.Errorf("darajaguard: %w", err)
	}
	for _, op := range daraja.Ops {
		v, err := g.vk.Do(ctx, g.vk.B().Hget().Key(g.key("breaker", string(op))).Field("open_until").Build()).ToString()
		if err != nil && !valkey.IsValkeyNil(err) {
			return st, fmt.Errorf("darajaguard: %w", err)
		}
		if v != "" && v != "0" {
			st.OpenOps[op] = true
		}
	}
	return st, nil
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func ms(d time.Duration) string { return strconv.FormatInt(max(d.Milliseconds(), 1), 10) }

package audit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
)

// The chain (ADR 0048): every audit row is sealed into a chain of links, each an HMAC of the row and the link before
// it, keyed from the deployment's AUTH_KEY. Rows are sealed in the order a sealing job finds them, after they commit,
// so writing an audit row never waits on the chain.
const (
	// LateMargin is how long before the last seal the sealer still looks for rows: a transaction open this long before
	// it commits writes rows dated before the last seal. A row older than that and never sealed is reported.
	LateMargin = time.Hour
	// SealEvery is how often the sealer runs; VerifyEvery how often the whole chain is checked.
	SealEvery   = time.Minute
	VerifyEvery = 24 * time.Hour
	sealBatch   = 5000
	sealBatches = 20 // per run: a first run over a long log seals 100,000 rows and the next runs the rest
)

// Chain seals the audit log and verifies it.
type Chain struct {
	pool *pgxpool.Pool
	clk  clock.Clock
	key  []byte
}

// ChainKey is the key of the chain's links, derived from the deployment's AUTH_KEY: the api, its workers and
// lotteryctl must all use it.
func ChainKey(authKey []byte) []byte { return crypto.MAC(authKey, "audit-chain") }

// NewChain returns a Chain whose links are keyed with key (ChainKey).
func NewChain(pool *pgxpool.Pool, clk clock.Clock, key []byte) *Chain {
	return &Chain{pool: pool, clk: clk, key: key}
}

// row is an audit row as the chain reads it.
type row struct {
	id                                     int64
	at                                     time.Time
	actorType, action, entityType, details string
	actorID, entityID                      *string
}

// link is the MAC of r after prev: every field length-prefixed, so no two rows encode alike.
func link(key, prev []byte, r row) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(prev)
	field := func(s *string) {
		var n [4]byte
		if s == nil {
			binary.BigEndian.PutUint32(n[:], 0xffffffff)
			m.Write(n[:])
			return
		}
		binary.BigEndian.PutUint32(n[:], uint32(len(*s))) //nolint:gosec // audit fields are far below 4 GiB
		m.Write(n[:])
		m.Write([]byte(*s))
	}
	id, at := strconv.FormatInt(r.id, 10), r.at.UTC().Format(time.RFC3339Nano)
	for _, f := range []*string{&id, &at, &r.actorType, r.actorID, &r.action, &r.entityType, r.entityID, &r.details} {
		field(f)
	}
	return m.Sum(nil)
}

func ts(t pgtype.Timestamptz) time.Time { return t.Time }

func tz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Seal adds the rows written since the last run to the chain and returns how many it sealed.
func (c *Chain) Seal(ctx context.Context) (int, error) {
	total := 0
	for range sealBatches {
		n, err := c.sealBatch(ctx)
		total += n
		if err != nil || n < sealBatch {
			return total, err
		}
	}
	return total, nil
}

func (c *Chain) sealBatch(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		// one sealer at a time: two would both extend the same head
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('audit.chain'))`); err != nil {
			return err
		}
		q := store.New(tx)
		head, err := q.ChainHead(ctx)
		if err != nil {
			return err
		}
		since := time.Time{}
		if head.SealedAt.Valid {
			since = head.SealedAt.Time.Add(-LateMargin)
		}
		rows, err := q.UnsealedAudit(ctx, store.UnsealedAuditParams{Since: tz(since), MaxRows: sealBatch})
		if err != nil || len(rows) == 0 {
			return err
		}
		now, err := c.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		prev, seq := head.Mac, head.Seq
		for _, r := range rows {
			seq++
			prev = link(c.key, prev, row{id: r.ID, at: ts(r.At), actorType: r.ActorType, actorID: r.ActorID, action: r.Action,
				entityType: r.EntityType, entityID: r.EntityID, details: r.Details})
			if err := q.InsertChainLink(ctx, store.InsertChainLinkParams{Seq: seq, AuditID: r.ID, Mac: prev, SealedAt: tz(now)}); err != nil {
				return err
			}
		}
		n = len(rows)
		return nil
	})
	return n, err
}

// Report is one verification of the chain. Problems must never happen: a row changed or removed after it was sealed,
// a link changed, or a row that was never sealed (investigate it as tampering).
type Report struct {
	RanAt    time.Time           `json:"ran_at"`
	OK       bool                `json:"ok"`
	Links    int64               `json:"links"`
	Head     string              `json:"head"` // the last link, hex: noting it down elsewhere pins the chain up to it
	HeadSeq  int64               `json:"head_seq"`
	Problems map[string][]string `json:"problems"`
}

// Verify recomputes every link from the rows, stores the result and returns it.
func (c *Chain) Verify(ctx context.Context) (Report, error) {
	r := Report{Problems: map[string][]string{}}
	note := func(kind, what string) {
		if len(r.Problems[kind]) < 100 {
			r.Problems[kind] = append(r.Problems[kind], what)
		}
	}
	err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY"); err != nil {
			return err
		}
		q := store.New(tx)
		now, err := c.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		r.RanAt = now
		// a link is checked against the stored link before it and against what that one should have been: a changed row
		// breaks only its own link (the next still follows the stored one), a changed link only itself (the next follows
		// the right one), so each change is reported once
		var prev, want []byte
		var seq int64
		for {
			page, err := q.ChainPage(ctx, store.ChainPageParams{After: seq, MaxRows: sealBatch})
			if err != nil {
				return err
			}
			for _, l := range page {
				gap := l.Seq != seq+1
				if gap {
					note("gap", "links "+strconv.FormatInt(seq+1, 10)+" to "+strconv.FormatInt(l.Seq-1, 10)+" are missing")
				}
				if !l.RowID.Valid {
					note("row_removed", "audit row "+strconv.FormatInt(l.AuditID, 10)+" (link "+strconv.FormatInt(l.Seq, 10)+")")
					prev, want, seq = l.Mac, l.Mac, l.Seq
					r.Links++
					continue
				}
				rw := row{id: l.AuditID, at: ts(l.At), actorType: deref(l.ActorType), actorID: l.ActorID, action: deref(l.Action),
					entityType: deref(l.EntityType), entityID: l.EntityID, details: l.Details}
				fromStored, fromWant := link(c.key, prev, rw), link(c.key, want, rw)
				switch {
				case bytes.Equal(l.Mac, fromStored), bytes.Equal(l.Mac, fromWant):
					want = l.Mac
				case gap: // the link before is missing: what this one follows is unknown, and the gap is reported
					want = l.Mac
				default:
					note("row_or_link_changed", "audit row "+strconv.FormatInt(l.AuditID, 10)+" (link "+strconv.FormatInt(l.Seq, 10)+")")
					want = fromStored
				}
				prev, seq = l.Mac, l.Seq
				r.Links++
			}
			if len(page) < sealBatch {
				break
			}
		}
		r.HeadSeq, r.Head = seq, hex.EncodeToString(prev)
		late, err := q.UnsealedBefore(ctx, tz(now.Add(-LateMargin-2*SealEvery)))
		if err != nil {
			return err
		}
		for _, id := range late {
			note("never_sealed", "audit row "+strconv.FormatInt(id, 10))
		}
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	r.OK = len(r.Problems) == 0
	raw, err := json.Marshal(r)
	if err != nil {
		return Report{}, err
	}
	if err := store.New(c.pool).InsertChainCheck(ctx, store.InsertChainCheckParams{RanAt: tz(r.RanAt), Ok: r.OK, Report: raw}); err != nil {
		return Report{}, err
	}
	if r.OK {
		slog.InfoContext(ctx, "audit chain verified", "links", r.Links, "head", r.Head)
	} else {
		slog.ErrorContext(ctx, "audit chain broken", "problems", r.Problems, "links", r.Links)
	}
	return r, nil
}

// VerifyBy is Verify on a staff member's request: sealing first, then checking, then recording who asked and what they
// were shown (audit.chain.verified; the record is sealed by the next run).
func (c *Chain) VerifyBy(ctx context.Context, operator string) (Report, error) {
	if _, err := c.Seal(ctx); err != nil {
		return Report{}, err
	}
	r, err := c.Verify(ctx)
	if err != nil {
		return Report{}, err
	}
	err = pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		return NewWriter().Record(ctx, tx, Event{ActorType: Staff, ActorID: operator, Action: "audit.chain.verified", EntityType: "audit_chain",
			Details: map[string]any{"ok": r.OK, "links": r.Links, "head": r.Head}})
	})
	return r, err
}

// LastCheck is the latest verification, or nil before the first.
func (c *Chain) LastCheck(ctx context.Context) (*Report, error) {
	row, err := store.New(c.pool).LatestChainCheck(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(row.Report, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

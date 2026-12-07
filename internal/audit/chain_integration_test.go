//go:build integration

package audit_test

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
)

var chainKey = audit.ChainKey([]byte("0123456789abcdef0123456789abcdef"))

// record writes n audit events, each in its own transaction, and returns the last row's id.
func record(t *testing.T, pool *pgxpool.Pool, n int) int64 {
	t.Helper()
	ctx := context.Background()
	for i := range n {
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return audit.NewWriter().Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: "staff:alice", Action: "test.action",
				EntityType: "thing", EntityID: strconv.Itoa(i), Details: map[string]any{"n": i, "note": "ünïcode, \"quotes\""}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	var id int64
	if err := pool.QueryRow(ctx, `SELECT max(id) FROM audit.audit_log`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// owner runs sql as the database owner with triggers and foreign keys off: what someone with the database's keys,
// but not the api's, could do.
func owner(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	c, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	for _, s := range []string{"RESET ROLE", "SET session_replication_role = replica"} {
		if _, err := c.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	_, err = c.Exec(ctx, sql, args...)
	_, _ = c.Exec(ctx, "SET session_replication_role = origin")
	_, _ = c.Exec(ctx, "SET ROLE app_api")
	if err != nil {
		t.Fatal(err)
	}
}

func verify(t *testing.T, c *audit.Chain) audit.Report {
	t.Helper()
	r, err := c.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestChain_SealsEveryRowOnceAndVerifies(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	c := audit.NewChain(pool, clock.Postgres{}, chainKey)
	if r := verify(t, c); !r.OK || r.Links != 0 || r.HeadSeq != 0 {
		t.Fatalf("an empty chain: %+v", r)
	}
	record(t, pool, 5)
	if n, err := c.Seal(ctx); err != nil || n != 5 {
		t.Fatalf("seal %d %v", n, err)
	}
	if n, err := c.Seal(ctx); err != nil || n != 0 {
		t.Fatalf("sealing again sealed %d %v", n, err)
	}
	first := verify(t, c)
	if !first.OK || first.Links != 5 || first.HeadSeq != 5 || len(first.Head) != 64 {
		t.Fatalf("verify %+v", first)
	}
	record(t, pool, 3)
	if n, _ := c.Seal(ctx); n != 3 {
		t.Fatalf("the next rows: %d", n)
	}
	second := verify(t, c)
	if !second.OK || second.Links != 8 || second.Head == first.Head {
		t.Fatalf("after more rows %+v", second)
	}
	// the chain and its checks are append-only for the application
	if _, err := pool.Exec(ctx, `UPDATE audit.audit_chain SET mac = mac WHERE seq = 1`); err == nil {
		t.Fatal("a link was updated")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM audit.audit_chain_checks`); err == nil {
		t.Fatal("a check was deleted")
	}
	last, err := c.LastCheck(ctx)
	if err != nil || last == nil || last.Head != second.Head {
		t.Fatalf("last check %+v %v", last, err)
	}
	// another key cannot vouch for this chain: every link fails
	if r := verify(t, audit.NewChain(pool, clock.Postgres{}, audit.ChainKey([]byte("another deployment's AUTH_KEY..")))); r.OK || len(r.Problems["row_or_link_changed"]) != 8 {
		t.Fatalf("another key: %+v", r)
	}
}

func TestChain_ConcurrentSealersNeverForkTheChain(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	c := audit.NewChain(pool, clock.Postgres{}, chainKey)
	record(t, pool, 30)
	var wg sync.WaitGroup
	sealed := make([]int, 4)
	for i := range sealed {
		wg.Go(func() {
			n, err := c.Seal(ctx)
			if err != nil {
				t.Error(err)
			}
			sealed[i] = n
		})
	}
	wg.Wait()
	if total := sealed[0] + sealed[1] + sealed[2] + sealed[3]; total != 30 {
		t.Fatalf("sealed %v", sealed)
	}
	if r := verify(t, c); !r.OK || r.Links != 30 {
		t.Fatalf("%+v", r)
	}
}

func TestChain_FindsEveryKindOfTampering(t *testing.T) {
	for name, tc := range map[string]struct {
		sql  string
		kind string
	}{
		"a row's details changed":     {`UPDATE audit.audit_log SET details = '{"n": 99}' WHERE id = $1`, "row_or_link_changed"},
		"a row's actor changed":       {`UPDATE audit.audit_log SET actor_id = 'staff:mallory' WHERE id = $1`, "row_or_link_changed"},
		"a row's time changed":        {`UPDATE audit.audit_log SET at = at - interval '1 day' WHERE id = $1`, "row_or_link_changed"},
		"a row removed":               {`DELETE FROM audit.audit_log WHERE id = $1`, "row_removed"},
		"a link changed":              {`UPDATE audit.audit_chain SET mac = sha256(mac) WHERE audit_id = $1`, "row_or_link_changed"},
		"a link removed":              {`DELETE FROM audit.audit_chain WHERE audit_id = $1`, "gap"},
		"a row slipped in, backdated": {`INSERT INTO audit.audit_log (at, actor_type, action, entity_type) SELECT now() - interval '3 hours', 'system', 'forged', 'thing' WHERE $1::bigint > 0`, "never_sealed"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			pool := testpg.Pool(t, "app_api")
			c := audit.NewChain(pool, clock.Postgres{}, chainKey)
			last := record(t, pool, 4)
			if _, err := c.Seal(ctx); err != nil {
				t.Fatal(err)
			}
			owner(t, pool, tc.sql, last-2)
			if _, err := c.Seal(ctx); err != nil { // the sealer does not pick up a backdated row
				t.Fatal(err)
			}
			r := verify(t, c)
			if r.OK || len(r.Problems[tc.kind]) == 0 {
				t.Fatalf("not caught as %s: %+v", tc.kind, r)
			}
			if tc.kind == "row_or_link_changed" && !strings.Contains(r.Problems[tc.kind][0], "audit row "+strconv.FormatInt(last-2, 10)) {
				t.Fatalf("the wrong row named: %v", r.Problems)
			}
			if len(r.Problems) != 1 || len(r.Problems[tc.kind]) != 1 {
				t.Fatalf("one change, reported once: %v", r.Problems)
			}
		})
	}
}

func TestChain_VerifyByRecordsWhoAsked(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Pool(t, "app_api")
	c := audit.NewChain(pool, clock.Postgres{}, chainKey)
	record(t, pool, 2)
	r, err := c.VerifyBy(ctx, "staff:owner")
	if err != nil || !r.OK || r.Links != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	var actor, head string
	if err := pool.QueryRow(ctx, `SELECT actor_id, details->>'head' FROM audit.audit_log WHERE action = 'audit.chain.verified'`).Scan(&actor, &head); err != nil ||
		actor != "staff:owner" || head != r.Head {
		t.Fatalf("recorded %q %q %v", actor, head, err)
	}
	if n, _ := c.Seal(ctx); n != 1 {
		t.Fatalf("the record of the check is sealed by the next run: %d", n)
	}
}

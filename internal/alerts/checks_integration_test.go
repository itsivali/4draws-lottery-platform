//go:build integration

package alerts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
)

func TestWatch_AWarningThatWaitsTooLongBecomesAPageAndIsSentAgain(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	f := &firing{alerts: []alerts.Alert{{Kind: "test.wait", Subject: "a", Severity: alerts.Warn, Summary: "waiting 1 h", Details: map[string]any{"age": "1 h"}}}}
	svc := e.service(f.check("test", "test.wait"))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "raised test.wait") {
		t.Fatalf("first %v", got)
	}
	e.clk.Advance(3 * time.Hour)
	f.alerts[0].Severity, f.alerts[0].Summary, f.alerts[0].Details = alerts.Page, "waiting 4 h", map[string]any{"age": "4 h"}
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	msgs := e.inbox.got
	if len(msgs) != 1 || msgs[0].Event != "escalated" || msgs[0].Alert.Severity != alerts.Page || !strings.HasPrefix(msgs[0].Text, "[ESCALATED] [PAGE] waiting 4 h") {
		t.Fatalf("escalation %+v", msgs)
	}
	e.inbox.take()
	open, _ := openAlerts(svc)
	if len(open) != 1 || open[0].Severity != alerts.Page || open[0].Occurrences != 2 || open[0].Notifications != 2 {
		t.Fatalf("after escalation %+v", open)
	}
	var details map[string]any
	if err := json.Unmarshal(open[0].Details, &details); err != nil || details["escalated_from"] != "warn" || details["age"] != "4 h" || details["escalated_at"] == nil {
		t.Fatalf("details %s", open[0].Details)
	}
	// still a page an hour on: a reminder, and the escalation record survives the refresh of the details
	e.clk.Advance(61 * time.Minute)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "reminder test.wait") {
		t.Fatalf("reminder %v", got)
	}
	// raised again as a warning, it stays a page
	f.alerts[0].Severity = alerts.Warn
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := svc.Get(ctx, open[0].ID)
	if err != nil || d.Severity != alerts.Page || d.Check != "test" || len(d.History) != 2 || d.History[0].Event != "raised" || d.History[1].Event != "escalated" {
		t.Fatalf("detail %+v %v", d, err)
	}
	if err := json.Unmarshal(d.Details, &details); err != nil || details["escalated_from"] != "warn" {
		t.Fatalf("details after the refresh %s", d.Details)
	}
	if _, err := svc.Get(ctx, "not-a-uuid"); !errors.Is(err, alerts.ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}

func TestList_FiltersPagesAndCountsKinds(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	var fired []alerts.Alert
	for i, sub := range []string{"a", "b", "c", "d", "e"} {
		sev := alerts.Warn
		if i%2 == 0 {
			sev = alerts.Page
		}
		fired = append(fired, alerts.Alert{Kind: "test.k" + strings.Repeat("x", i%2), Subject: sub, Severity: sev, Summary: "s " + sub})
	}
	f := &firing{}
	svc := e.service(f.check("test", "test.k", "test.kx"), (&firing{}).check("quiet", "test.quiet"))
	// Raise them a minute apart, a first, so "newest first" has one right answer: alerts raised in the same Watch
	// share first_seen_at, and ids made in the same millisecond do not sort in creation order.
	for i := range fired {
		f.alerts = fired[:i+1]
		if err := svc.Watch(ctx); err != nil {
			t.Fatal(err)
		}
		e.clk.Advance(time.Minute)
	}
	all, _ := openAlerts(svc)
	if len(all) != 5 {
		t.Fatalf("open %+v", all)
	}
	// acknowledge one, resolve another
	if _, err := svc.Acknowledge(ctx, all[0].ID, "operator:alice", "mine"); err != nil {
		t.Fatal(err)
	}
	f.alerts = fired[1:]
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		f    alerts.Filter
		want int
	}{
		"open":         {alerts.Filter{}, 4},
		"acknowledged": {alerts.Filter{State: alerts.Acknowledged}, 1},
		"resolved":     {alerts.Filter{State: alerts.Resolved}, 1},
		"all":          {alerts.Filter{State: alerts.All}, 5},
		"pages":        {alerts.Filter{Severity: alerts.Page}, 2},
		"warn of kind": {alerts.Filter{Kind: "test.kx", Severity: alerts.Warn}, 2},
		"no such kind": {alerts.Filter{Kind: "nope"}, 0},
	} {
		l, err := svc.List(ctx, tc.f)
		if err != nil || len(l.Alerts) != tc.want || l.NextBefore != "" {
			t.Errorf("%s: %d alerts (want %d), next %q, %v", name, len(l.Alerts), tc.want, l.NextBefore, err)
		}
	}
	// pages of two, newest first, continued with the cursor
	var seen []string
	before := ""
	for pages := 0; pages < 5; pages++ {
		l, err := svc.List(ctx, alerts.Filter{State: alerts.All, Limit: 2, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range l.Alerts {
			seen = append(seen, a.Subject)
		}
		if l.NextBefore == "" {
			break
		}
		before = l.NextBefore
	}
	if strings.Join(seen, "") != "edcba" {
		t.Fatalf("paged %v", seen)
	}
	if _, err := svc.List(ctx, alerts.Filter{Before: "yesterday|x"}); !errors.Is(err, alerts.ErrCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
	kinds, err := svc.Kinds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, k := range kinds {
		got[k.Kind] = k.Open
	}
	if len(kinds) != 4 || got["test.k"] != 2 || got["test.kx"] != 2 || got["test.quiet"] != 0 || got["alerts.check_failed"] != 0 {
		t.Fatalf("kinds %+v", kinds)
	}
}

// seed makes a player and returns their id.
func seed(t *testing.T, e *env, msisdn string) string {
	t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO identity.users (msisdn) VALUES ($1) RETURNING id::text`, msisdn).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func exec(t *testing.T, e *env, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// asAPI runs one statement as the api's role (which, unlike the worker's, may insert closure requests).
func asAPI(t *testing.T, e *env, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SET ROLE app_api"); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, sql, args...)
	if _, rerr := conn.Exec(ctx, "SET ROLE app_worker"); rerr != nil {
		t.Fatal(rerr)
	}
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func kindsOf(msgs []alerts.Message) map[string]alerts.Message {
	out := map[string]alerts.Message{}
	for _, m := range msgs {
		out[m.Event+" "+m.Alert.Kind] = m
	}
	return out
}

func TestTopUpsCheck_UnconfirmedWarnsThenPagesStuckPendingPagesOrphansWarn(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	th := alerts.DefaultThresholds()
	svc := e.service(alerts.TopUpsCheck(e.pool, e.clk, 15*time.Minute, th))
	user := seed(t, e, "254705000001")
	at := now(t, e)
	var unconfirmed, pending string
	if err := e.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, msisdn, idempotency_key, failure_reason, created_at, updated_at)
		VALUES ($1, 'stk', 'unconfirmed', 50, '254705000001', 'k1', 'still_pending_at_expiry', $2, $2) RETURNING id::text`, user, at.Add(-20*time.Minute)).Scan(&unconfirmed); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, msisdn, idempotency_key, created_at, updated_at)
		VALUES ($1, 'stk', 'stk_sent', 20, '254705000001', 'k2', $2, $2) RETURNING id::text`, user, at.Add(-20*time.Minute)).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	exec(t, e, `INSERT INTO payments.stk_orphan_callbacks (checkout_request_id, raw_payload, received_at) VALUES ('ws_CO_1', '{}', $1), ('ws_CO_1', '{}', $1)`, at.Add(-time.Hour))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if len(got) != 1 {
		t.Fatalf("too early for the unconfirmed one and the pending one: %v", got)
	}
	orphan := got["raised "+alerts.KindTopUpOrphanCallbacks]
	if orphan.Alert.Subject != "ws_CO_1" || orphan.Alert.Severity != alerts.Warn || !strings.Contains(orphan.Alert.Summary, "2 STK callback(s)") {
		t.Fatalf("orphans %+v", orphan.Alert)
	}
	e.clk.Advance(11 * time.Minute) // 31 min: the unconfirmed one warns; 15 + 10 min: the pending one is stuck
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	u := got["raised "+alerts.KindTopUpUnconfirmed]
	if u.Alert.Subject != unconfirmed || u.Alert.Severity != alerts.Warn || !strings.Contains(u.Alert.Summary, "KES 50 from 254705***001") || !strings.Contains(u.Alert.Summary, "31 min") {
		t.Fatalf("unconfirmed %+v", u.Alert)
	}
	var details map[string]any
	if json.Unmarshal(u.Alert.Details, &details) != nil || details["reason"] != "still_pending_at_expiry" || details["msisdn"] != "254705***001" {
		t.Fatalf("details %s", u.Alert.Details)
	}
	p := got["raised "+alerts.KindTopUpOverduePending]
	if p.Alert.Subject != pending || p.Alert.Severity != alerts.Page || !strings.Contains(p.Alert.Summary, "still stk_sent") {
		t.Fatalf("pending %+v", p.Alert)
	}
	// four hours on, the unconfirmed one pages; the pending one got settled and the orphan is older than a day
	exec(t, e, `UPDATE payments.payments SET status = 'unconfirmed', failure_reason = 'still_pending_at_expiry' WHERE id = $1`, pending)
	e.clk.Advance(4 * time.Hour)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if esc := got["escalated "+alerts.KindTopUpUnconfirmed]; esc.Alert.Subject != unconfirmed || esc.Alert.Severity != alerts.Page {
		t.Fatalf("escalated %v", got)
	}
	if _, ok := got["resolved "+alerts.KindTopUpOverduePending]; !ok {
		t.Fatalf("pending settled %v", got)
	}
	if _, ok := got["raised "+alerts.KindTopUpUnconfirmed]; !ok { // the formerly pending one, now unconfirmed for 4 h 31 min
		t.Fatalf("second unconfirmed %v", got)
	}
	e.clk.Advance(20 * time.Hour)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "resolved "+alerts.KindTopUpOrphanCallbacks, "reminder "+alerts.KindTopUpUnconfirmed, "reminder "+alerts.KindTopUpUnconfirmed) {
		t.Fatalf("a day later %v", got)
	}
	// an operator settles them: the alerts clear
	exec(t, e, `UPDATE payments.payments SET status = 'failed' WHERE status = 'unconfirmed'`)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "resolved "+alerts.KindTopUpUnconfirmed, "resolved "+alerts.KindTopUpUnconfirmed) {
		t.Fatalf("settled %v", got)
	}
}

func TestPaybillCheck_SuspenseWarnsThenPagesAndUnverifiedWarns(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.PaybillCheck(e.pool, e.clk, alerts.DefaultThresholds()))
	at := now(t, e)
	exec(t, e, `INSERT INTO payments.c2b_unmatched (mpesa_receipt, msisdn, account_ref, amount_kes, raw_payload, reason, created_at)
		VALUES ('RCPT00001', '254705000002', '0799', 300, '{}', 'no_such_account', $1)`, at.Add(-30*time.Minute))
	exec(t, e, `INSERT INTO payments.c2b_confirmations (trans_id, shortcode, bill_ref, amount_kes, raw_confirmation, status, outcome_reason, created_at)
		VALUES ('TJK1AB2CD3', '600982', '254705000002', 100, '{}', 'unverified', 'status query failed', $1)`, at.Add(-30*time.Minute))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if len(got) != 1 || got["raised "+alerts.KindPaybillUnverified].Alert.Subject != "TJK1AB2CD3" {
		t.Fatalf("first %v", got)
	}
	e.clk.Advance(31 * time.Minute)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if s := got["raised "+alerts.KindSuspenseOpen]; s.Alert.Subject != "RCPT00001" || s.Alert.Severity != alerts.Warn || !strings.Contains(s.Alert.Summary, "KES 300") || !strings.Contains(s.Alert.Summary, "no_such_account") {
		t.Fatalf("suspense %+v", s.Alert)
	}
	e.clk.Advance(24 * time.Hour)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if s := got["escalated "+alerts.KindSuspenseOpen]; s.Alert.Severity != alerts.Page {
		t.Fatalf("a day in suspense %v", got)
	}
	exec(t, e, `UPDATE payments.c2b_unmatched SET status = 'refunded', refund_ref = 'R1', resolved_at = now(), resolved_by = 'operator:alice' WHERE mpesa_receipt = 'RCPT00001'`)
	exec(t, e, `UPDATE payments.c2b_confirmations SET status = 'status_requested' WHERE trans_id = 'TJK1AB2CD3'`)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "resolved "+alerts.KindSuspenseOpen, "resolved "+alerts.KindPaybillUnverified) {
		t.Fatalf("settled %v", got)
	}
}

func TestPayoutsCheck_AwaitingApprovalWarnsThenPagesAndFailuresPageForADay(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.PayoutsCheck(e.pool, e.clk, alerts.DefaultThresholds()))
	user := seed(t, e, "254705000003")
	at := now(t, e)
	var held, failed string
	if err := e.pool.QueryRow(ctx, `INSERT INTO payouts.payouts (user_id, kind, status, gross_kes, net_kes, msisdn, originator_conversation_id, idempotency_key, reason, created_at, updated_at)
		VALUES ($1, 'withdrawal', 'held', 5000, 5000, '254705000003', 'oc-1', 'k1', 'above the automatic limit', $2, $2) RETURNING id::text`, user, at.Add(-time.Hour)).Scan(&held); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO payouts.payouts (user_id, kind, status, gross_kes, net_kes, msisdn, originator_conversation_id, idempotency_key, reason, settled_at, created_at, updated_at)
		VALUES ($1, 'withdrawal', 'failed', 200, 200, '254705000003', 'oc-2', 'k2', 'B2C: insufficient float', $2, $2, $2) RETURNING id::text`, user, at.Add(-time.Hour)).Scan(&failed); err != nil {
		t.Fatal(err)
	}
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if len(got) != 1 || got["raised "+alerts.KindPayoutFailed].Alert.Subject != failed || got["raised "+alerts.KindPayoutFailed].Alert.Severity != alerts.Page {
		t.Fatalf("first %v", got)
	}
	e.clk.Advance(time.Hour + time.Minute)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if a := got["raised "+alerts.KindPayoutAwaiting]; a.Alert.Subject != held || a.Alert.Severity != alerts.Warn || !strings.Contains(a.Alert.Summary, "KES 5000") || !strings.Contains(a.Alert.Summary, "for approval") {
		t.Fatalf("held %+v (%v)", a.Alert, got)
	}
	e.clk.Advance(24 * time.Hour)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if a := got["escalated "+alerts.KindPayoutAwaiting]; a.Alert.Severity != alerts.Page {
		t.Fatalf("a day held %v", got)
	}
	if _, ok := got["resolved "+alerts.KindPayoutFailed]; !ok {
		t.Fatalf("a day-old failure still pages %v", got)
	}
}

func TestOpsChecks_JobsThrottlingKYCQueueClosuresAndFloat(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	th := alerts.DefaultThresholds()
	th.B2CFloatFloorKES = 1000
	svc := e.service(alerts.JobsCheck(e.pool, e.clk, th), alerts.KYCQueueCheck(e.pool, e.clk, th), alerts.ClosuresCheck(e.pool, e.clk, th), alerts.B2CFloatCheck(e.pool, th))
	at := now(t, e)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if len(got) != 1 || !strings.Contains(got["raised "+alerts.KindB2CFloatLow].Alert.Summary, "KES 0, below the floor of KES 1000") {
		t.Fatalf("quiet system %v", got)
	}
	// jobs: one discarded, one retrying at attempt 5, and throttling in the STK errors
	errs := func(msg string, n int) string {
		parts := make([]string, 0, n)
		for i := 0; i < n; i++ {
			raw, _ := json.Marshal(map[string]any{"at": at.Add(-time.Minute), "attempt": i + 1, "error": msg})
			parts = append(parts, string(raw))
		}
		return "{" + strings.Join(quoted(parts), ",") + "}"
	}
	exec(t, e, `INSERT INTO river.river_job (kind, args, queue, state, max_attempts, priority, attempt, finalized_at, errors)
		VALUES ('payouts.send', '{}', 'default', 'discarded', 25, 1, 25, $1, $2::jsonb[])`, at, errs("daraja: refused the initiator", 1))
	exec(t, e, `INSERT INTO river.river_job (kind, args, queue, state, max_attempts, priority, attempt, errors)
		VALUES ('payments.stk_verify', '{}', 'default', 'retryable', 25, 1, 5, $1::jsonb[])`, errs("daraja: throttled", 5))
	// kyc: one account in manual review for 25 h; a closure open for 8 days
	user := seed(t, e, "254705000004")
	exec(t, e, `UPDATE identity.users SET kyc_status = 'manual_review' WHERE id = $1`, user)
	exec(t, e, `INSERT INTO kyc.kyc_checks (user_id, id_number_enc, id_number_hash, full_name_enc, date_of_birth_enc, status, provider, created_at)
		VALUES ($1, '\x00', '\x00', '\x00', '\x00', 'manual_review', 'manual', $2)`, user, at.Add(-25*time.Hour))
	asAPI(t, e, `INSERT INTO identity.closure_requests (user_id, requested_at) VALUES ($1, $2)`, user, at.Add(-8*24*time.Hour))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	sent := len(e.inbox.got)
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if sent != 5 { // two job kinds, the throttling, the queue and the closure
		t.Fatalf("sent %d: %v", sent, got)
	}
	l, _ := svc.List(ctx, alerts.Filter{Kind: alerts.KindJobsFailing})
	bySubject := map[string]alerts.View{}
	for _, a := range l.Alerts {
		bySubject[a.Subject] = a
	}
	if a := bySubject["payouts.send"]; a.Severity != alerts.Page || !strings.Contains(a.Summary, "1 payouts.send job(s) were given up on") || !strings.Contains(a.Summary, "refused the initiator") {
		t.Fatalf("discarded %+v", a)
	}
	if a := bySubject["payments.stk_verify"]; a.Severity != alerts.Warn || !strings.Contains(a.Summary, "after 5 attempts") {
		t.Fatalf("retrying %+v", a)
	}
	if thr := got["raised "+alerts.KindDarajaThrottled]; thr.Alert.Severity != alerts.Warn || !strings.Contains(thr.Alert.Summary, "throttled 5 STK requests") {
		t.Fatalf("throttled %+v", thr.Alert)
	}
	if k := got["raised "+alerts.KindKYCQueueStale]; k.Alert.Severity != alerts.Warn || k.Alert.Subject != "review" || !strings.Contains(k.Alert.Summary, "1 identity submission(s)") || !strings.Contains(k.Alert.Summary, "25 h") {
		t.Fatalf("kyc %+v", k.Alert)
	}
	if c := got["raised "+alerts.KindClosureWaiting]; c.Alert.Severity != alerts.Warn || c.Alert.Subject != user || !strings.Contains(c.Alert.Summary, "8 d ago") {
		t.Fatalf("closure %+v", c.Alert)
	}
	// the queue ages into a page; the jobs are retried and the closure carried out
	e.clk.Advance(48 * time.Hour)
	exec(t, e, `UPDATE river.river_job SET state = 'available', finalized_at = NULL, attempt = 0`)
	exec(t, e, `UPDATE identity.closure_requests SET closed_at = $1, closed_by = $2 WHERE user_id = $2`, at.Add(48*time.Hour), user)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "escalated "+alerts.KindKYCQueueStale, "resolved "+alerts.KindJobsFailing, "resolved "+alerts.KindJobsFailing,
		"resolved "+alerts.KindDarajaThrottled, "resolved "+alerts.KindClosureWaiting) {
		t.Fatalf("two days on %v", got)
	}
}

func quoted(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return out
}

// A receipt a player gave for an uncredited top-up (ADR 0024) reaches a person when M-Pesa does not confirm it, or does
// not answer about it in time; a claim being asked about is left alone.
func TestTopUpsCheck_ReceiptClaimsMpesaDidNotConfirmReachAPerson(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.TopUpsCheck(e.pool, e.clk, 15*time.Minute, alerts.DefaultThresholds()))
	user := seed(t, e, "254705000002")
	at := now(t, e)
	var checking, unverified string
	// started long ago so their unconfirmed alerts are out of the way; the claims are fresh
	for _, row := range []struct {
		dst         *string
		key, status string
		note        any
	}{{&checking, "c1", "checking", nil}, {&unverified, "c2", "unverified", "M-Pesa did not confirm the receipt: does not exist"}} {
		if err := e.pool.QueryRow(ctx, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, msisdn, idempotency_key, failure_reason,
			claimed_receipt, claimed_at, claim_status, claim_note, created_at, updated_at)
			VALUES ($1, 'stk', 'unconfirmed', 100, '254705000002', $2, 'paid_without_callback', $3, $4, $5, $6, $4, $4) RETURNING id::text`,
			user, row.key, "QJ7XK2M9P"+row.key[1:], at.Add(-5*time.Minute), row.status, row.note).Scan(row.dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	c := got["raised "+alerts.KindTopUpReceiptClaim]
	if c.Alert.Subject != unverified || c.Alert.Severity != alerts.Warn || !strings.Contains(c.Alert.Summary, "did not confirm") {
		t.Fatalf("unverified claim %+v (all %v)", c.Alert, got)
	}
	e.clk.Advance(11 * time.Minute) // the checking one has waited 16 min for M-Pesa
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if w := got["raised "+alerts.KindTopUpReceiptClaim]; w.Alert.Subject != checking || !strings.Contains(w.Alert.Summary, "has not answered") {
		t.Fatalf("waiting claim %v", got)
	}
	// both get settled: credited, and rejected by an operator
	exec(t, e, `UPDATE payments.payments SET status = 'credited', amount_confirmed_kes = 100, mpesa_receipt = claimed_receipt, claim_status = 'confirmed' WHERE id = $1`, checking)
	exec(t, e, `UPDATE payments.payments SET status = 'failed', failure_reason = 'not_on_statement', claim_status = 'rejected' WHERE id = $1`, unverified)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(e.inbox.got); n < 2 {
		t.Fatalf("both claim alerts resolve: %v", kindsOf(e.inbox.got))
	}
}

func TestTopUpsCheck_PromptsSafaricomAcceptedButNobodyAnsweredPage(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.TopUpsCheck(e.pool, e.clk, 15*time.Minute, alerts.DefaultThresholds()))
	user := seed(t, e, "254705000002")
	at := now(t, e)
	prompt := func(key string, ago time.Duration) {
		exec(t, e, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, msisdn, idempotency_key, checkout_request_id,
			failure_reason, created_at, updated_at)
			VALUES ($1, 'stk', 'unconfirmed', 50, '254705000002', $2, 'ws_CO_'||$2, 'still_pending_at_expiry', $3, $3)`, user, key, at.Add(-ago))
	}
	prompt("p1", 10*time.Minute)
	prompt("p2", 20*time.Minute)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); len(got) != 0 {
		t.Fatalf("two unanswered prompts are not yet a pattern: %v", got)
	}
	prompt("p3", 30*time.Minute)
	prompt("p0", 2*time.Hour) // outside the hour: not counted
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	a := got["raised "+alerts.KindPromptsUnanswered]
	if a.Alert.Severity != alerts.Page || !strings.Contains(a.Alert.Summary, "3 M-Pesa prompts") {
		t.Fatalf("unanswered prompts %+v (all: %v)", a.Alert, got)
	}
	// one answer is enough: M-Pesa is reaching phones
	exec(t, e, `UPDATE payments.payments SET raw_callback = '{}' WHERE idempotency_key = 'p2'`)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !slices.Contains(got, "resolved "+alerts.KindPromptsUnanswered) {
		t.Fatalf("not resolved after an answer: %v", got)
	}
}

func TestRegisterCheck_LicencesNearExpiryWarnExpiredOnesPageReviewsOverdueWarn(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.RegisterCheck(e.pool, e.clk))
	at := now(t, e)
	day := func(d int) string { return at.AddDate(0, 0, d).Format("2006-01-02") }
	exec(t, e, `INSERT INTO compliance.licences (name, issuer, status, expires_on, created_at, updated_at, updated_by) VALUES
		('Soon', 'GRA', 'active', $1::date, now(), now(), 'test'),
		('Gone', 'GRA', 'active', $2::date, now(), now(), 'test'),
		('Far', 'GRA', 'active', $3::date, now(), now(), 'test'),
		('Old, already recorded expired', 'GRA', 'expired', $2::date, now(), now(), 'test')`, day(30), day(-3), day(200))
	exec(t, e, `UPDATE compliance.requirements SET review_due = $1::date, owner = 'Counsel' WHERE id = 'GCA-16'`, day(-1))
	exec(t, e, `UPDATE compliance.requirements SET review_due = $1::date WHERE id = 'TAX-01'`, day(-1)) // not applicable: no review
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	var soon, gone, review []alerts.Message
	for _, m := range e.inbox.got {
		if m.Event != "raised" {
			continue
		}
		switch m.Alert.Kind {
		case alerts.KindLicenceExpiring:
			soon = append(soon, m)
		case alerts.KindLicenceExpired:
			gone = append(gone, m)
		case alerts.KindReviewOverdue:
			review = append(review, m)
		}
	}
	if len(soon) != 1 || soon[0].Alert.Severity != alerts.Warn || !strings.Contains(soon[0].Alert.Summary, "Soon expires in 30 days") {
		t.Fatalf("expiring %+v", soon)
	}
	if len(gone) != 1 || gone[0].Alert.Severity != alerts.Page || !strings.Contains(gone[0].Alert.Summary, "Gone expired 3 days ago") {
		t.Fatalf("expired %+v", gone)
	}
	if len(review) != 1 || review[0].Alert.Subject != "GCA-16" || !strings.Contains(review[0].Alert.Summary, "Counsel should review it") {
		t.Fatalf("reviews %+v", review)
	}
}

func TestComplaintsCheck_UnacknowledgedWarnsLatePagesAnsweredIsQuiet(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	svc := e.service(alerts.ComplaintsCheck(e.pool, e.clk))
	at := now(t, e)
	add := func(ref, status string, ackBy, answerBy time.Duration, acked bool) {
		exec(t, e, `INSERT INTO complaints.complaints (reference, contact, channel, category, subject, description, status, acknowledge_by, answer_by,
			acknowledged_at, resolved_at, outcome, created_by, created_at, updated_at)
			VALUES ($1, 'x@example.com', 'email', 'payment', 's', 'd', $2, $3, $4, CASE WHEN $5 THEN $6::timestamptz END,
			CASE WHEN $2 = 'resolved' THEN $6::timestamptz END, CASE WHEN $2 = 'resolved' THEN 'answered' ELSE '' END, 'test', $6, $6)`,
			ref, status, at.Add(ackBy), at.Add(answerBy), acked, at)
	}
	add("C-1", "open", -time.Hour, 13*24*time.Hour, false)        // not acknowledged in time
	add("C-2", "acknowledged", -48*time.Hour, -2*time.Hour, true) // answer late
	add("C-3", "acknowledged", -48*time.Hour, 24*time.Hour, true) // on time
	add("C-4", "resolved", -48*time.Hour, -24*time.Hour, true)    // answered
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	var unack, late []alerts.Message
	for _, m := range e.inbox.got {
		switch m.Alert.Kind {
		case alerts.KindComplaintUnacknowledged:
			unack = append(unack, m)
		case alerts.KindComplaintLate:
			late = append(late, m)
		}
	}
	if len(unack) != 1 || unack[0].Alert.Severity != alerts.Warn || !strings.Contains(unack[0].Alert.Summary, "C-1") {
		t.Fatalf("unacknowledged %+v", unack)
	}
	if len(late) != 1 || late[0].Alert.Severity != alerts.Page || !strings.Contains(late[0].Alert.Summary, "C-2") {
		t.Fatalf("late %+v", late)
	}
}

// Since ADR 0054 an outage at Daraja snoozes the verify job instead of failing it: the alerts read what verification
// recorded. Failed queries warn; top-ups settled unconfirmed because M-Pesa could not be asked page.
func TestJobsCheck_DarajaOutagesAreSeenInWhatVerificationRecorded(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	th := alerts.DefaultThresholds()
	svc := e.service(alerts.JobsCheck(e.pool, e.clk, th))
	at := now(t, e)
	user := seed(t, e, "254705000077")
	for i := range 5 {
		exec(t, e, `INSERT INTO payments.payments (user_id, channel, amount_requested_kes, msisdn, idempotency_key, status, last_verify_result, last_verify_at)
			VALUES ($1, 'stk', 100, '254705000077', $2, 'stk_sent', 'unavailable', $3)`, user, fmt.Sprint("u", i), at.Add(-time.Minute))
	}
	for i := range 5 {
		exec(t, e, `INSERT INTO payments.payments (user_id, channel, amount_requested_kes, msisdn, idempotency_key, status, last_verify_result, last_verify_at)
			VALUES ($1, 'stk', 100, '254705000077', $2, 'stk_sent', 'throttled', $3)`, user, fmt.Sprint("t", i), at.Add(-time.Minute))
	}
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if a := got["raised "+alerts.KindDarajaUnavailable]; a.Alert.Severity != alerts.Warn || !strings.Contains(a.Alert.Summary, "failed 5 STK status queries") {
		t.Fatalf("unavailable %+v (all %v)", a.Alert, got)
	}
	if a := got["raised "+alerts.KindDarajaThrottled]; a.Alert.Severity != alerts.Warn || !strings.Contains(a.Alert.Summary, "throttled 5 STK requests") {
		t.Fatalf("throttled %+v", a.Alert)
	}
	exec(t, e, `UPDATE payments.payments SET status = 'unconfirmed', failure_reason = 'provider_unavailable', settled_at = $1 WHERE idempotency_key = 'u0'`, at)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if got["escalated "+alerts.KindDarajaUnavailable].Alert.Severity != alerts.Page {
		t.Fatalf("an unconfirmed top-up did not page: %v", got)
	}
	e.clk.Advance(time.Hour) // the outage is over
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !slices.Contains(got, "resolved "+alerts.KindDarajaUnavailable) || !slices.Contains(got, "resolved "+alerts.KindDarajaThrottled) {
		t.Fatalf("an hour on: %v", got)
	}
}

func TestDarajaGuardCheck_OpenCircuitsWarnAndALostLimiterPages(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	var open []string
	var fail error
	svc := e.service(alerts.DarajaGuardCheck(func(context.Context) ([]string, error) { return open, fail }))
	open = []string{"stk_query"}
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	if a := got["raised "+alerts.KindDarajaCircuitOpen]; a.Alert.Severity != alerts.Warn || a.Alert.Subject != "stk_query" {
		t.Fatalf("circuit %v", got)
	}
	if err := svc.Watch(ctx); err != nil { // still open: no second message
		t.Fatal(err)
	}
	if got := e.inbox.take(); len(got) != 0 {
		t.Fatalf("repeated %v", got)
	}
	open, fail = nil, errors.New("dial tcp: connection refused")
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	if a := got["raised "+alerts.KindDarajaLimiter]; a.Alert.Severity != alerts.Page {
		t.Fatalf("limiter %v", got)
	}
}

// statementFile stores an uploaded statement as the payments service would (ADR 0065): its span and its rows.
func statementFile(t *testing.T, e *env, sha string, rows ...statementRow) {
	t.Helper()
	from, to := rows[0].at, rows[0].at
	for _, r := range rows {
		from, to = minTime(from, r.at), maxTime(to, r.at)
	}
	exec(t, e, `INSERT INTO payments.statement_files (sha256, first_seen_at, rows_total, from_at, to_at) VALUES ($1, now(), $2, $3, $4)`,
		strings.Repeat(sha, 64), len(rows), from, to)
	for _, r := range rows {
		exec(t, e, `INSERT INTO payments.statement_rows (receipt, completed_at, paid_in_kes, withdrawn_kes, status, first_sha256)
			VALUES ($1, $2, $3, 0, 'Completed', $4) ON CONFLICT DO NOTHING`, r.receipt, r.at, r.kes, strings.Repeat(sha, 64))
	}
}

type statementRow struct {
	receipt string
	at      time.Time
	kes     int64
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func TestStatementCheck_EachDayIsHeldAgainstTheUploadedStatements(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	th := alerts.DefaultThresholds()
	if off, err := alerts.StatementCheck(e.pool, e.clk, th).Run(ctx); err != nil || off != nil {
		t.Fatalf("off by default: %v %v", off, err)
	}
	th.StatementCheckDays = 3
	svc := e.service(alerts.StatementCheck(e.pool, e.clk, th))
	user := seed(t, e, "254705000009")
	eat := time.FixedZone("EAT", 3*3600)
	day := func(d, h int) time.Time { return time.Date(2026, 10, d, h, 0, 0, 0, eat) } // the clock is 25 Oct 12:00 Nairobi
	credit := func(receipt string, kes int64, at time.Time) {
		exec(t, e, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, amount_confirmed_kes, mpesa_receipt, msisdn, idempotency_key, created_at, updated_at)
			VALUES ($1, 'stk', 'credited', $2, $2, $3, '254705000009', $3, $4, $4)`, user, kes, receipt, at)
	}
	credit("RCPTAAAA01", 100, day(23, 10))
	credit("SANDBOX-xyz", 40, day(23, 11)) // the sandbox's made-up receipts are never on a statement
	credit("RCPTBBBB02", 50, day(24, 9))
	credit("RCPTCCCC03", 30, day(24, 9))
	credit("RCPTOLD004", 20, day(21, 9)) // before the window
	exec(t, e, `INSERT INTO payments.c2b_unmatched (mpesa_receipt, msisdn, account_ref, amount_kes, raw_payload, reason, created_at)
		VALUES ('RCPTSUSP05', '254705000002', '0799', 70, '{}', 'no_such_account', $1)`, day(23, 12))
	statementFile(t, e, "a",
		statementRow{"RCPTAAAA01", day(23, 10).Add(time.Minute), 100},
		statementRow{"RCPTSUSP05", day(23, 12), 70},
		statementRow{"RCPTXXXX06", day(23, 14), 250},
		statementRow{"RCPTLATE07", day(23, 23), 10})
	exec(t, e, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, msisdn, idempotency_key, claimed_receipt, claimed_at, claim_status, created_at, updated_at)
		VALUES ($1, 'stk', 'unconfirmed', 10, '254705000009', 'claim', 'RCPTLATE07', $2, 'unverified', $2, $2)`, user, day(23, 23))

	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got := kindsOf(e.inbox.got)
	e.inbox.take()
	missing, unknown := got["raised "+alerts.KindStatementMissing], got["raised "+alerts.KindStatementNotCredited]
	if len(got) != 2 || missing.Alert.Subject != "2026-10-24" || missing.Alert.Severity != alerts.Warn || !strings.Contains(missing.Alert.Summary, "2 credit(s) of KES 80") ||
		unknown.Alert.Subject != "2026-10-23" || unknown.Alert.Severity != alerts.Page || !strings.Contains(unknown.Alert.Summary, "1 payment(s) of KES 250") {
		t.Fatalf("first watch %v", got)
	}
	var details map[string]any
	if err := json.Unmarshal(mustJSON(t, unknown.Alert.Details), &details); err != nil || details["statement_paid_in_kes"] != float64(430) ||
		details["credited_kes"] != float64(100) || fmt.Sprint(details["receipts"]) != "[RCPTXXXX06]" {
		t.Fatalf("details %v", details)
	}

	// the 24th's statement arrives without one of the credits
	statementFile(t, e, "b", statementRow{"RCPTBBBB02", day(24, 9).Add(time.Minute), 50}, statementRow{"RCPTZZZZ08", day(24, 23), 5})
	exec(t, e, `INSERT INTO payments.c2b_unmatched (mpesa_receipt, msisdn, account_ref, amount_kes, raw_payload, reason, created_at)
		VALUES ('RCPTZZZZ08', '254705000002', '0799', 5, '{}', 'no_such_account', $1)`, day(24, 23))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	got = kindsOf(e.inbox.got)
	e.inbox.take()
	notOn := got["raised "+alerts.KindStatementCreditMissing]
	if len(got) != 2 || got["resolved "+alerts.KindStatementMissing].Alert.Subject != "2026-10-24" ||
		notOn.Alert.Subject != "2026-10-24" || !strings.Contains(notOn.Alert.Summary, "1 credit(s) of KES 30") {
		t.Fatalf("second watch %v", got)
	}

	// a corrected export and the unknown payment settled: everything clears
	statementFile(t, e, "c", statementRow{"RCPTCCCC03", day(24, 9).Add(2 * time.Minute), 30}, statementRow{"RCPTBBBB02", day(24, 9).Add(time.Minute), 50})
	exec(t, e, `INSERT INTO payments.c2b_unmatched (mpesa_receipt, msisdn, account_ref, amount_kes, raw_payload, reason, created_at)
		VALUES ('RCPTXXXX06', '254705000002', '0799', 250, '{}', 'no_such_account', $1)`, day(23, 14))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "resolved "+alerts.KindStatementCreditMissing, "resolved "+alerts.KindStatementNotCredited) {
		t.Fatalf("settled %v", got)
	}
}

func TestStatementCheck_ADayWithoutAStatementPagesAfterTwoAndAHalfDays(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	th := alerts.DefaultThresholds()
	th.StatementCheckDays = 7
	svc := e.service(alerts.StatementCheck(e.pool, e.clk, th))
	user := seed(t, e, "254705000010")
	eat := time.FixedZone("EAT", 3*3600)
	// a credit on the 25th (today): its day has not ended, so nothing yet
	exec(t, e, `INSERT INTO payments.payments (user_id, channel, status, amount_requested_kes, amount_confirmed_kes, mpesa_receipt, msisdn, idempotency_key, created_at, updated_at)
		VALUES ($1, 'stk', 'credited', 50, 50, 'RCPTDDDD09', '254705000010', 'k', $2, $2)`, user, time.Date(2026, 10, 25, 8, 0, 0, 0, eat))
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); len(got) != 0 {
		t.Fatalf("today %v", got)
	}
	e.clk.Advance(23 * time.Hour) // 26 Oct 11:00: the 25th ended 11 h ago, inside the grace
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); len(got) != 0 {
		t.Fatalf("inside the grace %v", got)
	}
	e.clk.Advance(time.Hour)
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox.take(); !same(got, "raised "+alerts.KindStatementMissing) {
		t.Fatalf("after the grace %v", got)
	}
	e.clk.Advance(48 * time.Hour) // 60 h after the 25th ended
	if err := svc.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := kindsOf(e.inbox.got); got["escalated "+alerts.KindStatementMissing].Alert.Severity != alerts.Page {
		t.Fatalf("after 60 h %v", got)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

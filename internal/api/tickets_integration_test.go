//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
	"github.com/itsivali/4draws-lottery-platform/internal/wallet"
)

// canBuy makes the player able to buy tickets: a verified identity, a confirmed number and gross KES topped up (the
// wallet gets it less the deposit excise in force).
func (e *env) canBuy(t *testing.T, s session, gross int64) {
	t.Helper()
	e.verified(t, s)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE identity.users SET msisdn_verified_at = now() WHERE msisdn = $1`, s.msisdn); err != nil {
		t.Fatal(err)
	}
	ls := ledger.NewStore()
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		var user, paymentID string
		if err := tx.QueryRow(ctx, `SELECT id::text, platform.uuid_v7()::text FROM identity.users WHERE msisdn = $1`, s.msisdn).Scan(&user, &paymentID); err != nil {
			return err
		}
		rule, err := ls.ActiveRule(ctx, tx, "deposit_excise", time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC))
		if err != nil {
			return err
		}
		p, err := ledger.Deposit(paymentID, user, gross, rule, true)
		if err != nil {
			return err
		}
		_, err = wallet.NewService(ls).Apply(ctx, tx, p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// noSplit fails when a player's answer carries any part of the split but the jackpots' shares: the operator's and
// charity's shares and the pool rules stay in the back office.
func noSplit(t *testing.T, raw string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				for _, bad := range []string{"operator", "charity", "company", "config_id", "bps", "split"} {
					if strings.Contains(k, bad) {
						t.Fatalf("a player's answer carries %q: %s", k, raw)
					}
				}
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
}

func TestAPI_TicketJourneyFromPurchaseToDetails(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000) // credited 950

	cfg := e.do(t, http.MethodGet, "/v1/tickets/config", s.access, nil)
	if cfg.Code != http.StatusOK || cfg.Body["price_kes"] != float64(50) || cfg.Body["remaining_today"] != float64(50) || cfg.Body["max_per_purchase"] != float64(10) {
		t.Fatalf("config: %d %s", cfg.Code, cfg.Raw)
	}
	r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "buy-1", map[string]any{"quantity": 3})
	if r.Code != http.StatusCreated || r.Body["balance_kes"] != float64(800) || r.Body["total_kes"] != float64(150) || len(r.Body["tickets"].([]any)) != 3 {
		t.Fatalf("buy: %d %s", r.Code, r.Raw)
	}
	first := r.Body["tickets"].([]any)[0].(map[string]any)
	number := first["ticket_number"].(string)
	if len(number) != 14 || len(first["draws"].([]any)) != 4 || first["status"] != "paid" {
		t.Fatalf("ticket %v", first)
	}
	// the ticket says what it gave each jackpot (the seeded split) and the purchase how many entries it holds
	if c, _ := first["jackpot_contributions"].(map[string]any); c["daily_kes"] != float64(14) || c["weekly_kes"] != float64(11) ||
		c["monthly_kes"] != float64(8) || c["quarterly_kes"] != float64(7) {
		t.Fatalf("contributions %v", first["jackpot_contributions"])
	}
	if n, _ := r.Body["entries"].(map[string]any); n["daily"] != float64(3) || n["weekly"] != float64(3) || n["monthly"] != float64(3) ||
		n["quarterly"] != float64(3) || n["total"] != float64(12) {
		t.Fatalf("entries %v", r.Body["entries"])
	}
	// one instant, with its offset, for the purchase and every ticket in it
	if at, err := time.Parse(time.RFC3339Nano, first["purchased_at"].(string)); err != nil || first["purchased_at"] != r.Body["purchased_at"] ||
		!at.Equal(time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)) || first["purchase_date"] != "2026-10-21" ||
		r.Body["tickets"].([]any)[2].(map[string]any)["purchased_at"] != r.Body["purchased_at"] {
		t.Fatalf("purchased at %v / %v", first["purchased_at"], r.Body["purchased_at"])
	}
	noSplit(t, r.Raw)
	for _, path := range []string{"/v1/tickets", "/v1/tickets/" + number, "/v1/tickets/config", "/v1/jackpots"} {
		got := e.do(t, http.MethodGet, path, s.access, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, got.Code, got.Raw)
		}
		noSplit(t, got.Raw)
	}
	// the same request again (a lost answer on a slow network) returns the same tickets and charges nothing
	again := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "buy-1", map[string]any{"quantity": 3})
	if again.Header.Get("Idempotent-Replay") != "true" || again.Body["tickets"].([]any)[0].(map[string]any)["ticket_number"] != number ||
		again.Body["balance_kes"] != float64(800) {
		t.Fatalf("replay: %d %s", again.Code, again.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "buy-2", map[string]any{"quantity": 100}); r.Code != http.StatusBadRequest || !hasType(r, "invalid-quantity") {
		t.Fatalf("too many: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "buy-3", map[string]any{"quantity": 10}); r.Code != http.StatusCreated || r.Body["balance_kes"] != float64(300) {
		t.Fatalf("ten more: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "buy-4", map[string]any{"quantity": 7}); r.Code != http.StatusConflict || !hasType(r, "insufficient-funds") {
		t.Fatalf("over the balance: %d %s", r.Code, r.Raw) // 350 for 300
	}
	if r := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); r.Body["balance_kes"] != float64(300) {
		t.Fatalf("a refused purchase moved money: %s", r.Raw)
	}
}

func TestAPI_TicketsAreThePlayersOwnAndTheWheelIsGone(t *testing.T) {
	e := setup(t)
	s, other := e.signIn(t), e.signIn(t)
	e.canBuy(t, s, 1000)
	r := e.do(t, http.MethodPost, "/v1/tickets", s.access, map[string]any{"quantity": 2})
	if r.Code != http.StatusCreated {
		t.Fatalf("buy: %d %s", r.Code, r.Raw)
	}
	number := r.Body["tickets"].([]any)[0].(map[string]any)["ticket_number"].(string)
	list := e.do(t, http.MethodGet, "/v1/tickets?limit=1", s.access, nil)
	if list.Code != http.StatusOK || len(list.Body["tickets"].([]any)) != 1 || list.Body["next_before"] == nil {
		t.Fatalf("list: %d %s", list.Code, list.Raw)
	}
	if one := e.do(t, http.MethodGet, "/v1/tickets/"+strings.ToLower(strings.ReplaceAll(number, "-", "")), s.access, nil); one.Code != http.StatusOK || one.Body["ticket_number"] != number {
		t.Fatalf("by number as typed: %d %s", one.Code, one.Raw)
	}
	if none := e.do(t, http.MethodGet, "/v1/tickets/"+number, other.access, nil); none.Code != http.StatusNotFound {
		t.Fatalf("another player's ticket: %d %s", none.Code, none.Raw)
	}
	if gone := e.do(t, http.MethodPost, "/v1/plays", s.access, nil); gone.Code != http.StatusGone || !hasType(gone, "replaced-by-tickets") {
		t.Fatalf("plays: %d %s", gone.Code, gone.Raw)
	}
	jp := e.do(t, http.MethodGet, "/v1/jackpots", "", nil)
	pools, _ := jp.Body["jackpots"].([]any)
	if jp.Code != http.StatusOK || len(pools) != 4 || pools[0].(map[string]any)["jackpot_kes"] != float64(28) || pools[1].(map[string]any)["jackpot_kes"] != float64(22) ||
		pools[0].(map[string]any)["entries"] != float64(2) {
		t.Fatalf("jackpots: %d %s", jp.Code, jp.Raw)
	}
	// what one ticket adds to each jackpot, and nothing else of the split
	daily := pools[0].(map[string]any)
	_, payout := daily["payout_bps"]
	if daily["per_ticket_kes"] != float64(14) || pools[3].(map[string]any)["per_ticket_kes"] != float64(7) || jp.Body["ticket"] != nil || payout {
		t.Fatalf("jackpots per ticket: %s", jp.Raw)
	}
	if up := e.do(t, http.MethodGet, "/v1/draws/upcoming", "", nil); up.Code != http.StatusOK || len(up.Body["draws"].([]any)) != 4 {
		t.Fatalf("upcoming: %d %s", up.Code, up.Raw)
	}
}

func TestStaffAPI_OnlyAJackpotManagerRecordsFundingAndItIsMarkedManual(t *testing.T) {
	e := setup(t)
	body := map[string]any{"pool": "daily", "funding_type": "opening", "amount_kes": 50_000, "source": "bank", "reference": "FT2610ABC",
		"funded_on": "2026-10-20", "description": "launch jackpot"}
	for _, role := range []staff.Role{staff.Staff, staff.Admin} {
		if r := e.do(t, http.MethodPost, "/v1/staff/jackpots/fundings", e.member(role), body); r.Code != http.StatusForbidden {
			t.Fatalf("%s recorded funding: %d %s", role, r.Code, r.Raw)
		}
	}
	jm := e.member(staff.JackpotManager)
	r := e.do(t, http.MethodPost, "/v1/staff/jackpots/fundings", jm, body)
	if r.Code != http.StatusCreated || r.Body["entry_method"] != "manual" || r.Body["independently_verified"] != false || r.Body["recorded_by"] == nil {
		t.Fatalf("funding: %d %s", r.Code, r.Raw)
	}
	id, journal := r.Body["id"].(string), r.Body["journal_id"].(string)
	if bad := e.do(t, http.MethodPost, "/v1/staff/jackpots/fundings", jm, map[string]any{"pool": "daily", "funding_type": "opening", "amount_kes": 1,
		"source": "bank", "funded_on": "2026-10-20"}); bad.Code != http.StatusConflict || !hasType(bad, "opening-exists") {
		t.Fatalf("second opening: %d %s", bad.Code, bad.Raw)
	}
	ov := e.do(t, http.MethodGet, "/v1/staff/jackpots", e.member(staff.Staff), nil)
	if ov.Code != http.StatusOK || !strings.Contains(ov.Body["funding_notice"].(string), "not independently verified") ||
		ov.Body["pools"].([]any)[0].(map[string]any)["available_kes"] != float64(50_000) {
		t.Fatalf("overview: %d %s", ov.Code, ov.Raw)
	}
	if j := e.do(t, http.MethodGet, "/v1/staff/journals/"+journal, jm, nil); j.Code != http.StatusOK || len(j.Body["lines"].([]any)) != 2 {
		t.Fatalf("journal: %d %s", j.Code, j.Raw)
	}
	if h := e.do(t, http.MethodGet, "/v1/staff/jackpots/daily/history", jm, nil); h.Code != http.StatusOK || len(h.Body["entries"].([]any)) != 1 {
		t.Fatalf("history: %d %s", h.Code, h.Raw)
	}
	if rv := e.do(t, http.MethodPost, "/v1/staff/jackpots/fundings/"+id+"/reverse", e.member(staff.Admin), map[string]any{"reason": "x"}); rv.Code != http.StatusForbidden {
		t.Fatalf("an admin reversed: %d", rv.Code)
	}
	if rv := e.do(t, http.MethodPost, "/v1/staff/jackpots/fundings/"+id+"/reverse", jm, map[string]any{"reason": "wrong amount"}); rv.Code != http.StatusOK || rv.Body["reversal_reason"] != "wrong amount" {
		t.Fatalf("reverse: %d %s", rv.Code, rv.Raw)
	}
	var audited int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit.audit_log WHERE entity_id = $1 AND action LIKE 'jackpot.funding.%'`, id).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("%d audit records %v", audited, err)
	}
}

func TestStaffAPI_RefundsAndConfigurationAreForAdmins(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	r := e.do(t, http.MethodPost, "/v1/tickets", s.access, map[string]any{"quantity": 1})
	if r.Code != http.StatusCreated {
		t.Fatalf("buy: %d %s", r.Code, r.Raw)
	}
	number := r.Body["tickets"].([]any)[0].(map[string]any)["ticket_number"].(string)
	if rf := e.do(t, http.MethodPost, "/v1/staff/tickets/"+number+"/refund", e.member(staff.Staff), map[string]any{"reason": "x"}); rf.Code != http.StatusForbidden {
		t.Fatalf("staff refunded: %d", rf.Code)
	}
	rf := e.do(t, http.MethodPost, "/v1/staff/tickets/"+number+"/refund", e.member(staff.Admin), map[string]any{"reason": "paid twice"})
	if rf.Code != http.StatusOK || rf.Body["status"] != "refunded" || rf.Body["refund_reason"] != "paid twice" {
		t.Fatalf("refund: %d %s", rf.Code, rf.Raw)
	}
	if w := e.do(t, http.MethodGet, "/v1/wallet", s.access, nil); w.Body["balance_kes"] != float64(950) {
		t.Fatalf("wallet after the refund: %s", w.Raw)
	}
	cfg := map[string]any{"price_kes": 50, "daily_kes": 12, "weekly_kes": 8, "monthly_kes": 6, "quarterly_kes": 4, "operator_kes": 20,
		"max_per_purchase": 10, "max_per_day": 50, "effective_from": "2030-01-01T00:00:00+03:00", "reason": "more to the daily jackpot"}
	if c := e.do(t, http.MethodPost, "/v1/staff/config/tickets", e.member(staff.Staff), cfg); c.Code != http.StatusForbidden {
		t.Fatalf("staff changed the configuration: %d", c.Code)
	}
	if c := e.do(t, http.MethodPost, "/v1/staff/config/tickets", e.member(staff.Admin), cfg); c.Code != http.StatusCreated || c.Body["version"] != float64(3) {
		t.Fatalf("new version: %d %s", c.Code, c.Raw)
	}
	cfg["daily_kes"] = 13 // 51
	if c := e.do(t, http.MethodPost, "/v1/staff/config/tickets", e.member(staff.Admin), cfg); c.Code != http.StatusBadRequest || !hasType(c, "invalid-config") {
		t.Fatalf("a split that is not the price: %d %s", c.Code, c.Raw)
	}
	if l := e.do(t, http.MethodGet, "/v1/staff/config/pools", e.member(staff.Staff), nil); l.Code != http.StatusOK || len(l.Body["rules"].([]any)) != 8 /* versions 1 and 2 */ {
		t.Fatalf("pool rules: %d %s", l.Code, l.Raw)
	}

	// the split calculator: the split and the four pool rules in one request, admins only
	rules := []map[string]any{}
	for _, dt := range []string{"daily", "weekly", "monthly", "quarterly"} {
		rules = append(rules, map[string]any{"draw_type": dt, "payout_bps": 8000, "company_bps": 2000, "weights": []int{75, 50, 25}})
	}
	plan := map[string]any{
		"config": map[string]any{"price_kes": 50, "daily_kes": 14, "weekly_kes": 11, "monthly_kes": 8, "quarterly_kes": 7, "operator_kes": 10,
			"max_per_purchase": 10, "max_per_day": 50, "effective_from": "2030-02-01T00:00:00+03:00"},
		"rules": rules, "assumptions": map[string]any{"tickets_per_day": 1000}, "reason": "middle ground",
	}
	if c := e.do(t, http.MethodPost, "/v1/staff/config/split", e.member(staff.Staff), plan); c.Code != http.StatusForbidden {
		t.Fatalf("staff saved a split: %d", c.Code)
	}
	sp := e.do(t, http.MethodPost, "/v1/staff/config/split", e.member(staff.Admin), plan)
	if sp.Code != http.StatusCreated || sp.Body["config"].(map[string]any)["version"] != float64(4) || len(sp.Body["rules"].([]any)) != 4 {
		t.Fatalf("split: %d %s", sp.Code, sp.Raw)
	}
	plan["rules"] = rules[:3]
	if c := e.do(t, http.MethodPost, "/v1/staff/config/split", e.member(staff.Admin), plan); c.Code != http.StatusBadRequest || !hasType(c, "invalid-plan") {
		t.Fatalf("a plan without the quarterly rule: %d %s", c.Code, c.Raw)
	}
}

// hasType reports whether the problem response is of the given type.
func hasType(r resp, slug string) bool {
	typ, _ := r.Body["type"].(string)
	return strings.HasSuffix(typ, "/"+slug)
}

func TestAPI_ASpendingLimitStopsPurchasesOverItAndARefundGivesTheRoomBack(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	if r := e.doKey(t, http.MethodPut, "/v1/rg/limits", s.access, "spend-1", map[string]any{"kind": "spend", "period": "daily", "amount_kes": 100}); r.Code != http.StatusOK {
		t.Fatalf("set a spending limit: %d %s", r.Code, r.Raw)
	}
	l := e.do(t, http.MethodGet, "/v1/rg/limits", s.access, nil)
	spend, _ := l.Body["spend_limits"].(map[string]any)
	daily, _ := spend["daily"].(map[string]any)
	current, _ := daily["current"].(map[string]any)
	deposit, _ := l.Body["limits"].(map[string]any)
	if l.Code != http.StatusOK || current["amount_kes"] != float64(100) || len(deposit) != 0 {
		t.Fatalf("limits: %d %s", l.Code, l.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "within", map[string]any{"quantity": 2}); r.Code != http.StatusCreated {
		t.Fatalf("KES 100 within a KES 100 limit: %d %s", r.Code, r.Raw)
	}
	over := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "over", map[string]any{"quantity": 1})
	if over.Code != http.StatusForbidden || !hasType(over, "spend-limit") || !strings.Contains(over.Raw, "KES 0") {
		t.Fatalf("over the limit: %d %s", over.Code, over.Raw)
	}
	// a refunded ticket no longer counts against the limit
	mine := e.do(t, http.MethodGet, "/v1/tickets", s.access, nil)
	id := mine.Body["tickets"].([]any)[0].(map[string]any)["id"].(string)
	if rf := e.do(t, http.MethodPost, "/v1/staff/tickets/"+id+"/refund", e.member(staff.Admin), map[string]any{"reason": "bought by mistake"}); rf.Code != http.StatusOK {
		t.Fatalf("refund: %d %s", rf.Code, rf.Raw)
	}
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "after-refund", map[string]any{"quantity": 1}); r.Code != http.StatusCreated {
		t.Fatalf("after the refund: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPut, "/v1/rg/limits", s.access, "spend-bad", map[string]any{"kind": "wager", "period": "daily", "amount_kes": 100}); r.Code != http.StatusBadRequest {
		t.Fatalf("an unknown kind of limit: %d %s", r.Code, r.Raw)
	}
}

func TestAPI_ALossLimitStopsPurchasesAndRealityChecksReportTheSession(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	if r := e.doKey(t, http.MethodPut, "/v1/rg/limits", s.access, "loss-1", map[string]any{"kind": "loss", "period": "weekly", "amount_kes": 120}); r.Code != http.StatusOK {
		t.Fatalf("set a loss limit: %d %s", r.Code, r.Raw)
	}
	l := e.do(t, http.MethodGet, "/v1/rg/limits", s.access, nil)
	loss, _ := l.Body["loss_limits"].(map[string]any)
	weekly, _ := loss["weekly"].(map[string]any)
	current, _ := weekly["current"].(map[string]any)
	if spend, _ := l.Body["spend_limits"].(map[string]any); l.Code != http.StatusOK || current["amount_kes"] != float64(120) || len(spend) != 0 {
		t.Fatalf("limits: %d %s", l.Code, l.Raw)
	}
	now, _ := e.clk.Now(context.Background(), nil)
	start := now.Add(-time.Minute).Format(time.RFC3339)
	if r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "within", map[string]any{"quantity": 2}); r.Code != http.StatusCreated {
		t.Fatalf("KES 100 within a KES 120 loss limit: %d %s", r.Code, r.Raw)
	}
	// nothing won: KES 100 lost, and another KES 50 could take it to 150
	over := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "over", map[string]any{"quantity": 1})
	if over.Code != http.StatusForbidden || !hasType(over, "loss-limit") || !strings.Contains(over.Raw, "KES 20") || !strings.Contains(over.Raw, "weekly") {
		t.Fatalf("over the loss limit: %d %s", over.Code, over.Raw)
	}

	// the reality check: an hour by default, with what the session spent and won
	rc := e.do(t, http.MethodGet, "/v1/rg/reality-check?since="+url.QueryEscape(start), s.access, nil)
	if rc.Code != http.StatusOK || rc.Body["interval_minutes"] != float64(60) || rc.Body["spent_kes"] != float64(100) || rc.Body["won_kes"] != float64(0) {
		t.Fatalf("reality check: %d %s", rc.Code, rc.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/rg/reality-check", s.access, nil); r.Code != http.StatusOK || r.Body["spent_kes"] != nil || len(r.Body["choices"].([]any)) != 5 {
		t.Fatalf("without a session: %d %s", r.Code, r.Raw)
	}
	for _, bad := range []string{"yesterday", now.Add(-48 * time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339)} {
		if r := e.do(t, http.MethodGet, "/v1/rg/reality-check?since="+url.QueryEscape(bad), s.access, nil); r.Code != http.StatusBadRequest || !hasType(r, "invalid-since") {
			t.Fatalf("since %q: %d %s", bad, r.Code, r.Raw)
		}
	}
	if r := e.doKey(t, http.MethodPut, "/v1/rg/reality-check", s.access, "rc-45", map[string]any{"interval_minutes": 45}); r.Code != http.StatusBadRequest || !hasType(r, "invalid-interval") {
		t.Fatalf("an interval not offered: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPut, "/v1/rg/reality-check", s.access, "rc-off", map[string]any{"interval_minutes": 0}); r.Code != http.StatusOK || r.Body["interval_minutes"] != float64(0) {
		t.Fatalf("turning it off: %d %s", r.Code, r.Raw)
	}
	if r := e.do(t, http.MethodGet, "/v1/rg/reality-check", s.access, nil); r.Body["interval_minutes"] != float64(0) || len(r.Body["choices"].([]any)) != 5 {
		t.Fatalf("off: %d %s", r.Code, r.Raw)
	}
	if r := e.doKey(t, http.MethodPut, "/v1/rg/reality-check", s.access, "rc-30", map[string]any{"interval_minutes": 30}); r.Code != http.StatusOK || r.Body["interval_minutes"] != float64(30) {
		t.Fatalf("every 30 minutes: %d %s", r.Code, r.Raw)
	}

	// staff see the loss limit and the reminder on the player's page
	pl := e.do(t, http.MethodGet, "/v1/staff/players/"+e.userID(t, s), e.member(staff.Staff), nil)
	limits, _ := pl.Body["limits"].(map[string]any)
	if lossRows, _ := limits["loss"].([]any); pl.Code != http.StatusOK || len(lossRows) != 1 || limits["reality_check_minutes"] != float64(30) {
		t.Fatalf("staff player: %d %s", pl.Code, pl.Raw)
	}
}

// A ticket number carries the hour it was issued (ADR 0059): staff see it on each ticket, checked against the
// purchase, and can read any number a player gives, even one that does not exist or was mistyped.
func TestStaffAPI_ATicketNumberSaysWhenItWasIssued(t *testing.T) {
	e := setup(t)
	s := e.signIn(t)
	e.canBuy(t, s, 1000)
	r := e.doKey(t, http.MethodPost, "/v1/tickets", s.access, "numbered", map[string]any{"quantity": 1})
	if r.Code != http.StatusCreated {
		t.Fatalf("buy: %d %s", r.Code, r.Raw)
	}
	number := r.Body["tickets"].([]any)[0].(map[string]any)["ticket_number"].(string)
	if _, ok := r.Body["tickets"].([]any)[0].(map[string]any)["number_says"]; ok {
		t.Fatal("the player sees what the number says")
	}
	tok := e.member(staff.Staff)
	list := e.do(t, http.MethodGet, "/v1/staff/tickets?number="+url.QueryEscape(number), tok, nil)
	says, _ := list.Body["tickets"].([]any)[0].(map[string]any)["number_says"].(map[string]any)
	if list.Code != http.StatusOK || says["matches"] != true || says["issued_at"] != "2026-10-21T15:00:00+03:00" {
		t.Fatalf("staff list: %d %s", list.Code, list.Raw)
	}
	c := e.do(t, http.MethodGet, "/v1/staff/ticket-numbers/"+strings.ToLower(strings.ReplaceAll(number, "-", "")), tok, nil)
	if c.Code != http.StatusOK || c.Body["valid"] != true || c.Body["number"] != number || c.Body["issued_at"] != "2026-10-21T15:00:00+03:00" ||
		c.Body["format_ok"] != true || c.Body["checksum_ok"] != true || c.Body["date_ok"] != true || c.Body["reason"] != nil {
		t.Fatalf("check: %d %s", c.Code, c.Raw)
	}
	// the date and hour it carries, and the weekday worked out from the date (21 October 2026 is a Wednesday)
	if enc, _ := c.Body["encoded"].(map[string]any); enc["year"] != float64(2026) || enc["month"] != float64(10) || enc["day"] != float64(21) ||
		enc["hour"] != float64(15) || enc["weekday"] != "Wednesday" {
		t.Fatalf("encoded: %s", c.Raw)
	}
	typo := number[:len(number)-1] + map[bool]string{true: "1", false: "0"}[number[len(number)-1] == '0']
	if c := e.do(t, http.MethodGet, "/v1/staff/ticket-numbers/"+typo, tok, nil); c.Code != http.StatusOK || c.Body["valid"] != false ||
		c.Body["reason"] != "checksum" || c.Body["format_ok"] != true || c.Body["checksum_ok"] != false || c.Body["encoded"] != nil || c.Body["issued_at"] != nil {
		t.Fatalf("a typo: %d %s", c.Code, c.Raw)
	}
	if c := e.do(t, http.MethodGet, "/v1/staff/ticket-numbers/ABC", tok, nil); c.Code != http.StatusOK || c.Body["valid"] != false ||
		c.Body["reason"] != "format" || c.Body["number"] != "" {
		t.Fatalf("not a number: %d %s", c.Code, c.Raw)
	}
	if c := e.do(t, http.MethodGet, "/v1/staff/ticket-numbers/"+number, "", nil); c.Code != http.StatusUnauthorized {
		t.Fatalf("without staff: %d", c.Code)
	}
}

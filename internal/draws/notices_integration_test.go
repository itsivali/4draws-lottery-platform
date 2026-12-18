//go:build integration

package draws_test

import (
	"context"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/notices"
)

func noticesOf(t *testing.T, ns *notices.Service, user string) map[string]notices.Notice {
	t.Helper()
	list, _, _, err := ns.List(context.Background(), user, 100, "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]notices.Notice{}
	for _, n := range list {
		if _, dup := out[n.Kind]; dup {
			t.Fatalf("two %s notices for one player: %+v", n.Kind, list)
		}
		out[n.Kind] = n
	}
	return out
}

func produce(t *testing.T, ns *notices.Service) int {
	t.Helper()
	n, err := ns.Produce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// ADR 0066: a digital draw's holders are told their raffle numbers at purchase, that it is drawn at 09:00 when the
// entries close (not a player on a time-out), and its result once approved (not a player who switched results off).
// Each notice is written once.
func TestNotices_DigitalDrawFromPurchaseToResult(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 10, 24, 12, 0))
	ns := notices.NewService(e.pool, e.clk)
	a, b, c := e.player(t, 500), e.player(t, 500), e.player(t, 500)
	e.buy(t, a, 2)
	e.buy(t, b, 1)
	e.buy(t, c, 1)
	if _, err := ns.SetPreferences(ctx, b, map[string]bool{notices.KindResults: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO rg.restrictions (user_id, kind, starts_at, ends_at) VALUES ($1, 'timeout', $2, $2::timestamptz + interval '7 days')`,
		c, e.now(t)); err != nil {
		t.Fatal(err)
	}
	if n := produce(t, ns); n != 3 {
		t.Fatalf("purchase notices %d", n)
	}
	tk := noticesOf(t, ns, a)[notices.KindTickets]
	if tk.Title != "Your raffle numbers for 2 tickets" || strings.Count(tk.Body, "Ticket ") != 2 ||
		!strings.Contains(tk.Body, "Daily draw of Sat 24 Oct 2026: raffle number given when the entries close") ||
		!strings.Contains(tk.Body, "Quarterly draw of Oct–Dec 2026") || tk.ReadAt != nil {
		t.Fatalf("purchase notice %+v", tk)
	}
	if n := produce(t, ns); n != 0 {
		t.Fatalf("written twice: %d", n)
	}

	e.clk.Set(nairobi(2026, 10, 25, 0, 6))
	e.schedule(t)
	d := e.draw(t, "daily", "2026-10-24", "frozen")
	if n := produce(t, ns); n != 2 { // a and b; c is on a time-out
		t.Fatalf("draw-day notices %d", n)
	}
	day := noticesOf(t, ns, a)[notices.KindDrawDay]
	if day.Title != "The daily draw of Sat 24 Oct 2026 is drawn at 09:00" || !strings.Contains(day.Body, "Your raffle numbers: ") {
		t.Fatalf("draw-day notice %+v", day)
	}
	if _, ok := noticesOf(t, ns, c)[notices.KindDrawDay]; ok {
		t.Fatal("a player on a time-out was reminded")
	}

	e.signConductApprove(t, d, nairobi(2026, 10, 25, 9, 1))
	if n := produce(t, ns); n != 2 { // a and c; b switched results off
		t.Fatalf("result notices %d", n)
	}
	res := noticesOf(t, ns, a)[notices.KindResults]
	if !strings.HasPrefix(res.Title, "Result of the daily draw of") || !strings.Contains(res.Body, "Winning number") {
		t.Fatalf("result notice %+v", res)
	}
	if _, ok := noticesOf(t, ns, b)[notices.KindResults]; ok {
		t.Fatal("results sent to a player who switched them off")
	}

	// reading: unread counts, one marked, then all
	list, next, unread, err := ns.List(ctx, a, 2, "")
	if err != nil || len(list) != 2 || next == "" || unread != 3 || list[0].Kind != notices.KindResults {
		t.Fatalf("first page %+v %q %d %v", list, next, unread, err)
	}
	rest, next2, _, err := ns.List(ctx, a, 2, next)
	if err != nil || len(rest) != 1 || next2 != "" || rest[0].Kind != notices.KindTickets {
		t.Fatalf("second page %+v %q %v", rest, next2, err)
	}
	if n, err := ns.MarkRead(ctx, a, []string{list[0].ID}); err != nil || n != 1 {
		t.Fatalf("mark one %d %v", n, err)
	}
	if n, err := ns.MarkRead(ctx, b, []string{list[1].ID}); err != nil || n != 0 {
		t.Fatalf("another player's notice marked: %d %v", n, err)
	}
	if n, err := ns.MarkRead(ctx, a, nil); err != nil || n != 2 {
		t.Fatalf("mark all %d %v", n, err)
	}
	if _, _, unread, _ := ns.List(ctx, a, 20, ""); unread != 0 {
		t.Fatalf("unread after marking all %d", unread)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE notices.notices SET body = 'changed' WHERE user_id = $1`, a); err == nil {
		t.Fatal("a notice was changed")
	}
	if _, err := ns.SetPreferences(ctx, a, map[string]bool{"marketing": true}); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
	if p, err := ns.Preferences(ctx, b); err != nil || !p[notices.KindTickets] || !p[notices.KindDrawDay] || p[notices.KindResults] {
		t.Fatalf("preferences %v %v", p, err)
	}
}

// A physical draw's holders get their raffle number at purchase, and "about to start" once the room and drum are
// prepared and witnessed, not before.
func TestNotices_PhysicalDrawIsAnnouncedWhenThePreparationIsWitnessed(t *testing.T) {
	ctx := context.Background()
	e := physicalSetup(t)
	ns := notices.NewService(e.pool, e.clk)
	d, _ := frozenPhysical(t, e)
	if n := produce(t, ns); n != 6 { // six purchases of one ticket each: one notice per purchase
		t.Fatalf("purchase notices %d", n)
	}
	var body string
	if err := e.pool.QueryRow(ctx, `SELECT body FROM notices.notices WHERE kind = 'tickets' ORDER BY created_at LIMIT 1`).Scan(&body); err != nil ||
		!strings.Contains(body, "Daily draw of Mon 14 Dec 2026: raffle number ") || strings.Contains(body, "Daily draw of Mon 14 Dec 2026: raffle number given") {
		t.Fatalf("physical purchase notice %q %v", body, err)
	}
	if n := produce(t, ns); n != 0 {
		t.Fatalf("frozen but not prepared: %d", n)
	}
	must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
	b := must(e.svc.GenerateBatch(ctx, d.ID, 10, alice))(t)
	must(e.svc.OpenBatch(ctx, b.ID, alice))(t)
	must(e.svc.RecordPrinted(ctx, b.ID, b.SlipCount, alice))(t)
	must(e.svc.RecordCount(ctx, b.ID, b.SlipCount, 0, 0, 0, "", alice))(t)
	b = must(e.svc.ApproveBatch(ctx, b.ID, bob))(t)
	must(e.svc.Prepare(ctx, d.ID, draws.PrepareInput{Location: "4draws studio, Nairobi", DrumRef: "DRUM-01", SlipsInDrum: b.SlipCount}, alice))(t)
	if n := produce(t, ns); n != 0 {
		t.Fatalf("prepared but not witnessed: %d", n)
	}
	must(e.svc.WitnessPreparation(ctx, d.ID, bob))(t)
	if n := produce(t, ns); n != 3 {
		t.Fatalf("about-to-start notices %d", n)
	}
	var title, dayBody string
	if err := e.pool.QueryRow(ctx, `SELECT title, body FROM notices.notices WHERE kind = 'draw_day' AND subject_id = $1 ORDER BY created_at LIMIT 1`, d.ID).
		Scan(&title, &dayBody); err != nil || title != "The daily draw of Mon 14 Dec 2026 is about to start" || !strings.Contains(dayBody, "about to draw the numbers") {
		t.Fatalf("about-to-start notice %q %q %v", title, dayBody, err)
	}
}

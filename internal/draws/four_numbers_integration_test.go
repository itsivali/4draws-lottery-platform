//go:build integration

package draws_test

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/slips"
	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// With every draw physical, each ticket holds four different numbers, one per draw, and each draw's frozen manifest
// and printed slips carry exactly the numbers its players were shown for that draw: never another draw's number and
// never a ticket number.
var phone = regexp.MustCompile(`2547\d{8}`)

func TestPhysical_EachDrawsSlipsCarryThatDrawsNumbersFromTheTickets(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nairobi(2026, 12, 14, 10, 0)) // a Monday
	for _, typ := range draws.Types {
		must(e.svc.SetMethod(ctx, typ, draws.MethodPhysical, "presenter-led draws", "staff:admin"))(t)
	}
	for _, typ := range draws.Types {
		e.fund(t, typ, 10_000)
	}

	held := map[string][]int{} // draw type → the numbers shown to players
	var all []tickets.Ticket
	a, b := e.player(t, 1_000), e.player(t, 1_000)
	for _, buy := range []struct {
		user string
		n    int
	}{{a, 1}, {b, 3}, {a, 2}} {
		for _, tk := range e.buy(t, buy.user, buy.n) {
			all = append(all, tk)
			mine := map[string]bool{}
			for _, p := range tk.Draws {
				if p.SelectionMethod != draws.MethodPhysical || p.EntryRef == "" {
					t.Fatalf("ticket %s: %+v", tk.Number, p)
				}
				if mine[p.EntryRef] {
					t.Fatalf("ticket %s holds %s twice: %+v", tk.Number, p.EntryRef, tk.Draws)
				}
				mine[p.EntryRef] = true
				n, err := strconv.Atoi(p.EntryRef)
				if err != nil || draws.FormatEntryNo(n, 6) != p.EntryRef {
					t.Fatalf("entry ref %q", p.EntryRef)
				}
				held[p.DrawType] = append(held[p.DrawType], n)
			}
		}
	}
	if fmt.Sprint(held["daily"]) != "[1 2 3 4 5 6]" || fmt.Sprint(held["weekly"]) != "[2 3 4 5 6 7]" ||
		fmt.Sprint(held["monthly"]) != "[3 4 5 6 7 8]" || fmt.Sprint(held["quarterly"]) != "[4 5 6 7 8 9]" {
		t.Fatalf("numbers %v", held)
	}

	check := func(d draws.Draw, typ string) {
		t.Helper()
		m := must(e.svc.VerifyManifest(ctx, d.ID, alice))(t)
		if !m.Verified || m.EntryCount != len(held[typ]) || m.FirstNo != held[typ][0] || m.LastNo != held[typ][len(held[typ])-1] {
			t.Fatalf("%s manifest %+v", typ, m)
		}
		raw, _, err := e.svc.ManifestFile(ctx, d.ID, carol)
		if err != nil {
			t.Fatal(err)
		}
		var inManifest []int
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n")[1:] {
			n, err := strconv.Atoi(strings.SplitN(line, "|", 2)[0])
			if err != nil {
				t.Fatal(err)
			}
			inManifest = append(inManifest, n)
		}
		if !slices.Equal(inManifest, held[typ]) {
			t.Fatalf("%s manifest numbers %v, tickets show %v", typ, inManifest, held[typ])
		}
		batch := must(e.svc.GenerateBatch(ctx, d.ID, 12, alice))(t)
		f := must(e.svc.OpenBatch(ctx, batch.ID, alice))(t)
		var pdf bytes.Buffer
		must(f.WriteTo(&pdf))(t)
		pages := must(slips.Extract(pdf.Bytes()))(t)
		var onSlips []int
		for _, p := range pages[1:] {
			onSlips = append(onSlips, slips.EntryNumbers(p, m.NumberWidth)...)
		}
		if !slices.Equal(onSlips, held[typ]) {
			t.Fatalf("%s slips %v, tickets show %v", typ, onSlips, held[typ])
		}
		// no player's phone number on any slip (the players are 2547######## numbers)
		for _, p := range pages {
			if phone.MatchString(strings.Join(p.Strings, " ")) {
				t.Fatalf("a phone number on a %s slip page: %q", typ, p.Strings)
			}
		}
		for _, tk := range all {
			if bytes.Contains(pdf.Bytes(), []byte(tk.Number)) || bytes.Contains(pdf.Bytes(), []byte(strings.ReplaceAll(tk.Number, "-", ""))) {
				t.Fatalf("ticket number %s printed on a %s slip", tk.Number, typ)
			}
		}
	}

	e.clk.Set(nairobi(2026, 12, 15, 0, 6))
	e.schedule(t)
	check(e.draw(t, "daily", "2026-12-14", "frozen"), "daily")
	e.clk.Set(nairobi(2026, 12, 21, 0, 6))
	e.schedule(t)
	check(e.draw(t, "weekly", "2026-12-14", "frozen"), "weekly")
	// the month and the quarter end together: December 2026 and Q4 freeze at 00:05 on 1 January 2027 (Nairobi)
	e.clk.Set(nairobi(2027, 1, 1, 0, 6))
	e.schedule(t)
	check(e.draw(t, "monthly", "2026-12-01", "frozen"), "monthly")
	check(e.draw(t, "quarterly", "2026-10-01", "frozen"), "quarterly")
}

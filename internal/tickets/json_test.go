package tickets

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// What players are sent about a ticket carries what it gave each jackpot and nothing else of the split: no operator or
// charity share, no configuration id.
func TestPlayerJSON_CarriesTheJackpotContributionsAndNoOtherPartOfTheSplit(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 34, 0, 0, time.UTC)
	tk := Ticket{ID: "t1", Number: "7K2M-9P4X-3D8Q", UserID: "u1", configID: "cfg-secret", PurchaseID: "p1", PriceKES: 50, Status: "paid",
		PurchasedAt: at, PurchaseDate: "2026-12-16", ConfigVersion: 3,
		JackpotContributions: JackpotContributions{DailyKES: 5, WeeklyKES: 3, MonthlyKES: 2, QuarterlyKES: 1},
		Draws: []Participation{{DrawType: "daily", DrawStatus: "open", EntryRef: "004281", EntryNo: 4281}, {DrawType: "weekly", DrawStatus: "open"},
			{DrawType: "monthly", DrawStatus: "open"}, {DrawType: "quarterly", DrawStatus: "open"}}}
	p := Purchase{ID: "p1", Quantity: 1, UnitPrice: 50, TotalKES: 50, PurchasedAt: at, Tickets: []Ticket{tk}, Entries: CountEntries([]Ticket{tk})}
	e := CountEntries([]Ticket{tk})
	o := MpesaOrder{Quantity: 1, Status: OrderBought, Tickets: []Ticket{tk}, Entries: &e}
	for name, v := range map[string]any{"ticket": tk, "purchase": p, "order": o} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		for _, leak := range []string{"operator", "charity", "company", "config_id", "cfg-secret", "split", "bps", "user_id", "u1"} {
			if strings.Contains(s, leak) {
				t.Errorf("%s JSON carries %q: %s", name, leak, s)
			}
		}
		if !strings.Contains(s, `"jackpot_contributions":{"daily_kes":5,"weekly_kes":3,"monthly_kes":2,"quarterly_kes":1}`) ||
			!strings.Contains(s, `"purchased_at":"2026-12-16T12:34:00Z"`) || !strings.Contains(s, `"entry_ref":"004281"`) {
			t.Errorf("%s JSON: %s", name, s)
		}
	}
	raw, _ := json.Marshal(p)
	if !strings.Contains(string(raw), `"entries":{"daily":1,"weekly":1,"monthly":1,"quarterly":1,"total":4}`) {
		t.Fatalf("purchase entries: %s", raw)
	}
	// a draw-entry reference not yet given is left out, never invented
	if raw, _ := json.Marshal(tk.Draws[1]); strings.Contains(string(raw), "entry_ref") || strings.Contains(string(raw), "entry_no") {
		t.Fatalf("pending entry: %s", raw)
	}
}

func TestCountEntries_FourForEveryTicket(t *testing.T) {
	four := func() Ticket {
		return Ticket{Draws: []Participation{{DrawType: "daily"}, {DrawType: "weekly"}, {DrawType: "monthly"}, {DrawType: "quarterly"}}}
	}
	for _, n := range []int{0, 1, 2, 3, 5} {
		ts := make([]Ticket, n)
		for i := range ts {
			ts[i] = four()
		}
		c := CountEntries(ts)
		if c != (EntryCounts{Daily: n, Weekly: n, Monthly: n, Quarterly: n, Total: 4 * n}) {
			t.Fatalf("%d tickets: %+v", n, c)
		}
	}
	// counted from the records, not assumed: a ticket missing a record counts what it has
	c := CountEntries([]Ticket{{Draws: []Participation{{DrawType: "daily"}, {DrawType: "weekly"}, {DrawType: "other"}}}})
	if c != (EntryCounts{Daily: 1, Weekly: 1, Total: 2}) {
		t.Fatalf("partial: %+v", c)
	}
}

package api

import (
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

// The back office says whether a ticket's number names the hour it was bought in (ADR 0059). An older ticket may hold a
// fully random number that passes the check by chance and names some other hour: it is not called a mismatch.
func TestToStaffTicket_AnOlderTicketIsNotFlagged(t *testing.T) {
	bought := time.Date(2026, 12, 16, 12, 34, 0, 0, time.UTC)
	now, _ := tickets.NewNumberAt(bought)
	elsewhere, _ := tickets.NewNumberAt(bought.Add(-5 * time.Hour))
	before := tickets.NumbersCarryTimeSince.Add(-48 * time.Hour)
	for _, c := range []struct {
		name    string
		t       tickets.Ticket
		says    bool
		matches bool
	}{
		{"current, matching", tickets.Ticket{Number: now, PurchasedAt: bought}, true, true},
		{"current, another hour", tickets.Ticket{Number: elsewhere, PurchasedAt: bought}, true, false},
		{"older, another hour", tickets.Ticket{Number: elsewhere, PurchasedAt: before}, false, false},
		{"older, does not decode", tickets.Ticket{Number: "0000-0000-0001", PurchasedAt: before}, false, false},
	} {
		got := toStaffTicket(c.t).NumberSays
		if (got != nil) != c.says || (got != nil && got.Matches != c.matches) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	// a ticket bought before the cut-over whose number does match is still confirmed
	older, _ := tickets.NewNumberAt(before)
	if got := toStaffTicket(tickets.Ticket{Number: older, PurchasedAt: before}).NumberSays; got == nil || !got.Matches {
		t.Fatalf("older but matching: %+v", got)
	}
}

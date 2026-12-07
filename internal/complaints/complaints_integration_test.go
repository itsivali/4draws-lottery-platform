//go:build integration

package complaints_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/complaints"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
)

const op, other = "staff:0192f000-0000-7000-8000-000000000001", "staff:0192f000-0000-7000-8000-000000000002"

func setup(t *testing.T) (*complaints.Service, *clock.Manual, string, string) {
	t.Helper()
	pool := testpg.Pool(t, "app_api")
	clk := clock.NewManual(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	var a, b string
	for i, dst := range []*string{&a, &b} {
		if err := pool.QueryRow(context.Background(), `INSERT INTO identity.users (msisdn) VALUES ($1) RETURNING id::text`, []string{"254700000101", "254700000102"}[i]).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	return complaints.NewService(pool, clk, audit.NewWriter()), clk, a, b
}

func TestComplaint_LodgedAcknowledgedRepliedAnsweredAndResolved(t *testing.T) {
	ctx := context.Background()
	svc, _, player, stranger := setup(t)
	for _, bad := range []complaints.Lodging{
		{UserID: &player, Channel: "app", Category: "luck", Subject: "x", Description: "y"},
		{UserID: &player, Channel: "fax", Category: "payment", Subject: "x", Description: "y"},
		{UserID: &player, Channel: "app", Category: "payment", Subject: " ", Description: "y"},
		{Channel: "email", Category: "payment", Subject: "x", Description: "y"}, // nobody to answer
	} {
		if _, err := svc.Lodge(ctx, bad, player, audit.Player); !errors.Is(err, complaints.ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	c, err := svc.Lodge(ctx, complaints.Lodging{UserID: &player, Channel: "app", Category: "payment", Subject: "Top-up not credited",
		Description: "I paid KES 50 and my wallet shows nothing", Related: "UJT6YBR9IQ"}, player, audit.Player)
	if err != nil || !regexp.MustCompile(`^C-2026-\d{5}$`).MatchString(c.Reference) || c.Status != complaints.Open ||
		!c.AnswerBy.Equal(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC).Add(complaints.AnswerWithin)) || len(c.Events) != 1 {
		t.Fatalf("lodged %+v %v", c, err)
	}
	if _, err := svc.ForPlayer(ctx, stranger, c.ID); !errors.Is(err, complaints.ErrNotFound) {
		t.Fatalf("another player saw it: %v", err)
	}

	steps := []complaints.Action{
		{Kind: "acknowledge"},
		{Kind: "assign", AssignTo: other},
		{Kind: "note", Body: "Statement shows the payment at 12:54; the callback never came"},
		{Kind: "reply", Body: "Please confirm the M-Pesa message you received", AwaitPlayer: true},
	}
	for _, a := range steps {
		if c, err = svc.Act(ctx, c.ID, a, op); err != nil {
			t.Fatalf("%s: %v", a.Kind, err)
		}
	}
	if c.Status != complaints.AwaitingPlayer || c.AcknowledgedAt == nil || c.AssignedTo == nil || *c.AssignedTo != other {
		t.Fatalf("after the steps %+v", c)
	}
	if _, err := svc.Act(ctx, c.ID, complaints.Action{Kind: "acknowledge"}, op); !errors.Is(err, complaints.ErrState) {
		t.Fatalf("acknowledged twice: %v", err)
	}
	mine, err := svc.PlayerMessage(ctx, player, c.ID, "UJT6YBR9IQ Confirmed. Ksh50.00 sent to 4draws")
	if err != nil || mine.Status != complaints.Acknowledged {
		t.Fatalf("player's answer %+v %v", mine, err)
	}
	// the player sees what was said to them, not the staff note or who handles it
	kinds := ""
	for _, e := range mine.Events {
		kinds += e.Kind + "/" + e.Actor + " "
	}
	if kinds != "lodged/you acknowledged/4draws reply/4draws player_message/you " || mine.AssignedTo != nil {
		t.Fatalf("player's view: %s %+v", kinds, mine.AssignedTo)
	}
	if _, err := svc.Act(ctx, c.ID, complaints.Action{Kind: "resolve", Body: "Credited from the statement"}, op); !errors.Is(err, complaints.ErrInvalid) {
		t.Fatalf("resolved without saying whether it was upheld: %v", err)
	}
	upheld := true
	if c, err = svc.Act(ctx, c.ID, complaints.Action{Kind: "resolve", Body: "Credited KES 50 from the M-Pesa statement", Upheld: &upheld}, op); err != nil ||
		c.Status != complaints.Resolved || c.Upheld == nil || !*c.Upheld || c.ResolvedAt == nil {
		t.Fatalf("resolved %+v %v", c, err)
	}
	if _, err := svc.PlayerMessage(ctx, player, c.ID, "thanks"); !errors.Is(err, complaints.ErrState) {
		t.Fatalf("a message to a resolved complaint: %v", err)
	}
	if c, err = svc.Act(ctx, c.ID, complaints.Action{Kind: "reopen", Body: "The player says it was KES 100"}, op); err != nil || c.Status != complaints.Acknowledged || c.ResolvedAt != nil {
		t.Fatalf("reopened %+v %v", c, err)
	}
	if c, err = svc.Act(ctx, c.ID, complaints.Action{Kind: "escalate", Body: "Referred to the regulator at the player's request"}, op); err != nil || c.Status != complaints.Escalated {
		t.Fatalf("escalated %+v %v", c, err)
	}
	open, _ := svc.Queue(ctx, false)
	closed, _ := svc.Queue(ctx, true)
	list, _ := svc.Mine(ctx, player)
	if len(open) != 0 || len(closed) != 1 || len(list) != 1 || len(list[0].Events) != 0 || list[0].Upheld != nil {
		t.Fatalf("queues %d %d mine %+v", len(open), len(closed), list)
	}
}

func TestComplaint_StaffLogAnEmailedComplaintWithoutAnAccount(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := setup(t)
	c, err := svc.Lodge(ctx, complaints.Lodging{Contact: "jane@example.com", Channel: "email", Category: "other", Subject: "Advert",
		Description: "Your advert ran on a children's channel"}, op, audit.Staff)
	if err != nil || c.UserID != nil || c.CreatedBy != op {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := svc.Act(ctx, c.ID, complaints.Action{Kind: "dance"}, op); !errors.Is(err, complaints.ErrInvalid) {
		t.Fatalf("an unknown step: %v", err)
	}
	if _, err := svc.Act(ctx, "not-an-id", complaints.Action{Kind: "note", Body: "x"}, op); !errors.Is(err, complaints.ErrNotFound) {
		t.Fatalf("unknown complaint: %v", err)
	}
}

// Package complaints keeps players' complaints and disputes (ADR 0050): lodged from the app or logged by staff from an
// email or a call, acknowledged and answered within deadlines, every step kept and audited. The player sees the
// replies meant for them; staff notes stay with staff.
package complaints

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/complaints/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Deadlines from a complaint being lodged (ADR 0050). Placeholders until the owner and counsel confirm the regulator's
// timelines.
const (
	AcknowledgeWithin = 48 * time.Hour
	AnswerWithin      = 14 * 24 * time.Hour
)

// Categories, channels and statuses.
var (
	Categories = []string{"payment", "ticket", "draw", "prize", "withdrawal", "account", "responsible_gambling", "other"}
	Channels   = []string{"app", "email", "phone", "other"}
)

// Statuses.
const (
	Open           = "open"
	Acknowledged   = "acknowledged"
	AwaitingPlayer = "awaiting_player"
	Resolved       = "resolved"
	Escalated      = "escalated" // referred to the regulator
)

// Errors.
var (
	ErrInvalid  = errors.New("complaints: check the fields")
	ErrNotFound = errors.New("complaints: no such complaint")
	ErrState    = errors.New("complaints: the complaint is not in a state that allows this")
)

// Service keeps complaints.
type Service struct {
	pool  *pgxpool.Pool
	clk   clock.Clock
	audit *audit.Writer
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, clk clock.Clock, aw *audit.Writer) *Service {
	return &Service{pool: pool, clk: clk, audit: aw}
}

// Complaint is a complaint as staff see it; Player hides what is staff's own.
type Complaint struct {
	ID             string     `json:"id"`
	Reference      string     `json:"reference"`
	UserID         *string    `json:"user_id"`
	Contact        string     `json:"contact"`
	Channel        string     `json:"channel"`
	Category       string     `json:"category"`
	Subject        string     `json:"subject"`
	Description    string     `json:"description"`
	Related        string     `json:"related"`
	Status         string     `json:"status"`
	AssignedTo     *string    `json:"assigned_to"`
	AcknowledgeBy  time.Time  `json:"acknowledge_by"`
	AnswerBy       time.Time  `json:"answer_by"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	Outcome        string     `json:"outcome"`
	Upheld         *bool      `json:"upheld"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Events         []Event    `json:"events,omitempty"`
}

// Event is one step of a complaint.
type Event struct {
	ID       int64     `json:"id"`
	Kind     string    `json:"kind"`
	Body     string    `json:"body"`
	ToPlayer bool      `json:"to_player"`
	Actor    string    `json:"actor"`
	At       time.Time `json:"at"`
}

// Closed reports whether the complaint has its answer.
func (c Complaint) Closed() bool { return c.Status == Resolved || c.Status == Escalated }

func of(r store.ComplaintsComplaint) Complaint {
	c := Complaint{ID: r.ID, Reference: r.Reference, UserID: r.UserID, Contact: r.Contact, Channel: r.Channel, Category: r.Category,
		Subject: r.Subject, Description: r.Description, Related: r.Related, Status: r.Status, AssignedTo: r.AssignedTo,
		AcknowledgeBy: r.AcknowledgeBy, AnswerBy: r.AnswerBy, AcknowledgedAt: r.AcknowledgedAt, ResolvedAt: r.ResolvedAt, Outcome: r.Outcome,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if r.Upheld.Valid {
		v := r.Upheld.Bool
		c.Upheld = &v
	}
	return c
}

func text(s string, maxLen int) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= maxLen
}

// Lodging is a new complaint: from the player (UserID, channel app) or logged by staff (any channel, a player or a
// contact to answer).
type Lodging struct {
	UserID      *string
	Contact     string
	Channel     string
	Category    string
	Subject     string
	Description string
	Related     string
}

// Lodge records a complaint and returns it with its reference. actor is the player's id or staff's operator.
func (s *Service) Lodge(ctx context.Context, l Lodging, actor string, actorType audit.ActorType) (Complaint, error) {
	l.Contact, l.Subject, l.Description, l.Related = strings.TrimSpace(l.Contact), strings.TrimSpace(l.Subject), strings.TrimSpace(l.Description), strings.TrimSpace(l.Related)
	if !slices.Contains(Channels, l.Channel) || !slices.Contains(Categories, l.Category) || !text(l.Subject, 200) || !text(l.Description, 4000) ||
		len(l.Related) > 200 || len(l.Contact) > 200 || (l.UserID == nil && l.Contact == "") || actor == "" {
		return Complaint{}, ErrInvalid
	}
	var id string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := q.NextReference(ctx)
		if err != nil {
			return err
		}
		num := strconv.FormatInt(n, 10)
		ref := "C-" + strconv.Itoa(now.Year()) + "-" + strings.Repeat("0", max(0, 5-len(num))) + num
		id, err = q.InsertComplaint(ctx, store.InsertComplaintParams{Reference: ref, UserID: l.UserID, Contact: l.Contact, Channel: l.Channel,
			Category: l.Category, Subject: l.Subject, Description: l.Description, Related: l.Related, AcknowledgeBy: now.Add(AcknowledgeWithin),
			AnswerBy: now.Add(AnswerWithin), CreatedBy: actor, At: now})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" { // an unknown player
			return ErrInvalid
		} else if err != nil {
			return err
		}
		if err := q.InsertComplaintEvent(ctx, store.InsertComplaintEventParams{ComplaintID: id, Kind: "lodged", Body: l.Description, ToPlayer: true, Actor: actor, At: now}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: actorType, ActorID: actor, Action: "complaint.lodged", EntityType: "complaint", EntityID: id,
			Details: map[string]any{"reference": ref, "category": l.Category, "channel": l.Channel}})
	})
	if err != nil {
		return Complaint{}, err
	}
	return s.Get(ctx, id)
}

// Get is a complaint with every step, as staff see it.
func (s *Service) Get(ctx context.Context, id string) (Complaint, error) {
	q := store.New(s.pool)
	r, err := q.GetComplaint(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return Complaint{}, ErrNotFound
	} else if err != nil {
		return Complaint{}, err
	}
	c := of(r)
	evs, err := q.ComplaintEvents(ctx, id)
	if err != nil {
		return Complaint{}, err
	}
	c.Events = make([]Event, 0, len(evs))
	for _, e := range evs {
		c.Events = append(c.Events, Event{ID: e.ID, Kind: e.Kind, Body: e.Body, ToPlayer: e.ToPlayer, Actor: e.Actor, At: e.At})
	}
	return c, nil
}

// ForPlayer is a player's own complaint as they see it: staff notes and who handles it stay with staff. Another
// player's complaint is ErrNotFound.
func (s *Service) ForPlayer(ctx context.Context, userID, id string) (Complaint, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return Complaint{}, err
	}
	if c.UserID == nil || *c.UserID != userID {
		return Complaint{}, ErrNotFound
	}
	return playerView(c), nil
}

func playerView(c Complaint) Complaint {
	c.AssignedTo, c.CreatedBy, c.Contact = nil, "", ""
	evs := make([]Event, 0, len(c.Events))
	for _, e := range c.Events {
		if e.ToPlayer {
			if strings.HasPrefix(e.Actor, "staff:") {
				e.Actor = "4draws"
			} else {
				e.Actor = "you"
			}
			evs = append(evs, e)
		}
	}
	c.Events = evs
	return c
}

// Mine lists the player's complaints, newest first (without their steps).
func (s *Service) Mine(ctx context.Context, userID string) ([]Complaint, error) {
	rows, err := store.New(s.pool).PlayerComplaints(ctx, &userID)
	if err != nil {
		return nil, err
	}
	out := make([]Complaint, 0, len(rows))
	for _, r := range rows {
		out = append(out, playerView(of(r)))
	}
	return out, nil
}

// Queue lists open complaints by the soonest answer-by time, or closed ones newest first.
func (s *Service) Queue(ctx context.Context, closed bool) ([]Complaint, error) {
	rows, err := store.New(s.pool).ListComplaints(ctx, closed)
	if err != nil {
		return nil, err
	}
	out := make([]Complaint, 0, len(rows))
	for _, r := range rows {
		out = append(out, of(r))
	}
	return out, nil
}

// Action is a step staff take on a complaint.
type Action struct {
	Kind     string // acknowledge, assign, note, reply, resolve, escalate, reopen
	Body     string // the note, the reply, the outcome
	AssignTo string // assign: the operator ("staff:<id>")
	Upheld   *bool  // resolve: whether the complaint was upheld
	// AwaitPlayer, on a reply, waits for the player's answer (awaiting_player) rather than leaving it open
	AwaitPlayer bool
}

// Act takes a staff member's step on a complaint. Every step is kept; replies, the outcome and the escalation are
// shown to the player.
func (s *Service) Act(ctx context.Context, id string, a Action, operator string) (Complaint, error) {
	a.Body, a.AssignTo = strings.TrimSpace(a.Body), strings.TrimSpace(a.AssignTo)
	if !strings.HasPrefix(operator, "staff:") {
		return Complaint{}, ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := q.LockComplaint(ctx, id)
		var pe *pgconn.PgError
		if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		c := of(r)
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		next := store.SetComplaintStateParams{Status: c.Status, AssignedTo: c.AssignedTo, AcknowledgedAt: c.AcknowledgedAt, ResolvedAt: c.ResolvedAt,
			Outcome: c.Outcome, Upheld: r.Upheld, At: now, ID: id}
		kind, body, toPlayer := a.Kind, a.Body, false
		open := !c.Closed()
		switch a.Kind {
		case "acknowledge":
			if !open || c.AcknowledgedAt != nil {
				return ErrState
			}
			next.Status, next.AcknowledgedAt, kind, toPlayer = Acknowledged, &now, "acknowledged", true
			if body == "" {
				body = "We have your complaint and are looking into it. We will answer by " + c.AnswerBy.Format("2 January 2006") + "."
			}
		case "assign":
			if !open || !strings.HasPrefix(a.AssignTo, "staff:") {
				return ErrInvalid
			}
			next.AssignedTo, kind, body = &a.AssignTo, "assigned", a.AssignTo
		case "note":
			if !text(body, 4000) {
				return ErrInvalid
			}
		case "reply":
			if !open || !text(body, 4000) {
				return ErrInvalid
			}
			toPlayer = true
			if c.AcknowledgedAt == nil { // a reply acknowledges it too
				next.AcknowledgedAt = &now
			}
			next.Status = Acknowledged
			if a.AwaitPlayer {
				next.Status = AwaitingPlayer
			}
		case "resolve", "escalate":
			if !open || !text(body, 4000) || (a.Kind == "resolve" && a.Upheld == nil) {
				return ErrInvalid
			}
			next.ResolvedAt, next.Outcome, toPlayer = &now, body, true
			if next.AcknowledgedAt == nil {
				next.AcknowledgedAt = &now
			}
			if a.Kind == "resolve" {
				next.Status, kind, next.Upheld = Resolved, "resolved", pgtype.Bool{Bool: *a.Upheld, Valid: true}
			} else {
				next.Status, kind = Escalated, "escalated"
			}
		case "reopen":
			if open || !text(body, 4000) {
				return ErrState
			}
			// the earlier answer no longer stands: its outcome stays in the steps
			next.Status, next.ResolvedAt, next.Outcome, next.Upheld, kind, toPlayer = Acknowledged, nil, "", pgtype.Bool{}, "reopened", true
		default:
			return ErrInvalid
		}
		if err := q.SetComplaintState(ctx, next); err != nil {
			return err
		}
		if err := q.InsertComplaintEvent(ctx, store.InsertComplaintEventParams{ComplaintID: id, Kind: kind, Body: body, ToPlayer: toPlayer, Actor: operator, At: now}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "complaint." + kind, EntityType: "complaint", EntityID: id,
			Details: map[string]any{"reference": c.Reference, "status": next.Status}})
	})
	if err != nil {
		return Complaint{}, err
	}
	return s.Get(ctx, id)
}

// PlayerMessage adds the player's answer to their open complaint; one awaiting the player goes back to staff.
func (s *Service) PlayerMessage(ctx context.Context, userID, id, body string) (Complaint, error) {
	body = strings.TrimSpace(body)
	if !text(body, 4000) {
		return Complaint{}, ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := q.LockComplaint(ctx, id)
		var pe *pgconn.PgError
		if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") || (err == nil && (r.UserID == nil || *r.UserID != userID)) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		c := of(r)
		if c.Closed() {
			return ErrState
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if c.Status == AwaitingPlayer {
			if err := q.SetComplaintState(ctx, store.SetComplaintStateParams{Status: Acknowledged, AssignedTo: c.AssignedTo, AcknowledgedAt: c.AcknowledgedAt,
				ResolvedAt: c.ResolvedAt, Outcome: c.Outcome, Upheld: r.Upheld, At: now, ID: id}); err != nil {
				return err
			}
		}
		if err := q.InsertComplaintEvent(ctx, store.InsertComplaintEventParams{ComplaintID: id, Kind: "player_message", Body: body, ToPlayer: true, Actor: userID, At: now}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Player, ActorID: userID, Action: "complaint.player_message", EntityType: "complaint", EntityID: id,
			Details: map[string]any{"reference": c.Reference}})
	})
	if err != nil {
		return Complaint{}, err
	}
	return s.ForPlayer(ctx, userID, id)
}

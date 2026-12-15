// Package raffle is the back office's raffle page (ADR 0053). In every mode: every ticket in a draw, and the live draw
// ceremony (close a draw whose period has ended, reveal its winners when its drand round is out; two officials sign and
// approve as for any draw). In sandbox mode only: a practice draw that picks winning tickets with the real algorithm and
// pays nothing, and "draw now", which closes the daily draw early so the whole path to a prize can be tested in minutes.
package raffle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// ShownEntries is how many tickets the board lists; a practice draw always uses all of them.
const ShownEntries = 1000

// Errors.
var (
	ErrNotSandbox = errors.New("raffle: practice draws and drawing early are only for sandbox mode")
	ErrDrawType   = errors.New("raffle: unknown draw type")
)

// Service is the raffle board.
type Service struct {
	pool  *pgxpool.Pool
	clk   clock.Clock
	gate  *compliance.Gate
	draws *draws.Service
	audit *audit.Writer
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, clk clock.Clock, gate *compliance.Gate, d *draws.Service, aw *audit.Writer) *Service {
	return &Service{pool: pool, clk: clk, gate: gate, draws: d, audit: aw}
}

// Entry is one ticket in the draw.
type Entry struct {
	EntryNo      int       `json:"entry_no"`
	TicketNumber string    `json:"ticket_number"`
	UserID       string    `json:"user_id"`
	MSISDN       string    `json:"msisdn"`
	BoughtAt     time.Time `json:"bought_at"`
}

// Prize is one rank as the draw would pay it now.
type Prize struct {
	Rank      int   `json:"rank"`
	AmountKES int64 `json:"amount_kes"`
}

// Board is the draw tickets are entering now, of one type.
type Board struct {
	DrawType    string  `json:"draw_type"`
	DrawID      string  `json:"draw_id,omitempty"`
	PeriodStart string  `json:"period_start"`
	PeriodEnd   string  `json:"period_end"`
	Tickets     int     `json:"tickets"`
	Players     int     `json:"players"`
	Entries     []Entry `json:"entries"` // the first ShownEntries
	JackpotKES  int64   `json:"jackpot_kes"`
	Prizes      []Prize `json:"prizes"` // ranks worth nothing now are listed at 0
	Sandbox     bool    `json:"sandbox"`
	// SelectionMethod is the draw's: drand, or physical (ADR 0060), whose entries carry the numbers on their slips.
	SelectionMethod string `json:"selection_method"`
}

// Win is one winning ticket of a practice draw.
type Win struct {
	Rank      int   `json:"rank"`
	AmountKES int64 `json:"amount_kes"`
	Entry     Entry `json:"entry"`
}

// Practice is a practice draw's result: nothing is recorded but the audit entry, and nothing is paid.
type Practice struct {
	Board Board  `json:"board"`
	Key   string `json:"key"` // the random key used, in place of the drand beacon and the company seed
	Wins  []Win  `json:"wins"`
}

func (s *Service) sandbox(ctx context.Context, q compliance.Querier) (bool, error) {
	st, err := s.gate.Status(ctx, q)
	if err != nil {
		return false, err
	}
	return st.Mode == compliance.Sandbox && st.Configured == compliance.Sandbox, nil
}

// Board shows the draw of drawType that tickets are entering now, and every ticket in it.
func (s *Service) Board(ctx context.Context, drawType string) (Board, error) {
	var b Board
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		b, _, err = s.board(ctx, tx, drawType, true)
		return err
	})
	return b, err
}

// board reads the board and, for a draw, every entry (shown or not).
func (s *Service) board(ctx context.Context, tx pgx.Tx, drawType string, trim bool) (Board, []Entry, error) {
	if !slices.Contains(draws.Types, drawType) {
		return Board{}, nil, ErrDrawType
	}
	q := store.New(tx)
	now, err := s.clk.Now(ctx, tx)
	if err != nil {
		return Board{}, nil, err
	}
	day := draws.NairobiDate(now)
	start, end, _ := draws.Period(drawType, day)
	if drawType == "daily" {
		if start, end, err = draws.DailyPeriodFrom(day, func(start time.Time) (*time.Time, time.Time, bool, error) {
			d, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: "daily", PeriodStart: start})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, time.Time{}, false, nil
			}
			return d.FrozenAt, d.PeriodEnd, err == nil, err
		}); err != nil {
			return Board{}, nil, err
		}
	}
	b := Board{DrawType: drawType, PeriodStart: start.Format(time.DateOnly), PeriodEnd: end.Format(time.DateOnly), Entries: []Entry{}, Prizes: []Prize{}}
	if d, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: drawType, PeriodStart: start}); err == nil {
		b.DrawID, b.SelectionMethod = d.ID, d.SelectionMethod
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Board{}, nil, err
	} else if b.SelectionMethod, err = q.MethodInForce(ctx, drawType); err != nil { // not open yet: the method it will take
		return Board{}, nil, err
	}
	if b.Sandbox, err = s.sandbox(ctx, tx); err != nil {
		return Board{}, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT t.ticket_number, t.user_id::text, coalesce(u.msisdn, ''), t.created_at, coalesce(p.entry_no, 0)
		FROM tickets.ticket_draws p JOIN tickets.tickets t ON t.id = p.ticket_id JOIN identity.users u ON u.id = t.user_id
		WHERE p.draw_type = $1 AND p.period_start = $2 AND t.status = 'paid' ORDER BY p.entry_no NULLS LAST, t.created_at, t.id`, drawType, start)
	if err != nil {
		return Board{}, nil, err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		var e Entry
		return e, r.Scan(&e.TicketNumber, &e.UserID, &e.MSISDN, &e.BoughtAt, &e.EntryNo)
	})
	if err != nil {
		return Board{}, nil, err
	}
	players := map[string]bool{}
	for i := range all {
		if all[i].EntryNo == 0 { // a drand draw numbers its entries at the freeze, in this order
			all[i].EntryNo = i + 1
		}
		players[all[i].UserID] = true
	}
	b.Tickets, b.Players = len(all), len(players)
	b.Entries = all
	if trim && len(all) > ShownEntries {
		b.Entries = all[:ShownEntries]
	}
	if b.JackpotKES, err = q.AccountBalance(ctx, ledger.PoolAccount(drawType)); err != nil {
		return Board{}, nil, err
	}
	rule, err := q.PoolRuleAt(ctx, store.PoolRuleAtParams{DrawType: drawType, At: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return b, all, nil
	} else if err != nil {
		return Board{}, nil, err
	}
	weights := make([]int, len(rule.Weights))
	for i, w := range rule.Weights {
		weights[i] = int(w)
	}
	f := draws.Figures(max(b.JackpotKES, 0), rule.PayoutBps, rule.CompanyBps)
	parts, err := draws.SplitByWeights(f.PrizeFund, weights)
	if err != nil {
		return Board{}, nil, err
	}
	for i, a := range parts {
		b.Prizes = append(b.Prizes, Prize{Rank: i + 1, AmountKES: a})
	}
	return b, all, nil
}

// Practice runs a practice draw of drawType: the real picking algorithm over every ticket in the draw, with a fresh
// random key, one win per player as in a real draw. Nothing is paid or kept but the audit entry. Sandbox mode only.
func (s *Service) Practice(ctx context.Context, drawType, operator string) (Practice, error) {
	var p Practice
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		b, all, err := s.board(ctx, tx, drawType, true)
		if err != nil {
			return err
		}
		if !b.Sandbox {
			return ErrNotSandbox
		}
		if b.SelectionMethod == draws.MethodPhysical {
			return draws.ErrMethod // a physical draw is practised in its own room, with paper, in sandbox
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		p = Practice{Board: b, Key: hex.EncodeToString(key), Wins: []Win{}}
		if len(all) == 0 {
			return draws.ErrNothingToDraw
		}
		users := make([]string, len(all))
		numbers := make([]string, len(all))
		for i, e := range all {
			users[i], numbers[i] = e.UserID, e.TicketNumber
		}
		ranks := make([]draws.Rank, len(b.Prizes))
		for i, pr := range b.Prizes {
			ranks[i] = draws.Rank{Rank: pr.Rank, AmountKES: pr.AmountKES}
		}
		if len(ranks) == 0 {
			ranks = []draws.Rank{{Rank: 1}}
		}
		for _, w := range draws.Award(key, users, numbers, ranks) {
			p.Wins = append(p.Wins, Win{Rank: w.Rank, AmountKES: w.AmountKES, Entry: all[w.EntryNo-1]})
		}
		tickets := make([]string, len(p.Wins))
		for i, w := range p.Wins {
			tickets[i] = w.Entry.TicketNumber
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "raffle.practice", EntityType: "draw",
			EntityID: b.DrawID, Details: map[string]any{"draw_type": drawType, "period_start": b.PeriodStart, "tickets": b.Tickets, "key": p.Key, "winning_tickets": tickets}})
	})
	return p, err
}

// DrawNow freezes the daily draw tickets are entering now, before its day ends (draws.FreezeEarly): sandbox mode only.
// Two officials then sign it within draws.EarlyRoundDelay, the winners are picked from the drand round after that,
// and two officials approve it, as for any draw.
func (s *Service) DrawNow(ctx context.Context, operator string) (draws.Draw, error) {
	if ok, err := s.sandbox(ctx, s.pool); err != nil {
		return draws.Draw{}, err
	} else if !ok {
		return draws.Draw{}, ErrNotSandbox
	}
	d, err := s.draws.FreezeEarly(ctx)
	if err != nil {
		return draws.Draw{}, err
	}
	return d, s.record(ctx, operator, "draws.drawn_early", d)
}

// Close closes a draw whose period has ended, at the ceremony, rather than at the scheduler's next run: its entry list,
// jackpot figures, seed commitment and drand round are fixed (draws.Freeze). Any mode; it refuses before the cut-off.
func (s *Service) Close(ctx context.Context, drawID, operator string) (draws.Draw, error) {
	d, err := s.draws.Freeze(ctx, drawID)
	if err != nil {
		return draws.Draw{}, err
	}
	return d, s.record(ctx, operator, "draws.closed", d)
}

// Reveal picks a signed draw's winners as soon as its drand round is published, at the ceremony, rather than at the
// scheduler's next run (draws.Conduct). Any mode: the winners follow from the committed seed and the public round, so
// when it runs changes nothing; it refuses until the round is out.
func (s *Service) Reveal(ctx context.Context, drawID, operator string) (draws.Draw, error) {
	d, err := s.draws.Conduct(ctx, drawID)
	if err != nil {
		return draws.Draw{}, err
	}
	return d, s.record(ctx, operator, "draws.revealed", d)
}

func (s *Service) record(ctx context.Context, operator, action string, d draws.Draw) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: action, EntityType: "draw",
			EntityID: d.ID, Details: map[string]any{"draw_type": d.Type, "period_start": d.PeriodStart}})
	})
}

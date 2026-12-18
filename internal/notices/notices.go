// Package notices keeps the in-app notices a player reads (ADR 0066): the raffle numbers of the tickets they bought,
// a draw about to start with their numbers in it, and each draw's result. The worker writes them, once per player,
// kind and purchase or draw; the app lists them and marks them read; a player can switch each kind off. They state
// facts about tickets already bought and never invite more play.
package notices

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Kinds of notice.
const (
	KindTickets = "tickets"  // the raffle numbers of a purchase
	KindDrawDay = "draw_day" // a draw is about to start (physical) or its entries closed (digital)
	KindResults = "results"  // a draw's result was approved
)

// Kinds are every kind, in the order the app shows the settings.
var Kinds = []string{KindTickets, KindDrawDay, KindResults}

// Errors.
var (
	ErrKind   = errors.New("notices: unknown kind of notice")
	ErrCursor = errors.New("notices: bad cursor")
)

// Lookback is how far back the producers look for purchases and draws: what happened before is never announced, so
// switching the notices on (or a deploy) does not write about the past.
const Lookback = 24 * time.Hour

// batch bounds how many notices one run writes per kind; the next run (a minute later) carries on.
const batch = 500

// Service writes and reads notices.
type Service struct {
	pool *pgxpool.Pool
	clk  clock.Clock
}

// NewService returns a Service on pool.
func NewService(pool *pgxpool.Pool, clk clock.Clock) *Service { return &Service{pool: pool, clk: clk} }

// Notice is one notice as the player sees it.
type Notice struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data"`
	CreatedAt time.Time      `json:"created_at"`
	ReadAt    *time.Time     `json:"read_at"`
}

// wanted is the condition that a player still gets notices of a kind: an account not closed, and the kind not
// switched off ($kind is the kind's placeholder).
func wanted(userCol, kind string) string {
	return `(SELECT status FROM identity.users WHERE id = ` + userCol + `) <> 'closed'
	  AND NOT EXISTS (SELECT 1 FROM notices.preferences pr WHERE pr.user_id = ` + userCol + ` AND pr.kind = ` + kind + ` AND NOT pr.enabled)`
}

// Produce writes the notices that are due and returns how many it wrote.
func (s *Service) Produce(ctx context.Context) (int, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, p := range []func(context.Context, time.Time) (int, error){s.produceTickets, s.produceDrawDay, s.produceResults} {
		n, err := p(ctx, now)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

type entry struct {
	DrawType    string `json:"draw_type"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	EntryNo     *int   `json:"entry_no"`
}

// produceTickets writes one notice per purchase of the last day: each ticket's number and its raffle number in each of
// the four draws (or that it is given when the draw's entries close).
func (s *Service) produceTickets(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.pool.Query(ctx, `
SELECT p.id::text, p.user_id::text, t.id::text, t.ticket_number, td.draw_type, td.period_start, td.period_end, td.entry_no
FROM (SELECT p.* FROM tickets.purchases p
      WHERE p.created_at >= $1 AND p.created_at <= $2
        AND NOT EXISTS (SELECT 1 FROM notices.notices n WHERE n.user_id = p.user_id AND n.kind = 'tickets' AND n.subject_id = p.id)
        AND `+wanted("p.user_id", "'tickets'")+`
      ORDER BY p.created_at, p.id LIMIT $3) p
JOIN tickets.tickets t ON t.purchase_id = p.id AND t.status = 'paid'
JOIN tickets.ticket_draws td ON td.ticket_id = t.id
ORDER BY p.created_at, p.id, t.ticket_number, array_position(ARRAY['daily','weekly','monthly','quarterly'], td.draw_type)`,
		now.Add(-Lookback), now, batch)
	if err != nil {
		return 0, err
	}
	type ticket struct {
		ID      string  `json:"id"`
		Number  string  `json:"number"`
		Entries []entry `json:"entries"`
	}
	type purchase struct {
		id, user string
		tickets  []ticket
	}
	var purchases []*purchase
	for rows.Next() {
		var pid, uid, tid, number, typ string
		var start, end time.Time
		var no *int32
		if err := rows.Scan(&pid, &uid, &tid, &number, &typ, &start, &end, &no); err != nil {
			rows.Close()
			return 0, err
		}
		if len(purchases) == 0 || purchases[len(purchases)-1].id != pid {
			purchases = append(purchases, &purchase{id: pid, user: uid})
		}
		p := purchases[len(purchases)-1]
		if len(p.tickets) == 0 || p.tickets[len(p.tickets)-1].ID != tid {
			p.tickets = append(p.tickets, ticket{ID: tid, Number: number})
		}
		e := entry{DrawType: typ, PeriodStart: start.Format(time.DateOnly), PeriodEnd: end.Format(time.DateOnly)}
		if no != nil {
			n := int(*no)
			e.EntryNo = &n
		}
		t := &p.tickets[len(p.tickets)-1]
		t.Entries = append(t.Entries, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	written := 0
	for _, p := range purchases {
		var b strings.Builder
		for i, t := range p.tickets {
			if i > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString("Ticket " + t.Number + ":")
			for _, e := range t.Entries {
				b.WriteString("\n• " + drawLabel(e.DrawType, e.PeriodStart, e.PeriodEnd) + ": ")
				if e.EntryNo != nil {
					b.WriteString("raffle number " + entryRef(*e.EntryNo))
				} else {
					b.WriteString("raffle number given when the entries close")
				}
			}
		}
		b.WriteString("\n\nEntries close at 00:05 the day after each period ends; the draw follows. Your numbers are also on each ticket.")
		title := "Your raffle numbers"
		if len(p.tickets) > 1 {
			title = "Your raffle numbers for " + strconv.Itoa(len(p.tickets)) + " tickets"
		}
		n, err := s.insert(ctx, p.user, KindTickets, p.id, title, b.String(), map[string]any{"purchase_id": p.id, "tickets": p.tickets}, now)
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

type drawRow struct {
	drawID, drawType, method, user string
	start, end                     time.Time
	numbers                        []int
}

// holders lists, for draws matched by the condition, each player holding entries in them with their raffle numbers.
func (s *Service) holders(ctx context.Context, kind, draws string, args ...any) ([]drawRow, error) {
	rows, err := s.pool.Query(ctx, `
SELECT d.id::text, d.draw_type, d.selection_method, d.period_start, d.period_end, e.user_id::text, array_agg(e.entry_no ORDER BY e.entry_no)
FROM draws.draws d
JOIN draws.draw_entries e ON e.draw_id = d.id
WHERE `+draws+`
  AND NOT EXISTS (SELECT 1 FROM notices.notices n WHERE n.user_id = e.user_id AND n.kind = '`+kind+`' AND n.subject_id = d.id)
  AND `+wanted("e.user_id", "'"+kind+"'")+`
GROUP BY d.id, d.draw_type, d.selection_method, d.period_start, d.period_end, e.user_id
ORDER BY d.period_end, d.id, e.user_id
LIMIT `+strconv.Itoa(batch), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (drawRow, error) {
		var r drawRow
		var nums []int32
		err := row.Scan(&r.drawID, &r.drawType, &r.method, &r.start, &r.end, &r.user, &nums)
		for _, n := range nums {
			r.numbers = append(r.numbers, int(n))
		}
		return r, err
	})
}

// produceDrawDay tells each holder that a draw is about to start: a physical draw once its room and drum are prepared
// and witnessed, a digital one when its entries close (it is drawn from the 09:00 drand round). Players on a time-out
// or self-excluded are not reminded: the tickets are theirs, but a reminder is not for them now.
func (s *Service) produceDrawDay(ctx context.Context, now time.Time) (int, error) {
	list, err := s.holders(ctx, KindDrawDay, `d.status IN ('frozen','signed') AND (
	    (d.selection_method = 'physical' AND EXISTS (SELECT 1 FROM draws.physical_sessions ps WHERE ps.draw_id = d.id
	        AND ps.status IN ('ready','live','paused') AND ps.witnessed_at >= $1))
	 OR (d.selection_method = 'drand' AND d.frozen_at >= $1))
	  AND NOT EXISTS (SELECT 1 FROM rg.restrictions r WHERE r.user_id = e.user_id AND r.starts_at <= $2 AND (r.ends_at IS NULL OR r.ends_at > $2))`,
		now.Add(-Lookback), now)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, r := range list {
		label := drawLabel(r.drawType, r.start.Format(time.DateOnly), r.end.Format(time.DateOnly))
		title, when := "The "+lowerFirst(label)+" is about to start", "The officials are about to draw the numbers."
		if r.method == "drand" {
			title, when = "The "+lowerFirst(label)+" is drawn at 09:00", "Entries have closed; the numbers are drawn from the 09:00 drand round (Nairobi time)."
		}
		body := when + " Your raffle " + plural(len(r.numbers), "number", "numbers") + ": " + joinInts(r.numbers) + ". Results appear here once two officials approve them."
		n, err := s.insert(ctx, r.user, KindDrawDay, r.drawID, title, body,
			map[string]any{"draw_id": r.drawID, "draw_type": r.drawType, "period_start": r.start.Format(time.DateOnly), "numbers": r.numbers}, now)
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

// produceResults tells each holder a draw's result once two officials approved it: the winning numbers, and which of
// theirs won. A winner is also emailed (ADR 0042) and paid as before.
func (s *Service) produceResults(ctx context.Context, now time.Time) (int, error) {
	list, err := s.holders(ctx, KindResults, `d.status IN ('approved','paid')
	  AND coalesce((SELECT max(so.signed_at) FROM draws.draw_signoffs so WHERE so.draw_id = d.id AND so.step = 'approve'), d.updated_at) >= $1`,
		now.Add(-Lookback))
	if err != nil {
		return 0, err
	}
	winning := map[string][]int{}
	written := 0
	for _, r := range list {
		w, ok := winning[r.drawID]
		if !ok {
			rows, err := s.pool.Query(ctx, `SELECT e.entry_no FROM draws.draw_results res JOIN draws.draw_entries e ON e.id = res.entry_id
				WHERE res.draw_id = $1 ORDER BY res.prize_rank`, r.drawID)
			if err != nil {
				return written, err
			}
			if w, err = pgx.CollectRows(rows, pgx.RowTo[int]); err != nil {
				return written, err
			}
			winning[r.drawID] = w
		}
		var won []int
		for _, n := range r.numbers {
			if slices.Contains(w, n) {
				won = append(won, n)
			}
		}
		label := drawLabel(r.drawType, r.start.Format(time.DateOnly), r.end.Format(time.DateOnly))
		body := "Winning " + plural(len(w), "number", "numbers") + ": " + joinInts(w) + "."
		if len(won) > 0 {
			body += " Your " + plural(len(won), "number", "numbers") + " " + joinInts(won) + " won a prize: see Draws for the amount; it is paid to your M-Pesa number."
		} else {
			body += " Your " + plural(len(r.numbers), "number", "numbers") + " " + joinInts(r.numbers) + " " + plural(len(r.numbers), "was", "were") + " not drawn this time."
		}
		n, err := s.insert(ctx, r.user, KindResults, r.drawID, "Result of the "+lowerFirst(label), body,
			map[string]any{"draw_id": r.drawID, "draw_type": r.drawType, "period_start": r.start.Format(time.DateOnly), "numbers": r.numbers,
				"winning": w, "won": won}, now)
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

// insert writes a notice unless the player already has it, and says whether it did.
func (s *Service) insert(ctx context.Context, user, kind, subject, title, body string, data map[string]any, now time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO notices.notices (user_id, kind, subject_id, title, body, data, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (user_id, kind, subject_id) DO NOTHING`, user, kind, subject, title, body, data, now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// List returns a player's notices, newest first, limit at a time; before is the cursor (the id of the last notice of
// the previous page). It also returns the cursor of the next page ("" at the end) and how many are unread.
func (s *Service) List(ctx context.Context, user string, limit int, before string) (list []Notice, next string, unread int, err error) {
	if before != "" && !uuidRE(before) {
		return nil, "", 0, ErrCursor
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, kind, title, body, data, created_at, read_at FROM notices.notices
		WHERE user_id = $1 AND ($2 = '' OR (created_at, id) < (SELECT created_at, id FROM notices.notices WHERE id = nullif($2, '')::uuid AND user_id = $1))
		ORDER BY created_at DESC, id DESC LIMIT $3`, user, before, limit+1)
	if err != nil {
		return nil, "", 0, err
	}
	list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Notice, error) {
		var n Notice
		err := row.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.Data, &n.CreatedAt, &n.ReadAt)
		return n, err
	})
	if err != nil {
		return nil, "", 0, err
	}
	if len(list) > limit {
		list, next = list[:limit], list[limit-1].ID
	}
	if list == nil {
		list = []Notice{}
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM notices.notices WHERE user_id = $1 AND read_at IS NULL`, user).Scan(&unread); err != nil {
		return nil, "", 0, err
	}
	return list, next, unread, nil
}

// MarkRead records that the player read the given notices (all of theirs when ids is empty) and returns how many
// were unread.
func (s *Service) MarkRead(ctx context.Context, user string, ids []string) (int, error) {
	for _, id := range ids {
		if !uuidRE(id) {
			return 0, ErrCursor
		}
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return 0, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE notices.notices SET read_at = $3 WHERE user_id = $1 AND read_at IS NULL
		AND (coalesce(cardinality($2::uuid[]), 0) = 0 OR id = ANY($2::uuid[]))`, user, ids, now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// Preferences says, for each kind, whether the player gets it.
func (s *Service) Preferences(ctx context.Context, user string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, k := range Kinds {
		out[k] = true
	}
	rows, err := s.pool.Query(ctx, `SELECT kind, enabled FROM notices.preferences WHERE user_id = $1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var on bool
		if err := rows.Scan(&k, &on); err != nil {
			return nil, err
		}
		out[k] = on
	}
	return out, rows.Err()
}

// SetPreferences switches kinds on or off for the player and returns every kind's setting.
func (s *Service) SetPreferences(ctx context.Context, user string, set map[string]bool) (map[string]bool, error) {
	for k := range set {
		if !slices.Contains(Kinds, k) {
			return nil, ErrKind
		}
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for k, on := range set {
			if _, err := tx.Exec(ctx, `INSERT INTO notices.preferences (user_id, kind, enabled, updated_at) VALUES ($1, $2, $3, $4)
				ON CONFLICT (user_id, kind) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = EXCLUDED.updated_at`, user, k, on, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Preferences(ctx, user)
}

// drawLabel names a draw for a person: "Daily draw of Fri 18 Dec 2026", "Weekly draw of 14–20 Dec 2026",
// "Monthly draw of December 2026", "Quarterly draw of Oct–Dec 2026".
func drawLabel(typ, start, end string) string {
	s, errS := time.Parse(time.DateOnly, start)
	e, errE := time.Parse(time.DateOnly, end)
	if errS != nil || errE != nil {
		return strings.ToUpper(typ[:1]) + typ[1:] + " draw"
	}
	switch typ {
	case "daily":
		return "Daily draw of " + s.Format("Mon 2 Jan 2006")
	case "weekly":
		if s.Month() == e.Month() {
			return "Weekly draw of " + s.Format("2") + "–" + e.Format("2 Jan 2006")
		}
		return "Weekly draw of " + s.Format("2 Jan") + " – " + e.Format("2 Jan 2006")
	case "monthly":
		return "Monthly draw of " + s.Format("January 2006")
	default:
		return "Quarterly draw of " + s.Format("Jan") + "–" + e.Format("Jan 2006")
	}
}

// lowerFirst lowers the first letter only: "Daily draw of Sat 24 Oct" → "daily draw of Sat 24 Oct".
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// joinInts writes raffle numbers as the tickets show them: "000012, 000040".
func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = entryRef(n)
	}
	return strings.Join(parts, ", ")
}

// entryRef is a raffle number as the tickets and slips show it, zero-padded (ADR 0060).
func entryRef(n int) string {
	width, err := draws.EntryWidth(n)
	if err != nil {
		return strconv.Itoa(n)
	}
	return draws.FormatEntryNo(n, width)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func uuidRE(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
		default:
			return false
		}
	}
	return true
}

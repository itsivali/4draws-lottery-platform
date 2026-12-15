package draws

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// Position is one prize of a physical draw and where it stands.
type Position struct {
	Rank      int    `json:"rank"`
	AmountKES int64  `json:"amount_kes"`
	Status    string `json:"status"` // open, pending, confirmed
	EntryRef  string `json:"entry_ref,omitempty"`
}

// Physical is everything the back office shows of a physical draw: for officials and auditors only.
type Physical struct {
	Draw             Draw              `json:"draw"`
	Manifest         *Manifest         `json:"manifest"`
	Batches          []PrintBatch      `json:"batches"`
	Session          *Session          `json:"session"`
	Checklist        []CheckItem       `json:"checklist"`
	Positions        []Position        `json:"positions"`
	CurrentRank      int               `json:"current_rank,omitempty"` // the next prize to draw; 0 when none is left
	Selections       []Selection       `json:"selections"`
	Exceptions       []DrawException   `json:"exceptions"`
	Players          int               `json:"players"`
	RemainingEntries int               `json:"remaining_entries"` // entries not drawn yet (rejected records aside)
	CanComplete      bool              `json:"can_complete"`
	Names            map[string]string `json:"names"` // staff operator → name, for the officials shown
}

// PhysicalState reads a physical draw's whole state.
func (s *Service) PhysicalState(ctx context.Context, drawID string) (Physical, error) {
	d, err := s.Get(ctx, drawID)
	if err != nil {
		return Physical{}, err
	}
	if d.SelectionMethod != MethodPhysical {
		return Physical{}, ErrMethod
	}
	out := Physical{Draw: d, Batches: []PrintBatch{}, Checklist: []CheckItem{}, Positions: []Position{}, Selections: []Selection{},
		Exceptions: []DrawException{}, Names: map[string]string{}}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetDraw(ctx, d.ID)
		if err != nil {
			return err
		}
		if out.Manifest, err = manifestView(ctx, q, row); err != nil {
			return err
		}
		if out.Batches, err = batchesView(ctx, q, d.ID); err != nil {
			return err
		}
		if r, err := q.SessionOf(ctx, d.ID); err == nil {
			sv, err := sessionView(ctx, q, r)
			if err != nil {
				return err
			}
			out.Session = &sv
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if row.Status == "frozen" || row.Status == "signed" {
			if out.Checklist, err = checklist(ctx, q, row); err != nil {
				return err
			}
		}
		if out.Manifest == nil {
			return nil
		}
		width := out.Manifest.NumberWidth
		sels, err := q.Selections(ctx, d.ID)
		if err != nil {
			return err
		}
		drawn := 0
		byRank := map[int]Selection{}
		winners := 0
		for _, x := range sels {
			v := selectionView(store.DrawsPhysicalSelection{ID: x.ID, Seq: x.Seq, EntryID: x.EntryID, EntryNo: x.EntryNo, Outcome: x.Outcome,
				PrizeRank: x.PrizeRank, AmountKes: x.AmountKes, Status: x.Status, RecordedBy: x.RecordedBy, RecordedAt: x.RecordedAt,
				ConfirmedBy: x.ConfirmedBy, ConfirmedAt: x.ConfirmedAt, RejectedBy: x.RejectedBy, RejectedAt: x.RejectedAt, RejectReason: x.RejectReason}, width)
			if x.Status == "confirmed" {
				v.TicketNumber, v.UserID = x.TicketNumber, x.UserID
			}
			if x.Status != "rejected" {
				drawn++
				if v.Rank != nil {
					byRank[*v.Rank] = v
				}
			}
			if x.Status == "confirmed" && x.Outcome == "winner" {
				winners++
			}
			out.Selections = append(out.Selections, v)
		}
		ranks, err := ranksOf(ctx, q, row)
		if err != nil {
			return err
		}
		for _, r := range ranks {
			p := Position{Rank: r.Rank, AmountKES: r.AmountKES, Status: "open"}
			if v, ok := byRank[r.Rank]; ok {
				p.Status, p.EntryRef = v.Status, v.EntryRef
			} else if out.CurrentRank == 0 {
				out.CurrentRank = r.Rank
			}
			out.Positions = append(out.Positions, p)
		}
		players, err := q.PlayerCount(ctx, d.ID)
		if err != nil {
			return err
		}
		out.Players = int(players)
		out.RemainingEntries = out.Manifest.EntryCount - drawn
		pending := false
		for _, x := range out.Selections {
			pending = pending || x.Status == "pending"
			if x.Status == "pending" && x.Rank != nil {
				out.CurrentRank = *x.Rank // the prize whose slip is being confirmed is still the one being drawn
			}
		}
		out.CanComplete = row.Status == "signed" && out.Session != nil && out.Session.Status == "live" && !pending &&
			(winners >= len(ranks) || winners >= out.Players)
		if out.CanComplete || winners >= out.Players {
			out.CurrentRank = 0
		}
		xs, err := q.Exceptions(ctx, d.ID)
		if err != nil {
			return err
		}
		for _, x := range xs {
			out.Exceptions = append(out.Exceptions, exceptionView(x))
		}
		return nil
	})
	if err != nil {
		return Physical{}, err
	}
	out.Names, err = s.staffNames(ctx, out)
	return out, err
}

// staffNames maps the operators a state mentions ("staff:<id>") to the members' names.
func (s *Service) staffNames(ctx context.Context, p Physical) (map[string]string, error) {
	ids := map[string]bool{}
	add := func(op *string) {
		if op != nil && strings.HasPrefix(*op, "staff:") {
			ids[strings.TrimPrefix(*op, "staff:")] = true
		}
	}
	for _, so := range p.Draw.Signoffs {
		add(&so.Official)
	}
	for _, b := range p.Batches {
		for _, op := range []*string{&b.GeneratedBy, b.PrintedBy, b.CountedBy, b.ApprovedBy, b.RevokeRequestedBy, b.RevokedBy, b.DestructionBy, b.DestructionWitness} {
			add(op)
		}
	}
	if p.Session != nil {
		add(&p.Session.PreparedBy)
		add(p.Session.WitnessedBy)
		for _, e := range p.Session.Events {
			add(&e.Actor)
		}
	}
	for _, x := range p.Selections {
		add(&x.RecordedBy)
		add(x.ConfirmedBy)
		add(x.RejectedBy)
	}
	for _, x := range p.Exceptions {
		add(&x.ReportedBy)
		add(x.ResolvedBy)
	}
	if p.Manifest != nil {
		for _, c := range p.Manifest.Checks {
			add(&c.CheckedBy)
		}
	}
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	rows, err := s.pool.Query(ctx, "SELECT id::text, coalesce(nullif(name, ''), email) FROM staff.members WHERE id::text = ANY($1)", list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out["staff:"+id] = name
	}
	return out, rows.Err()
}

// Display is what the public screen in the room shows: confirmed results only, no players, no controls.
type Display struct {
	Reference     string            `json:"reference"`
	DrawType      string            `json:"draw_type"`
	PeriodStart   string            `json:"period_start"`
	PeriodEnd     string            `json:"period_end"`
	Status        string            `json:"status"`
	SessionStatus string            `json:"session_status,omitempty"`
	Sandbox       bool              `json:"sandbox"`
	Entries       int               `json:"entries"`
	PrizeFundKES  int64             `json:"prize_fund_kes"`
	CurrentRank   int               `json:"current_rank,omitempty"`
	Confirming    bool              `json:"confirming"` // a slip was drawn and awaits its second official
	Positions     []DisplayPosition `json:"positions"`
}

// DisplayPosition is one prize on the public screen: its entry number only once confirmed.
type DisplayPosition struct {
	Rank      int    `json:"rank"`
	AmountKES int64  `json:"amount_kes"`
	Confirmed bool   `json:"confirmed"`
	EntryRef  string `json:"entry_ref,omitempty"`
}

// DisplayOf reads the public screen of a physical draw.
func (s *Service) DisplayOf(ctx context.Context, drawID string) (Display, error) {
	p, err := s.PhysicalState(ctx, drawID)
	if err != nil {
		return Display{}, err
	}
	out := Display{Reference: p.Draw.Reference, DrawType: p.Draw.Type, PeriodStart: p.Draw.PeriodStart, PeriodEnd: p.Draw.PeriodEnd,
		Status: p.Draw.Status, Entries: p.Draw.Entries, PrizeFundKES: derefInt(p.Draw.PrizeFundKES), CurrentRank: p.CurrentRank,
		Positions: []DisplayPosition{}}
	if p.Session != nil {
		out.SessionStatus = p.Session.Status
	}
	for _, b := range p.Batches {
		out.Sandbox = out.Sandbox || b.Sandbox
	}
	for _, x := range p.Selections {
		out.Confirming = out.Confirming || x.Status == "pending"
	}
	for _, pos := range p.Positions {
		dp := DisplayPosition{Rank: pos.Rank, AmountKES: pos.AmountKES, Confirmed: pos.Status == "confirmed"}
		if dp.Confirmed {
			dp.EntryRef = pos.EntryRef
		}
		out.Positions = append(out.Positions, dp)
	}
	return out, nil
}

// RegisterEntry is one line of a physical draw's entry register.
type RegisterEntry struct {
	EntryNo      int       `json:"entry_no"`
	EntryRef     string    `json:"entry_ref"`
	TicketNumber string    `json:"ticket_number"`
	Player       string    `json:"player"` // masked phone number
	PaidAt       time.Time `json:"paid_at"`
	Status       string    `json:"status"` // eligible (frozen), entered, or refunded (open draw)
}

// RegisterPage is one page of the register; NextAfter continues it.
type RegisterPage struct {
	Entries   []RegisterEntry `json:"entries"`
	NextAfter int             `json:"next_after,omitempty"`
	Frozen    bool            `json:"frozen"`
}

// RegisterQuery filters the register: by entry number, ticket number or (open draws) status.
type RegisterQuery struct {
	EntryNo      string
	TicketNumber string
	Status       string
	After        int
	Limit        int
}

// MaskMSISDN shows a phone number's country code and last three digits only.
func MaskMSISDN(m string) string {
	if len(m) < 7 {
		return strings.Repeat("•", len(m))
	}
	return m[:3] + strings.Repeat("•", len(m)-6) + m[len(m)-3:]
}

// Register reads a physical draw's entry register: before its freeze, the period's tickets and the numbers they were
// given; after, the manifest's entries. Players are shown masked.
func (s *Service) Register(ctx context.Context, drawID string, rq RegisterQuery) (RegisterPage, error) {
	if rq.Limit < 1 || rq.Limit > 500 {
		rq.Limit = 100
	}
	var entryNo pgtype.Int4
	if e := strings.TrimSpace(rq.EntryNo); e != "" {
		n, err := strconv.Atoi(e)
		if err != nil || n < 1 || n > MaxEntryNo {
			return RegisterPage{}, ErrEntryNumber
		}
		entryNo = pgtype.Int4{Int32: int32(n), Valid: true} //nolint:gosec // bounded
	}
	var ticket, status *string
	if t := strings.ToUpper(strings.TrimSpace(rq.TicketNumber)); t != "" {
		ticket = &t
	}
	if st := strings.TrimSpace(rq.Status); st != "" {
		if st != "paid" && st != "refunded" {
			return RegisterPage{}, ErrInput
		}
		status = &st
	}
	q := store.New(s.pool)
	d, err := q.GetDraw(ctx, drawID)
	if errors.Is(err, pgx.ErrNoRows) || isBadUUID(err) {
		return RegisterPage{}, ErrNotFound
	} else if err != nil {
		return RegisterPage{}, err
	}
	if d.SelectionMethod != MethodPhysical {
		return RegisterPage{}, ErrMethod
	}
	out := RegisterPage{Entries: []RegisterEntry{}, Frozen: d.Status != "open"}
	// the cursor and page size come from a query string: each is narrowed only inside its range check
	cursor, limit := int32(0), int32(101)
	if rq.After > 0 && rq.After <= MaxEntryNo {
		cursor = int32(rq.After)
	}
	if rq.Limit >= 1 && rq.Limit <= 500 {
		limit = int32(rq.Limit) + 1
	}
	if d.Status == "open" {
		rows, err := q.RegisterOpen(ctx, store.RegisterOpenParams{DrawType: d.DrawType, PeriodStart: d.PeriodStart, EntryNo: entryNo,
			TicketNumber: ticket, Status: status, After: cursor, MaxRows: limit})
		if err != nil {
			return RegisterPage{}, err
		}
		for _, r := range rows {
			w, _ := EntryWidth(int(r.EntryNo))
			st := "entered"
			if r.Status != "paid" {
				st = r.Status
			}
			out.Entries = append(out.Entries, RegisterEntry{EntryNo: int(r.EntryNo), EntryRef: FormatEntryNo(int(r.EntryNo), w), TicketNumber: r.TicketNumber,
				Player: MaskMSISDN(r.Msisdn), PaidAt: r.CreatedAt, Status: st})
		}
	} else {
		width := MinEntryWidth
		if m, err := q.ManifestOf(ctx, d.ID); err == nil {
			width = int(m.NumberWidth)
		}
		rows, err := q.RegisterFrozen(ctx, store.RegisterFrozenParams{DrawID: d.ID, EntryNo: entryNo, TicketNumber: ticket, After: cursor, MaxRows: limit})
		if err != nil {
			return RegisterPage{}, err
		}
		for _, r := range rows {
			out.Entries = append(out.Entries, RegisterEntry{EntryNo: int(r.EntryNo), EntryRef: FormatEntryNo(int(r.EntryNo), width), TicketNumber: r.TicketNumber,
				Player: MaskMSISDN(r.Msisdn), PaidAt: r.CreatedAt, Status: "eligible"})
		}
	}
	if len(out.Entries) > rq.Limit {
		out.Entries = out.Entries[:rq.Limit]
		out.NextAfter = out.Entries[len(out.Entries)-1].EntryNo
	}
	return out, nil
}

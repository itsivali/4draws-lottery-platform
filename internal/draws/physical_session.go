package draws

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

func isBadUUID(err error) bool {
	return err != nil && strings.Contains(err.Error(), "22P02")
}

// Session is the physical draw session: the room, the drum, the batch in it, and the ceremony's state.
type Session struct {
	ID          string         `json:"id"`
	DrawID      string         `json:"draw_id"`
	BatchID     string         `json:"batch_id"`
	Location    string         `json:"location"`
	DrumRef     string         `json:"drum_ref"`
	SlipsInDrum int            `json:"slips_in_drum"`
	PrepNote    *string        `json:"prep_note,omitempty"`
	PreparedBy  string         `json:"prepared_by"`
	PreparedAt  time.Time      `json:"prepared_at"`
	WitnessedBy *string        `json:"witnessed_by,omitempty"`
	WitnessedAt *time.Time     `json:"witnessed_at,omitempty"`
	Status      string         `json:"status"`
	StartedAt   *time.Time     `json:"started_at,omitempty"`
	CompletedAt *time.Time     `json:"completed_at,omitempty"`
	Events      []SessionEvent `json:"events"`
}

// SessionEvent is one step of the session (prepared, witnessed, started, paused, resumed, held, released, completed,
// cancelled).
type SessionEvent struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	Reason *string   `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

func sessionView(ctx context.Context, q *store.Queries, r store.DrawsPhysicalSession) (Session, error) {
	out := Session{ID: r.ID, DrawID: r.DrawID, BatchID: r.BatchID, Location: r.Location, DrumRef: r.DrumRef, SlipsInDrum: int(r.SlipsInDrum),
		PrepNote: r.PrepNote, PreparedBy: r.PreparedBy, PreparedAt: r.PreparedAt, WitnessedBy: r.WitnessedBy, WitnessedAt: r.WitnessedAt,
		Status: r.Status, StartedAt: r.StartedAt, CompletedAt: r.CompletedAt, Events: []SessionEvent{}}
	evs, err := q.SessionEvents(ctx, r.ID)
	if err != nil {
		return out, err
	}
	for _, e := range evs {
		out.Events = append(out.Events, SessionEvent{Action: e.Action, Actor: e.Actor, Reason: e.Reason, At: e.At})
	}
	return out, nil
}

// PrepareInput is the preparation of the drum, as declared by the official who did it.
type PrepareInput struct {
	Location    string `json:"location"`
	DrumRef     string `json:"drum_ref"`
	SlipsInDrum int    `json:"slips_in_drum"`
	Note        string `json:"note"`
}

// Prepare records that the active batch's slips, counted, folded and mixed, are in the drum: where, which drum and how
// many. The count must be the batch's. A second official witnesses it before the draw can be authorised. These are
// declarations of what people did; the platform cannot see the room.
func (s *Service) Prepare(ctx context.Context, drawID string, in PrepareInput, operator string) (Session, error) {
	loc, ok1 := trimmed(in.Location, 200)
	drum, ok2 := trimmed(in.DrumRef, 100)
	if !ok1 || !ok2 || in.SlipsInDrum < 1 {
		return Session{}, ErrInput
	}
	var note *string
	if n, ok := trimmed(in.Note, 1000); ok {
		note = &n
	}
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, d store.DrawsDraw, _ *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if d.Status != "frozen" {
			return "", "", ErrState
		}
		b, err := q.ActiveBatch(ctx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", ErrNotReady
		} else if err != nil {
			return "", "", err
		}
		if in.SlipsInDrum != int(b.SlipCount) {
			return "", "", ErrSlipCount
		}
		if _, err := q.SessionOf(ctx, d.ID); err == nil {
			return "", "", ErrSession
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", "", err
		}
		r, err := q.InsertSession(ctx, store.InsertSessionParams{DrawID: d.ID, BatchID: b.ID, Location: loc, DrumRef: drum,
			SlipsInDrum: int32(in.SlipsInDrum), PrepNote: note, PreparedBy: operator, At: now}) //nolint:gosec // equals a slip count
		if err != nil {
			return "", "", err
		}
		return r.ID, "prepared", nil
	}, map[string]any{"location": loc, "drum_ref": drum, "slips_in_drum": in.SlipsInDrum})
}

// WitnessPreparation confirms the drum's preparation as a second official.
func (s *Service) WitnessPreparation(ctx context.Context, drawID, operator string) (Session, error) {
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, d store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if sess == nil || sess.Status != "preparing" || d.Status != "frozen" {
			return "", "", ErrSession
		}
		if sess.PreparedBy == operator {
			return "", "", ErrSameOfficial
		}
		return sess.ID, "witnessed", q.SetSessionWitnessed(ctx, store.SetSessionWitnessedParams{By: &operator, At: &now, ID: sess.ID})
	}, map[string]any{})
}

// sessionTx locks the physical draw and its session, runs f, and records the session event and the audit entry. f
// returns the session id and the event's action.
func (s *Service) sessionTx(ctx context.Context, drawID, operator string, f func(q *store.Queries, d store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error), details map[string]any, reason ...string) (Session, error) {
	if err := needOperator(operator); err != nil {
		return Session{}, err
	}
	var out Session
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		var sess *store.DrawsPhysicalSession
		if r, err := q.LockSessionOf(ctx, d.ID); err == nil {
			sess = &r
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		id, action, err := f(q, d, sess, now)
		if err != nil {
			return err
		}
		var why *string
		if len(reason) > 0 && reason[0] != "" {
			why = &reason[0]
			details["reason"] = reason[0]
		}
		if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: id, Action: action, Actor: operator, Reason: why, At: now}); err != nil {
			return err
		}
		details["session_id"] = id
		if err := record(ctx, tx, operator, "draws.session_"+action, "draw", d.ID, details); err != nil {
			return err
		}
		r, err := q.SessionByID(ctx, id)
		if err != nil {
			return err
		}
		out, err = sessionView(ctx, q, r)
		return err
	})
	if isRestricted(err) {
		return Session{}, ErrSession
	}
	return out, err
}

// CheckItem is one condition the draw must meet before two officials may authorise it.
type CheckItem struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Done   bool   `json:"done"`
	Detail string `json:"detail,omitempty"`
}

// checklist lists what authorising a physical draw needs, and what is done.
func checklist(ctx context.Context, q *store.Queries, d store.DrawsDraw) ([]CheckItem, error) {
	items := []CheckItem{}
	add := func(key, label string, done bool, detail string) {
		items = append(items, CheckItem{Key: key, Label: label, Done: done, Detail: detail})
	}
	m, err := manifestView(ctx, q, d)
	if err != nil {
		return nil, err
	}
	add("manifest_frozen", "Entries frozen into the official manifest", m != nil, "")
	verified := m != nil && m.Verified
	detail := ""
	if m != nil && len(m.Checks) > 0 && !m.Verified {
		detail = "a recomputation did not match: investigate before going on"
	}
	add("manifest_verified", "Manifest recomputed and verified by an official", verified, detail)
	batches, err := q.PrintBatches(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	var active *store.DrawsPrintBatch
	for i := range batches {
		if batches[i].Status == "active" {
			active = &batches[i]
		}
	}
	add("batch_generated", "Slip PDF generated from the manifest", len(batches) > 0, "")
	reconciled := active != nil
	for _, b := range batches {
		reconciled = reconciled || b.Status == "reconciled"
	}
	add("batch_reconciled", "Printed slips counted and reconciled", reconciled, "")
	add("batch_approved", "Print batch approved by a second official", active != nil, "")
	unsettled, err := q.PeriodBatchesUnsettled(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	add("no_conflicting_batches", "No other batch in use and every revoked batch destroyed", unsettled == 0,
		map[bool]string{true: "", false: strconv.Itoa(int(unsettled)) + " other batch(es) of this period not yet destroyed"}[unsettled == 0])
	sess, err := q.SessionOf(ctx, d.ID)
	has := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	add("drum_prepared", "Slips placed in the drum and the preparation recorded", has, "")
	add("preparation_witnessed", "Preparation witnessed by a second official", has && sess.WitnessedAt != nil, "")
	n, err := q.SignoffCount(ctx, store.SignoffCountParams{DrawID: d.ID, Step: "sign"})
	if err != nil {
		return nil, err
	}
	add("first_authorisation", "First official's authorisation", n >= 1, "")
	add("second_authorisation", "Second official's authorisation", n >= Officials, "")
	return items, nil
}

// Authorise records one official's authorisation of a prepared physical draw. It commits to the manifest, the active
// batch and its PDF hash, and the session. The second different official makes the draw signed: it may then go live.
func (s *Service) Authorise(ctx context.Context, drawID, operator string) (Draw, error) {
	if err := needOperator(operator); err != nil {
		return Draw{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "frozen" {
			return ErrState
		}
		items, err := checklist(ctx, q, d)
		if err != nil {
			return err
		}
		for _, it := range items {
			if !it.Done && it.Key != "first_authorisation" && it.Key != "second_authorisation" {
				return fmt.Errorf("%w (%s)", ErrNotReady, it.Label)
			}
		}
		b, err := q.ActiveBatch(ctx, d.ID)
		if err != nil {
			return err
		}
		sess, err := q.SessionOf(ctx, d.ID)
		if err != nil {
			return err
		}
		if sess.Status != "ready" || sess.BatchID != b.ID {
			return ErrNotReady
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := signoff(ctx, q, "sign", operator, d, now, b.ID, b.PdfSha256, sess.ID)
		if err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.physical_authorised", "draw", d.ID, map[string]any{"batch": b.Reference,
			"pdf_sha256": b.PdfSha256, "manifest_hash": deref(d.EntryListHash), "session_id": sess.ID, "authorisations": n}); err != nil {
			return err
		}
		if n < Officials {
			return nil
		}
		return q.SetStatus(ctx, store.SetStatusParams{Status: "signed", At: now, ID: d.ID})
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// Start puts an authorised draw's session live: slips may now be drawn and recorded.
func (s *Service) Start(ctx context.Context, drawID, operator string) (Session, error) {
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, d store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if d.Status != "signed" || sess == nil || sess.Status != "ready" {
			return "", "", ErrSession
		}
		return sess.ID, "started", q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "live", At: now, ID: sess.ID})
	}, map[string]any{})
}

// Pause pauses a live session (a reason is required). Nothing is recorded or confirmed while paused.
func (s *Service) Pause(ctx context.Context, drawID, reason, operator string) (Session, error) {
	reason, ok := trimmed(reason, 1000)
	if !ok {
		return Session{}, ErrReason
	}
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, _ store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if sess == nil || sess.Status != "live" {
			return "", "", ErrSession
		}
		return sess.ID, "paused", q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "paused", At: now, ID: sess.ID})
	}, map[string]any{}, reason)
}

// Resume puts a paused session live again.
func (s *Service) Resume(ctx context.Context, drawID, operator string) (Session, error) {
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, d store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if sess == nil || sess.Status != "paused" || d.Status != "signed" {
			return "", "", ErrSession
		}
		return sess.ID, "resumed", q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "live", At: now, ID: sess.ID})
	}, map[string]any{})
}

// Release lifts a hold once every exception is resolved (the session becomes paused; Resume then goes on).
func (s *Service) Release(ctx context.Context, drawID, reason, operator string) (Session, error) {
	reason, ok := trimmed(reason, 1000)
	if !ok {
		return Session{}, ErrReason
	}
	return s.sessionTx(ctx, drawID, operator, func(q *store.Queries, _ store.DrawsDraw, sess *store.DrawsPhysicalSession, now time.Time) (string, string, error) {
		if sess == nil || sess.Status != "on_hold" {
			return "", "", ErrSession
		}
		if n, err := q.OpenExceptionCount(ctx, sess.ID); err != nil {
			return "", "", err
		} else if n > 0 {
			return "", "", ErrOpenException
		}
		return sess.ID, "released", q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "paused", At: now, ID: sess.ID})
	}, map[string]any{}, reason)
}

// ---------------------------------------------------------------------------------------------------------------
// Selections

// Selection is one slip drawn.
type Selection struct {
	ID           string     `json:"id"`
	Seq          int        `json:"seq"`
	EntryNo      int        `json:"entry_no"`
	EntryRef     string     `json:"entry_ref"` // zero-padded, as on the slip
	Outcome      string     `json:"outcome"`   // winner, or set_aside (the player already holds a prize in this draw)
	Rank         *int       `json:"rank,omitempty"`
	AmountKES    *int64     `json:"amount_kes,omitempty"`
	Status       string     `json:"status"` // pending, confirmed, rejected
	RecordedBy   string     `json:"recorded_by"`
	RecordedAt   time.Time  `json:"recorded_at"`
	ConfirmedBy  *string    `json:"confirmed_by,omitempty"`
	ConfirmedAt  *time.Time `json:"confirmed_at,omitempty"`
	RejectedBy   *string    `json:"rejected_by,omitempty"`
	RejectedAt   *time.Time `json:"rejected_at,omitempty"`
	RejectReason *string    `json:"reject_reason,omitempty"`
	// for staff, once confirmed
	TicketNumber string `json:"ticket_number,omitempty"`
	UserID       string `json:"user_id,omitempty"`
	Replayed     bool   `json:"replayed,omitempty"` // the request key was seen before: this is the original result
}

func selectionView(r store.DrawsPhysicalSelection, width int) Selection {
	return Selection{ID: r.ID, Seq: int(r.Seq), EntryNo: int(r.EntryNo), EntryRef: FormatEntryNo(int(r.EntryNo), width), Outcome: r.Outcome,
		Rank: i4(r.PrizeRank), AmountKES: r.AmountKes, Status: r.Status, RecordedBy: r.RecordedBy, RecordedAt: r.RecordedAt,
		ConfirmedBy: r.ConfirmedBy, ConfirmedAt: r.ConfirmedAt, RejectedBy: r.RejectedBy, RejectedAt: r.RejectedAt, RejectReason: r.RejectReason}
}

// ranksOf are a frozen draw's prize positions, from its fixed prize fund and pool rule.
func ranksOf(ctx context.Context, q *store.Queries, d store.DrawsDraw) ([]Rank, error) {
	if d.PoolRuleID == nil {
		return nil, ErrNoPoolRule
	}
	rule, err := q.PoolRuleByID(ctx, *d.PoolRuleID)
	if err != nil {
		return nil, err
	}
	return Ranks(derefInt(d.PrizeFundKes), ints(rule.Weights))
}

func widthOf(ctx context.Context, q *store.Queries, drawID string) (int, error) {
	m, err := q.ManifestOf(ctx, drawID)
	if err != nil {
		return 0, err
	}
	return int(m.NumberWidth), nil
}

// Record records the number the presenter announced from the slip just drawn. The backend checks it against the
// frozen manifest: an entry of this draw, not drawn before. Its slip wins the next open prize; if its player already
// holds a prize in this draw, it is set aside (one prize per player per draw) and the presenter draws again. Either way
// a different official must confirm it. key makes a retry return the original result. A number that is not an entry
// of this draw is refused (and the refusal audited) without saying whose any entry is.
func (s *Service) Record(ctx context.Context, drawID, announced, key, operator string) (Selection, error) {
	if err := needOperator(operator); err != nil {
		return Selection{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 200 {
		return Selection{}, ErrInput
	}
	var out Selection
	var refusal string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		width, err := widthOf(ctx, q, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrState
		} else if err != nil {
			return err
		}
		n, err := ParseEntryNo(announced, width)
		if prev, perr := q.SelectionByKey(ctx, store.SelectionByKeyParams{DrawID: d.ID, IdempotencyKey: key}); perr == nil {
			if err != nil || int(prev.EntryNo) != n || prev.RecordedBy != operator {
				return ErrKeyReused
			}
			out = selectionView(prev, width)
			out.Replayed = true
			return nil
		} else if !errors.Is(perr, pgx.ErrNoRows) {
			return perr
		}
		if err != nil {
			refusal = "malformed"
			return err
		}
		if d.Status != "signed" {
			return ErrState
		}
		sess, err := q.LockSessionOf(ctx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSession
		} else if err != nil {
			return err
		}
		if sess.Status != "live" {
			return ErrSession
		}
		all, err := q.Selections(ctx, d.ID)
		if err != nil {
			return err
		}
		held := map[int32]bool{}
		for _, x := range all {
			if x.Status == "pending" {
				return ErrPendingSelection
			}
			if x.Status != "rejected" && x.PrizeRank.Valid {
				held[x.PrizeRank.Int32] = true
			}
		}
		e, err := q.EntryByNo(ctx, store.EntryByNoParams{DrawID: d.ID, EntryNo: int32(n)}) //nolint:gosec // bounded by MaxEntryNo
		if errors.Is(err, pgx.ErrNoRows) {
			refusal = "no such entry"
			return ErrNoSuchEntry
		} else if err != nil {
			return err
		}
		if drawn, err := q.EntrySelected(ctx, store.EntrySelectedParams{DrawID: d.ID, EntryID: e.ID}); err != nil {
			return err
		} else if drawn {
			refusal = "already drawn"
			return ErrAlreadyDrawn
		}
		ranks, err := ranksOf(ctx, q, d)
		if err != nil {
			return err
		}
		var next *Rank
		for i := range ranks {
			if !held[int32(ranks[i].Rank)] { //nolint:gosec // small
				next = &ranks[i]
				break
			}
		}
		if next == nil {
			return ErrAllDrawn
		}
		won, err := q.PlayerHasWon(ctx, store.PlayerHasWonParams{DrawID: d.ID, UserID: e.UserID})
		if err != nil {
			return err
		}
		p := store.InsertSelectionParams{DrawID: d.ID, SessionID: sess.ID, EntryID: e.ID, EntryNo: e.EntryNo, Outcome: "winner",
			PrizeRank: pgtype.Int4{Int32: int32(next.Rank), Valid: true}, AmountKes: &next.AmountKES, RecordedBy: operator, IdempotencyKey: key} //nolint:gosec // small
		if won {
			p.Outcome, p.PrizeRank, p.AmountKes = "set_aside", pgtype.Int4{}, nil
		}
		if p.Seq, err = q.NextSelectionSeq(ctx, d.ID); err != nil {
			return err
		}
		if p.RecordedAt, err = s.clk.Now(ctx, tx); err != nil {
			return err
		}
		r, err := q.InsertSelection(ctx, p)
		if isUnique(err) {
			return ErrAlreadyDrawn
		} else if err != nil {
			return err
		}
		out = selectionView(r, width)
		return record(ctx, tx, operator, "draws.selection_recorded", "draw", d.ID, map[string]any{"selection_id": r.ID, "seq": r.Seq,
			"entry_no": out.EntryRef, "outcome": r.Outcome, "rank": out.Rank})
	})
	if refusal != "" {
		s.refused(ctx, operator, "draws.selection_refused", "draw", drawID, map[string]any{"announced": strings.TrimSpace(announced), "reason": refusal})
	}
	if refusal == "already drawn" {
		// a slip whose number was drawn before: a second slip with that number is in the drum, or the first was put back.
		// Either way the draw cannot go on as if nothing happened: an exception holds it until a different official
		// resolves it (ADR 0060, release acceptance AT-22).
		if _, xerr := s.RaiseException(ctx, drawID, ExceptionInput{Kind: "already_selected", AnnouncedNo: strings.TrimSpace(announced),
			Description: "Announced " + strings.TrimSpace(announced) + ", an entry already drawn in this draw: a duplicate slip or a slip put back. " +
				"Raised automatically when the number was recorded; the draw is held until a different official resolves it.",
			Witnesses: "the officials in the draw room", Evidence: "draw room recording"}, operator); xerr != nil {
			slog.ErrorContext(ctx, "could not hold a draw after a duplicate selection", "draw", drawID, "err", xerr)
		} else {
			err = fmt.Errorf("%w: the draw is held until a different official resolves the exception", ErrAlreadyDrawn)
		}
	}
	return out, err
}

// selectionTx locks the selection's draw, then the selection, and runs f.
func (s *Service) selectionTx(ctx context.Context, selectionID, operator string, f func(tx pgx.Tx, q *store.Queries, d store.DrawsDraw, r store.DrawsPhysicalSelection, now time.Time) error) (Selection, error) {
	if err := needOperator(operator); err != nil {
		return Selection{}, err
	}
	var out Selection
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var drawID string
		if err := tx.QueryRow(ctx, "SELECT draw_id::text FROM draws.physical_selections WHERE id = $1", selectionID).Scan(&drawID); errors.Is(err, pgx.ErrNoRows) || isBadUUID(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		r, err := q.LockSelection(ctx, selectionID)
		if err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := f(tx, q, d, r, now); err != nil {
			return err
		}
		width, err := widthOf(ctx, q, d.ID)
		if err != nil {
			return err
		}
		if r, err = q.LockSelection(ctx, selectionID); err != nil {
			return err
		}
		out = selectionView(r, width)
		return nil
	})
	if isRestricted(err) {
		return Selection{}, ErrSession
	}
	return out, err
}

// Confirm confirms a pending selection as the second official: they enter the number from the slip themselves, and it
// must match. Only while the session is live.
func (s *Service) Confirm(ctx context.Context, selectionID, announced, operator string) (Selection, error) {
	mismatch := false
	out, err := s.selectionTx(ctx, selectionID, operator, func(tx pgx.Tx, q *store.Queries, d store.DrawsDraw, r store.DrawsPhysicalSelection, now time.Time) error {
		if r.Status != "pending" {
			return ErrState
		}
		if r.RecordedBy == operator {
			return ErrSameOfficial
		}
		width, err := widthOf(ctx, q, d.ID)
		if err != nil {
			return err
		}
		if n, err := ParseEntryNo(announced, width); err != nil || n != int(r.EntryNo) {
			mismatch = true
			return ErrMismatch
		}
		if d.Status != "signed" {
			return ErrState
		}
		sess, err := q.SessionByID(ctx, r.SessionID)
		if err != nil {
			return err
		}
		if sess.Status != "live" {
			return ErrSession
		}
		if err := q.ConfirmSelection(ctx, store.ConfirmSelectionParams{By: &operator, At: &now, ID: r.ID}); err != nil {
			return err
		}
		return record(ctx, tx, operator, "draws.selection_confirmed", "draw", d.ID, map[string]any{"selection_id": r.ID, "seq": r.Seq,
			"entry_no": FormatEntryNo(int(r.EntryNo), width), "outcome": r.Outcome, "rank": i4(r.PrizeRank)})
	})
	if mismatch {
		s.refused(ctx, operator, "draws.selection_mismatch", "physical_selection", selectionID, map[string]any{"entered": strings.TrimSpace(announced)})
	}
	return out, err
}

// Reject rejects a pending selection with a reason (a mistyped number, typically): a different official from the
// one who recorded it. The selection stays on record as rejected; the slip's number can then be recorded again.
func (s *Service) Reject(ctx context.Context, selectionID, reason, operator string) (Selection, error) {
	reason, ok := trimmed(reason, 1000)
	if !ok {
		return Selection{}, ErrReason
	}
	return s.selectionTx(ctx, selectionID, operator, func(tx pgx.Tx, q *store.Queries, d store.DrawsDraw, r store.DrawsPhysicalSelection, now time.Time) error {
		if r.Status != "pending" {
			return ErrState
		}
		if r.RecordedBy == operator {
			return ErrSameOfficial
		}
		if err := q.RejectSelection(ctx, store.RejectSelectionParams{By: &operator, At: &now, Reason: &reason, ID: r.ID}); err != nil {
			return err
		}
		return record(ctx, tx, operator, "draws.selection_rejected", "draw", d.ID, map[string]any{"selection_id": r.ID, "seq": r.Seq, "reason": reason})
	})
}

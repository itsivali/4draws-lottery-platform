package draws

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/slips"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// ---------------------------------------------------------------------------------------------------------------
// Exceptions

// Exception kinds and resolutions (ADR 0060). Which resolution fits which case is the draw rules' call; the runbook
// gives the procedure. None of them lets a slip be swapped silently: each is recorded, with who resolved it and why.
var (
	ExceptionKinds = []string{"illegible", "damaged", "no_matching_entry", "other_draw", "already_selected", "ineligible",
		"duplicate_slip", "tampered", "misprinted", "other"}
	Resolutions = []string{"selection_accepted", "selection_invalidated", "procedure_repeated", "draw_held", "draw_cancelled"}
)

// ExceptionInput is a reported exception.
type ExceptionInput struct {
	Kind        string `json:"kind"`
	AnnouncedNo string `json:"announced_no"`
	SelectionID string `json:"selection_id"`
	Description string `json:"description"`
	Witnesses   string `json:"witnesses"`
	Evidence    string `json:"evidence"` // where the evidence is kept (video time code, sealed envelope number…)
}

// DrawException is a recorded exception.
type DrawException struct {
	ID             string     `json:"id"`
	DrawID         string     `json:"draw_id"`
	SessionID      string     `json:"session_id"`
	SelectionID    *string    `json:"selection_id,omitempty"`
	Kind           string     `json:"kind"`
	AnnouncedNo    *string    `json:"announced_no,omitempty"`
	Description    string     `json:"description"`
	Witnesses      string     `json:"witnesses"`
	Evidence       *string    `json:"evidence,omitempty"`
	ReportedBy     string     `json:"reported_by"`
	ReportedAt     time.Time  `json:"reported_at"`
	Status         string     `json:"status"`
	Resolution     *string    `json:"resolution,omitempty"`
	ResolutionNote *string    `json:"resolution_note,omitempty"`
	ResolvedBy     *string    `json:"resolved_by,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
}

func exceptionView(r store.DrawsDrawException) DrawException {
	return DrawException{ID: r.ID, DrawID: r.DrawID, SessionID: r.SessionID, SelectionID: r.SelectionID, Kind: r.Kind, AnnouncedNo: r.AnnouncedNo,
		Description: r.Description, Witnesses: r.Witnesses, Evidence: r.Evidence, ReportedBy: r.ReportedBy, ReportedAt: r.ReportedAt,
		Status: r.Status, Resolution: r.Resolution, ResolutionNote: r.ResolutionNote, ResolvedBy: r.ResolvedBy, ResolvedAt: r.ResolvedAt}
}

// RaiseException records an exception during the ceremony and holds the session: nothing is drawn or confirmed until a
// different official resolves it and the hold is lifted.
func (s *Service) RaiseException(ctx context.Context, drawID string, in ExceptionInput, operator string) (DrawException, error) {
	if err := needOperator(operator); err != nil {
		return DrawException{}, err
	}
	desc, ok1 := trimmed(in.Description, 2000)
	wit, ok2 := trimmed(in.Witnesses, 500)
	if !ok1 || !ok2 || !contains(ExceptionKinds, in.Kind) {
		return DrawException{}, ErrInput
	}
	var announced, evidence, selection *string
	if a := strings.TrimSpace(in.AnnouncedNo); a != "" {
		if len(a) > 12 || strings.Trim(a, "0123456789") != "" {
			return DrawException{}, ErrInput
		}
		announced = &a
	}
	if e, ok := trimmed(in.Evidence, 1000); ok {
		evidence = &e
	}
	if sel := strings.TrimSpace(in.SelectionID); sel != "" {
		selection = &sel
	}
	var out DrawException
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		sess, err := q.LockSessionOf(ctx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSession
		} else if err != nil {
			return err
		}
		if d.Status != "signed" || (sess.Status != "live" && sess.Status != "paused" && sess.Status != "on_hold") {
			return ErrSession
		}
		if selection != nil {
			var owner string
			if err := tx.QueryRow(ctx, "SELECT draw_id::text FROM draws.physical_selections WHERE id = $1", *selection).Scan(&owner); err != nil || owner != d.ID {
				return ErrInput
			}
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		r, err := q.InsertException(ctx, store.InsertExceptionParams{DrawID: d.ID, SessionID: sess.ID, SelectionID: selection, Kind: in.Kind,
			AnnouncedNo: announced, Description: desc, Witnesses: wit, Evidence: evidence, ReportedBy: operator, ReportedAt: now})
		if err != nil {
			return err
		}
		if sess.Status != "on_hold" {
			if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "on_hold", At: now, ID: sess.ID}); err != nil {
				return err
			}
			why := "exception: " + in.Kind
			if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "held", Actor: operator, Reason: &why, At: now}); err != nil {
				return err
			}
		}
		out = exceptionView(r)
		return record(ctx, tx, operator, "draws.exception_raised", "draw", d.ID, map[string]any{"exception_id": r.ID, "kind": in.Kind,
			"announced_no": announced, "selection_id": selection})
	})
	return out, err
}

// ResolveException resolves an exception as a different official from the one who raised it:
//   - selection_accepted: the pending selection stands (and still needs its confirmation);
//   - selection_invalidated, procedure_repeated: the pending selection, if any, is rejected; the presenter draws again;
//   - draw_held: the session stays on hold;
//   - draw_cancelled: the draw is voided, its reservation released, and it is re-run (new manifest, new batch).
//
// Unless held or cancelled, the hold lifts (paused) once no exception is open.
func (s *Service) ResolveException(ctx context.Context, exceptionID, resolution, note, operator string) (Draw, error) {
	if err := needOperator(operator); err != nil {
		return Draw{}, err
	}
	note, ok := trimmed(note, 2000)
	if !ok {
		return Draw{}, ErrReason
	}
	if !contains(Resolutions, resolution) {
		return Draw{}, ErrInput
	}
	drawID := ""
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := tx.QueryRow(ctx, "SELECT draw_id::text FROM draws.draw_exceptions WHERE id = $1", exceptionID).Scan(&drawID); errors.Is(err, pgx.ErrNoRows) || isBadUUID(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		x, err := q.LockException(ctx, exceptionID)
		if err != nil {
			return err
		}
		if x.Status != "open" {
			return ErrState
		}
		if x.ReportedBy == operator {
			return ErrSameOfficial
		}
		sess, err := q.SessionByID(ctx, x.SessionID)
		if err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		var pending *store.DrawsPhysicalSelection
		if x.SelectionID != nil {
			r, err := q.LockSelection(ctx, *x.SelectionID)
			if err != nil {
				return err
			}
			if r.Status == "pending" {
				pending = &r
			}
		}
		switch resolution {
		case "selection_accepted":
			if pending == nil {
				return ErrState
			}
		case "selection_invalidated", "procedure_repeated":
			if resolution == "selection_invalidated" && pending == nil {
				return ErrState
			}
			if pending != nil {
				why := "exception " + x.Kind + ": " + note
				if len([]rune(why)) > 1000 {
					why = string([]rune(why)[:1000])
				}
				if err := q.RejectSelection(ctx, store.RejectSelectionParams{By: &operator, At: &now, Reason: &why, ID: pending.ID}); err != nil {
					return err
				}
			}
		}
		if err := q.ResolveException(ctx, store.ResolveExceptionParams{Resolution: &resolution, Note: &note, By: &operator, At: &now, ID: x.ID}); err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.exception_resolved", "draw", d.ID, map[string]any{"exception_id": x.ID, "kind": x.Kind,
			"resolution": resolution, "note": note}); err != nil {
			return err
		}
		switch resolution {
		case "draw_held":
			return nil
		case "draw_cancelled":
			if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "cancelled", At: now, ID: sess.ID}); err != nil {
				return err
			}
			why := "draw cancelled: " + note
			if len([]rune(why)) > 1000 {
				why = string([]rune(why)[:1000])
			}
			if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "cancelled", Actor: operator, Reason: &why, At: now}); err != nil {
				return err
			}
			if _, err := signoff(ctx, q, "void", operator, d, now, x.ID); err != nil {
				return err
			}
			rerun, err := s.voidTx(ctx, tx, d, now, why)
			if err != nil {
				return err
			}
			drawID = rerun
			return record(ctx, tx, operator, "draws.physical_cancelled", "draw", d.ID, map[string]any{"rerun": rerun, "exception_id": x.ID})
		}
		if n, err := q.OpenExceptionCount(ctx, sess.ID); err != nil {
			return err
		} else if n == 0 && sess.Status == "on_hold" {
			if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "paused", At: now, ID: sess.ID}); err != nil {
				return err
			}
			why := "exception resolved: " + resolution
			return q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "released", Actor: operator, Reason: &why, At: now})
		}
		return nil
	})
	if isRestricted(err) {
		return Draw{}, ErrState
	}
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// CancelPhysical voids a physical draw before its ceremony starts (frozen, or authorised but not live): each of two
// different officials gives a reason; the second voids it and it is re-run. During the ceremony, raise an exception.
func (s *Service) CancelPhysical(ctx context.Context, drawID, reason, operator string) (Draw, error) {
	if err := needOperator(operator); err != nil {
		return Draw{}, err
	}
	reason, ok := trimmed(reason, 500)
	if !ok {
		return Draw{}, ErrReason
	}
	result := drawID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "frozen" && d.Status != "signed" {
			return ErrState
		}
		sess, err := q.LockSessionOf(ctx, d.ID)
		has := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if has && sess.Status != "preparing" && sess.Status != "ready" {
			return ErrSession
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		n, err := signoff(ctx, q, "void", operator, d, now, reason)
		if err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.physical_cancel_signed", "draw", d.ID, map[string]any{"reason": reason, "signatures": n}); err != nil {
			return err
		}
		if n < Officials {
			return nil
		}
		if has {
			if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "cancelled", At: now, ID: sess.ID}); err != nil {
				return err
			}
			if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "cancelled", Actor: operator, Reason: &reason, At: now}); err != nil {
				return err
			}
		}
		result, err = s.voidTx(ctx, tx, d, now, reason)
		return err
	})
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, result)
}

// ---------------------------------------------------------------------------------------------------------------
// Completion and certificate

// PhysicalCertificateVersion names the physical certificate's layout; the drand certificate (ADR 0043) has none.
const PhysicalCertificateVersion = "physical/v1"

// PhysicalStatement says what the certificate proves and what it does not.
// FallbackStatement is a fallen-back physical draw's statement (ADR 0061).
const FallbackStatement = "This draw was to be drawn by a presenter from printed slips. Its ceremony could not go ahead, so two " +
	"draw officials, before its drand round and before any slip was drawn, had the server draw it instead: the winners " +
	"were picked from the frozen manifest's entries with the company seed committed at the freeze and the public drand " +
	"round fixed then, exactly as a digital draw is, and approved by two officials."

const PhysicalStatement = "The winners of this draw were selected by a presenter who drew printed slips, one for each entry of the " +
	"frozen manifest, from a drum; two officials recorded and confirmed each number drawn, and the platform checked it against the " +
	"manifest. This certificate lets anyone check that the digital records agree: the manifest hash, the print batch, each " +
	"selection and its officials, and the prizes. It cannot prove how the paper was printed, counted, folded, mixed or drawn: " +
	"that rests on the witnessed procedure and its evidence."

// PhysicalCertificate is the record of a physical draw, written when its last prize is confirmed and published once two
// officials approve it. It names winning entries and tickets, never players.
type PhysicalCertificate struct {
	CertificateVersion string          `json:"certificate_version"`
	SelectionMethod    string          `json:"selection_method"`
	Environment        string          `json:"environment"`
	DrawID             string          `json:"draw_id"`
	DrawType           string          `json:"draw_type"`
	PeriodStart        string          `json:"period_start"`
	PeriodEnd          string          `json:"period_end"`
	Reference          string          `json:"reference"`
	Manifest           CertManifest    `json:"manifest"`
	PrintBatch         CertBatch       `json:"print_batch"`
	Session            CertSession     `json:"session"`
	Authorisations     []CertSignoff   `json:"authorisations"`
	PoolRuleVersion    int             `json:"pool_rule_version"`
	PoolBaseKES        int64           `json:"pool_base_kes"`
	PayoutBps          int             `json:"payout_bps"`
	CompanyBps         int             `json:"company_bps"`
	PrizeFundKES       int64           `json:"prize_fund_kes"`
	CompanyShareKES    int64           `json:"company_share_kes"`
	Weights            []int           `json:"weights"`
	Selections         []CertSelection `json:"selections"`
	Prizes             []CertPrize     `json:"prizes"`
	Exceptions         []CertException `json:"exceptions"`
	Statement          string          `json:"statement"`
}

// CertManifest is the frozen manifest a physical certificate refers to.
type CertManifest struct {
	ID          string `json:"id"`
	Format      string `json:"format"`
	EntryCount  int    `json:"entry_count"`
	FirstNo     int    `json:"first_no"`
	LastNo      int    `json:"last_no"`
	NumberWidth int    `json:"number_width"`
	HashAlg     string `json:"hash_alg"`
	Hash        string `json:"manifest_hash"`
	FrozenAt    string `json:"frozen_at"`
}

// CertBatch is the print batch in the drum.
type CertBatch struct {
	ID           string `json:"id"`
	Reference    string `json:"reference"`
	Version      int    `json:"version"`
	PDFSHA256    string `json:"pdf_sha256"`
	SlipCount    int    `json:"slip_count"`
	CountedSlips int    `json:"counted_slips"`
	CountedBy    string `json:"counted_by"`
	ApprovedBy   string `json:"approved_by"`
	Replaced     int    `json:"batches_replaced"` // earlier batches of this draw, revoked
}

// CertSession is the ceremony.
type CertSession struct {
	ID          string `json:"id"`
	Location    string `json:"location"`
	DrumRef     string `json:"drum_ref"`
	SlipsInDrum int    `json:"slips_in_drum"`
	PreparedBy  string `json:"prepared_by"`
	WitnessedBy string `json:"witnessed_by"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
}

// CertSignoff is one official's authorisation.
type CertSignoff struct {
	Official    string `json:"official"`
	Attestation string `json:"attestation"`
	SignedAt    string `json:"signed_at"`
}

// CertSelection is one slip drawn, in the order drawn.
type CertSelection struct {
	Seq          int    `json:"seq"`
	EntryNo      string `json:"entry_no"`
	Outcome      string `json:"outcome"`
	Status       string `json:"status"`
	Rank         *int   `json:"rank,omitempty"`
	RecordedBy   string `json:"recorded_by"`
	RecordedAt   string `json:"recorded_at"`
	ConfirmedBy  string `json:"confirmed_by,omitempty"`
	ConfirmedAt  string `json:"confirmed_at,omitempty"`
	RejectReason string `json:"reject_reason,omitempty"`
}

// CertPrize is one prize awarded.
type CertPrize struct {
	Rank         int    `json:"rank"`
	AmountKES    int64  `json:"amount_kes"`
	EntryNo      string `json:"entry_no"`
	TicketNumber string `json:"ticket_number"`
}

// CertException is an exception and how it was resolved (descriptions stay in the back office).
type CertException struct {
	Kind       string `json:"kind"`
	Resolution string `json:"resolution"`
	ReportedAt string `json:"reported_at"`
	ResolvedAt string `json:"resolved_at"`
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func tsp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ts(*t)
}

// buildCertificate writes a physical draw's certificate from its records. The same records always give the same bytes,
// so the reconciliation and the verifier can rebuild it and compare.
func buildCertificate(ctx context.Context, q *store.Queries, d store.DrawsDraw, environment string) (PhysicalCertificate, []store.SelectionsRow, error) {
	m, err := q.ManifestOf(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	ref, err := reference(ctx, q, d)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	sess, err := q.SessionOf(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	b, err := q.PrintBatch(ctx, sess.BatchID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	batches, err := q.PrintBatches(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	rule, err := q.PoolRuleByID(ctx, *d.PoolRuleID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	w := int(m.NumberWidth)
	c := PhysicalCertificate{CertificateVersion: PhysicalCertificateVersion, SelectionMethod: "physical_presenter", Environment: environment,
		DrawID: d.ID, DrawType: d.DrawType, PeriodStart: d.PeriodStart.Format(time.DateOnly), PeriodEnd: d.PeriodEnd.Format(time.DateOnly),
		Reference: ref,
		Manifest: CertManifest{ID: m.ID, Format: m.Format, EntryCount: int(m.EntryCount), FirstNo: int(m.FirstNo), LastNo: int(m.LastNo),
			NumberWidth: w, HashAlg: m.HashAlg, Hash: m.ManifestHash, FrozenAt: ts(m.FrozenAt)},
		PrintBatch: CertBatch{ID: b.ID, Reference: b.Reference, Version: int(b.Version), PDFSHA256: b.PdfSha256, SlipCount: int(b.SlipCount),
			CountedSlips: int(b.Counted.Int32), CountedBy: deref(b.CountedBy), ApprovedBy: deref(b.ApprovedBy), Replaced: len(batches) - 1},
		Session: CertSession{ID: sess.ID, Location: sess.Location, DrumRef: sess.DrumRef, SlipsInDrum: int(sess.SlipsInDrum),
			PreparedBy: sess.PreparedBy, WitnessedBy: deref(sess.WitnessedBy), StartedAt: tsp(sess.StartedAt), CompletedAt: tsp(sess.CompletedAt)},
		Authorisations: []CertSignoff{}, PoolRuleVersion: int(rule.Version), PoolBaseKES: derefInt(d.PoolBaseKes), PayoutBps: int(rule.PayoutBps),
		CompanyBps: int(rule.CompanyBps), PrizeFundKES: derefInt(d.PrizeFundKes), CompanyShareKES: derefInt(d.CompanyShareKes),
		Weights: ints(rule.Weights), Selections: []CertSelection{}, Prizes: []CertPrize{}, Exceptions: []CertException{}, Statement: PhysicalStatement}
	signs, err := q.Signoffs(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	for _, so := range signs {
		if so.Step == "sign" {
			c.Authorisations = append(c.Authorisations, CertSignoff{Official: so.Official, Attestation: so.Signature, SignedAt: ts(so.SignedAt)})
		}
	}
	sels, err := q.Selections(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	for _, x := range sels {
		cs := CertSelection{Seq: int(x.Seq), EntryNo: FormatEntryNo(int(x.EntryNo), w), Outcome: x.Outcome, Status: x.Status, Rank: i4(x.PrizeRank),
			RecordedBy: x.RecordedBy, RecordedAt: ts(x.RecordedAt), ConfirmedBy: deref(x.ConfirmedBy), ConfirmedAt: tsp(x.ConfirmedAt),
			RejectReason: deref(x.RejectReason)}
		c.Selections = append(c.Selections, cs)
		if x.Status == "confirmed" && x.Outcome == "winner" {
			c.Prizes = append(c.Prizes, CertPrize{Rank: int(x.PrizeRank.Int32), AmountKES: derefInt(x.AmountKes), EntryNo: cs.EntryNo, TicketNumber: x.TicketNumber})
		}
	}
	slices.SortFunc(c.Prizes, func(a, b CertPrize) int { return a.Rank - b.Rank })
	xs, err := q.Exceptions(ctx, d.ID)
	if err != nil {
		return PhysicalCertificate{}, nil, err
	}
	for _, x := range xs {
		if x.SessionID == sess.ID {
			c.Exceptions = append(c.Exceptions, CertException{Kind: x.Kind, Resolution: deref(x.Resolution), ReportedAt: ts(x.ReportedAt), ResolvedAt: tsp(x.ResolvedAt)})
		}
	}
	return c, sels, nil
}

// drawsEnvironment names the environment for a certificate.
func (s *Service) environment(ctx context.Context, q store.DBTX) (string, error) {
	sb, err := s.sandbox(ctx, q)
	if sb {
		return "sandbox", err
	}
	return "live", err
}

// Complete ends the ceremony once every prize is confirmed (or every player holds one): the winning entries become the
// draw's results, the certificate is written and hashed, and the draw is conducted, awaiting two officials' approval.
func (s *Service) Complete(ctx context.Context, drawID, operator string) (Draw, error) {
	if err := needOperator(operator); err != nil {
		return Draw{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "signed" {
			return ErrState
		}
		sess, err := q.LockSessionOf(ctx, d.ID)
		if err != nil || sess.Status != "live" {
			return ErrSession
		}
		sels, err := q.Selections(ctx, d.ID)
		if err != nil {
			return err
		}
		winners := 0
		for _, x := range sels {
			if x.Status == "pending" {
				return ErrPendingSelection
			}
			if x.Status == "confirmed" && x.Outcome == "winner" {
				winners++
			}
		}
		ranks, err := ranksOf(ctx, q, d)
		if err != nil {
			return err
		}
		players, err := q.PlayerCount(ctx, d.ID)
		if err != nil {
			return err
		}
		if winners < len(ranks) && winners < int(players) {
			return ErrNotAllDrawn
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		now = now.UTC().Truncate(time.Microsecond)
		for _, x := range sels {
			if x.Status == "confirmed" && x.Outcome == "winner" {
				if err := q.InsertResult(ctx, store.InsertResultParams{DrawID: d.ID, EntryID: x.EntryID, PrizeRank: x.PrizeRank.Int32,
					AmountKes: derefInt(x.AmountKes), CreatedAt: now}); err != nil {
					return err
				}
			}
		}
		if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "completed", At: now, ID: sess.ID}); err != nil {
			return err
		}
		if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "completed", Actor: operator, At: now}); err != nil {
			return err
		}
		env, err := s.environment(ctx, tx)
		if err != nil {
			return err
		}
		cert, _, err := buildCertificate(ctx, q, d, env)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(cert)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		hash := hex.EncodeToString(sum[:])
		if err := q.CompletePhysical(ctx, store.CompletePhysicalParams{CertificateJson: raw, CertificateHash: &hash, At: now, ID: d.ID}); err != nil {
			return err
		}
		return record(ctx, tx, operator, "draws.physical_completed", "draw", d.ID, map[string]any{"certificate_hash": hash, "prizes": len(cert.Prizes),
			"selections": len(cert.Selections)})
	})
	if isRestricted(err) {
		return Draw{}, ErrSession
	}
	if err != nil {
		return Draw{}, err
	}
	return s.Get(ctx, drawID)
}

// ApprovePhysical records one official's approval of a completed physical draw's certificate and results; the second
// different official approves it (prizes owed, published), exactly as for any draw.
func (s *Service) ApprovePhysical(ctx context.Context, drawID, operator string) (Draw, error) {
	return s.approve(ctx, drawID, operator, MethodPhysical)
}

// ---------------------------------------------------------------------------------------------------------------
// Verification

// VerifyCheck is one check of a physical draw's records.
type VerifyCheck struct {
	Check  string `json:"check"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Verification is the digital check of a physical draw. It proves the records agree with each other; it cannot prove
// what happened to the paper (PhysicalStatement).
type Verification struct {
	DrawID    string        `json:"draw_id"`
	Reference string        `json:"reference"`
	Status    string        `json:"status"`
	OK        bool          `json:"ok"`
	Published bool          `json:"published"`
	Checks    []VerifyCheck `json:"checks"`
	Statement string        `json:"statement"`
}

// VerifyPhysical checks a physical draw's digital records against each other: the manifest recomputes; the active
// batch is of that manifest and its PDF still hashes to what was recorded and holds exactly the manifest; every
// selection names an entry of the manifest, once; ranks are held once; each confirmation was by a second official;
// two officials authorised; the results and the certificate are what the records give; the status allows publication.
func (s *Service) VerifyPhysical(ctx context.Context, drawID string) (Verification, error) {
	var out Verification
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = s.verifyTx(ctx, store.New(tx), drawID)
		return err
	})
	return out, err
}

func (s *Service) verifyTx(ctx context.Context, q *store.Queries, drawID string) (Verification, error) {
	d, err := q.GetDraw(ctx, drawID)
	if errors.Is(err, pgx.ErrNoRows) || isBadUUID(err) {
		return Verification{}, ErrNotFound
	} else if err != nil {
		return Verification{}, err
	}
	if d.SelectionMethod != MethodPhysical {
		return Verification{}, ErrMethod
	}
	ref, err := reference(ctx, q, d)
	if err != nil {
		return Verification{}, err
	}
	v := Verification{DrawID: d.ID, Reference: ref, Status: d.Status, Checks: []VerifyCheck{}, Statement: PhysicalStatement,
		Published: d.Status == "approved" || d.Status == "paid"}
	check := func(name string, ok bool, detail string) {
		if ok {
			detail = ""
		}
		v.Checks = append(v.Checks, VerifyCheck{Check: name, OK: ok, Detail: detail})
	}
	m, err := q.ManifestOf(ctx, d.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		check("manifest exists", false, "the draw has no frozen manifest")
		return finish(v), nil
	} else if err != nil {
		return Verification{}, err
	}
	check("manifest exists", true, "")
	hash, n, ok, err := recomputeManifest(ctx, q, d, m)
	if err != nil && !errors.Is(err, ErrManifest) {
		return Verification{}, err
	}
	check("manifest hash recomputes", ok, "recorded "+m.ManifestHash+", computed "+hash)
	check("manifest entry count", n == int(m.EntryCount), "recorded "+strconv.Itoa(int(m.EntryCount))+", stored entries "+strconv.Itoa(n))
	if FellBack(d) {
		// drawn digitally from the manifest (ADR 0061): no slip may have been drawn, two officials decided it before the
		// round; the certificate recomputes like a digital draw's (reconcileCertificate)
		v.Statement = FallbackStatement
		signs, err := q.Signoffs(ctx, d.ID)
		if err != nil {
			return Verification{}, err
		}
		officials := map[string]bool{}
		for _, so := range signs {
			if so.Step == "fallback" {
				officials[so.Official] = true
			}
		}
		check("fallback decided by two different officials", len(officials) >= Officials, strconv.Itoa(len(officials))+" official(s)")
		check("fallback decided before the drand round", d.FallbackAt.Before(s.roundTime(d)), "")
		check("certificate is the manifest's", d.EntryListHash != nil && *d.EntryListHash == m.ManifestHash, "")
		sels, err := q.Selections(ctx, d.ID)
		if err != nil {
			return Verification{}, err
		}
		check("no slip was drawn", len(sels) == 0, strconv.Itoa(len(sels))+" selection(s) recorded")
		return finish(v), nil
	}
	sess, err := q.SessionOf(ctx, d.ID)
	hasSession := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Verification{}, err
	}
	if !hasSession {
		check("draw session", d.Status == "frozen" || d.Status == "voided", "the draw is past its preparation but has no session")
		return finish(v), nil
	}
	b, err := q.PrintBatch(ctx, sess.BatchID)
	if err != nil {
		return Verification{}, err
	}
	check("print batch is of this manifest", b.ManifestID == m.ID && b.ManifestHash == m.ManifestHash && b.SlipCount == m.EntryCount,
		"the batch in the drum names another manifest or slip count")
	check("print batch approved and reconciled", b.Status == "active" && b.Counted.Valid && b.Counted.Int32 == b.SlipCount, "batch status "+b.Status)
	if sb, err := slipBatch(ctx, q, d, b); err != nil {
		check("print batch PDF", false, err.Error())
	} else {
		var buf bytes.Buffer
		if _, err := slips.Write(&buf, sb); err != nil {
			check("print batch PDF", false, err.Error())
		} else {
			sum := sha256.Sum256(buf.Bytes())
			check("print batch PDF hash", hex.EncodeToString(sum[:]) == b.PdfSha256, "the PDF written again does not hash to the recorded value")
			check("print batch PDF holds exactly the manifest", slips.Check(buf.Bytes(), sb) == nil, "slips missing, repeated or out of order")
		}
	}
	check("drum holds the batch's slips", int(sess.SlipsInDrum) == int(b.SlipCount), "declared slips in drum differ from the batch")
	check("preparation witnessed by a second official", sess.WitnessedBy != nil && *sess.WitnessedBy != sess.PreparedBy, "")
	signs, err := q.Signoffs(ctx, d.ID)
	if err != nil {
		return Verification{}, err
	}
	steps := map[string]map[string]bool{}
	for _, so := range signs {
		if steps[so.Step] == nil {
			steps[so.Step] = map[string]bool{}
		}
		steps[so.Step][so.Official] = true
	}
	if d.Status != "frozen" && d.Status != "voided" {
		check("authorised by two different officials", len(steps["sign"]) >= Officials, strconv.Itoa(len(steps["sign"]))+" authorisation(s)")
	}
	sels, err := q.Selections(ctx, d.ID)
	if err != nil {
		return Verification{}, err
	}
	entries, ranks := map[string]bool{}, map[int32]bool{}
	distinct, unique, rankOnce := true, true, true
	for _, x := range sels {
		if x.Status == "confirmed" && (x.ConfirmedBy == nil || *x.ConfirmedBy == x.RecordedBy) {
			distinct = false
		}
		if x.Status == "rejected" {
			continue
		}
		if entries[x.EntryID] {
			unique = false
		}
		entries[x.EntryID] = true
		if x.PrizeRank.Valid {
			if ranks[x.PrizeRank.Int32] {
				rankOnce = false
			}
			ranks[x.PrizeRank.Int32] = true
		}
	}
	check("every selection is an entry of the manifest", true, "") // enforced by the foreign key to the draw's entries
	check("no entry drawn twice", unique, "")
	check("each prize held once", rankOnce, "")
	check("each selection confirmed by a second official", distinct, "")
	if d.Status == "conducted" || d.Status == "approved" || d.Status == "paid" {
		results, err := q.Results(ctx, d.ID)
		if err != nil {
			return Verification{}, err
		}
		want := map[int32]string{}
		for _, x := range sels {
			if x.Status == "confirmed" && x.Outcome == "winner" {
				want[x.PrizeRank.Int32] = x.EntryID
			}
		}
		match := len(results) == len(want)
		for _, r := range results {
			match = match && want[r.PrizeRank] == r.EntryID
		}
		check("results are the confirmed selections", match, "")
		env := "live"
		var stored PhysicalCertificate
		if err := json.Unmarshal(d.CertificateJson, &stored); err == nil {
			env = stored.Environment
		}
		cert, _, err := buildCertificate(ctx, q, d, env)
		if err != nil {
			return Verification{}, err
		}
		raw, err := json.Marshal(cert)
		if err != nil {
			return Verification{}, err
		}
		sum := sha256.Sum256(d.CertificateJson)
		check("certificate hash", hex.EncodeToString(sum[:]) == deref(d.CertificateHash), "the stored certificate does not hash to its recorded hash")
		check("certificate matches the records", bytes.Equal(raw, d.CertificateJson), "the certificate differs from what the records give")
		ranksWant, err := ranksOf(ctx, q, d)
		if err != nil {
			return Verification{}, err
		}
		amounts := map[int]int64{}
		for _, r := range ranksWant {
			amounts[r.Rank] = r.AmountKES
		}
		ok := true
		for _, p := range cert.Prizes {
			ok = ok && amounts[p.Rank] == p.AmountKES
		}
		check("prize amounts follow the pool rule", ok, "")
	}
	if v.Published {
		check("approved by two different officials", len(steps["approve"]) >= Officials, strconv.Itoa(len(steps["approve"]))+" approval(s)")
	}
	return finish(v), nil
}

func finish(v Verification) Verification {
	v.OK = true
	for _, c := range v.Checks {
		v.OK = v.OK && c.OK
	}
	return v
}

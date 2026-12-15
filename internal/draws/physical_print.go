package draws

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/slips"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// PrintBatch is a batch of slips and what has happened to its paper.
type PrintBatch struct {
	ID                 string       `json:"id"`
	DrawID             string       `json:"draw_id"`
	ManifestID         string       `json:"manifest_id"`
	ManifestHash       string       `json:"manifest_hash"`
	Version            int          `json:"version"`
	Reference          string       `json:"reference"`
	SlipCount          int          `json:"slip_count"`
	FirstNo            int          `json:"first_no"`
	LastNo             int          `json:"last_no"`
	SlipsPerPage       int          `json:"slips_per_page"`
	Sandbox            bool         `json:"sandbox"`
	PDFSHA256          string       `json:"pdf_sha256"`
	PDFBytes           int64        `json:"pdf_bytes"`
	PDFPages           int          `json:"pdf_pages"`
	Filename           string       `json:"filename"`
	Status             string       `json:"status"`
	GeneratedBy        string       `json:"generated_by"`
	GeneratedAt        time.Time    `json:"generated_at"`
	FirstDownloadedAt  *time.Time   `json:"first_downloaded_at,omitempty"`
	PrintedBy          *string      `json:"printed_by,omitempty"`
	PrintedAt          *time.Time   `json:"printed_at,omitempty"`
	PrintedCount       *int         `json:"printed_count,omitempty"`
	CountedBy          *string      `json:"counted_by,omitempty"`
	CountedAt          *time.Time   `json:"counted_at,omitempty"`
	Counted            *int         `json:"counted,omitempty"`
	Missing            *int         `json:"missing,omitempty"`
	Damaged            *int         `json:"damaged,omitempty"`
	Extra              *int         `json:"extra,omitempty"`
	CountNote          *string      `json:"count_note,omitempty"`
	ApprovedBy         *string      `json:"approved_by,omitempty"`
	ApprovedAt         *time.Time   `json:"approved_at,omitempty"`
	RevokeRequestedBy  *string      `json:"revoke_requested_by,omitempty"`
	RevokeRequestedAt  *time.Time   `json:"revoke_requested_at,omitempty"`
	RevokeReason       *string      `json:"revoke_reason,omitempty"`
	RevokedBy          *string      `json:"revoked_by,omitempty"`
	RevokedAt          *time.Time   `json:"revoked_at,omitempty"`
	DestructionBy      *string      `json:"destruction_by,omitempty"`
	DestructionAt      *time.Time   `json:"destruction_at,omitempty"`
	DestructionNote    *string      `json:"destruction_note,omitempty"`
	DestructionWitness *string      `json:"destruction_witness,omitempty"`
	DestroyedAt        *time.Time   `json:"destroyed_at,omitempty"`
	Events             []BatchEvent `json:"events"`
}

// BatchEvent is one step or download of a batch.
type BatchEvent struct {
	Action  string          `json:"action"`
	Actor   string          `json:"actor"`
	Details json.RawMessage `json:"details"`
	At      time.Time       `json:"at"`
}

func batchView(b store.DrawsPrintBatch) PrintBatch {
	return PrintBatch{ID: b.ID, DrawID: b.DrawID, ManifestID: b.ManifestID, ManifestHash: b.ManifestHash, Version: int(b.Version),
		Reference: b.Reference, SlipCount: int(b.SlipCount), FirstNo: int(b.FirstNo), LastNo: int(b.LastNo), SlipsPerPage: int(b.SlipsPerPage),
		Sandbox: b.Sandbox, PDFSHA256: b.PdfSha256, PDFBytes: b.PdfBytes, PDFPages: int(b.PdfPages), Filename: b.Filename, Status: b.Status,
		GeneratedBy: b.GeneratedBy, GeneratedAt: b.GeneratedAt, FirstDownloadedAt: b.FirstDownloadedAt, PrintedBy: b.PrintedBy, PrintedAt: b.PrintedAt,
		PrintedCount: i4(b.PrintedCount), CountedBy: b.CountedBy, CountedAt: b.CountedAt, Counted: i4(b.Counted), Missing: i4(b.Missing),
		Damaged: i4(b.Damaged), Extra: i4(b.Extra), CountNote: b.CountNote, ApprovedBy: b.ApprovedBy, ApprovedAt: b.ApprovedAt,
		RevokeRequestedBy: b.RevokeRequestedBy, RevokeRequestedAt: b.RevokeRequestedAt, RevokeReason: b.RevokeReason, RevokedBy: b.RevokedBy,
		RevokedAt: b.RevokedAt, DestructionBy: b.DestructionBy, DestructionAt: b.DestructionAt, DestructionNote: b.DestructionNote,
		DestructionWitness: b.DestructionWitness, DestroyedAt: b.DestroyedAt, Events: []BatchEvent{}}
}

func batchesView(ctx context.Context, q *store.Queries, drawID string) ([]PrintBatch, error) {
	rows, err := q.PrintBatches(ctx, drawID)
	if err != nil {
		return nil, err
	}
	out := make([]PrintBatch, 0, len(rows))
	for _, r := range rows {
		b := batchView(r)
		evs, err := q.BatchEvents(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		for _, e := range evs {
			b.Events = append(b.Events, BatchEvent{Action: e.Action, Actor: e.Actor, Details: e.Details, At: e.At})
		}
		out = append(out, b)
	}
	return out, nil
}

func batchEvent(ctx context.Context, q *store.Queries, batchID, action, actor string, details map[string]any, at time.Time) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return q.InsertBatchEvent(ctx, store.InsertBatchEventParams{BatchID: batchID, Action: action, Actor: actor, Details: raw, At: at})
}

// slipBatch is what a batch's PDF is made from: its draw's manifest entries and the batch's recorded settings, so the
// PDF can be written again, byte for byte, at any time.
func slipBatch(ctx context.Context, q *store.Queries, d store.DrawsDraw, b store.DrawsPrintBatch) (slips.Batch, error) {
	m, err := q.ManifestOf(ctx, d.ID)
	if err != nil {
		return slips.Batch{}, err
	}
	entries, err := q.ManifestEntries(ctx, d.ID)
	if err != nil {
		return slips.Batch{}, err
	}
	ref, err := reference(ctx, q, d)
	if err != nil {
		return slips.Batch{}, err
	}
	nums := make([]int, len(entries))
	for i, e := range entries {
		nums[i] = int(e.EntryNo)
	}
	return slips.Batch{DrawReference: ref, BatchReference: b.Reference, Version: int(b.Version), ManifestHash: b.ManifestHash,
		Width: int(m.NumberWidth), PerPage: int(b.SlipsPerPage), Sandbox: b.Sandbox, GeneratedAt: b.GeneratedAt, Entries: nums}, nil
}

// GenerateBatch writes a frozen physical draw's slips, one per manifest entry, checks the PDF against the manifest and
// records its hash. Only once an official has verified the manifest, and only when no other batch of the draw is in
// use (a replacement needs the old batch revoked by two officials first). The PDF itself is not stored: it is written
// again, and its hash checked, at each download.
func (s *Service) GenerateBatch(ctx context.Context, drawID string, perPage int, operator string) (PrintBatch, error) {
	if err := needOperator(operator); err != nil {
		return PrintBatch{}, err
	}
	if perPage == 0 {
		perPage = slips.DefaultPerPage
	}
	if _, ok := slips.Layouts[perPage]; !ok {
		return PrintBatch{}, ErrInput
	}
	var out PrintBatch
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		if d.Status != "frozen" {
			return ErrState
		}
		mv, err := manifestView(ctx, q, d)
		if err != nil {
			return err
		}
		if mv == nil {
			return ErrState
		}
		if !mv.Verified {
			return ErrManifestUnverified
		}
		batches, err := q.PrintBatches(ctx, d.ID)
		if err != nil {
			return err
		}
		for _, b := range batches {
			if b.Status != "revoked" && b.Status != "destroyed" {
				return ErrBatchInUse
			}
		}
		version, err := q.NextBatchVersion(ctx, d.ID)
		if err != nil {
			return err
		}
		sandbox, err := s.sandbox(ctx, tx)
		if err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		now = now.UTC().Truncate(time.Microsecond) // as the database keeps it, so the PDF can be written again identically
		ref := "PB-" + mv.Reference + "-V" + strconv.Itoa(int(version))
		row := store.DrawsPrintBatch{Reference: ref, Version: version, ManifestHash: mv.Hash, SlipsPerPage: int16(perPage), Sandbox: sandbox, //nolint:gosec // 8..12
			GeneratedAt: now}
		sb, err := slipBatch(ctx, q, d, row)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		info, err := slips.Write(&buf, sb)
		if err != nil {
			return err
		}
		// the PDF must hold exactly the manifest: every entry once, in order, nothing else
		if err := slips.Check(buf.Bytes(), sb); err != nil || info.Slips != mv.EntryCount {
			slog.ErrorContext(ctx, "a generated slip PDF does not match its manifest", "draw", d.ID, "err", err, "slips", info.Slips, "entries", mv.EntryCount)
			return ErrBatchIntegrity
		}
		sum := sha256.Sum256(buf.Bytes())
		b, err := q.InsertPrintBatch(ctx, store.InsertPrintBatchParams{DrawID: d.ID, ManifestID: mv.ID, ManifestHash: mv.Hash, Version: version,
			Reference: ref, SlipCount: int32(info.Slips), FirstNo: int32(mv.FirstNo), LastNo: int32(mv.LastNo), SlipsPerPage: int16(perPage), //nolint:gosec // bounded
			Sandbox: sandbox, PdfSha256: hex.EncodeToString(sum[:]), PdfBytes: info.Bytes, PdfPages: int32(info.Pages), Filename: ref + ".pdf", //nolint:gosec // bounded
			GeneratedBy: operator, GeneratedAt: now})
		if err != nil {
			return err
		}
		details := map[string]any{"reference": ref, "slips": info.Slips, "pages": info.Pages, "pdf_sha256": b.PdfSha256, "manifest_hash": mv.Hash,
			"slips_per_page": perPage, "sandbox": sandbox}
		if err := batchEvent(ctx, q, b.ID, "generated", operator, details, now); err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.batch_generated", "print_batch", b.ID, details); err != nil {
			return err
		}
		out = batchView(b)
		return nil
	})
	return out, err
}

// BatchFile is a batch's PDF, ready to be written to a download.
type BatchFile struct {
	Filename string
	Size     int64
	SHA256   string
	batch    slips.Batch
}

// WriteTo writes the PDF (again: the hash was checked when the file was opened).
func (f BatchFile) WriteTo(w io.Writer) (int64, error) {
	info, err := slips.Write(w, f.batch)
	return info.Bytes, err
}

// OpenBatch checks a batch's PDF against its recorded hash (by writing it again) and records the download. Only
// before the printing is recorded: a printed batch is never downloaded again, as a second print would make
// duplicate slips; a reprint is a replacement batch.
func (s *Service) OpenBatch(ctx context.Context, batchID, operator string) (BatchFile, error) {
	if err := needOperator(operator); err != nil {
		return BatchFile{}, err
	}
	var out BatchFile
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		b, d, err := s.lockBatch(ctx, q, batchID)
		if err != nil {
			return err
		}
		if b.Status != "generated" && b.Status != "downloaded" {
			return ErrBatchState
		}
		sb, err := slipBatch(ctx, q, d, b)
		if err != nil {
			return err
		}
		h := sha256.New()
		info, err := slips.Write(h, sb)
		if err != nil {
			return err
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if sum != b.PdfSha256 || info.Bytes != b.PdfBytes {
			slog.ErrorContext(ctx, "print batch PDF does not match its recorded hash", "batch", b.ID, "recorded", b.PdfSha256, "computed", sum)
			return ErrBatchIntegrity
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := q.SetBatchDownloaded(ctx, store.SetBatchDownloadedParams{At: &now, ID: b.ID}); err != nil {
			return err
		}
		details := map[string]any{"reference": b.Reference, "pdf_sha256": sum}
		if err := batchEvent(ctx, q, b.ID, "downloaded", operator, details, now); err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.batch_downloaded", "print_batch", b.ID, details); err != nil {
			return err
		}
		out = BatchFile{Filename: b.Filename, Size: info.Bytes, SHA256: sum, batch: sb}
		return nil
	})
	if errors.Is(err, ErrBatchIntegrity) {
		s.refused(ctx, operator, "draws.batch_integrity_failed", "print_batch", batchID, map[string]any{})
	}
	return out, err
}

// lockBatch locks a batch and its draw (the draw first, as every physical step does).
func (s *Service) lockBatch(ctx context.Context, q *store.Queries, batchID string) (store.DrawsPrintBatch, store.DrawsDraw, error) {
	b, err := q.PrintBatch(ctx, batchID)
	if errors.Is(err, pgx.ErrNoRows) || isBadUUID(err) {
		return b, store.DrawsDraw{}, ErrNotFound
	} else if err != nil {
		return b, store.DrawsDraw{}, err
	}
	d, err := lockPhysical(ctx, q, b.DrawID)
	if err != nil {
		return b, d, err
	}
	b, err = q.LockPrintBatch(ctx, batchID)
	return b, d, err
}

// batchStep runs one step on a batch: f checks and updates it; the event and the audit entry follow.
func (s *Service) batchStep(ctx context.Context, batchID, operator, action string, f func(q *store.Queries, b store.DrawsPrintBatch, d store.DrawsDraw, now time.Time) (map[string]any, error)) (PrintBatch, error) {
	if err := needOperator(operator); err != nil {
		return PrintBatch{}, err
	}
	var out PrintBatch
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		b, d, err := s.lockBatch(ctx, q, batchID)
		if err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		details, err := f(q, b, d, now)
		if err != nil {
			return err
		}
		details["reference"] = b.Reference
		if err := batchEvent(ctx, q, b.ID, action, operator, details, now); err != nil {
			return err
		}
		if err := record(ctx, tx, operator, "draws.batch_"+action, "print_batch", b.ID, details); err != nil {
			return err
		}
		nb, err := q.PrintBatch(ctx, b.ID)
		out = batchView(nb)
		return err
	})
	if isRestricted(err) {
		return PrintBatch{}, ErrBatchState
	}
	return out, err
}

// RecordPrinted records that a downloaded batch was printed, and how many slips came out of the printer.
func (s *Service) RecordPrinted(ctx context.Context, batchID string, printed int, operator string) (PrintBatch, error) {
	return s.batchStep(ctx, batchID, operator, "printed", func(q *store.Queries, b store.DrawsPrintBatch, _ store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status != "downloaded" {
			return nil, ErrBatchState
		}
		if printed < 0 || printed > 10*int(b.SlipCount) {
			return nil, ErrInput
		}
		return map[string]any{"printed_count": printed}, q.SetBatchPrinted(ctx, store.SetBatchPrintedParams{By: &operator, At: &now,
			PrintedCount: pgtype.Int4{Int32: int32(printed), Valid: true}, ID: b.ID}) //nolint:gosec // bounded above
	})
}

// RecordCount records the count of the cut slips: reconciled when every slip is there exactly once and undamaged,
// otherwise a discrepancy (which a recount may settle, or the batch is revoked and replaced). A discrepancy needs a note.
func (s *Service) RecordCount(ctx context.Context, batchID string, counted, missing, damaged, extra int, note, operator string) (PrintBatch, error) {
	return s.batchStep(ctx, batchID, operator, "counted", func(q *store.Queries, b store.DrawsPrintBatch, _ store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status != "printed" && b.Status != "discrepancy" {
			return nil, ErrBatchState
		}
		limit := 10 * int(b.SlipCount)
		for _, n := range []int{counted, missing, damaged, extra} {
			if n < 0 || n > limit {
				return nil, ErrInput
			}
		}
		status := "reconciled"
		if counted != int(b.SlipCount) || missing != 0 || damaged != 0 || extra != 0 {
			status = "discrepancy"
		}
		var notePtr *string
		if n, ok := trimmed(note, 1000); ok {
			notePtr = &n
		} else if note != "" {
			return nil, ErrInput
		}
		if status == "discrepancy" && notePtr == nil {
			return nil, ErrReason
		}
		n32 := func(n int) pgtype.Int4 { return pgtype.Int4{Int32: int32(n), Valid: true} } //nolint:gosec // bounded above
		return map[string]any{"expected": b.SlipCount, "counted": counted, "missing": missing, "damaged": damaged, "extra": extra, "outcome": status},
			q.SetBatchCount(ctx, store.SetBatchCountParams{Status: status, By: &operator, At: &now, Counted: n32(counted), Missing: n32(missing),
				Damaged: n32(damaged), Extra: n32(extra), Note: notePtr, ID: b.ID})
	})
}

// ApproveBatch makes a reconciled batch the draw's active batch: a different official from the one who counted it.
func (s *Service) ApproveBatch(ctx context.Context, batchID, operator string) (PrintBatch, error) {
	return s.batchStep(ctx, batchID, operator, "approved", func(q *store.Queries, b store.DrawsPrintBatch, d store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status != "reconciled" || d.Status != "frozen" {
			return nil, ErrBatchState
		}
		if deref(b.CountedBy) == operator {
			return nil, ErrSameOfficial
		}
		return map[string]any{"slips": b.SlipCount}, q.SetBatchApproved(ctx, store.SetBatchApprovedParams{By: &operator, At: &now, ID: b.ID})
	})
}

// RequestRevoke asks for a batch to be revoked (to replace it): a second official confirms. Only while the draw is
// not yet authorised (or after it was voided): an authorised draw's batch stays, and any problem is a draw exception.
func (s *Service) RequestRevoke(ctx context.Context, batchID, reason, operator string) (PrintBatch, error) {
	reason, ok := trimmed(reason, 1000)
	if !ok {
		return PrintBatch{}, ErrReason
	}
	return s.batchStep(ctx, batchID, operator, "revoke_requested", func(q *store.Queries, b store.DrawsPrintBatch, d store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status == "revoked" || b.Status == "destroyed" || b.RevokeRequestedAt != nil || (d.Status != "frozen" && d.Status != "voided") {
			return nil, ErrBatchState
		}
		return map[string]any{"reason": reason}, q.SetBatchRevokeRequested(ctx, store.SetBatchRevokeRequestedParams{By: &operator, At: &now, Reason: &reason, ID: b.ID})
	})
}

// ConfirmRevoke revokes a batch whose revocation another official asked for. A preparation made with it is cancelled.
// Its paper must then be destroyed before two witnesses.
func (s *Service) ConfirmRevoke(ctx context.Context, batchID, operator string) (PrintBatch, error) {
	return s.batchStep(ctx, batchID, operator, "revoked", func(q *store.Queries, b store.DrawsPrintBatch, d store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.RevokeRequestedAt == nil || b.Status == "revoked" || b.Status == "destroyed" {
			return nil, ErrBatchState
		}
		if deref(b.RevokeRequestedBy) == operator {
			return nil, ErrSameOfficial
		}
		if err := q.SetBatchRevoked(ctx, store.SetBatchRevokedParams{By: &operator, At: &now, ID: b.ID}); err != nil {
			return nil, err
		}
		if sess, err := q.LockSessionOf(ctx, d.ID); err == nil && sess.BatchID == b.ID {
			if err := q.SetSessionStatus(ctx, store.SetSessionStatusParams{Status: "cancelled", At: now, ID: sess.ID}); err != nil {
				return nil, err
			}
			reason := "its print batch " + b.Reference + " was revoked"
			if err := q.InsertSessionEvent(ctx, store.InsertSessionEventParams{SessionID: sess.ID, Action: "cancelled", Actor: operator, Reason: &reason, At: now}); err != nil {
				return nil, err
			}
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		return map[string]any{"reason": deref(b.RevokeReason)}, nil
	})
}

// RecordDestruction records how a revoked batch's paper was destroyed; a second official witnesses it.
func (s *Service) RecordDestruction(ctx context.Context, batchID, note, operator string) (PrintBatch, error) {
	note, ok := trimmed(note, 1000)
	if !ok {
		return PrintBatch{}, ErrReason
	}
	return s.batchStep(ctx, batchID, operator, "destruction_recorded", func(q *store.Queries, b store.DrawsPrintBatch, _ store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status != "revoked" || b.DestructionAt != nil {
			return nil, ErrBatchState
		}
		return map[string]any{"note": note}, q.SetBatchDestruction(ctx, store.SetBatchDestructionParams{By: &operator, At: &now, Note: &note, ID: b.ID})
	})
}

// WitnessDestruction confirms, as a second official, that a revoked batch's paper was destroyed as recorded.
func (s *Service) WitnessDestruction(ctx context.Context, batchID, operator string) (PrintBatch, error) {
	return s.batchStep(ctx, batchID, operator, "destroyed", func(q *store.Queries, b store.DrawsPrintBatch, _ store.DrawsDraw, now time.Time) (map[string]any, error) {
		if b.Status != "revoked" || b.DestructionAt == nil {
			return nil, ErrBatchState
		}
		if deref(b.DestructionBy) == operator {
			return nil, ErrSameOfficial
		}
		return map[string]any{}, q.SetBatchDestroyed(ctx, store.SetBatchDestroyedParams{By: &operator, At: &now, ID: b.ID})
	})
}

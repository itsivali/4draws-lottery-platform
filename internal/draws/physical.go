package draws

// Presenter-led physical draws (ADR 0060).
//
// The platform decides who is eligible; the physical draw decides who wins; the back office verifies and records what
// happened. A physical draw is frozen like any draw (its entries keep the numbers they were given at payment, and the
// canonical manifest is hashed), then: an official recomputes the manifest; the slip PDF is generated from it
// (one slip per entry) and checked against it; the paper is printed, counted and reconciled, and a second official
// approves the batch; the drum is prepared and a second official witnesses it; two officials authorise the draw
// (status signed); the session goes live; for each slip the presenter draws, one official records the announced number
// and a different official re-enters it to confirm; when every prize is drawn the certificate is written (status
// conducted) and two officials approve it (status approved: certified and published). Nothing here chooses a winner.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// Errors of the physical draw.
var (
	ErrManifestUnverified = errors.New("draws: no official has verified the manifest yet (or a check failed)")
	ErrBatchInUse         = errors.New("draws: the draw already has a print batch in use: revoke it before generating another")
	ErrBatchState         = errors.New("draws: the print batch is not in a state that allows this")
	ErrBatchIntegrity     = errors.New("draws: the print batch no longer matches its recorded hash")
	ErrSameOfficial       = errors.New("draws: a second, different official must do this")
	ErrSlipCount          = errors.New("draws: the slips in the drum must be exactly the approved batch's slips")
	ErrNotReady           = errors.New("draws: the draw is not ready: see its checklist")
	ErrSession            = errors.New("draws: the draw session is not in a state that allows this")
	ErrNoSuchEntry        = errors.New("draws: no entry of this draw has that number")
	ErrAlreadyDrawn       = errors.New("draws: that entry has already been drawn in this draw")
	ErrPendingSelection   = errors.New("draws: the last slip drawn awaits confirmation")
	ErrMismatch           = errors.New("draws: the number entered does not match the number recorded")
	ErrKeyReused          = errors.New("draws: that request key was used for another number")
	ErrAllDrawn           = errors.New("draws: every prize has been drawn")
	ErrNotAllDrawn        = errors.New("draws: prizes remain to be drawn")
	ErrReason             = errors.New("draws: a reason is required")
	ErrInput              = errors.New("draws: invalid input")
	ErrOpenException      = errors.New("draws: a draw exception is still open")
)

// Environment reports whether the platform runs in sandbox mode (practice money): sandbox slips and certificates
// say so. Without one, the service assumes sandbox.
type Environment func(ctx context.Context, q store.DBTX) (sandbox bool, err error)

// WithEnvironment sets how the service tells sandbox from live.
func (s *Service) WithEnvironment(e Environment) *Service { s.env = e; return s }

func (s *Service) sandbox(ctx context.Context, q store.DBTX) (bool, error) {
	if s.env == nil {
		return true, nil
	}
	return s.env(ctx, q)
}

// record writes an audit event in tx.
func record(ctx context.Context, tx pgx.Tx, operator, action, entityType, entityID string, details map[string]any) error {
	return audit.NewWriter().Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: action,
		EntityType: entityType, EntityID: entityID, Details: details})
}

// refused records, in its own transaction, an operation that was refused (the refusal itself is evidence).
func (s *Service) refused(ctx context.Context, operator, action, entityType, entityID string, details map[string]any) {
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return record(ctx, tx, operator, action, entityType, entityID, details)
	}); err != nil {
		slog.ErrorContext(ctx, "could not record a refused draw step", "entity", entityID, "action", action, "err", err)
	}
}

func needOperator(operator string) error {
	if strings.TrimSpace(operator) == "" {
		return ErrOfficial
	}
	return nil
}

func trimmed(s string, maxLen int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, s != "" && len([]rune(s)) <= maxLen
}

// lockPhysical locks a physical draw that is still drawn from the drum: one that fell back to the digital pick
// (ADR 0061) takes no physical step again.
func lockPhysical(ctx context.Context, q *store.Queries, drawID string) (store.DrawsDraw, error) {
	d, err := lock(ctx, q, drawID)
	if err != nil {
		return d, err
	}
	if d.SelectionMethod != MethodPhysical {
		return d, ErrMethod
	}
	if d.FallbackAt != nil {
		return d, ErrFellBack
	}
	return d, nil
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func isRestricted(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "23001" || pe.Code == "23514")
}

func i4(p pgtype.Int4) *int {
	if !p.Valid {
		return nil
	}
	n := int(p.Int32)
	return &n
}

func reference(ctx context.Context, q *store.Queries, d store.DrawsDraw) (string, error) {
	n, err := q.RerunIndex(ctx, d.ID)
	if err != nil {
		return "", err
	}
	return Reference(d.DrawType, d.PeriodStart, int(n)), nil
}

// ---------------------------------------------------------------------------------------------------------------
// Selection method

// MethodRule is one setting of a draw type's selection method: draws of the type opened from CreatedAt on use it.
type MethodRule struct {
	ID        string    `json:"id"`
	DrawType  string    `json:"draw_type"`
	Method    string    `json:"method"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// MethodsInForce returns, per draw type, the method new draws take (drand when never set) and every setting made.
func (s *Service) MethodsInForce(ctx context.Context) (map[string]string, []MethodRule, error) {
	rows, err := store.New(s.pool).MethodRules(ctx)
	if err != nil {
		return nil, nil, err
	}
	current := map[string]string{}
	for _, t := range Types {
		current[t] = MethodDrand
	}
	seen := map[string]bool{}
	out := make([]MethodRule, 0, len(rows))
	for _, r := range rows { // newest first
		if !seen[r.DrawType] {
			current[r.DrawType], seen[r.DrawType] = r.Method, true
		}
		out = append(out, MethodRule{ID: r.ID, DrawType: r.DrawType, Method: r.Method, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt})
	}
	return current, out, nil
}

// SetMethod sets the selection method for draws of a type opened from now on. Draws already open keep theirs: a
// draw's method never changes. Audited.
func (s *Service) SetMethod(ctx context.Context, drawType, method, reason, operator string) (MethodRule, error) {
	reason, ok := trimmed(reason, 500)
	if !ok {
		return MethodRule{}, ErrReason
	}
	if err := needOperator(operator); err != nil {
		return MethodRule{}, err
	}
	if !contains(Types, drawType) || !contains(Methods, method) {
		return MethodRule{}, ErrInput
	}
	var out MethodRule
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		r, err := store.New(tx).InsertMethodRule(ctx, store.InsertMethodRuleParams{DrawType: drawType, Method: method, Reason: reason,
			CreatedBy: operator, CreatedAt: now})
		if err != nil {
			return err
		}
		out = MethodRule{ID: r.ID, DrawType: r.DrawType, Method: r.Method, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt}
		return record(ctx, tx, operator, "draws.method_set", "draw_type", drawType, map[string]any{"method": method, "reason": reason})
	})
	return out, err
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------------------------------------------
// Freeze and manifest

// freezePhysical fixes a physical draw's entries under the numbers given at payment, hashes the manifest and
// reserves the prize fund. The winners will come from the drum; it also seals a seed and fixes a drand round
// FallbackWindow ahead, used only if two officials fall back to the digital pick before then (ADR 0061).
func (s *Service) freezePhysical(ctx context.Context, tx pgx.Tx, d store.DrawsDraw, now time.Time) (bool, error) {
	q := store.New(tx)
	tickets, err := q.PeriodTicketsPhysical(ctx, store.PeriodTicketsPhysicalParams{DrawType: d.DrawType, PeriodStart: d.PeriodStart})
	if err != nil {
		return false, err
	}
	if len(tickets) == 0 {
		return true, q.VoidDraw(ctx, store.VoidDrawParams{Reason: strPtr("no entries"), At: now, ID: d.ID})
	}
	rows := make([]store.InsertEntriesParams, len(tickets))
	for i, t := range tickets {
		if !t.EntryNo.Valid {
			// a paid ticket of a physical draw without its number: never guess one; the draw stays open and is reported
			return false, fmt.Errorf("%w: ticket %s has no draw-entry number", ErrManifest, t.TicketNumber)
		}
		rows[i] = store.InsertEntriesParams{DrawID: d.ID, EntryNo: t.EntryNo.Int32, UserID: t.UserID, TicketID: t.TicketID}
	}
	if _, err := q.InsertEntries(ctx, rows); err != nil {
		return false, err
	}
	entries, err := q.ManifestEntries(ctx, d.ID)
	if err != nil {
		return false, err
	}
	h, me, err := manifestOf(ctx, q, d, entries)
	if err != nil {
		return false, err
	}
	hash, err := ManifestHash(h, me)
	if err != nil {
		return false, err
	}
	rule, f, err := s.reserve(ctx, tx, d)
	if err != nil {
		return false, err
	}
	enc, commit, err := s.sealSeed(d.ID)
	if err != nil {
		return false, err
	}
	round := int64(s.fallbackRound(now))                                                                                            //nolint:gosec // drand rounds stay far below 2^63
	if _, err := q.InsertManifest(ctx, store.InsertManifestParams{DrawID: d.ID, Format: ManifestFormat, EntryCount: int32(len(me)), //nolint:gosec // bounded by MaxEntryNo
		FirstNo: int32(me[0].EntryNo), LastNo: int32(me[len(me)-1].EntryNo), NumberWidth: int16(h.Width), ManifestHash: hash, //nolint:gosec // bounded
		Generator: ManifestGenerator, FrozenAt: now}); err != nil {
		return false, err
	}
	return false, q.FreezePhysical(ctx, store.FreezePhysicalParams{EntryListHash: &hash, At: &now, PoolRuleID: &rule.ID, PoolBaseKes: &f.Base,
		PrizeFundKes: &f.PrizeFund, CompanyShareKes: &f.CompanyShare, SeedCommit: &commit, SeedEnc: enc, BeaconRound: &round, ID: d.ID})
}

// manifestOf builds the canonical manifest of a draw from its stored entries.
func manifestOf(ctx context.Context, q *store.Queries, d store.DrawsDraw, entries []store.ManifestEntriesRow) (ManifestHeader, []ManifestEntry, error) {
	if len(entries) == 0 {
		return ManifestHeader{}, nil, ErrManifest
	}
	width, err := EntryWidth(int(entries[len(entries)-1].EntryNo))
	if err != nil {
		return ManifestHeader{}, nil, err
	}
	ref, err := reference(ctx, q, d)
	if err != nil {
		return ManifestHeader{}, nil, err
	}
	h := ManifestHeader{DrawID: d.ID, DrawType: d.DrawType, PeriodStart: d.PeriodStart.Format(time.DateOnly),
		PeriodEnd: d.PeriodEnd.Format(time.DateOnly), Reference: ref, Width: width}
	me := make([]ManifestEntry, len(entries))
	for i, e := range entries {
		me[i] = ManifestEntry{EntryNo: int(e.EntryNo), EntryID: e.ID, TicketNumber: e.TicketNumber, TicketID: e.TicketID, UserID: e.UserID, PaidAt: e.CreatedAt}
	}
	return h, me, nil
}

// Manifest is a frozen manifest and its checks.
type Manifest struct {
	ID          string          `json:"id"`
	DrawID      string          `json:"draw_id"`
	Reference   string          `json:"reference"`
	Format      string          `json:"format"`
	EntryCount  int             `json:"entry_count"`
	FirstNo     int             `json:"first_no"`
	LastNo      int             `json:"last_no"`
	NumberWidth int             `json:"number_width"`
	HashAlg     string          `json:"hash_alg"`
	Hash        string          `json:"manifest_hash"`
	Generator   string          `json:"generator"`
	FrozenAt    time.Time       `json:"frozen_at"`
	Checks      []ManifestCheck `json:"checks"`
	Verified    bool            `json:"verified"` // checked by an official and never found different
}

// ManifestCheck is one official's recomputation of the manifest.
type ManifestCheck struct {
	CheckedBy    string    `json:"checked_by"`
	OK           bool      `json:"ok"`
	ComputedHash string    `json:"computed_hash"`
	EntryCount   int       `json:"entry_count"`
	CheckedAt    time.Time `json:"checked_at"`
}

func manifestView(ctx context.Context, q *store.Queries, d store.DrawsDraw) (*Manifest, error) {
	m, err := q.ManifestOf(ctx, d.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // no manifest yet is not an error
	} else if err != nil {
		return nil, err
	}
	ref, err := reference(ctx, q, d)
	if err != nil {
		return nil, err
	}
	checks, err := q.ManifestChecks(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	out := &Manifest{ID: m.ID, DrawID: m.DrawID, Reference: ref, Format: m.Format, EntryCount: int(m.EntryCount), FirstNo: int(m.FirstNo),
		LastNo: int(m.LastNo), NumberWidth: int(m.NumberWidth), HashAlg: m.HashAlg, Hash: m.ManifestHash, Generator: m.Generator,
		FrozenAt: m.FrozenAt, Checks: make([]ManifestCheck, 0, len(checks))}
	failed := false
	for _, c := range checks {
		out.Checks = append(out.Checks, ManifestCheck{CheckedBy: c.CheckedBy, OK: c.Ok, ComputedHash: c.ComputedHash, EntryCount: int(c.EntryCount), CheckedAt: c.CheckedAt})
		failed = failed || !c.Ok
	}
	out.Verified = len(checks) > 0 && !failed
	return out, nil
}

// recompute rebuilds a draw's manifest from its stored entries and reports whether it matches the recorded one.
func recomputeManifest(ctx context.Context, q *store.Queries, d store.DrawsDraw, m store.DrawsManifest) (string, int, bool, error) {
	entries, err := q.ManifestEntries(ctx, d.ID)
	if err != nil {
		return "", 0, false, err
	}
	h, me, err := manifestOf(ctx, q, d, entries)
	if err != nil {
		return "", len(entries), false, err
	}
	hash, err := ManifestHash(h, me)
	if err != nil {
		return "", len(entries), false, err
	}
	ok := hash == m.ManifestHash && hash == deref(d.EntryListHash) && len(me) == int(m.EntryCount) && h.Width == int(m.NumberWidth) &&
		me[0].EntryNo == int(m.FirstNo) && me[len(me)-1].EntryNo == int(m.LastNo)
	return hash, len(me), ok, nil
}

// VerifyManifest recomputes a frozen physical draw's manifest from its stored entries, as an official, and records the
// result. A mismatch is tampering or a bug: the draw cannot be printed or authorised until it is investigated.
func (s *Service) VerifyManifest(ctx context.Context, drawID, operator string) (Manifest, error) {
	if err := needOperator(operator); err != nil {
		return Manifest{}, err
	}
	var out *Manifest
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := lockPhysical(ctx, q, drawID)
		if err != nil {
			return err
		}
		m, err := q.ManifestOf(ctx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrState
		} else if err != nil {
			return err
		}
		hash, n, ok, err := recomputeManifest(ctx, q, d, m)
		if err != nil && !errors.Is(err, ErrManifest) {
			return err
		}
		if hash == "" {
			hash = strings.Repeat("0", 64)
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := q.InsertManifestCheck(ctx, store.InsertManifestCheckParams{ManifestID: m.ID, CheckedBy: operator, Ok: ok, ComputedHash: hash,
			EntryCount: int32(n), CheckedAt: now}); err != nil { //nolint:gosec // bounded
			return err
		}
		if !ok {
			slog.ErrorContext(ctx, "physical draw manifest does not recompute", "draw", d.ID, "recorded", m.ManifestHash, "computed", hash)
		}
		if err := record(ctx, tx, operator, "draws.manifest_verified", "draw", d.ID, map[string]any{"ok": ok, "manifest_hash": m.ManifestHash,
			"computed_hash": hash, "entries": n}); err != nil {
			return err
		}
		out, err = manifestView(ctx, q, d)
		return err
	})
	if err != nil {
		return Manifest{}, err
	}
	return *out, nil
}

// ManifestFile returns the canonical manifest of a frozen physical draw, exactly the bytes that hash to its manifest
// hash: private (it names players' ids), for officials and auditors. Every download is audited.
func (s *Service) ManifestFile(ctx context.Context, drawID, operator string) ([]byte, string, error) {
	if err := needOperator(operator); err != nil {
		return nil, "", err
	}
	var out []byte
	var name string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := q.GetDraw(ctx, drawID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if d.SelectionMethod != MethodPhysical {
			return ErrMethod
		}
		if _, err := q.ManifestOf(ctx, d.ID); errors.Is(err, pgx.ErrNoRows) {
			return ErrState
		} else if err != nil {
			return err
		}
		entries, err := q.ManifestEntries(ctx, d.ID)
		if err != nil {
			return err
		}
		h, me, err := manifestOf(ctx, q, d, entries)
		if err != nil {
			return err
		}
		var b strings.Builder
		if err := WriteManifest(&b, h, me); err != nil {
			return err
		}
		out, name = []byte(b.String()), "manifest-"+h.Reference+".txt"
		return record(ctx, tx, operator, "draws.manifest_downloaded", "draw", d.ID, map[string]any{"reference": h.Reference, "entries": len(me)})
	})
	return out, name, err
}

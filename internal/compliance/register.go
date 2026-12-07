package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// The compliance register (ADR 0049): the requirements the platform must meet, what proves each one, and the
// licences and registrations the operator holds. A change is made by a named staff member with a reason, kept
// (append-only) and audited. The register records; it does not decide what the law requires.

// Requirement statuses. Technical verification is never regulatory approval: only a document from the regulator, a
// lab or a store makes a requirement externally_approved.
var RequirementStatuses = []string{"gap", "planned", "partial", "implemented", "technically_verified", "awaiting_external_evidence",
	"externally_approved", "blocked", "counsel", "owner", "review", "not_applicable"}

// LicenceStatuses are where a licence or registration stands.
var LicenceStatuses = []string{"not_applied", "applied", "active", "renewal_due", "expired", "revoked"}

// Register errors.
var (
	ErrNoRequirement = errors.New("compliance: no such requirement")
	ErrNoLicence     = errors.New("compliance: no such licence")
	ErrNoChange      = errors.New("compliance: nothing changed")
)

// Register keeps the compliance register.
type Register struct {
	pool  *pgxpool.Pool
	clk   clock.Clock
	audit *audit.Writer
}

// NewRegister returns a Register.
func NewRegister(pool *pgxpool.Pool, clk clock.Clock, aw *audit.Writer) *Register {
	return &Register{pool: pool, clk: clk, audit: aw}
}

// Requirement is one row of the register.
type Requirement struct {
	ID          string    `json:"id"`
	Area        string    `json:"area"`
	Requirement string    `json:"requirement"`
	Source      string    `json:"source"`
	Basis       string    `json:"basis"`
	Kind        string    `json:"kind"`
	Control     string    `json:"control"`
	Status      string    `json:"status"`
	Owner       string    `json:"owner"`
	ReviewDue   *string   `json:"review_due"` // YYYY-MM-DD
	Notes       string    `json:"notes"`
	UpdatedAt   time.Time `json:"updated_at"`
	UpdatedBy   string    `json:"updated_by"`
	Evidence    int       `json:"evidence"`
}

// Evidence is what proves a requirement: where it is kept and, for a file, its SHA-256.
type Evidence struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Location string    `json:"location"`
	SHA256   *string   `json:"sha256"`
	AddedBy  string    `json:"added_by"`
	AddedAt  time.Time `json:"added_at"`
}

// ChangeRecord is one kept change: each field's value before and after, and why.
type ChangeRecord struct {
	ID        int64             `json:"id"`
	Changes   map[string][2]any `json:"changes"`
	Reason    string            `json:"reason"`
	ChangedBy string            `json:"changed_by"`
	At        time.Time         `json:"at"`
}

// RequirementDetail is a requirement with its evidence and history.
type RequirementDetail struct {
	Requirement
	EvidenceList []Evidence     `json:"evidence_list"`
	History      []ChangeRecord `json:"history"`
}

// RequirementPatch is what staff may change on a requirement; nil fields stay as they are. A review date of "" clears it.
type RequirementPatch struct {
	Status    *string `json:"status"`
	Owner     *string `json:"owner"`
	ReviewDue *string `json:"review_due"`
	Notes     *string `json:"notes"`
	Control   *string `json:"control"`
}

// Licence is a licence, permit or registration.
type Licence struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Issuer           string    `json:"issuer"`
	Reference        string    `json:"reference"`
	Status           string    `json:"status"`
	IssuedOn         *string   `json:"issued_on"`
	ExpiresOn        *string   `json:"expires_on"`
	DocumentLocation string    `json:"document_location"`
	DocumentSHA256   *string   `json:"document_sha256"`
	Notes            string    `json:"notes"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	UpdatedBy        string    `json:"updated_by"`
}

const dateLayout = "2006-01-02"

func dateOut(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(dateLayout)
	return &s
}

// dateIn reads YYYY-MM-DD; nil or "" is no date.
func dateIn(s *string) (pgtype.Date, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return pgtype.Date{}, true
	}
	t, err := time.Parse(dateLayout, strings.TrimSpace(*s))
	if err != nil {
		return pgtype.Date{}, false
	}
	return pgtype.Date{Time: t, Valid: true}, true
}

func optSHA(s *string) (*string, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, true
	}
	v := strings.ToLower(strings.TrimSpace(*s))
	return &v, sha256Hex.MatchString(v)
}

func fits(s string, maxLen int) bool { return len(s) <= maxLen }

func requirementOf(r store.ComplianceRequirement) Requirement {
	return Requirement{ID: r.ID, Area: r.Area, Requirement: r.Requirement, Source: r.Source, Basis: r.Basis, Kind: r.Kind, Control: r.Control,
		Status: r.Status, Owner: r.Owner, ReviewDue: dateOut(r.ReviewDue), Notes: r.Notes, UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy}
}

func licenceOf(l store.ComplianceLicence) Licence {
	return Licence{ID: l.ID, Name: l.Name, Issuer: l.Issuer, Reference: l.Reference, Status: l.Status, IssuedOn: dateOut(l.IssuedOn),
		ExpiresOn: dateOut(l.ExpiresOn), DocumentLocation: l.DocumentLocation, DocumentSHA256: l.DocumentSha256, Notes: l.Notes,
		CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt, UpdatedBy: l.UpdatedBy}
}

// Requirements lists the register, by area.
func (g *Register) Requirements(ctx context.Context) ([]Requirement, error) {
	rows, err := store.New(g.pool).ListRequirements(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Requirement, 0, len(rows))
	for _, r := range rows {
		req := requirementOf(store.ComplianceRequirement{ID: r.ID, Area: r.Area, Requirement: r.Requirement, Source: r.Source, Basis: r.Basis,
			Kind: r.Kind, Control: r.Control, Status: r.Status, Owner: r.Owner, ReviewDue: r.ReviewDue, Notes: r.Notes, UpdatedAt: r.UpdatedAt,
			UpdatedBy: r.UpdatedBy})
		req.Evidence = int(r.Evidence)
		out = append(out, req)
	}
	return out, nil
}

// Requirement is one requirement with its evidence and history.
func (g *Register) Requirement(ctx context.Context, id string) (RequirementDetail, error) {
	var d RequirementDetail
	err := pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := q.LockRequirement(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoRequirement
		} else if err != nil {
			return err
		}
		d.Requirement = requirementOf(r)
		ev, err := q.RequirementEvidence(ctx, id)
		if err != nil {
			return err
		}
		d.EvidenceList = make([]Evidence, 0, len(ev))
		for _, e := range ev {
			d.EvidenceList = append(d.EvidenceList, Evidence{ID: e.ID, Title: e.Title, Location: e.Location, SHA256: e.Sha256, AddedBy: e.AddedBy, AddedAt: e.AddedAt})
		}
		d.Evidence = len(d.EvidenceList)
		ch, err := q.RequirementChanges(ctx, id)
		if err != nil {
			return err
		}
		d.History, err = history(ch)
		return err
	})
	return d, err
}

func history[T store.RequirementChangesRow | store.LicenceChangesRow](rows []T) ([]ChangeRecord, error) {
	out := make([]ChangeRecord, 0, len(rows))
	for _, row := range rows {
		r := store.RequirementChangesRow(row)
		c := ChangeRecord{ID: r.ID, Reason: r.Reason, ChangedBy: r.ChangedBy, At: r.At}
		if err := json.Unmarshal(r.Changes, &c.Changes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// UpdateRequirement applies a patch with a reason: the fields that change are kept, before and after, and audited.
func (g *Register) UpdateRequirement(ctx context.Context, id string, p RequirementPatch, reason, actor string) (Requirement, error) {
	reason = strings.TrimSpace(reason)
	if !validActor(actor) || !text(reason, 1000) {
		return Requirement{}, ErrInvalid
	}
	var out Requirement
	err := pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		cur, err := q.LockRequirement(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoRequirement
		} else if err != nil {
			return err
		}
		before := requirementOf(cur)
		next := before
		changes := map[string][2]any{}
		set := func(field string, from string, to *string, maxLen int, dst *string) bool {
			if to == nil {
				return true
			}
			v := strings.TrimSpace(*to)
			if !fits(v, maxLen) {
				return false
			}
			if v != from {
				changes[field] = [2]any{from, v}
				*dst = v
			}
			return true
		}
		if p.Status != nil && !slices.Contains(RequirementStatuses, strings.TrimSpace(*p.Status)) {
			return ErrInvalid
		}
		if !set("status", before.Status, p.Status, 40, &next.Status) || !set("owner", before.Owner, p.Owner, 120, &next.Owner) ||
			!set("notes", before.Notes, p.Notes, 4000, &next.Notes) || !set("control", before.Control, p.Control, 2000, &next.Control) {
			return ErrInvalid
		}
		due, ok := dateIn(p.ReviewDue)
		if !ok {
			return ErrInvalid
		}
		if p.ReviewDue != nil {
			was, now := "", ""
			if before.ReviewDue != nil {
				was = *before.ReviewDue
			}
			if d := dateOut(due); d != nil {
				now = *d
			}
			if was != now {
				changes["review_due"] = [2]any{was, now}
				next.ReviewDue = dateOut(due)
			}
		} else if before.ReviewDue != nil {
			due, _ = dateIn(before.ReviewDue)
		}
		if len(changes) == 0 {
			return ErrNoChange
		}
		at, err := g.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if err := q.UpdateRequirement(ctx, store.UpdateRequirementParams{Status: next.Status, Owner: next.Owner, ReviewDue: due, Notes: next.Notes,
			Control: next.Control, At: at, By: actor, ID: id}); err != nil {
			return err
		}
		raw, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		if err := q.InsertRequirementChange(ctx, store.InsertRequirementChangeParams{RequirementID: id, Changes: raw, Reason: reason,
			ChangedBy: actor, At: at}); err != nil {
			return err
		}
		next.UpdatedAt, next.UpdatedBy = at, actor
		out = next
		return g.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: actor, Action: "compliance.requirement.updated",
			EntityType: "compliance_requirement", EntityID: id, Details: map[string]any{"changes": changes, "reason": reason}})
	})
	return out, err
}

// AddEvidence records what proves a requirement. Evidence is never edited or removed: a better document is added.
func (g *Register) AddEvidence(ctx context.Context, id string, e Evidence, actor string) (Evidence, error) {
	e.Title, e.Location = strings.TrimSpace(e.Title), strings.TrimSpace(e.Location)
	sha, ok := optSHA(e.SHA256)
	if !validActor(actor) || !text(e.Title, 200) || !text(e.Location, 500) || !ok {
		return Evidence{}, ErrInvalid
	}
	e.SHA256 = sha
	err := pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.LockRequirement(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNoRequirement
		} else if err != nil {
			return err
		}
		at, err := g.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		e.AddedBy, e.AddedAt = actor, at
		if e.ID, err = q.InsertEvidence(ctx, store.InsertEvidenceParams{RequirementID: id, Title: e.Title, Location: e.Location, Sha256: e.SHA256,
			AddedBy: actor, AddedAt: at}); err != nil {
			return err
		}
		return g.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: actor, Action: "compliance.evidence.added",
			EntityType: "compliance_requirement", EntityID: id, Details: map[string]any{"evidence": e.ID, "title": e.Title, "location": e.Location, "sha256": e.SHA256}})
	})
	return e, err
}

// Licences lists the licences, the soonest to expire first.
func (g *Register) Licences(ctx context.Context) ([]Licence, error) {
	rows, err := store.New(g.pool).ListLicences(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Licence, 0, len(rows))
	for _, l := range rows {
		out = append(out, licenceOf(l))
	}
	return out, nil
}

// LicenceHistory is a licence's kept changes, newest first.
func (g *Register) LicenceHistory(ctx context.Context, id string) ([]ChangeRecord, error) {
	rows, err := store.New(g.pool).LicenceChanges(ctx, id)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "22P02" {
		return nil, ErrNoLicence
	} else if err != nil {
		return nil, err
	}
	return history(rows)
}

// checkLicence trims and validates a licence as staff entered it.
func checkLicence(l *Licence) (store.InsertLicenceParams, error) {
	l.Name, l.Issuer, l.Reference = strings.TrimSpace(l.Name), strings.TrimSpace(l.Issuer), strings.TrimSpace(l.Reference)
	l.DocumentLocation, l.Notes = strings.TrimSpace(l.DocumentLocation), strings.TrimSpace(l.Notes)
	issued, ok1 := dateIn(l.IssuedOn)
	expires, ok2 := dateIn(l.ExpiresOn)
	sha, ok3 := optSHA(l.DocumentSHA256)
	if !ok1 || !ok2 || !ok3 || !text(l.Name, 200) || !text(l.Issuer, 200) || !fits(l.Reference, 200) || !fits(l.DocumentLocation, 500) ||
		!fits(l.Notes, 4000) || !slices.Contains(LicenceStatuses, l.Status) ||
		(issued.Valid && expires.Valid && !expires.Time.After(issued.Time)) {
		return store.InsertLicenceParams{}, ErrInvalid
	}
	l.IssuedOn, l.ExpiresOn, l.DocumentSHA256 = dateOut(issued), dateOut(expires), sha
	return store.InsertLicenceParams{Name: l.Name, Issuer: l.Issuer, Reference: l.Reference, Status: l.Status, IssuedOn: issued, ExpiresOn: expires,
		DocumentLocation: l.DocumentLocation, DocumentSha256: sha, Notes: l.Notes}, nil
}

// SaveLicence adds a licence (no id) or changes one, with a reason: the fields that change are kept and audited.
func (g *Register) SaveLicence(ctx context.Context, l Licence, reason, actor string) (Licence, error) {
	reason = strings.TrimSpace(reason)
	if !validActor(actor) || !text(reason, 1000) {
		return Licence{}, ErrInvalid
	}
	p, err := checkLicence(&l)
	if err != nil {
		return Licence{}, err
	}
	var out Licence
	err = pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		at, err := g.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		p.At, p.By = at, actor
		changes := map[string][2]any{}
		action := "compliance.licence.updated"
		if l.ID == "" {
			action = "compliance.licence.added"
			if l.ID, err = q.InsertLicence(ctx, p); err != nil {
				return err
			}
			changes["status"] = [2]any{"", l.Status}
			l.CreatedAt = at
		} else {
			cur, err := q.LockLicence(ctx, l.ID)
			var pe *pgconn.PgError
			if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
				return ErrNoLicence
			} else if err != nil {
				return err
			}
			was := licenceOf(cur)
			str := func(s *string) string {
				if s == nil {
					return ""
				}
				return *s
			}
			for f, v := range map[string][2]string{
				"name": {was.Name, l.Name}, "issuer": {was.Issuer, l.Issuer}, "reference": {was.Reference, l.Reference}, "status": {was.Status, l.Status},
				"issued_on": {str(was.IssuedOn), str(l.IssuedOn)}, "expires_on": {str(was.ExpiresOn), str(l.ExpiresOn)},
				"document_location": {was.DocumentLocation, l.DocumentLocation}, "document_sha256": {str(was.DocumentSHA256), str(l.DocumentSHA256)},
				"notes": {was.Notes, l.Notes},
			} {
				if v[0] != v[1] {
					changes[f] = [2]any{v[0], v[1]}
				}
			}
			if len(changes) == 0 {
				return ErrNoChange
			}
			if err := q.UpdateLicence(ctx, store.UpdateLicenceParams{Name: p.Name, Issuer: p.Issuer, Reference: p.Reference, Status: p.Status,
				IssuedOn: p.IssuedOn, ExpiresOn: p.ExpiresOn, DocumentLocation: p.DocumentLocation, DocumentSha256: p.DocumentSha256, Notes: p.Notes,
				At: at, By: actor, ID: l.ID}); err != nil {
				return err
			}
			l.CreatedAt = was.CreatedAt
		}
		raw, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		if err := q.InsertLicenceChange(ctx, store.InsertLicenceChangeParams{LicenceID: l.ID, Changes: raw, Reason: reason, ChangedBy: actor, At: at}); err != nil {
			return err
		}
		l.UpdatedAt, l.UpdatedBy = at, actor
		out = l
		return g.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: actor, Action: action, EntityType: "compliance_licence",
			EntityID: l.ID, Details: map[string]any{"changes": changes, "reason": reason}})
	})
	return out, err
}

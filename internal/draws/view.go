package draws

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
)

// Draw is what is known about a draw. RevealedSeed, the beacon and the certificate exist once it is conducted.
type Draw struct {
	ID              string          `json:"id"`
	Type            string          `json:"draw_type"`
	PeriodStart     string          `json:"period_start"`
	PeriodEnd       string          `json:"period_end"`
	Status          string          `json:"status"`
	SelectionMethod string          `json:"selection_method"` // drand or physical (ADR 0060)
	Reference       string          `json:"reference"`        // DLY-20261215, printed on slips and certificates
	FreezeAt        time.Time       `json:"freeze_at"`
	EntryListHash   string          `json:"entry_list_hash,omitempty"`
	SeedCommit      string          `json:"seed_commit,omitempty"`
	BeaconRound     int64           `json:"drand_round,omitempty"`
	RoundAt         *time.Time      `json:"drand_round_at,omitempty"`
	RevealedSeed    string          `json:"revealed_seed,omitempty"`
	Certificate     json.RawMessage `json:"certificate,omitempty"`
	CertificateHash string          `json:"certificate_hash,omitempty"`
	VoidedReason    string          `json:"voided_reason,omitempty"`
	RerunOf         string          `json:"rerun_of,omitempty"`
	// FallbackAt is when two officials had a physical draw drawn digitally instead (ADR 0061); FallbackBy is the round
	// after which it no longer can (a physical draw frozen with a sealed seed).
	FallbackAt     *time.Time `json:"fallback_at,omitempty"`
	FallbackReason string     `json:"fallback_reason,omitempty"`
	FallbackBy     *time.Time `json:"fallback_by,omitempty"`
	// the jackpot figures fixed at the freeze (ADR 0043)
	PoolBaseKES     *int64    `json:"pool_base_kes,omitempty"`
	PrizeFundKES    *int64    `json:"prize_fund_kes,omitempty"`
	CompanyShareKES *int64    `json:"company_share_kes,omitempty"`
	Entries         int       `json:"entries"`
	Signoffs        []Signoff `json:"signoffs"`
	Results         []Result  `json:"results"`
}

// Signoff is one official's step.
type Signoff struct {
	Step      string    `json:"step"`
	Official  string    `json:"official"`
	Signature string    `json:"attestation"`
	SignedAt  time.Time `json:"signed_at"`
}

// Result is one awarded rank: the winning ticket and its prize.
type Result struct {
	ID           string `json:"id"`
	Rank         int    `json:"rank"`
	AmountKES    int64  `json:"amount_kes"`
	EntryNo      int    `json:"entry_no"`
	TicketNumber string `json:"ticket_number"`
	TicketID     string `json:"ticket_id"`
	UserID       string `json:"user_id"`
}

// Get returns one draw with its sign-offs and results.
func (s *Service) Get(ctx context.Context, id string) (Draw, error) {
	q := store.New(s.pool)
	d, err := q.GetDraw(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return Draw{}, ErrNotFound
	}
	if err != nil {
		return Draw{}, err
	}
	out := Draw{ID: d.ID, Type: d.DrawType, PeriodStart: d.PeriodStart.Format(time.DateOnly), PeriodEnd: d.PeriodEnd.Format(time.DateOnly),
		Status: d.Status, SelectionMethod: d.SelectionMethod, FreezeAt: FreezeTime(d.PeriodEnd), EntryListHash: deref(d.EntryListHash), SeedCommit: deref(d.SeedCommit),
		BeaconRound: derefInt(d.BeaconRound), RevealedSeed: deref(d.RevealedSeed), Certificate: d.CertificateJson,
		CertificateHash: deref(d.CertificateHash), VoidedReason: deref(d.VoidedReason), RerunOf: deref(d.RerunOf),
		PoolBaseKES: d.PoolBaseKes, PrizeFundKES: d.PrizeFundKes, CompanyShareKES: d.CompanyShareKes,
		Signoffs: []Signoff{}, Results: []Result{}}
	if d.BeaconRound != nil {
		t := s.roundTime(d)
		out.RoundAt = &t
		if d.SelectionMethod == MethodPhysical && d.FallbackAt == nil && d.Status == "frozen" {
			out.FallbackBy = &t
		}
	}
	out.FallbackAt, out.FallbackReason = d.FallbackAt, deref(d.FallbackReason)
	if out.Reference, err = reference(ctx, q, d); err != nil {
		return Draw{}, err
	}
	n, err := q.EntryCount(ctx, d.ID)
	if err != nil {
		return Draw{}, err
	}
	out.Entries = int(n)
	signs, err := q.Signoffs(ctx, d.ID)
	if err != nil {
		return Draw{}, err
	}
	for _, so := range signs {
		out.Signoffs = append(out.Signoffs, Signoff{Step: so.Step, Official: so.Official, Signature: so.Signature, SignedAt: so.SignedAt})
	}
	results, err := q.Results(ctx, d.ID)
	if err != nil {
		return Draw{}, err
	}
	for _, r := range results {
		out.Results = append(out.Results, Result{ID: r.ID, Rank: int(r.PrizeRank), AmountKES: r.AmountKes, EntryNo: int(r.EntryNo),
			TicketNumber: r.TicketNumber, TicketID: r.TicketID, UserID: r.UserID})
	}
	return out, nil
}

// Published reports whether the draw's results are public: a drand draw's from its conduct (the certificate fixes
// them), a physical draw's only once two officials have approved them (ADR 0060).
func (d Draw) Published() bool {
	if d.SelectionMethod == MethodPhysical {
		return d.Status == "approved" || d.Status == "paid"
	}
	return d.Status == "conducted" || d.Status == "approved" || d.Status == "paid"
}

// Public is the draw as anyone may see it: a physical draw's results and certificate are withheld until published.
func (d Draw) Public() Draw {
	if d.SelectionMethod == MethodPhysical && !d.Published() {
		d.Results, d.Certificate, d.CertificateHash = []Result{}, nil, ""
	}
	return d
}

// ErrBadCursor is returned for a page cursor that is not a draw id.
var ErrBadCursor = errors.New("draws: bad cursor")

// Page is one page of the draw list. NextBefore continues it (pass it as before); empty on the last page.
type Page struct {
	Draws      []Draw
	NextBefore string
}

// List returns draws, newest period first and the latest draw first within a period, of one type or (drawType "")
// all. before is the id of the last draw of the previous page, or "". A cursor that is no draw's id gives an empty page.
func (s *Service) List(ctx context.Context, limit int, before, drawType string) (Page, error) {
	var cursor, typ *string
	if before != "" {
		cursor = &before
	}
	if drawType != "" {
		typ = &drawType
	}
	// one extra row tells whether another page exists
	ids, err := store.New(s.pool).ListDraws(ctx, store.ListDrawsParams{DrawType: typ, Before: cursor, MaxRows: int32(limit) + 1}) //nolint:gosec // callers pass small limits
	if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == "22P02" {                                                  // not a uuid
		return Page{}, ErrBadCursor
	}
	if err != nil {
		return Page{}, err
	}
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	page := Page{Draws: make([]Draw, 0, len(ids))}
	for _, id := range ids {
		d, err := s.Get(ctx, id)
		if err != nil {
			return Page{}, err
		}
		page.Draws = append(page.Draws, d)
	}
	if more {
		page.NextBefore = ids[len(ids)-1]
	}
	return page, nil
}

// CertificateOf returns a conducted draw's certificate exactly as it was hashed, with its hash.
func (s *Service) CertificateOf(ctx context.Context, id string) ([]byte, string, error) {
	d, err := store.New(s.pool).GetDraw(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if d.CertificateJson == nil || (d.SelectionMethod == MethodPhysical && d.Status != "approved" && d.Status != "paid") {
		return nil, "", ErrState
	}
	return d.CertificateJson, deref(d.CertificateHash), nil
}

// MyEntry is one of a player's entries in a draw: one of their tickets.
type MyEntry struct {
	EntryNo      int    `json:"entry_no"`
	TicketID     string `json:"ticket_id"`
	TicketNumber string `json:"ticket_number"`
}

// MyEntries is what a player can see of their part in a draw.
type MyEntries struct {
	DrawID  string    `json:"draw_id"`
	UserID  string    `json:"user_id"`
	Entries []MyEntry `json:"entries"`
	Prizes  []Result  `json:"prizes"`
}

// EntriesOf returns a player's own entries in a draw and any prize they won.
func (s *Service) EntriesOf(ctx context.Context, drawID, userID string) (MyEntries, error) {
	d, err := s.Get(ctx, drawID)
	if err != nil {
		return MyEntries{}, err
	}
	rows, err := store.New(s.pool).EntriesOf(ctx, store.EntriesOfParams{DrawID: d.ID, UserID: userID})
	if err != nil {
		return MyEntries{}, err
	}
	out := MyEntries{DrawID: d.ID, UserID: userID, Entries: make([]MyEntry, 0, len(rows)), Prizes: []Result{}}
	for _, e := range rows {
		out.Entries = append(out.Entries, MyEntry{EntryNo: int(e.EntryNo), TicketID: e.TicketID, TicketNumber: e.TicketNumber})
	}
	for _, r := range d.Public().Results {
		if r.UserID == userID {
			out.Prizes = append(out.Prizes, r)
		}
	}
	return out, nil
}

// ListEntry is one line of a draw's full entry list, the input that hashes to entry_list_hash.
type ListEntry struct {
	EntryNo      int    `json:"entry_no"`
	TicketNumber string `json:"ticket_number"`
	TicketID     string `json:"ticket_id"`
	UserID       string `json:"user_id"`
}

// EntryList returns a draw's full entry list in entry order (for the regulator and tools/verifier; never public).
func (s *Service) EntryList(ctx context.Context, drawID string) ([]ListEntry, error) {
	d, err := s.Get(ctx, drawID)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).Entries(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ListEntry, 0, len(rows))
	for _, e := range rows {
		out = append(out, ListEntry{EntryNo: int(e.EntryNo), TicketNumber: e.TicketNumber, TicketID: e.TicketID, UserID: e.UserID})
	}
	return out, nil
}

// Upcoming is a current period's draw as a player sees it before it is drawn.
type Upcoming struct {
	DrawID      string    `json:"draw_id"`
	DrawType    string    `json:"draw_type"`
	PeriodStart string    `json:"period_start"`
	PeriodEnd   string    `json:"period_end"`
	ClosesAt    time.Time `json:"closes_at"`
	DrawnAt     time.Time `json:"drawn_at"` // the 09:00 drand round after the period, as planned (a drand draw's)
	Entries     int       `json:"entries"`
	// SelectionMethod is the draw's (ADR 0060): a physical draw is drawn at its ceremony, not at drawn_at.
	SelectionMethod string `json:"selection_method"`
}

// Upcoming returns the current period of each draw type, with its entries so far.
func (s *Service) Upcoming(ctx context.Context) ([]Upcoming, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	today := NairobiDate(now)
	out := make([]Upcoming, 0, len(Types))
	for _, t := range Types {
		start, end, _ := Period(t, today)
		if t == "daily" {
			// after an early daily draw (sandbox, ADR 0053) tickets enter the next day's: show that one, as purchases do
			if start, end, err = DailyPeriodFrom(today, func(start time.Time) (*time.Time, time.Time, bool, error) {
				d, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: "daily", PeriodStart: start})
				if errors.Is(err, pgx.ErrNoRows) {
					return nil, time.Time{}, false, nil
				}
				return d.FrozenAt, d.PeriodEnd, err == nil, err
			}); err != nil {
				return nil, err
			}
		}
		u := Upcoming{DrawType: t, PeriodStart: start.Format(time.DateOnly), PeriodEnd: end.Format(time.DateOnly),
			ClosesAt: Cutoff(end), DrawnAt: at(end.AddDate(0, 0, 1), roundAt)}
		if d, err := q.LiveDraw(ctx, store.LiveDrawParams{DrawType: t, PeriodStart: start}); err == nil {
			u.DrawID, u.SelectionMethod = d.ID, d.SelectionMethod
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		} else if u.SelectionMethod, err = q.MethodInForce(ctx, t); err != nil { // not open yet: the method it will take
			return nil, err
		}
		n, err := q.PeriodTicketCount(ctx, store.PeriodTicketCountParams{DrawType: t, PeriodStart: start})
		if err != nil {
			return nil, err
		}
		u.Entries = int(n)
		out = append(out, u)
	}
	return out, nil
}

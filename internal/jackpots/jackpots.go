// Package jackpots shows the four progressive jackpots and records the company's manual funding of them (ADR 0043,
// ADR 0044). Every figure is computed from the ledger; no balance is stored anywhere it could be edited. Funding
// entries are recorded by a jackpot manager, are not verified against M-Pesa or a bank, and are reversed (never edited)
// when wrong.
package jackpots

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/jackpots/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Errors.
var (
	ErrPool           = errors.New("jackpots: unknown pool")
	ErrFundingType    = errors.New("jackpots: funding type is opening or additional")
	ErrSource         = errors.New("jackpots: funding source is mpesa, bank or other")
	ErrAmount         = errors.New("jackpots: the amount is a positive whole number of shillings")
	ErrFundedOn       = errors.New("jackpots: the funding date is required and cannot be in the future")
	ErrText           = errors.New("jackpots: the reference is at most 100 characters and the description at most 500")
	ErrReason         = errors.New("jackpots: a reason of 1 to 500 characters is required")
	ErrOperator       = errors.New("jackpots: the staff member is required")
	ErrIdempotencyKey = errors.New("jackpots: an idempotency key is required")
	ErrOpeningExists  = errors.New("jackpots: this pool already has an opening funding; record additional funding, or reverse the opening one first")
	ErrNotFound       = errors.New("jackpots: no such funding entry")
	ErrReversed       = errors.New("jackpots: this funding entry is already reversed")
	ErrInsufficient   = errors.New("jackpots: the pool's available balance is below the amount (it was already reserved or paid out)")
)

// Sources of manual funding.
var Sources = []string{"mpesa", "bank", "other"}

// Ledger posts journals.
type Ledger interface {
	Post(ctx context.Context, tx pgx.Tx, j ledger.Journal) (string, error)
}

// Service reads and funds the jackpots.
type Service struct {
	pool   *pgxpool.Pool
	clk    clock.Clock
	ledger Ledger
	audit  *audit.Writer
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, clk clock.Clock, l Ledger, aw *audit.Writer) *Service {
	return &Service{pool: pool, clk: clk, ledger: l, audit: aw}
}

func known(pool string) bool { return ledger.PoolAccount(pool) != "" }

// Overview is one jackpot's figures, all from the ledger.
type Overview struct {
	Pool               string `json:"pool"`
	OpeningFundingKES  int64  `json:"opening_funding_kes"`
	AdditionalFundKES  int64  `json:"additional_funding_kes"`
	FundingReversedKES int64  `json:"funding_reversed_kes"`
	ContributionsKES   int64  `json:"ticket_contributions_kes"`
	RefundedKES        int64  `json:"ticket_refunds_kes"`
	CarriedForwardKES  int64  `json:"carried_forward_kes"`
	ReservedTotalKES   int64  `json:"reserved_total_kes"` // ever reserved by frozen draws, net of releases
	AwardedKES         int64  `json:"awarded_kes"`
	CompanyShareKES    int64  `json:"company_share_kes"`
	PaidKES            int64  `json:"paid_kes"`
	AvailableKES       int64  `json:"available_kes"`   // PRIZE_POOL_*: the jackpot now
	ReservedKES        int64  `json:"reserved_kes"`    // PRIZE_RESERVED_*: held for draws not yet approved
	OutstandingKES     int64  `json:"outstanding_kes"` // PRIZES_PAYABLE_*: awarded, not yet paid
	NetKES             int64  `json:"net_kes"`         // available + reserved: what still belongs to the jackpot
	CurrentDraw        *Draw  `json:"current_draw,omitempty"`
}

// Draw is a jackpot's current draw.
type Draw struct {
	ID          string `json:"id"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	Status      string `json:"status"`
}

// Overviews returns the four jackpots.
func (s *Service) Overviews(ctx context.Context) ([]Overview, error) {
	q := store.New(s.pool)
	rows, err := q.PoolMovements(ctx)
	if err != nil {
		return nil, err
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	current, err := q.NextDraws(ctx, draws.NairobiDate(now))
	if err != nil {
		return nil, err
	}
	out := make([]Overview, 0, len(ledger.Pools))
	for _, p := range ledger.Pools {
		o := Overview{Pool: p}
		poolAcct, resAcct, payAcct := ledger.PoolAccount(p), ledger.ReservedAccount(p), ledger.PayableAccount(p)
		for _, m := range rows {
			signed := m.AmountKes
			if m.Direction == "D" {
				signed = -signed
			}
			switch m.Code {
			case poolAcct:
				o.AvailableKES += signed
				switch m.Kind {
				case "jackpot_funding_opening":
					o.OpeningFundingKES += m.AmountKes
				case "jackpot_funding_additional":
					o.AdditionalFundKES += m.AmountKes
				case "jackpot_funding_reversal":
					o.FundingReversedKES += m.AmountKes
				case "ticket_allocation":
					o.ContributionsKES += m.AmountKes
				case "ticket_refund":
					o.RefundedKES += m.AmountKes
				case "jackpot_carry_forward":
					o.CarriedForwardKES += m.AmountKes
				}
			case resAcct:
				o.ReservedKES += signed
				switch m.Kind {
				case "prize_reservation":
					o.ReservedTotalKES += m.AmountKes
				case "prize_reservation_release":
					o.ReservedTotalKES -= m.AmountKes
				}
			case payAcct:
				o.OutstandingKES += signed
				switch {
				case m.Kind == "prize_award":
					o.AwardedKES += m.AmountKes
				case m.Kind == "prize_payout" && m.Direction == "D":
					o.PaidKES += m.AmountKes
				case m.Kind == "prize_payout_failed" && m.Direction == "C":
					o.PaidKES -= m.AmountKes
				}
			}
		}
		for _, m := range rows { // the company's share is taken out of the reservation on approval
			if m.Code == resAcct && m.Kind == "prize_award" && m.Direction == "D" {
				o.CompanyShareKES += m.AmountKes
			}
		}
		o.CompanyShareKES -= o.AwardedKES
		o.NetKES = o.AvailableKES + o.ReservedKES
		for _, d := range current {
			if d.DrawType == p {
				o.CurrentDraw = &Draw{ID: d.ID, PeriodStart: d.PeriodStart.Format(time.DateOnly), PeriodEnd: d.PeriodEnd.Format(time.DateOnly), Status: d.Status}
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// Available returns each jackpot's available balance (what players see).
func (s *Service) Available(ctx context.Context) (map[string]int64, error) {
	q := store.New(s.pool)
	out := map[string]int64{}
	for _, p := range ledger.Pools {
		b, err := q.Balance(ctx, ledger.PoolAccount(p))
		if err != nil {
			return nil, err
		}
		out[p] = b
	}
	return out, nil
}

// Funding is one manually recorded funding entry.
type Funding struct {
	ID              string     `json:"id"`
	Pool            string     `json:"pool"`
	FundingType     string     `json:"funding_type"`
	AmountKES       int64      `json:"amount_kes"`
	Source          string     `json:"source"`
	Reference       string     `json:"reference,omitempty"`
	FundedOn        string     `json:"funded_on"`
	Description     string     `json:"description,omitempty"`
	EntryMethod     string     `json:"entry_method"` // always "manual"
	Verified        bool       `json:"independently_verified"`
	RecordedBy      string     `json:"recorded_by"`
	RecordedByName  string     `json:"recorded_by_name"`
	JournalID       string     `json:"journal_id"`
	CreatedAt       time.Time  `json:"created_at"`
	ReversedAt      *time.Time `json:"reversed_at,omitempty"`
	ReversalReason  string     `json:"reversal_reason,omitempty"`
	ReversedByName  string     `json:"reversed_by_name,omitempty"`
	ReversalJournal string     `json:"reversal_journal_id,omitempty"`
}

func val(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Service) funding(ctx context.Context, q *store.Queries, id string) (Funding, error) {
	r, err := q.GetFunding(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return Funding{}, ErrNotFound
	} else if err != nil {
		return Funding{}, err
	}
	return Funding{ID: r.ID, Pool: r.Pool, FundingType: r.FundingType, AmountKES: r.AmountKes, Source: r.Source, Reference: val(r.Reference),
		FundedOn: r.FundedOn.Format(time.DateOnly), Description: val(r.Description), EntryMethod: r.EntryMethod, RecordedBy: r.RecordedBy,
		RecordedByName: r.RecordedByName, JournalID: r.JournalID, CreatedAt: r.CreatedAt, ReversedAt: r.ReversedAt,
		ReversalReason: val(r.ReversalReason), ReversedByName: val(r.ReversedByName), ReversalJournal: val(r.ReversalJournalID)}, nil
}

// FundingInput is what a jackpot manager enters.
type FundingInput struct {
	Pool        string
	FundingType string
	AmountKES   int64
	Source      string
	Reference   string
	FundedOn    time.Time // a date
	Description string
}

// Operator is the staff member recording an entry.
type Operator struct {
	ID   string // "staff:<uuid>", as in every audit record
	Name string
}

func optText(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// lockPool serialises funding changes of one pool (the opening rule and the balance check).
func lockPool(ctx context.Context, tx pgx.Tx, pool string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('jackpots.pool'), hashtext($1))", pool)
	return err
}

// Fund records a manual funding entry and its journal in one transaction. The same key returns the same entry.
func (s *Service) Fund(ctx context.Context, in FundingInput, by Operator, key string) (Funding, error) {
	switch {
	case strings.TrimSpace(by.ID) == "":
		return Funding{}, ErrOperator
	case key == "" || len(key) > 200:
		return Funding{}, ErrIdempotencyKey
	case !known(in.Pool):
		return Funding{}, ErrPool
	case in.FundingType != ledger.FundingOpening && in.FundingType != ledger.FundingAdditional:
		return Funding{}, ErrFundingType
	case in.Source != "mpesa" && in.Source != "bank" && in.Source != "other":
		return Funding{}, ErrSource
	case in.AmountKES <= 0 || in.AmountKES > ledger.MaxAmountKES:
		return Funding{}, ErrAmount
	case in.FundedOn.IsZero():
		return Funding{}, ErrFundedOn
	case len([]rune(strings.TrimSpace(in.Reference))) > 100 || len([]rune(strings.TrimSpace(in.Description))) > 500:
		return Funding{}, ErrText
	}
	var id string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := lockPool(ctx, tx, in.Pool); err != nil {
			return err
		}
		if existing, err := q.FundingByKey(ctx, store.FundingByKeyParams{RecordedBy: by.ID, IdempotencyKey: key}); err == nil {
			id = existing
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		if in.FundedOn.After(draws.NairobiDate(now)) {
			return ErrFundedOn
		}
		if in.FundingType == ledger.FundingOpening {
			exists, err := q.LiveOpeningFunding(ctx, in.Pool)
			if err != nil {
				return err
			}
			if exists {
				return ErrOpeningExists
			}
		}
		if err := tx.QueryRow(ctx, "SELECT platform.uuid_v7()::text").Scan(&id); err != nil {
			return err
		}
		desc := "Manually recorded " + in.FundingType + " funding of the " + in.Pool + " jackpot (not independently verified)"
		if d := strings.TrimSpace(in.Description); d != "" {
			desc += ": " + d
		}
		j, err := ledger.JackpotFunding(id, in.Pool, in.FundingType, in.AmountKES, desc)
		if err != nil {
			return err
		}
		journal, err := s.ledger.Post(ctx, tx, j)
		if err != nil {
			return err
		}
		if _, err := q.InsertFunding(ctx, store.InsertFundingParams{ID: id, Pool: in.Pool, FundingType: in.FundingType, AmountKes: in.AmountKES,
			Source: in.Source, Reference: optText(in.Reference), FundedOn: in.FundedOn, Description: optText(in.Description),
			RecordedBy: by.ID, RecordedByName: by.Name, IdempotencyKey: key, JournalID: journal, CreatedAt: now}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: by.ID, Action: "jackpot.funding.record",
			EntityType: "jackpot_funding", EntityID: id, Details: map[string]any{"pool": in.Pool, "funding_type": in.FundingType,
				"amount_kes": in.AmountKES, "source": in.Source, "reference": strings.TrimSpace(in.Reference),
				"funded_on": in.FundedOn.Format(time.DateOnly), "entry_method": "manual", "independently_verified": false, "journal": journal}})
	})
	if err != nil {
		return Funding{}, err
	}
	return s.funding(ctx, store.New(s.pool), id)
}

// Reverse reverses a funding entry recorded by mistake. It is refused when the pool no longer holds the amount.
func (s *Service) Reverse(ctx context.Context, fundingID, reason string, by Operator) (Funding, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case strings.TrimSpace(by.ID) == "":
		return Funding{}, ErrOperator
	case reason == "" || len([]rune(reason)) > 500:
		return Funding{}, ErrReason
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		f, err := s.funding(ctx, q, fundingID)
		if err != nil {
			return err
		}
		if err := lockPool(ctx, tx, f.Pool); err != nil {
			return err
		}
		if f, err = s.funding(ctx, q, fundingID); err != nil {
			return err
		}
		if f.ReversedAt != nil {
			return ErrReversed
		}
		bal, err := q.Balance(ctx, ledger.PoolAccount(f.Pool))
		if err != nil {
			return err
		}
		if bal < f.AmountKES {
			return ErrInsufficient
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		j, err := ledger.JackpotFundingReversal(f.ID, f.Pool, f.AmountKES, "Reversal of manually recorded funding: "+reason)
		if err != nil {
			return err
		}
		journal, err := s.ledger.Post(ctx, tx, j)
		if err != nil {
			return err
		}
		if _, err := q.InsertReversal(ctx, store.InsertReversalParams{FundingID: f.ID, Reason: reason, RecordedBy: by.ID,
			RecordedByName: by.Name, JournalID: journal, CreatedAt: now}); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return ErrReversed
			}
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: by.ID, Action: "jackpot.funding.reverse",
			EntityType: "jackpot_funding", EntityID: f.ID, Details: map[string]any{"pool": f.Pool, "amount_kes": f.AmountKES,
				"reason": reason, "journal": journal}})
	})
	if err != nil {
		return Funding{}, err
	}
	return s.funding(ctx, store.New(s.pool), fundingID)
}

// FundingPage is a page of funding entries.
type FundingPage struct {
	Fundings   []Funding `json:"fundings"`
	NextBefore string    `json:"next_before,omitempty"`
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Fundings lists funding entries of one pool or (pool "") all, newest first.
func (s *Service) Fundings(ctx context.Context, pool string, limit int, before string) (FundingPage, error) {
	if pool != "" && !known(pool) {
		return FundingPage{}, ErrPool
	}
	q := store.New(s.pool)
	ids, err := q.ListFundings(ctx, store.ListFundingsParams{Pool: opt(pool), Before: opt(before), MaxRows: int32(limit + 1)}) //nolint:gosec // small
	if err != nil {
		return FundingPage{}, err
	}
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	p := FundingPage{Fundings: make([]Funding, 0, len(ids))}
	for _, id := range ids {
		f, err := s.funding(ctx, q, id)
		if err != nil {
			return FundingPage{}, err
		}
		p.Fundings = append(p.Fundings, f)
	}
	if more {
		p.NextBefore = ids[len(ids)-1]
	}
	return p, nil
}

// HistoryEntry is one movement on a jackpot's accounts.
type HistoryEntry struct {
	EntryID       string    `json:"entry_id"`
	At            time.Time `json:"at"`
	Kind          string    `json:"kind"`
	Account       string    `json:"account"`    // available, reserved or payable
	AmountKES     int64     `json:"amount_kes"` // signed: + into the account, - out of it
	ReferenceType string    `json:"reference_type"`
	ReferenceID   string    `json:"reference_id"`
	TicketNumber  string    `json:"ticket_number,omitempty"`
	DrawPeriod    string    `json:"draw_period_start,omitempty"`
	Source        string    `json:"funding_source,omitempty"`
	SourceRef     string    `json:"funding_reference,omitempty"`
	CreatedBy     string    `json:"created_by"`
	Description   string    `json:"description,omitempty"`
	JournalID     string    `json:"journal_id"`
}

// HistoryPage is a page of a jackpot's history.
type HistoryPage struct {
	Entries    []HistoryEntry `json:"entries"`
	NextBefore string         `json:"next_before,omitempty"`
}

// History returns a jackpot's movements, newest first, optionally of one journal kind.
func (s *Service) History(ctx context.Context, pool, kind string, limit int, before string) (HistoryPage, error) {
	if !known(pool) {
		return HistoryPage{}, ErrPool
	}
	rows, err := store.New(s.pool).PoolHistory(ctx, store.PoolHistoryParams{PoolCode: ledger.PoolAccount(pool),
		ReservedCode: ledger.ReservedAccount(pool), PayableCode: ledger.PayableAccount(pool), Kind: opt(kind), Before: opt(before),
		MaxRows: int32(limit + 1)}) //nolint:gosec // small
	if err != nil {
		return HistoryPage{}, err
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	p := HistoryPage{Entries: make([]HistoryEntry, 0, len(rows))}
	for _, r := range rows {
		amt := r.AmountKes
		if r.Direction == "D" {
			amt = -amt
		}
		acct := "available"
		switch r.Account {
		case ledger.ReservedAccount(pool):
			acct = "reserved"
		case ledger.PayableAccount(pool):
			acct = "payable"
		}
		by := r.RecordedBy
		if by == "" {
			by = createdBy(r.Kind)
		}
		p.Entries = append(p.Entries, HistoryEntry{EntryID: r.EntryID, At: r.CreatedAt, Kind: r.Kind, Account: acct, AmountKES: amt,
			ReferenceType: r.ReferenceType, ReferenceID: r.ReferenceID, TicketNumber: r.TicketNumber, DrawPeriod: r.DrawPeriodStart,
			Source: r.FundingSource, SourceRef: r.FundingReference, CreatedBy: by, Description: val(r.Description), JournalID: r.JournalID})
	}
	if more {
		p.NextBefore = rows[len(rows)-1].EntryID
	}
	return p, nil
}

// createdBy says who causes a movement that no staff member entered.
func createdBy(kind string) string {
	switch kind {
	case "ticket_allocation":
		return "ticket purchase"
	case "ticket_refund":
		return "ticket refund (staff)"
	case "prize_award", "jackpot_carry_forward":
		return "draw approval (two officials)"
	case "prize_payout", "prize_payout_failed":
		return "prize payout"
	}
	return "draw schedule"
}

// JournalLine is one entry of a journal.
type JournalLine struct {
	Account     string `json:"account"`
	AccountName string `json:"account_name"`
	AccountType string `json:"account_type"`
	Direction   string `json:"direction"`
	AmountKES   int64  `json:"amount_kes"`
	PlayerID    string `json:"player_id,omitempty"`
}

// JournalDetail is one ledger journal with its lines.
type JournalDetail struct {
	ID            string        `json:"id"`
	Kind          string        `json:"kind"`
	ReferenceType string        `json:"reference_type"`
	ReferenceID   string        `json:"reference_id"`
	Description   string        `json:"description,omitempty"`
	CreatedAt     time.Time     `json:"created_at"`
	Lines         []JournalLine `json:"lines"`
}

// ErrJournalNotFound is an unknown journal id.
var ErrJournalNotFound = errors.New("jackpots: no such journal")

// Journal returns one journal with its lines, for inspecting a movement.
func (s *Service) Journal(ctx context.Context, id string) (JournalDetail, error) {
	q := store.New(s.pool)
	j, err := q.Journal(ctx, id)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") {
		return JournalDetail{}, ErrJournalNotFound
	} else if err != nil {
		return JournalDetail{}, err
	}
	out := JournalDetail{ID: j.ID, Kind: j.Kind, ReferenceType: j.ReferenceType, ReferenceID: j.ReferenceID, Description: val(j.Description),
		CreatedAt: j.CreatedAt, Lines: []JournalLine{}}
	lines, err := q.JournalEntries(ctx, id)
	if err != nil {
		return JournalDetail{}, err
	}
	for _, l := range lines {
		out.Lines = append(out.Lines, JournalLine{Account: l.Code, AccountName: l.Name, AccountType: l.Type, Direction: l.Direction,
			AmountKES: l.AmountKes, PlayerID: val(l.UserID)})
	}
	return out, nil
}

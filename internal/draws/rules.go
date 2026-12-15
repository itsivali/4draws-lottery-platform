package draws

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

// PoolRule is a version of what a draw type pays out of its jackpot (ADR 0043).
type PoolRule struct {
	ID            string    `json:"id"`
	DrawType      string    `json:"draw_type"`
	Version       int       `json:"version"`
	PayoutBps     int       `json:"payout_bps"`
	CompanyBps    int       `json:"company_bps"`
	CarryBps      int       `json:"carry_forward_bps"` // what neither takes stays in the jackpot
	Weights       []int     `json:"weights"`
	EffectiveFrom time.Time `json:"effective_from"`
	Reason        string    `json:"reason"`
	CreatedBy     string    `json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
}

func toRule(r store.DrawsPoolRule) PoolRule {
	return PoolRule{ID: r.ID, DrawType: r.DrawType, Version: int(r.Version), PayoutBps: int(r.PayoutBps), CompanyBps: int(r.CompanyBps),
		CarryBps: BasisPoints - int(r.PayoutBps) - int(r.CompanyBps), Weights: ints(r.Weights), EffectiveFrom: r.EffectiveFrom,
		Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt}
}

// PoolRules lists every version of every draw type.
func (s *Service) PoolRules(ctx context.Context) ([]PoolRule, error) {
	rows, err := store.New(s.pool).ListPoolRules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PoolRule, len(rows))
	for i, r := range rows {
		out[i] = toRule(r)
	}
	return out, nil
}

// ErrPoolRule is an invalid pool rule version.
var ErrPoolRule = errors.New("draws: a pool rule needs a known draw type, payout and company shares of 0 to 10000 basis points " +
	"that together are at most 10000, 1 to 20 weights of 1 to 1000000, a reason, and a start that is not in the past")

// NewPoolRule adds a version of a draw type's pool rule from effectiveFrom on. Draws already frozen keep theirs.
func (s *Service) NewPoolRule(ctx context.Context, r PoolRule, operator, reason string, aw *audit.Writer) (PoolRule, error) {
	if err := r.check(operator, reason); err != nil {
		return PoolRule{}, err
	}
	var out PoolRule
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		out, err = InsertPoolRule(ctx, tx, now, r, operator, reason, aw)
		return err
	})
	return out, err
}

// check validates a pool rule version before it is written.
func (r PoolRule) check(operator, reason string) error {
	reason = strings.TrimSpace(reason)
	if ledger.PoolAccount(r.DrawType) == "" || r.PayoutBps < 0 || r.CompanyBps < 0 || r.PayoutBps+r.CompanyBps > BasisPoints ||
		len(r.Weights) == 0 || len(r.Weights) > 20 || reason == "" || len([]rune(reason)) > 500 || strings.TrimSpace(operator) == "" {
		return ErrPoolRule
	}
	for _, w := range r.Weights {
		if w < 1 || w > MaxWeight {
			return ErrPoolRule
		}
	}
	return nil
}

// InsertPoolRule writes a pool rule version inside tx (now is the transaction's clock) and records it in the audit
// trail. It takes the pool rules' lock, so concurrent versions are numbered one after the other. Callers that change
// the ticket split in the same transaction (tickets.SavePlan) use it so that both take effect together or not at all.
func InsertPoolRule(ctx context.Context, tx pgx.Tx, now time.Time, r PoolRule, operator, reason string, aw *audit.Writer) (PoolRule, error) {
	if err := r.check(operator, reason); err != nil {
		return PoolRule{}, err
	}
	reason = strings.TrimSpace(reason)
	if r.EffectiveFrom.Before(now) {
		return PoolRule{}, ErrPoolRule
	}
	weights := make([]int32, len(r.Weights))
	for i, w := range r.Weights {
		weights[i] = int32(w) //nolint:gosec // bounded by check
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('draws.pool_rules'))"); err != nil {
		return PoolRule{}, err
	}
	row, err := store.New(tx).InsertPoolRule(ctx, store.InsertPoolRuleParams{DrawType: r.DrawType, PayoutBps: int32(r.PayoutBps), //nolint:gosec // checked
		CompanyBps: int32(r.CompanyBps), Weights: weights, EffectiveFrom: r.EffectiveFrom, Reason: reason, CreatedBy: operator, CreatedAt: now}) //nolint:gosec // checked
	if err != nil {
		return PoolRule{}, err
	}
	out := toRule(row)
	err = aw.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "config.pool_rule", EntityType: "pool_rule",
		EntityID: out.ID, Details: map[string]any{"draw_type": out.DrawType, "version": out.Version, "payout_bps": out.PayoutBps,
			"company_bps": out.CompanyBps, "weights": out.Weights, "effective_from": out.EffectiveFrom, "reason": reason}})
	return out, err
}

// PoolRulesInForce is the pool rule version in force now for each draw type that has one.
func (s *Service) PoolRulesInForce(ctx context.Context) (map[string]PoolRule, error) {
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	out := make(map[string]PoolRule, len(Types))
	for _, t := range Types {
		r, err := q.PoolRuleAt(ctx, store.PoolRuleAtParams{DrawType: t, At: now})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		out[t] = toRule(r)
	}
	return out, nil
}

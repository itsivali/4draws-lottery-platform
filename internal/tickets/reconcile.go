package tickets

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/itsivali/4draws-lottery-platform/internal/tickets/store"
)

// Report is one ticket reconciliation run. Mismatches break an invariant between tickets, purchases, draws and the
// ledger; they must never happen (a bug or tampering: investigate).
type Report struct {
	RanAt      time.Time           `json:"ran_at"`
	OK         bool                `json:"ok"`
	Mismatches map[string][]string `json:"mismatches"`
	Totals     map[string]int64    `json:"totals"`
}

// Reconcile checks every ticket against its purchase, its four draws and its journals, stores the run and returns it.
func (s *Service) Reconcile(ctx context.Context) (Report, error) {
	r := Report{Mismatches: map[string][]string{}, Totals: map[string]int64{}}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY"); err != nil {
			return err
		}
		q := store.New(tx)
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		r.RanAt = now
		for name, f := range map[string]func(context.Context) ([]string, error){
			"tickets_without_journals":   q.RaffleTicketsWithoutJournals, // a purchase and an allocation journal each
			"allocation_mismatch":        q.RaffleAllocationMismatch,     // the split of the ticket's own version
			"refund_mismatch":            q.RefundedWithoutRefundJournal, // refunded exactly when a refund is journalled
			"tickets_without_four_draws": q.TicketsWithoutFourDraws,
			"purchase_quantity_mismatch": q.PurchaseQuantityMismatch,
		} {
			ids, err := f(ctx)
			if err != nil {
				return err
			}
			if len(ids) > 0 {
				r.Mismatches[name] = ids
			}
		}
		clearing, err := q.ClearingBalance(ctx)
		if err != nil {
			return err
		}
		if clearing != 0 {
			r.Mismatches["clearing_not_empty"] = []string{"TICKET_SALES_CLEARING holds " + kes(clearing)}
		}
		t, err := q.RaffleTotals(ctx)
		if err != nil {
			return err
		}
		r.Totals["tickets_paid"], r.Totals["tickets_refunded"], r.Totals["paid_kes"] = t.Paid, t.Refunded, t.PaidKes
		r.OK = len(r.Mismatches) == 0
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return Report{}, err
	}
	if err := store.New(s.pool).InsertReconciliationRun(ctx, store.InsertReconciliationRunParams{RanAt: r.RanAt, Ok: r.OK, Report: raw}); err != nil {
		return Report{}, err
	}
	if r.OK {
		slog.InfoContext(ctx, "ticket reconciliation clean", "totals", r.Totals)
	} else {
		slog.ErrorContext(ctx, "ticket reconciliation found mismatches", "mismatches", r.Mismatches, "totals", r.Totals)
	}
	return r, nil
}

func kes(n int64) string {
	b, _ := json.Marshal(n)
	return string(b) + " KES"
}

// ReconcileEvery is how often the ticket reconciliation runs.
const ReconcileEvery = 24 * time.Hour

// ReconcileArgs runs the daily ticket reconciliation.
type ReconcileArgs struct{}

// Kind implements river.JobArgs.
func (ReconcileArgs) Kind() string { return "tickets.reconcile" }

type reconcileWorker struct {
	river.WorkerDefaults[ReconcileArgs]
	svc *Service
}

func (w *reconcileWorker) Work(ctx context.Context, _ *river.Job[ReconcileArgs]) error {
	_, err := w.svc.Reconcile(ctx)
	return err
}

// AddWorkers registers the ticket job workers.
func AddWorkers(workers *river.Workers, svc *Service) {
	river.AddWorker(workers, &reconcileWorker{svc: svc})
}

// PeriodicJobs are the scheduled ticket jobs.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(ReconcileEvery),
			func() (river.JobArgs, *river.InsertOpts) { return ReconcileArgs{}, nil }, &river.PeriodicJobOpts{ID: "tickets.reconcile", RunOnStart: true}),
	}
}

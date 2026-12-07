package alerts

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Kinds of alert about complaints (ADR 0050).
const (
	KindComplaintUnacknowledged = "complaint.unacknowledged"
	KindComplaintLate           = "complaint.late"
)

// ComplaintsCheck warns about a complaint nobody acknowledged by its acknowledge-by time, and pages about one not
// answered by its answer-by time: the player is owed a written answer.
func ComplaintsCheck(pool *pgxpool.Pool, clk clock.Clock) Check {
	return Check{Name: "complaints", Kinds: []string{KindComplaintUnacknowledged, KindComplaintLate}, Run: func(ctx context.Context) ([]Alert, error) {
		now, err := clk.Now(ctx, pool)
		if err != nil {
			return nil, err
		}
		rows, err := store.New(pool).ComplaintsLate(ctx, now)
		if err != nil {
			return nil, err
		}
		out := make([]Alert, 0, len(rows))
		for _, c := range rows {
			details := map[string]any{"complaint": c.ID, "reference": c.Reference, "category": c.Category, "status": c.Status, "assigned_to": deref(c.AssignedTo),
				"acknowledge_by": c.AcknowledgeBy, "answer_by": c.AnswerBy}
			if c.AnswerBy.Before(now) {
				out = append(out, Alert{Kind: KindComplaintLate, Subject: c.ID, Severity: Page, Details: details,
					Summary: "Complaint " + c.Reference + " (" + c.Category + ") was due an answer " + ages(now.Sub(c.AnswerBy)) + " ago: answer the player or record why not"})
				continue
			}
			out = append(out, Alert{Kind: KindComplaintUnacknowledged, Subject: c.ID, Severity: Warn, Details: details,
				Summary: "Complaint " + c.Reference + " (" + c.Category + ") has waited " + ages(now.Sub(c.AcknowledgeBy)) + " past its acknowledgement time: acknowledge it"})
		}
		return out, nil
	}}
}

package alerts

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Kinds of the statement check (ADR 0065): each Nairobi day's M-Pesa money held against the uploaded statements.
const (
	// KindStatementMissing: the platform booked M-Pesa money on a day no uploaded statement covers (warn; page after
	// StatementPageAfter).
	KindStatementMissing = "statement.missing"
	// KindStatementCreditMissing: a credit with a receipt the statements covering its day do not show (page).
	KindStatementCreditMissing = "statement.credit_not_on_statement"
	// KindStatementNotCredited: money paid in on a statement that the platform knows nothing of (page).
	KindStatementNotCredited = "statement.paid_not_credited"
)

const (
	// StatementGrace is how long after a Nairobi day ends its statement is expected: by noon the next day.
	StatementGrace = 12 * time.Hour
	// StatementPageAfter is when a day still without a statement pages, counted from the day's end.
	StatementPageAfter = 60 * time.Hour
	// statementCompletion is how long after a prompt M-Pesa may complete it (payments' matchBefore): a credit is held
	// against the statements only once one reaches that far.
	statementCompletion = 2 * time.Hour
	// statementListed bounds the receipts an alert lists in its details.
	statementListed = 20
)

// StatementCheck holds the last StatementCheckDays Nairobi days (0: off), each once StatementGrace has passed since it
// ended, against the uploaded M-Pesa statements: a day with M-Pesa money and no statement warns, then pages; on a
// covered day, a credit the statement does not show pages, and so does money paid in that no player received and
// that is not in suspense. It reads only; an alert clears when the statement is uploaded or the money is settled.
func StatementCheck(pool *pgxpool.Pool, clk clock.Clock, th Thresholds) Check {
	return Check{Name: "statement", Kinds: []string{KindStatementMissing, KindStatementCreditMissing, KindStatementNotCredited}, Run: func(ctx context.Context) ([]Alert, error) {
		if th.StatementCheckDays <= 0 {
			return nil, nil
		}
		now, err := clk.Now(ctx, pool)
		if err != nil {
			return nil, err
		}
		n := clock.InNairobi(now)
		today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, clock.Nairobi)
		var days []time.Time // oldest first, each ended StatementGrace ago
		for i := th.StatementCheckDays; i >= 1; i-- {
			d := today.AddDate(0, 0, -i)
			if !now.Before(d.AddDate(0, 0, 1).Add(StatementGrace)) {
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return nil, nil
		}
		from, to := days[0], days[len(days)-1].AddDate(0, 0, 1)
		q := store.New(pool)
		files, err := q.StatementFilesOverlapping(ctx, from)
		if err != nil {
			return nil, err
		}
		credits, err := q.CreditsForStatement(ctx, store.CreditsForStatementParams{FromAt: from, ToAt: to})
		if err != nil {
			return nil, err
		}
		paid, err := q.StatementPaidInRows(ctx, store.StatementPaidInRowsParams{FromAt: from, ToAt: to})
		if err != nil {
			return nil, err
		}
		var reach time.Time // the last completion any statement shows
		for _, f := range files {
			if f.ToAt.After(reach) {
				reach = f.ToAt
			}
		}
		var out []Alert
		for _, d := range days {
			end := d.AddDate(0, 0, 1)
			key, label := d.Format("2006-01-02"), d.Format("Mon 2 Jan 2006")
			var booked, credited, paidIn int64
			var notOn, unknown []string
			var notOnKES, unknownKES int64
			for _, c := range credits {
				if c.CreatedAt.Before(d) || !c.CreatedAt.Before(end) {
					continue
				}
				booked++
				credited += c.AmountKes
				if !c.OnStatement && !c.CreatedAt.Add(statementCompletion).After(reach) {
					notOn = append(notOn, c.Receipt)
					notOnKES += c.AmountKes
				}
			}
			for _, r := range paid {
				if r.CompletedAt.Before(d) || !r.CompletedAt.Before(end) {
					continue
				}
				paidIn += r.PaidInKes
				if !r.Known {
					unknown = append(unknown, r.Receipt)
					unknownKES += r.PaidInKes
				}
			}
			totals := map[string]any{"day": key, "credited": booked, "credited_kes": credited, "statement_paid_in_kes": paidIn}
			if !coveredDay(files, d) {
				if booked == 0 {
					continue // no M-Pesa money that day: nothing to hold against a statement
				}
				sev := Warn
				if !now.Before(end.Add(StatementPageAfter)) {
					sev = Page
				}
				out = append(out, Alert{Kind: KindStatementMissing, Subject: key, Severity: sev,
					Summary: "No M-Pesa statement covers " + label + ": " + strconv.FormatInt(booked, 10) + " credit(s) of KES " +
						strconv.FormatInt(credited, 10) + " are unchecked. Export the day from the M-Pesa portal and import it (Back office → Payments)",
					Details: totals})
				continue
			}
			if len(notOn) > 0 {
				out = append(out, Alert{Kind: KindStatementCreditMissing, Subject: key, Severity: Page,
					Summary: strconv.Itoa(len(notOn)) + " credit(s) of KES " + strconv.FormatInt(notOnKES, 10) + " booked on " + label +
						" are not on the M-Pesa statement: the file is partial, or M-Pesa never paid them. Check each receipt",
					Details: withList(totals, "receipts", notOn, notOnKES)})
			}
			if len(unknown) > 0 {
				out = append(out, Alert{Kind: KindStatementNotCredited, Subject: key, Severity: Page,
					Summary: "M-Pesa received " + strconv.Itoa(len(unknown)) + " payment(s) of KES " + strconv.FormatInt(unknownKES, 10) + " on " + label +
						" that no player was credited for and that are not in suspense: credit or refund each from the statement import",
					Details: withList(totals, "receipts", unknown, unknownKES)})
			}
		}
		return out, nil
	}}
}

// coveredDay says whether an uploaded statement spans the Nairobi day d (its first and last completions fall on or
// around it). A partial file still counts: its gaps show up as credits not on the statement.
func coveredDay(files []store.StatementFilesOverlappingRow, d time.Time) bool {
	for _, f := range files {
		first, last := clock.InNairobi(f.FromAt), clock.InNairobi(f.ToAt)
		firstDay := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, clock.Nairobi)
		if !firstDay.After(d) && !last.Before(d) {
			return true
		}
	}
	return false
}

// withList copies the day's totals and adds the receipts (at most statementListed) and their sum.
func withList(totals map[string]any, key string, receipts []string, kes int64) map[string]any {
	out := make(map[string]any, len(totals)+3)
	for k, v := range totals {
		out[k] = v
	}
	out["count"], out["kes"] = len(receipts), kes
	if len(receipts) > statementListed {
		receipts = receipts[:statementListed]
	}
	out[key] = receipts
	return out
}

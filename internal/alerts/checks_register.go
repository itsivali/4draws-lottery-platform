package alerts

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts/store"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Kinds of alert about the compliance register (ADR 0049).
const (
	KindLicenceExpiring = "licence.expiring"
	KindLicenceExpired  = "licence.expired"
	KindReviewOverdue   = "compliance.review_overdue"
)

// LicenceWarnAhead is how long before a licence expires the register warns: time to renew.
const LicenceWarnAhead = 60 * 24 * time.Hour

// RegisterCheck watches the compliance register: a licence held that expires within LicenceWarnAhead warns, one past
// its expiry date pages (operating under an expired licence is an offence), and a requirement past its review date
// warns. Dates are Nairobi calendar days.
func RegisterCheck(pool *pgxpool.Pool, clk clock.Clock) Check {
	return Check{Name: "register", Kinds: []string{KindLicenceExpiring, KindLicenceExpired, KindReviewOverdue}, Run: func(ctx context.Context) ([]Alert, error) {
		now, err := clk.Now(ctx, pool)
		if err != nil {
			return nil, err
		}
		n := clock.InNairobi(now)
		today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
		q := store.New(pool)
		lic, err := q.LicencesExpiringBy(ctx, today.Add(LicenceWarnAhead))
		if err != nil {
			return nil, err
		}
		var out []Alert
		for _, l := range lic {
			days := int(l.ExpiresOn.Time.Sub(today).Hours() / 24)
			details := map[string]any{"licence": l.ID, "name": l.Name, "issuer": l.Issuer, "reference": l.Reference, "status": l.Status,
				"expires_on": l.ExpiresOn.Time.Format("2006-01-02")}
			if days < 0 {
				out = append(out, Alert{Kind: KindLicenceExpired, Subject: l.ID, Severity: Page, Details: details,
					Summary: l.Name + " expired " + strconv.Itoa(-days) + " days ago: renew it, or record it as expired and stop what it covers"})
				continue
			}
			out = append(out, Alert{Kind: KindLicenceExpiring, Subject: l.ID, Severity: Warn, Details: details,
				Summary: l.Name + " expires in " + strconv.Itoa(days) + " days (" + l.ExpiresOn.Time.Format("2 January 2006") + "): start the renewal"})
		}
		due, err := q.RequirementReviewsOverdue(ctx, today)
		if err != nil {
			return nil, err
		}
		for _, r := range due {
			who := r.Owner
			if who == "" {
				who = "its owner"
			}
			out = append(out, Alert{Kind: KindReviewOverdue, Subject: r.ID, Severity: Warn,
				Summary: r.ID + " was due for review on " + r.ReviewDue.Time.Format("2 January 2006") + ": " + who + " should review it",
				Details: map[string]any{"requirement": r.ID, "owner": r.Owner, "review_due": r.ReviewDue.Time.Format("2006-01-02")}})
		}
		return out, nil
	}}
}

package alerts

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/draws"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
)

// Kinds of alert about the four-draw numbering and physical draws (ADR 0060–0062). Each says, in its details, whether
// ticket sales, the publication of results and payouts must stop, which runbook applies and what evidence to keep.
const (
	// KindNumberingInconsistent: an entry counter, a number or a database guard is not what it must be.
	KindNumberingInconsistent = "numbering.inconsistent"
	// KindNumberingSalesRefused: the policy is four_distinct and the four draws are not all physical: every purchase
	// is refused.
	KindNumberingSalesRefused = "numbering.sales_refused"
	// KindManifestMismatch: an official's recomputation of a manifest did not match the recorded hash.
	KindManifestMismatch = "physical.manifest_mismatch"
	// KindBatchDiscrepancy: the officials' count of a print batch did not match the manifest.
	KindBatchDiscrepancy = "physical.batch_discrepancy"
	// KindExceptionOpen: a draw exception holds a physical draw.
	KindExceptionOpen = "physical.exception_open"
	// KindSelectionUnconfirmed: a recorded slip has waited too long for the second official.
	KindSelectionUnconfirmed = "physical.selection_unconfirmed"
)

// SelectionConfirmWarn and SelectionConfirmPage are how long a recorded slip may wait for its confirmation.
const (
	SelectionConfirmWarn = 10 * time.Minute
	SelectionConfirmPage = time.Hour
)

const physicalRunbook = "docs/runbooks/physical-draws.md"

// what each kind stops, for the details every alert of this file carries
func stops(sales, publication, payouts bool, runbook, evidence string) map[string]any {
	word := func(stop bool) string {
		if stop {
			return "stop"
		}
		return "continue"
	}
	return map[string]any{"sales": word(sales), "publication": word(publication), "payouts": word(payouts),
		"runbook": runbook, "evidence": evidence}
}

func with(base map[string]any, more map[string]any) map[string]any {
	for k, v := range more {
		base[k] = v
	}
	return base
}

// NumberingCheck pages while the four-draw numbering is inconsistent (stop sales and investigate) and while the
// four_distinct policy refuses every purchase although money may move (the draws are not all physical yet). readiness
// is draws.Service.Readiness with the operating mode filled in.
func NumberingCheck(readiness func(ctx context.Context) (draws.Readiness, error)) Check {
	return Check{Name: "numbering", Kinds: []string{KindNumberingInconsistent, KindNumberingSalesRefused}, Run: func(ctx context.Context) ([]Alert, error) {
		r, err := readiness(ctx)
		if err != nil {
			return nil, err
		}
		var codes []string
		for _, b := range r.Blockers {
			codes = append(codes, b.Code)
		}
		var out []Alert
		switch {
		case r.State == draws.InconsistentState:
			msgs := make([]string, 0, len(r.Blockers))
			for _, b := range r.Blockers {
				if b.Code == "counter_inconsistent" || b.Code == "database_guard" {
					msgs = append(msgs, b.Message)
				}
			}
			out = append(out, Alert{Kind: KindNumberingInconsistent, Subject: "numbering", Severity: Page,
				Summary: "Raffle numbering is inconsistent: stop ticket sales (Operating mode → pause tickets) and investigate. " +
					strings.Join(msgs, " "),
				Details: with(stops(true, true, false, physicalRunbook+" (before the first physical draw, step 6); incidents.md",
					"do not change the database: keep draws.entry_counters and tickets.ticket_draws as they are"),
					map[string]any{"blockers": codes})})
		case r.Policy == draws.PolicyFourDistinct && !r.SalesOpen && r.OperatingMode != "disabled" && hasCode(codes, "sales_refused"):
			s := "Ticket sales are refused: the numbering policy is four different numbers and the draws tickets enter now are not all physical."
			if r.EligibleFrom != nil {
				s += " They start again " + clock.InNairobi(*r.EligibleFrom).Format("Mon 2 Jan 15:04") + " Nairobi"
			}
			out = append(out, Alert{Kind: KindNumberingSalesRefused, Subject: "numbering", Severity: Page,
				Summary: s + ". See Live draw → Four-draw physical readiness.",
				Details: with(stops(true, false, false, physicalRunbook+" (before the first physical draw, steps 5–7)", "none"),
					map[string]any{"blockers": codes, "eligible_from": r.EligibleFrom})})
		}
		return out, nil
	}}
}

func hasCode(codes []string, c string) bool {
	for _, x := range codes {
		if x == c {
			return true
		}
	}
	return false
}

const (
	manifestMismatchSQL = `SELECT d.id::text, d.draw_type, d.period_start::text, c.checked_by, c.checked_at
FROM draws.draws d
JOIN draws.manifests m ON m.draw_id = d.id
JOIN LATERAL (SELECT * FROM draws.manifest_checks x WHERE x.manifest_id = m.id ORDER BY x.checked_at DESC, x.id DESC LIMIT 1) c ON true
WHERE d.selection_method = 'physical' AND d.status IN ('frozen','signed') AND NOT c.ok`
	batchDiscrepancySQL = `SELECT b.id::text, b.reference, d.id::text, d.draw_type, d.period_start::text, b.slip_count, coalesce(b.counted, 0),
       coalesce(b.missing, 0), coalesce(b.damaged, 0), coalesce(b.extra, 0), b.counted_at
FROM draws.print_batches b JOIN draws.draws d ON d.id = b.draw_id
WHERE b.status = 'discrepancy'`
	exceptionsOpenSQL = `SELECT x.id::text, x.kind, x.reported_by, x.reported_at, d.id::text, d.draw_type, d.period_start::text
FROM draws.draw_exceptions x JOIN draws.draws d ON d.id = x.draw_id
WHERE x.status = 'open'`
	selectionsPendingSQL = `SELECT s.id::text, s.seq, s.recorded_by, s.recorded_at, d.id::text, d.draw_type, d.period_start::text
FROM draws.physical_selections s JOIN draws.draws d ON d.id = s.draw_id
WHERE s.status = 'pending' AND s.recorded_at <= $1`
)

// PhysicalCheck watches the physical draws' controls: a manifest whose latest check did not match (page), a print
// batch whose count disagreed (warn), an open exception holding a draw (page), and a recorded slip waiting for its
// second official (warn after SelectionConfirmWarn, page after SelectionConfirmPage). Each clears when the draw moves
// on. Alerts name the draw, never a player.
func PhysicalCheck(pool *pgxpool.Pool, clk clock.Clock) Check {
	kinds := []string{KindManifestMismatch, KindBatchDiscrepancy, KindExceptionOpen, KindSelectionUnconfirmed}
	return Check{Name: "physical", Kinds: kinds, Run: func(ctx context.Context) ([]Alert, error) {
		now, err := clk.Now(ctx, pool)
		if err != nil {
			return nil, err
		}
		var out []Alert
		ref := func(typ, start string) string {
			t, err := time.Parse(time.DateOnly, start)
			if err != nil {
				return typ + " " + start
			}
			return draws.Reference(typ, t, 0)
		}

		rows, err := pool.Query(ctx, manifestMismatchSQL)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, typ, start, by string
			var at time.Time
			if err := rows.Scan(&id, &typ, &start, &by, &at); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, Alert{Kind: KindManifestMismatch, Subject: id, Severity: Page,
				Summary: "The " + ref(typ, start) + " manifest DID NOT MATCH its recorded hash: do not print or authorise this draw; open an incident",
				Details: with(stops(false, true, true, physicalRunbook+" (Entries, step 3); incidents.md",
					"the manifest file, the manifest check record and the database as it is"),
					map[string]any{"draw": id, "checked_by": by, "checked_at": at})})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}

		rows, err = pool.Query(ctx, batchDiscrepancySQL)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, batch, drawID, typ, start string
			var slips, counted, missing, damaged, extra int32
			var at *time.Time
			if err := rows.Scan(&id, &batch, &drawID, &typ, &start, &slips, &counted, &missing, &damaged, &extra, &at); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, Alert{Kind: KindBatchDiscrepancy, Subject: id, Severity: Warn,
				Summary: "Print batch " + batch + " of " + ref(typ, start) + " did not count true (" + itoa(counted) + " counted of " + itoa(slips) +
					"): it cannot be approved; recount, or revoke and reprint",
				Details: with(stops(false, true, false, physicalRunbook+" (Slips)", "the counted slips, sealed, with the count sheet"),
					map[string]any{"draw": drawID, "batch": id, "slips": slips, "counted": counted, "missing": missing, "damaged": damaged,
						"extra": extra, "counted_at": at})})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}

		rows, err = pool.Query(ctx, exceptionsOpenSQL)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, kind, by, drawID, typ, start string
			var at time.Time
			if err := rows.Scan(&id, &kind, &by, &at, &drawID, &typ, &start); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, Alert{Kind: KindExceptionOpen, Subject: id, Severity: Page,
				Summary: "The " + ref(typ, start) + " draw is held by a " + strings.ReplaceAll(kind, "_", " ") + " exception (open " +
					ages(now.Sub(at)) + "): a different official must resolve it",
				Details: with(stops(false, true, false, physicalRunbook+" (Exceptions)", "the slip, the recording and the exception record"),
					map[string]any{"draw": drawID, "exception": id, "kind": kind, "reported_by": by, "reported_at": at})})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}

		rows, err = pool.Query(ctx, selectionsPendingSQL, now.Add(-SelectionConfirmWarn))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, by, drawID, typ, start string
			var seq int32
			var at time.Time
			if err := rows.Scan(&id, &seq, &by, &at, &drawID, &typ, &start); err != nil {
				return nil, err
			}
			sev := Warn
			if now.Sub(at) >= SelectionConfirmPage {
				sev = Page
			}
			out = append(out, Alert{Kind: KindSelectionUnconfirmed, Subject: id, Severity: sev,
				Summary: "Slip " + itoa(seq) + " of " + ref(typ, start) + " has waited " + ages(now.Sub(at)) +
					" for a second official to confirm or reject it",
				Details: with(stops(false, true, false, physicalRunbook+" (The ceremony)", "the drawn slip, kept apart"),
					map[string]any{"draw": drawID, "selection": id, "seq": seq, "recorded_by": by, "recorded_at": at})})
		}
		return out, rows.Err()
	}}
}

func itoa(n int32) string { return strconv.Itoa(int(n)) }

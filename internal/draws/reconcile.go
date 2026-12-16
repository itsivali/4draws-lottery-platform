package draws

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/draws/store"
	"github.com/itsivali/4draws-lottery-platform/internal/ledger"
)

// Report is one draw reconciliation run. Mismatches break an invariant between entries, hashes, certificates, results
// and the jackpot ledger; they must never happen (a bug or tampering: investigate). Each lists the draws concerned.
type Report struct {
	RanAt      time.Time           `json:"ran_at"`
	OK         bool                `json:"ok"`
	Mismatches map[string][]string `json:"mismatches"`
	Totals     map[string]int64    `json:"totals"`
}

func (r *Report) flag(name, drawID, detail string) {
	r.Mismatches[name] = append(r.Mismatches[name], drawID+": "+detail)
}

// journalSums is what one kind of journal moved for one draw.
type journalSums struct {
	n                        int
	debits, payable, company int64
}

// Reconcile recomputes every fixed draw from what is stored, checks each jackpot's reserved and payable accounts, stores
// the run and returns it. Beacons are verified again offline; nothing is fetched.
func (s *Service) Reconcile(ctx context.Context) (Report, error) {
	r := Report{Mismatches: map[string][]string{}, Totals: map[string]int64{}}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// one consistent snapshot for every check
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY"); err != nil {
			return err
		}
		now, err := s.clk.Now(ctx, tx)
		if err != nil {
			return err
		}
		r.RanAt = now
		rows, err := q.DrawJournals(ctx)
		if err != nil {
			return err
		}
		journals := map[string]map[string]journalSums{}
		for _, j := range rows {
			if journals[j.DrawID] == nil {
				journals[j.DrawID] = map[string]journalSums{}
			}
			journals[j.DrawID][j.Kind] = journalSums{n: int(j.Journals), debits: j.AmountKes, payable: j.PayableKes, company: j.CompanyKes}
		}
		ids, err := q.DrawsToReconcile(ctx)
		if err != nil {
			return err
		}
		reserved := map[string]int64{}
		seen := map[string]bool{}
		for _, id := range ids {
			seen[id] = true
			d, err := q.GetDraw(ctx, id)
			if err != nil {
				return err
			}
			if err := s.reconcileDraw(ctx, q, d, journals[id], &r); err != nil {
				return fmt.Errorf("draw %s: %w", id, err)
			}
			if d.Status == "frozen" || d.Status == "signed" || d.Status == "conducted" {
				reserved[d.DrawType] += derefInt(d.PrizeFundKes) + derefInt(d.CompanyShareKes)
			}
		}
		for id := range journals {
			if !seen[id] {
				r.flag("journal_without_draw", id, "jackpot journals reference a draw that was never frozen")
			}
		}
		awarded, err := q.AwardedByType(ctx)
		if err != nil {
			return err
		}
		out, err := q.PrizesOutByType(ctx)
		if err != nil {
			return err
		}
		owed := map[string]int64{}
		for _, a := range awarded {
			owed[a.DrawType] += a.AwardedKes
		}
		for _, o := range out {
			owed[o.DrawType] -= o.GrossKes
		}
		for _, t := range Types {
			for _, c := range []struct {
				code string
				want int64
				what string
			}{
				{ledger.ReservedAccount(t), reserved[t], "reserved by draws not yet approved"},
				{ledger.PayableAccount(t), owed[t], "prizes awarded minus prizes paid out"},
			} {
				bal, err := q.AccountBalance(ctx, c.code)
				if err != nil {
					return err
				}
				r.Totals[c.code] = bal
				if bal != c.want {
					r.flag("jackpot_balance_mismatch", c.code, "balance "+kes(bal)+" != "+c.what+" "+kes(c.want))
				}
			}
			bal, err := q.AccountBalance(ctx, ledger.PoolAccount(t))
			if err != nil {
				return err
			}
			r.Totals[ledger.PoolAccount(t)] = bal
			if bal < 0 {
				r.flag("jackpot_negative", ledger.PoolAccount(t), "available balance "+kes(bal))
			}
		}
		r.Totals["draws_checked"] = int64(len(ids))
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
	if !r.OK {
		slog.ErrorContext(ctx, "draw reconciliation found mismatches", "mismatches", r.Mismatches, "totals", r.Totals)
	} else {
		slog.InfoContext(ctx, "draw reconciliation clean", "totals", r.Totals)
	}
	return r, nil
}

// reconcileDraw checks one fixed draw: entries, figures, journals, certificate and results.
func (s *Service) reconcileDraw(ctx context.Context, q *store.Queries, d store.DrawsDraw, js map[string]journalSums, r *Report) error {
	entries, err := q.Entries(ctx, d.ID)
	if err != nil {
		return err
	}
	r.Totals["entries_checked"] += int64(len(entries))
	physical := d.SelectionMethod == MethodPhysical
	if physical {
		// a physical draw: its manifest, batch, selections and certificate are checked against each other (ADR 0060)
		v, err := s.verifyTx(ctx, q, d.ID)
		if err != nil {
			return err
		}
		for _, c := range v.Checks {
			if !c.OK {
				r.flag("physical_records", d.ID, c.Check+": "+c.Detail)
			}
		}
		if err := s.reconcileFigures(ctx, q, d, js, r); err != nil || !FellBack(d) {
			return err
		}
		// drawn digitally from the manifest (ADR 0061): its certificate recomputes like a digital draw's
		users, numbers := make([]string, len(entries)), make([]string, len(entries))
		for i, e := range entries {
			users[i], numbers[i] = e.UserID, e.TicketNumber
		}
		return s.reconcileCertificate(ctx, q, d, r, entries, users, numbers)
	}
	h := sha256.New()
	users := make([]string, len(entries))
	numbers := make([]string, len(entries))
	for i, e := range entries {
		if int(e.EntryNo) != i+1 {
			r.flag("entry_numbering", d.ID, "entry "+strconv.Itoa(i+1)+" is numbered "+strconv.Itoa(int(e.EntryNo)))
			break
		}
		users[i], numbers[i] = e.UserID, e.TicketNumber
		_, _ = fmt.Fprintf(h, "%d|%s|%s|%s\n", e.EntryNo, e.TicketNumber, e.TicketID, e.UserID)
	}
	if hex.EncodeToString(h.Sum(nil)) != deref(d.EntryListHash) {
		r.flag("entry_list_hash_mismatch", d.ID, "the entries do not hash to the frozen entry list hash")
	}
	if err := s.reconcileFigures(ctx, q, d, js, r); err != nil {
		return err
	}
	return s.reconcileCertificate(ctx, q, d, r, entries, users, numbers)
}

// reconcileFigures checks a draw's pool figures, journals and results against its prize fund. A physical draw's
// certificate was checked with its records (verifyTx); a drand draw's follows (reconcileCertificate).
func (s *Service) reconcileFigures(ctx context.Context, q *store.Queries, d store.DrawsDraw, js map[string]journalSums, r *Report) error {
	// the figures follow from the base and the rule; the reservation and its outcome are journalled exactly once
	if d.PoolRuleID == nil {
		r.flag("pool_rule_missing", d.ID, "a frozen draw has no pool rule")
		return nil
	}
	rule, err := q.PoolRuleByID(ctx, *d.PoolRuleID)
	if err != nil {
		return err
	}
	fund, company := derefInt(d.PrizeFundKes), derefInt(d.CompanyShareKes)
	if f := Figures(derefInt(d.PoolBaseKes), rule.PayoutBps, rule.CompanyBps); f.PrizeFund != fund || f.CompanyShare != company {
		r.flag("pool_figures", d.ID, "prize fund and company share do not follow from the base and rule version "+strconv.Itoa(int(rule.Version)))
	}
	reserve := fund + company
	check := func(kind string, want bool, debits int64) {
		got := js[kind]
		switch {
		case want && (got.n != 1 || got.debits != debits):
			r.flag("journal_mismatch", d.ID, kind+": want one journal of "+kes(debits)+", found "+strconv.Itoa(got.n)+" of "+kes(got.debits))
		case !want && got.n > 0:
			r.flag("journal_mismatch", d.ID, kind+": not expected in state "+d.Status)
		}
	}
	check("prize_reservation", reserve > 0, reserve)
	check("prize_reservation_release", d.Status == "voided" && reserve > 0, reserve)
	approved := d.Status == "approved" || d.Status == "paid"

	results, err := q.Results(ctx, d.ID)
	if err != nil {
		return err
	}
	var awarded int64
	for _, res := range results {
		awarded += res.AmountKes
	}
	if awarded > fund {
		r.flag("prizes_exceed_fund", d.ID, "prizes "+kes(awarded)+" > fund "+kes(fund))
	}
	check("prize_award", approved && awarded+company > 0, awarded+company)
	if aw := js["prize_award"]; approved && (aw.payable != awarded || aw.company != company) {
		r.flag("journal_mismatch", d.ID, "prize_award: payable "+kes(aw.payable)+" / company "+kes(aw.company)+", want "+kes(awarded)+" / "+kes(company))
	}
	check("jackpot_carry_forward", approved && fund > awarded, fund-awarded)
	if d.CertificateJson == nil && len(results) > 0 {
		r.flag("results_vs_certificate", d.ID, "results exist without a certificate")
	}
	return nil
}

// reconcileCertificate recomputes a conducted drand draw's winners from its certificate and checks the results.
func (s *Service) reconcileCertificate(ctx context.Context, q *store.Queries, d store.DrawsDraw, r *Report, entries []store.EntriesRow, users, numbers []string) error {
	if d.CertificateJson == nil {
		return nil
	}
	if d.PoolRuleID == nil {
		return nil
	}
	rule, err := q.PoolRuleByID(ctx, *d.PoolRuleID)
	if err != nil {
		return err
	}
	fund, company := derefInt(d.PrizeFundKes), derefInt(d.CompanyShareKes)
	results, err := q.Results(ctx, d.ID)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(d.CertificateJson); hex.EncodeToString(sum[:]) != deref(d.CertificateHash) {
		r.flag("certificate_hash_mismatch", d.ID, "the stored certificate does not hash to certificate_hash")
	}
	var cert Certificate
	if err := json.Unmarshal(d.CertificateJson, &cert); err != nil {
		r.flag("certificate_unreadable", d.ID, err.Error())
		return nil
	}
	seed, err := hex.DecodeString(cert.RevealedSeed)
	if c := sha256.Sum256(seed); err != nil || hex.EncodeToString(c[:]) != deref(d.SeedCommit) {
		r.flag("seed_commit_mismatch", d.ID, "the revealed seed is not the one committed to at freeze")
	}
	if cert.DrawID != d.ID || cert.DrawType != d.DrawType || cert.EntryListHash != deref(d.EntryListHash) || cert.SeedCommit != deref(d.SeedCommit) ||
		cert.RevealedSeed != deref(d.RevealedSeed) || int64(cert.Beacon.Round) != derefInt(d.BeaconRound) || //nolint:gosec // rounds stay far below 2^63
		cert.Beacon.Randomness != deref(d.BeaconValue) || cert.Entries != len(entries) || cert.PoolBaseKES != derefInt(d.PoolBaseKes) ||
		cert.PrizeFundKES != fund || cert.CompanyShareKES != company || cert.PoolRuleVersion != int(rule.Version) ||
		!reflect.DeepEqual(cert.Weights, ints(rule.Weights)) {
		r.flag("certificate_vs_draw", d.ID, "the certificate disagrees with the draw, its rule or its entries")
	}
	if err := s.beacon.Verify(cert.Beacon); err != nil {
		r.flag("beacon_invalid", d.ID, err.Error())
	}
	wins, err := recompute(d.ID, cert, seed, users, numbers)
	if err == nil && FellBack(d) {
		wins = atEntryNumbers(wins, entryNos(entries))
	}
	switch {
	case errors.Is(err, errNotReproducible):
		r.flag("winners_not_reproducible", d.ID, err.Error())
	case err != nil:
		return err
	case !reflect.DeepEqual(certified(wins), cert.Prizes):
		r.flag("winners_not_reproducible", d.ID, "the winners recomputed from the certificate differ from the certified ones")
	}
	same := len(results) == len(cert.Prizes)
	for i, res := range results {
		if same {
			w := cert.Prizes[i]
			same = int(res.PrizeRank) == w.Rank && res.AmountKes == w.AmountKES && int(res.EntryNo) == w.EntryNo && res.TicketNumber == w.TicketNumber
		}
	}
	if !same {
		r.flag("results_vs_certificate", d.ID, "the result rows differ from the certified prizes")
	}
	return nil
}

// certified is what a certificate records of the wins: the winners' ids are left out.
func certified(wins []CertifiedWin) []CertifiedWin {
	out := make([]CertifiedWin, len(wins))
	for i, w := range wins {
		w.UserID = ""
		out[i] = w
	}
	return out
}

func kes(n int64) string { return strconv.FormatInt(n, 10) }

var errNotReproducible = errors.New("draws: not reproducible")

// recompute derives the winners again from the certificate and the stored entries.
func recompute(drawID string, cert Certificate, seed []byte, users, numbers []string) ([]CertifiedWin, error) {
	randomness, err := hex.DecodeString(cert.Beacon.Randomness)
	if err != nil || len(users) == 0 {
		return nil, fmt.Errorf("%w: no randomness or no entries", errNotReproducible)
	}
	ranks, err := Ranks(cert.PrizeFundKES, cert.Weights)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNotReproducible, err)
	}
	return Award(Key(randomness, seed, cert.EntryListHash, drawID), users, numbers, ranks), nil
}

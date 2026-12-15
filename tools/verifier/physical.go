package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// A physical draw's certificate (ADR 0060, certificate_version physical/v1): the winners were drawn by hand from printed
// slips. Nothing here can check the paper; what can be checked is that the digital records agree.
type physicalCertificate struct {
	Version         string `json:"certificate_version"`
	SelectionMethod string `json:"selection_method"`
	Environment     string `json:"environment"`
	DrawID          string `json:"draw_id"`
	DrawType        string `json:"draw_type"`
	PeriodStart     string `json:"period_start"`
	PeriodEnd       string `json:"period_end"`
	Reference       string `json:"reference"`
	Manifest        struct {
		Format      string `json:"format"`
		EntryCount  int    `json:"entry_count"`
		FirstNo     int    `json:"first_no"`
		LastNo      int    `json:"last_no"`
		NumberWidth int    `json:"number_width"`
		HashAlg     string `json:"hash_alg"`
		Hash        string `json:"manifest_hash"`
	} `json:"manifest"`
	PrintBatch struct {
		Reference    string `json:"reference"`
		PDFSHA256    string `json:"pdf_sha256"`
		SlipCount    int    `json:"slip_count"`
		CountedSlips int    `json:"counted_slips"`
		CountedBy    string `json:"counted_by"`
		ApprovedBy   string `json:"approved_by"`
	} `json:"print_batch"`
	Session struct {
		SlipsInDrum int    `json:"slips_in_drum"`
		PreparedBy  string `json:"prepared_by"`
		WitnessedBy string `json:"witnessed_by"`
	} `json:"session"`
	Authorisations []struct {
		Official string `json:"official"`
	} `json:"authorisations"`
	PoolBaseKES     int64   `json:"pool_base_kes"`
	PayoutBps       int64   `json:"payout_bps"`
	CompanyBps      int64   `json:"company_bps"`
	PrizeFundKES    int64   `json:"prize_fund_kes"`
	CompanyShareKES int64   `json:"company_share_kes"`
	Weights         []int64 `json:"weights"`
	Selections      []struct {
		Seq         int    `json:"seq"`
		EntryNo     string `json:"entry_no"`
		Outcome     string `json:"outcome"`
		Status      string `json:"status"`
		Rank        *int   `json:"rank"`
		RecordedBy  string `json:"recorded_by"`
		ConfirmedBy string `json:"confirmed_by"`
	} `json:"selections"`
	Prizes []struct {
		Rank         int    `json:"rank"`
		AmountKES    int64  `json:"amount_kes"`
		EntryNo      string `json:"entry_no"`
		TicketNumber string `json:"ticket_number"`
	} `json:"prizes"`
}

// manifestLine is one entry of a pm1 manifest.
type manifestLine struct {
	ticket, user string
}

// readManifest reads a pm1 manifest (GET /v1/staff/physical/draws/{id}/manifest), checks it is the one the certificate
// names, and returns its entries by number.
func readManifest(path string, c physicalCertificate) (map[int]manifestLine, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the file the user names on the command line
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != c.Manifest.Hash {
		return nil, mismatch("the manifest file does not hash to the certificate's manifest_hash %s", c.Manifest.Hash)
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	if !sc.Scan() {
		return nil, mismatch("the manifest is empty")
	}
	head := strings.Split(sc.Text(), "|")
	want := []string{"pm1", c.DrawID, c.DrawType, c.PeriodStart, c.PeriodEnd, c.Reference, "width=" + strconv.Itoa(c.Manifest.NumberWidth),
		"count=" + strconv.Itoa(c.Manifest.EntryCount)}
	if strings.Join(head, "|") != strings.Join(want, "|") {
		return nil, mismatch("the manifest's header %q is not this draw's", sc.Text())
	}
	out := map[int]manifestLine{}
	prev, first, last := 0, 0, 0
	for sc.Scan() {
		f := strings.Split(sc.Text(), "|")
		if len(f) != 7 || len(f[0]) != c.Manifest.NumberWidth || f[6] != "eligible" {
			return nil, mismatch("manifest line %q is not canonical", sc.Text())
		}
		n, err := strconv.Atoi(f[0])
		if err != nil || n <= prev {
			return nil, mismatch("manifest entry numbers are not strictly increasing at %q", f[0])
		}
		if first == 0 {
			first = n
		}
		prev, last = n, n
		out[n] = manifestLine{ticket: f[2], user: f[4]}
	}
	if len(out) != c.Manifest.EntryCount || first != c.Manifest.FirstNo || last != c.Manifest.LastNo {
		return nil, mismatch("the manifest holds %d entries %d..%d, the certificate says %d entries %d..%d", len(out), first, last,
			c.Manifest.EntryCount, c.Manifest.FirstNo, c.Manifest.LastNo)
	}
	return out, sc.Err()
}

// runPhysical checks a physical draw's certificate.
func runPhysical(raw []byte, manifestPath, pdfPath string, out io.Writer) error {
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format+"\n", a...) }
	var c physicalCertificate
	if err := json.Unmarshal(raw, &c); err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	if c.Version != "physical/v1" {
		return mismatch("unknown physical certificate version %q", c.Version)
	}
	say("physical draw %s (%s), certificate %s, environment %s", c.Reference, c.DrawID, c.Version, c.Environment)
	if c.Manifest.Format != "pm1" || c.Manifest.HashAlg != "sha256" || len(c.Manifest.Hash) != 64 || c.Manifest.EntryCount < 1 {
		return mismatch("the manifest reference is incomplete")
	}
	var manifest map[int]manifestLine
	if manifestPath != "" {
		var err error
		if manifest, err = readManifest(manifestPath, c); err != nil {
			return err
		}
		say("manifest ok: %d entries hash to %s", len(manifest), c.Manifest.Hash)
	}
	if pdfPath != "" {
		raw, err := os.ReadFile(pdfPath) //nolint:gosec // the file the user names on the command line
		if err != nil {
			return err
		}
		if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != c.PrintBatch.PDFSHA256 {
			return mismatch("the slip PDF does not hash to the print batch's pdf_sha256 %s", c.PrintBatch.PDFSHA256)
		}
		say("slip PDF ok: %s hashes to %s", c.PrintBatch.Reference, c.PrintBatch.PDFSHA256)
	}
	if c.PrintBatch.SlipCount != c.Manifest.EntryCount || c.PrintBatch.CountedSlips != c.PrintBatch.SlipCount || c.Session.SlipsInDrum != c.PrintBatch.SlipCount {
		return mismatch("slips: manifest %d, batch %d, counted %d, in the drum %d", c.Manifest.EntryCount, c.PrintBatch.SlipCount,
			c.PrintBatch.CountedSlips, c.Session.SlipsInDrum)
	}
	if c.PrintBatch.ApprovedBy == "" || c.PrintBatch.ApprovedBy == c.PrintBatch.CountedBy || c.Session.WitnessedBy == "" || c.Session.WitnessedBy == c.Session.PreparedBy {
		return mismatch("the batch approval or the drum's preparation was not by a second official")
	}
	officials := map[string]bool{}
	for _, a := range c.Authorisations {
		officials[a.Official] = true
	}
	if len(officials) < 2 {
		return mismatch("the draw was authorised by %d official(s), not two", len(officials))
	}
	say("records ok: %d slips counted and in the drum, two officials authorised", c.PrintBatch.SlipCount)

	if c.PoolBaseKES < 0 || c.PayoutBps < 0 || c.CompanyBps < 0 || c.PayoutBps+c.CompanyBps > 10_000 ||
		c.PoolBaseKES*c.PayoutBps/10_000 != c.PrizeFundKES || c.PoolBaseKES*c.CompanyBps/10_000 != c.CompanyShareKES {
		return mismatch("the prize fund or company share does not follow from the pool base and shares")
	}
	amounts, err := split(c.PrizeFundKES, c.Weights)
	if err != nil {
		return err
	}

	won := map[string]bool{}   // players holding a prize, by the order drawn (needs the manifest)
	drawn := map[string]bool{} // entries drawn (not rejected)
	ranks := map[int]string{}  // rank → entry
	prizes := map[int]string{} // from the prizes list
	for _, p := range c.Prizes {
		if p.Rank < 1 || p.Rank > len(amounts) || p.AmountKES != amounts[p.Rank-1] {
			return mismatch("prize rank %d of %d KES is not the fund split by weight", p.Rank, p.AmountKES)
		}
		prizes[p.Rank] = p.EntryNo
	}
	for i, s := range c.Selections {
		if s.Seq != i+1 || len(s.EntryNo) != c.Manifest.NumberWidth {
			return mismatch("selection %d is out of sequence or not a %d-digit number", s.Seq, c.Manifest.NumberWidth)
		}
		if s.Status == "rejected" {
			continue
		}
		if s.Status != "confirmed" || s.ConfirmedBy == "" || s.ConfirmedBy == s.RecordedBy {
			return mismatch("selection %d (%s) was not confirmed by a second official", s.Seq, s.EntryNo)
		}
		if drawn[s.EntryNo] {
			return mismatch("entry %s was drawn twice", s.EntryNo)
		}
		drawn[s.EntryNo] = true
		n, _ := strconv.Atoi(s.EntryNo)
		var line manifestLine
		if manifest != nil {
			var ok bool
			if line, ok = manifest[n]; !ok {
				return mismatch("selection %d names %s, which is not an entry of the manifest", s.Seq, s.EntryNo)
			}
		}
		switch s.Outcome {
		case "winner":
			if s.Rank == nil || ranks[*s.Rank] != "" || prizes[*s.Rank] != s.EntryNo {
				return mismatch("selection %d (%s) does not hold its prize once, as the prize list says", s.Seq, s.EntryNo)
			}
			ranks[*s.Rank] = s.EntryNo
			if manifest != nil {
				if won[line.user] {
					return mismatch("entry %s won although its player already held a prize in this draw", s.EntryNo)
				}
				won[line.user] = true
			}
		case "set_aside":
			if s.Rank != nil {
				return mismatch("set-aside selection %d holds a prize", s.Seq)
			}
			if manifest != nil && !won[line.user] {
				return mismatch("entry %s was set aside although its player held no prize yet", s.EntryNo)
			}
		default:
			return mismatch("selection %d has an unknown outcome %q", s.Seq, s.Outcome)
		}
	}
	if len(ranks) != len(prizes) {
		return mismatch("%d prizes listed, %d won by confirmed selections", len(prizes), len(ranks))
	}
	say("selections ok: %d prizes, each from a slip confirmed by a second official, no entry drawn twice", len(prizes))
	if manifest != nil {
		say("one prize per player ok; every set-aside slip belonged to a player already holding a prize")
	} else {
		say("pass -manifest (the official's manifest download) to check every drawn number is in the frozen manifest and one prize per player")
	}
	say("note: this checks that the digital records agree. It cannot prove how the slips were printed, counted, folded, mixed or drawn.")
	return nil
}

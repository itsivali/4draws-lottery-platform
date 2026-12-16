package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	bls12381 "github.com/drand/kyber-bls12381"
	"github.com/drand/kyber/sign/bdn"
)

// The drand quicknet chain, pinned here (never taken from the certificate): https://api.drand.sh/<hash>/info.
const (
	quicknetHash = "52db9ba70e0cc0f6eaf7803dd07447a1f5477735fd3f661792ba94600c84e971"
	quicknetKey  = "83cf0f2896adee7eb8b5f01fcad3912212c437e0073e911fb90022d3e760183c8c4b450b6a0a6c3ac6a5776a2d1064510d1fec758c921cc22b0e17e63aaf4bcb5ed66304de9cf809bd274ca73bab4af5a6e9c76a4bc09e76eae8991ef5ece45a"
)

type certificate struct {
	DrawID        string `json:"draw_id"`
	Entries       int    `json:"entries"`
	EntryListHash string `json:"entry_list_hash"`
	SeedCommit    string `json:"seed_commit"`
	RevealedSeed  string `json:"revealed_seed"`
	Beacon        struct {
		Round      uint64 `json:"round"`
		Randomness string `json:"randomness"`
		Signature  string `json:"signature"`
	} `json:"beacon"`
	ChainHash       string  `json:"drand_chain_hash"`
	PoolBaseKES     int64   `json:"pool_base_kes"`
	PayoutBps       int64   `json:"payout_bps"`
	CompanyBps      int64   `json:"company_bps"`
	PrizeFundKES    int64   `json:"prize_fund_kes"`
	CompanyShareKES int64   `json:"company_share_kes"`
	Weights         []int64 `json:"weights"`
	Prizes          []struct {
		Rank         int    `json:"rank"`
		Weight       int64  `json:"weight"`
		AmountKES    int64  `json:"amount_kes"`
		EntryNo      int    `json:"entry_no"`
		Position     int    `json:"position"` // a fallen-back physical draw's (ADR 0061): the pick among its entries
		TicketNumber string `json:"ticket_number"`
		UserID       string `json:"-"`
	} `json:"prizes"`
	// Fallback is present when a physical draw was drawn digitally instead (ADR 0061): its entries are its manifest's,
	// in number order, and entry_list_hash is the manifest's SHA-256.
	Fallback *struct {
		Reason      string `json:"reason"`
		ConfirmedAt string `json:"confirmed_at"`
	} `json:"fallback"`
}

// at is where a prize's entry was picked: its entry number, or for a fallen-back physical draw its position.
func (c certificate) at(i int) int {
	if c.Fallback != nil {
		return c.Prizes[i].Position
	}
	return c.Prizes[i].EntryNo
}

type entry struct {
	EntryNo      int    `json:"entry_no"`
	TicketNumber string `json:"ticket_number"`
	TicketID     string `json:"ticket_id"`
	UserID       string `json:"user_id"`
}

func mismatch(format string, a ...any) error { return fmt.Errorf("MISMATCH: "+format, a...) }

// runDraw checks a draw certificate: go run ./tools/verifier draw -certificate cert.json [-hash HEX] [-entries entries.jsonl]
func runDraw(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("verifier draw", flag.ContinueOnError)
	certPath := fs.String("certificate", "", "the certificate as downloaded from GET /v1/draws/{id}/certificate")
	wantHash := fs.String("hash", "", "the draw's certificate_hash (optional)")
	entriesPath := fs.String("entries", "", "the full entry list, one JSON object per line (optional; lotteryctl draws entries)")
	manifestPath := fs.String("manifest", "", "a physical draw's manifest file (optional; GET /v1/staff/physical/draws/{id}/manifest)")
	pdfPath := fs.String("pdf", "", "a physical draw's slip PDF (optional)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := os.ReadFile(*certPath)
	if err != nil {
		return err
	}
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format+"\n", a...) }
	if *wantHash != "" {
		if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != strings.ToLower(*wantHash) {
			return mismatch("the certificate does not hash to %s", *wantHash)
		}
		say("certificate hash ok")
	}
	// a physical draw's certificate says so; one without a selection method is a drand draw (every draw before ADR 0060)
	var method struct {
		SelectionMethod string `json:"selection_method"`
	}
	if err := json.Unmarshal(raw, &method); err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	if method.SelectionMethod == "physical_presenter" {
		return runPhysical(raw, *manifestPath, *pdfPath, out)
	}
	var c certificate
	if err := json.Unmarshal(raw, &c); err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	var entries []entry
	switch {
	case c.Fallback != nil:
		say("a physical draw drawn digitally instead (fallback): %q", c.Fallback.Reason)
		if *entriesPath != "" {
			return fmt.Errorf("a fallen-back physical draw's entries are its manifest: pass -manifest, not -entries")
		}
		if *manifestPath != "" {
			if entries, err = readFallbackManifest(*manifestPath, c); err != nil {
				return err
			}
			say("manifest ok: %d entries hash to %s; each prize names the entry at its position", len(entries), c.EntryListHash)
		}
	case *entriesPath != "":
		if entries, err = readEntries(*entriesPath, c); err != nil {
			return err
		}
		say("entry list ok: %d entries hash to %s", len(entries), c.EntryListHash)
	}

	if c.ChainHash != quicknetHash {
		return mismatch("the beacon is from chain %s, not quicknet", c.ChainHash)
	}
	if err := verifyBeacon(c.Beacon.Round, c.Beacon.Signature, c.Beacon.Randomness); err != nil {
		return err
	}
	say("beacon ok: quicknet round %d", c.Beacon.Round)
	seed, err := hex.DecodeString(c.RevealedSeed)
	if sum := sha256.Sum256(seed); err != nil || hex.EncodeToString(sum[:]) != c.SeedCommit {
		return mismatch("the revealed seed is not the one committed to at freeze")
	}
	say("seed commitment ok")

	if c.PoolBaseKES < 0 || c.PoolBaseKES > 1_000_000_000_000 || c.PayoutBps < 0 || c.CompanyBps < 0 || c.PayoutBps+c.CompanyBps > 10_000 {
		return mismatch("pool base %d or shares %d/%d out of range", c.PoolBaseKES, c.PayoutBps, c.CompanyBps)
	}
	if fund := c.PoolBaseKES * c.PayoutBps / 10_000; fund != c.PrizeFundKES {
		return mismatch("prize fund %d, but %d bp of the pool base %d is %d", c.PrizeFundKES, c.PayoutBps, c.PoolBaseKES, fund)
	}
	if company := c.PoolBaseKES * c.CompanyBps / 10_000; company != c.CompanyShareKES {
		return mismatch("company share %d, but %d bp of the pool base %d is %d", c.CompanyShareKES, c.CompanyBps, c.PoolBaseKES, company)
	}
	amounts, err := split(c.PrizeFundKES, c.Weights)
	if err != nil {
		return err
	}
	var ranks []int // the ranks worth something, in order
	for i, a := range amounts {
		if a > 0 {
			ranks = append(ranks, i)
		}
	}
	var total int64
	for i, p := range c.Prizes {
		if i >= len(ranks) || p.Rank != ranks[i]+1 || p.AmountKES != amounts[ranks[i]] || p.Weight != c.Weights[ranks[i]] {
			return mismatch("prize %d (rank %d, %d KES) is not the fund split by weight", i+1, p.Rank, p.AmountKES)
		}
		total += p.AmountKES
	}
	if total > c.PrizeFundKES {
		return mismatch("prizes %d exceed the prize fund %d", total, c.PrizeFundKES)
	}
	say("pool and prizes ok: base %d, prize fund %d (%d bp), company %d (%d bp), weights %v", c.PoolBaseKES, c.PrizeFundKES, c.PayoutBps,
		c.CompanyShareKES, c.CompanyBps, c.Weights)

	confirmed, unconfirmed, err := checkPicks(c, seed, entries)
	if err != nil {
		return err
	}
	say("winners ok: %d prizes are the algorithm's picks in rank order; skipped picks: %d confirmed, %d unconfirmed", len(c.Prizes), confirmed, unconfirmed)
	if entries == nil {
		say("certificates name winning entries, not players: pass -entries to check no player won twice and each skipped pick landed on a player who had already won")
	}
	return nil
}

// readEntries reads the entry list and checks it is the one the certificate's hash fixes.
func readEntries(path string, c certificate) ([]entry, error) {
	f, err := os.Open(path) //nolint:gosec // the user names the file to check
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var entries []entry
	h := sha256.New()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e entry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("entries line %d: %w", len(entries)+1, err)
		}
		if e.EntryNo != len(entries)+1 {
			return nil, mismatch("entry %d is numbered %d", len(entries)+1, e.EntryNo)
		}
		entries = append(entries, e)
		_, _ = fmt.Fprintf(h, "%d|%s|%s|%s\n", e.EntryNo, e.TicketNumber, e.TicketID, e.UserID)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(entries) != c.Entries {
		return nil, mismatch("%d entries, the certificate says %d", len(entries), c.Entries)
	}
	if hex.EncodeToString(h.Sum(nil)) != c.EntryListHash {
		return nil, mismatch("the entry list does not hash to the certificate's entry_list_hash")
	}
	return entries, nil
}

// verifyBeacon: a BLS signature on G1 of SHA-256(round as 8 big-endian bytes) under the pinned G2 key, and
// randomness = SHA-256(signature).
func verifyBeacon(round uint64, sigHex, randomness string) error {
	suite := bls12381.NewBLS12381Suite()
	pub := suite.G2().Point()
	key, _ := hex.DecodeString(quicknetKey)
	if err := pub.UnmarshalBinary(key); err != nil {
		return err
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil || round == 0 {
		return mismatch("the beacon's signature is not hex")
	}
	var r [8]byte
	binary.BigEndian.PutUint64(r[:], round)
	msg := sha256.Sum256(r[:])
	if err := bdn.NewSchemeOnG1(suite).Verify(pub, msg[:], sig); err != nil {
		return mismatch("the beacon's signature does not verify for round %d", round)
	}
	if sum := sha256.Sum256(sig); hex.EncodeToString(sum[:]) != strings.ToLower(randomness) {
		return mismatch("the beacon's randomness is not the SHA-256 of its signature")
	}
	return nil
}

// checkPicks replays the pick sequence: each prize must be the next pick that lands on a player who has not won.
// Without the entry list a skipped pick is confirmed only when it lands on an earlier winner's own entry.
func checkPicks(c certificate, seed []byte, entries []entry) (int, int, error) {
	randomness, err := hex.DecodeString(c.Beacon.Randomness)
	if err != nil || c.Entries < 1 {
		return 0, 0, mismatch("no randomness or no entries")
	}
	elh, err := hex.DecodeString(c.EntryListHash)
	if err != nil {
		return 0, 0, mismatch("entry_list_hash is not hex")
	}
	h := sha256.New()
	h.Write(randomness)
	h.Write(seed)
	h.Write(elh)
	h.Write([]byte(c.DrawID))
	key := h.Sum(nil)

	later := map[int]int{} // where a prize not reached yet was picked → its rank
	for i, p := range c.Prizes {
		if at := c.at(i); at < 1 || at > c.Entries {
			return 0, 0, mismatch("rank %d is certified at %d, outside 1..%d", p.Rank, at, c.Entries)
		}
		later[c.at(i)] = p.Rank
	}
	// who holds an entry: the entry list says; without it the entry stands for its holder
	who := func(no int, certified string) string {
		switch {
		case entries != nil:
			return entries[no-1].UserID
		case certified != "":
			return certified
		}
		return "entry:" + strconv.Itoa(no)
	}
	won := map[string]bool{}
	wonEntry := map[int]bool{}
	confirmed, unconfirmed := 0, 0
	r := 0
	for i := 0; r < len(c.Prizes); i++ {
		if i > 10*c.Entries+1000 {
			return 0, 0, mismatch("rank %d's pick %d is not among the picks", c.Prizes[r].Rank, c.at(r))
		}
		p := pick(key, i, uint64(c.Entries)) //nolint:gosec // a positive entry count
		prize := c.Prizes[r]
		switch {
		case p == c.at(r):
			u := who(p, prize.UserID)
			if won[u] {
				return 0, 0, mismatch("pick %d (entry %d) is certified for a player who already won", i, p)
			}
			if entries != nil && (entries[p-1].TicketNumber != prize.TicketNumber || (c.Fallback != nil && entries[p-1].EntryNo != prize.EntryNo)) {
				return 0, 0, mismatch("rank %d names ticket %s (entry %d), but pick %d is ticket %s (entry %d)", prize.Rank, prize.TicketNumber, prize.EntryNo, p,
					entries[p-1].TicketNumber, entries[p-1].EntryNo)
			}
			won[u], wonEntry[p] = true, true
			delete(later, p)
			r++
		case later[p] != 0:
			// that player had not won yet, so this pick would have given them the current rank
			return 0, 0, mismatch("pick %d landed on %d before rank %d went to %d", i, p, prize.Rank, c.at(r))
		case entries != nil:
			if !won[entries[p-1].UserID] {
				return 0, 0, mismatch("pick %d landed on %d, a player who had not won, but rank %d went to %d", i, p, prize.Rank, c.at(r))
			}
			confirmed++
		case wonEntry[p]:
			confirmed++
		default:
			unconfirmed++
		}
	}
	return confirmed, unconfirmed, nil
}

// pick: the first 64-bit big-endian word w of HMAC-SHA256(key, "pick:i:round") with w < 2^64 - (2^64 mod n), as
// entry w mod n + 1.
func pick(key []byte, i int, n uint64) int {
	rem := (^uint64(0)%n + 1) % n // 2^64 mod n
	for round := 0; ; round++ {
		m := hmac.New(sha256.New, key)
		_, _ = fmt.Fprintf(m, "pick:%d:%d", i, round)
		sum := m.Sum(nil)
		for j := 0; j < len(sum); j += 8 {
			if w := binary.BigEndian.Uint64(sum[j:]); rem == 0 || w <= ^uint64(0)-rem {
				return int(w%n) + 1 //nolint:gosec // below n
			}
		}
	}
}

// split divides total by the weights: each part rounded down, then one shilling each to the parts with the largest
// remainders, ties to the better rank; the parts sum to total.
func split(total int64, weights []int64) ([]int64, error) {
	if len(weights) == 0 || total < 0 || total > 1_000_000_000_000 {
		return nil, mismatch("no weights or a prize fund out of range")
	}
	var sum int64
	for _, w := range weights {
		if w <= 0 || w > 1_000_000 {
			return nil, mismatch("weight %d out of range", w)
		}
		sum += w
	}
	parts, rems := make([]int64, len(weights)), make([]int64, len(weights))
	var given int64
	for i, w := range weights {
		parts[i], rems[i] = total*w/sum, total*w%sum
		given += parts[i]
	}
	for left := total - given; left > 0; left-- {
		best := 0
		for i := range rems {
			if rems[i] > rems[best] {
				best = i
			}
		}
		parts[best]++
		rems[best] = -1
	}
	return parts, nil
}

// readFallbackManifest reads a fallen-back physical draw's pm1 manifest, checks it is the one its certificate hashes,
// and returns its entries in number order: entry i (from 1) is position i, carrying its own entry number.
func readFallbackManifest(path string, c certificate) ([]entry, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the user names the file to check
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != c.EntryListHash {
		return nil, mismatch("the manifest file does not hash to the certificate's entry_list_hash %s", c.EntryListHash)
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), "pm1|"+c.DrawID+"|") {
		return nil, mismatch("the manifest's header is not this draw's")
	}
	var out []entry
	prev := 0
	for sc.Scan() {
		f := strings.Split(sc.Text(), "|")
		n, err := strconv.Atoi(f[0])
		if len(f) != 7 || err != nil || n <= prev || f[6] != "eligible" {
			return nil, mismatch("manifest line %q is not canonical", sc.Text())
		}
		prev = n
		out = append(out, entry{EntryNo: n, TicketNumber: f[2], TicketID: f[3], UserID: f[4]})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) != c.Entries {
		return nil, mismatch("the manifest holds %d entries, the certificate says %d", len(out), c.Entries)
	}
	return out, nil
}

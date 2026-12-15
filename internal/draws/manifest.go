package draws

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Physical draws (ADR 0060): the entry numbers on the slips, the draw reference printed on them, and the frozen
// manifest whose hash fixes the entry list.

// Selection methods. A draw's method is fixed when it opens.
const (
	MethodDrand    = "drand"    // the server picks the winners from a sealed seed and a public drand round (ADR 0043)
	MethodPhysical = "physical" // a presenter draws printed slips from a drum; two officials record each (ADR 0060)
)

// Methods are the selection methods.
var Methods = []string{MethodDrand, MethodPhysical}

// Entry-number widths: six digits by default, wider only when a draw has more entries (never truncated).
const (
	MinEntryWidth = 6
	MaxEntryWidth = 8
	// MaxEntryNo is the largest entry number a draw can hold (the database refuses more).
	MaxEntryNo = 99_999_999
)

// ManifestFormat names the canonical manifest serialisation below; a new format gets a new name.
const ManifestFormat = "pm1"

// ManifestGenerator is written on each manifest: what produced it.
const ManifestGenerator = "4draws-api/draws.ManifestHash pm1"

// Errors about entry numbers and manifests.
var (
	ErrEntryNumber = errors.New("draws: not a valid entry number")
	ErrManifest    = errors.New("draws: the manifest is not consistent")
	ErrTooMany     = errors.New("draws: more entries than an entry number can hold")
)

// EntryWidth is how many digits a draw's entry numbers are shown with: MinEntryWidth, or the digits of the largest.
func EntryWidth(lastNo int) (int, error) {
	if lastNo < 0 || lastNo > MaxEntryNo {
		return 0, ErrTooMany
	}
	return max(len(strconv.Itoa(lastNo)), MinEntryWidth), nil
}

// FormatEntryNo writes n zero-padded to width. A number wider than width is written in full, never cut.
func FormatEntryNo(n, width int) string {
	s := strconv.Itoa(n)
	if len(s) >= width {
		return s
	}
	return strings.Repeat("0", width-len(s)) + s
}

// ParseEntryNo reads an announced entry number: exactly width digits (leading zeros included), between 1 and
// MaxEntryNo. Spaces around it are ignored; anything else is refused.
func ParseEntryNo(s string, width int) (int, error) {
	s = strings.TrimSpace(s)
	if len(s) != width || width < MinEntryWidth || width > MaxEntryWidth {
		return 0, ErrEntryNumber
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, ErrEntryNumber
		}
		n = n*10 + int(c-'0')
	}
	if n < 1 || n > MaxEntryNo {
		return 0, ErrEntryNumber
	}
	return n, nil
}

var referencePrefix = map[string]string{"daily": "DLY", "weekly": "WKY", "monthly": "MTH", "quarterly": "QTR"}

// Reference is a draw's official reference, printed on its slips and certificate: DLY-20261215, WKY-20261214 (the
// Monday), MTH-202612, QTR-2026Q4; a re-run of the same period adds -R1, -R2, …
func Reference(drawType string, periodStart time.Time, rerun int) string {
	var ref string
	switch drawType {
	case "daily", "weekly":
		ref = referencePrefix[drawType] + "-" + periodStart.Format("20060102")
	case "monthly":
		ref = "MTH-" + periodStart.Format("200601")
	case "quarterly":
		ref = "QTR-" + strconv.Itoa(periodStart.Year()) + "Q" + strconv.Itoa((int(periodStart.Month())-1)/3+1)
	default:
		ref = "DRW-" + periodStart.Format("20060102")
	}
	if rerun > 0 {
		ref += "-R" + strconv.Itoa(rerun)
	}
	return ref
}

// ManifestHeader is what a manifest says about its draw.
type ManifestHeader struct {
	DrawID      string
	DrawType    string
	PeriodStart string // YYYY-MM-DD
	PeriodEnd   string
	Reference   string
	Width       int
}

// ManifestEntry is one eligible entry as frozen: its number, the ticket behind it, the participation (the draw entry
// row) and when the ticket was paid for.
type ManifestEntry struct {
	EntryNo      int       `json:"entry_no"`
	EntryID      string    `json:"participation_id"`
	TicketNumber string    `json:"ticket_number"`
	TicketID     string    `json:"ticket_id"`
	UserID       string    `json:"user_id"`
	PaidAt       time.Time `json:"paid_at"`
}

// WriteManifest writes the canonical manifest (format pm1): a header line, then one line per entry in increasing
// entry-number order, every line ending in "\n", times in UTC to the microsecond:
//
//	pm1|<draw_id>|<draw_type>|<period_start>|<period_end>|<reference>|width=<w>|count=<n>
//	<entry_no, zero-padded to w>|<participation_id>|<ticket_number>|<ticket_id>|<user_id>|<paid_at>|eligible
//
// Entries must be in strictly increasing number order and fit the width; anything else is ErrManifest.
func WriteManifest(w io.Writer, h ManifestHeader, entries []ManifestEntry) error {
	if h.Width < MinEntryWidth || h.Width > MaxEntryWidth || len(entries) == 0 {
		return ErrManifest
	}
	for _, f := range []string{h.DrawID, h.DrawType, h.PeriodStart, h.PeriodEnd, h.Reference} {
		if f == "" || strings.ContainsAny(f, "|\n") {
			return ErrManifest
		}
	}
	if _, err := fmt.Fprintf(w, "%s|%s|%s|%s|%s|%s|width=%d|count=%d\n", ManifestFormat, h.DrawID, h.DrawType, h.PeriodStart,
		h.PeriodEnd, h.Reference, h.Width, len(entries)); err != nil {
		return err
	}
	prev := 0
	for _, e := range entries {
		if e.EntryNo <= prev || len(strconv.Itoa(e.EntryNo)) > h.Width {
			return ErrManifest
		}
		prev = e.EntryNo
		for _, f := range []string{e.EntryID, e.TicketNumber, e.TicketID, e.UserID} {
			if f == "" || strings.ContainsAny(f, "|\n") {
				return ErrManifest
			}
		}
		if _, err := fmt.Fprintf(w, "%s|%s|%s|%s|%s|%s|eligible\n", FormatEntryNo(e.EntryNo, h.Width), e.EntryID, e.TicketNumber,
			e.TicketID, e.UserID, e.PaidAt.UTC().Format("2006-01-02T15:04:05.000000Z")); err != nil {
			return err
		}
	}
	return nil
}

// ManifestHash is the SHA-256 of the canonical manifest, in hex.
func ManifestHash(h ManifestHeader, entries []ManifestEntry) (string, error) {
	sum := sha256.New()
	if err := WriteManifest(sum, h, entries); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

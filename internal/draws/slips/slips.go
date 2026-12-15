// Package slips writes the printable slips of a physical draw (ADR 0060): one slip per entry of the frozen manifest,
// on A4, behind a cover page of printing and handling instructions.
//
// The PDF is written by hand (PDF 1.4, the standard Helvetica fonts, nothing embedded, nothing compressed) so that it
// is exactly reproducible: the same batch always gives the same bytes, whatever the Go version. The hash recorded when a
// batch is generated can therefore be checked at every download by writing the file again. Each page's content stream
// carries /FourDrawsPage, so Extract can read the slips back and the batch can be checked against its manifest before
// anyone downloads it. The slips carry the entry number and the draw reference only: no ticket number, no player.
package slips

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Page geometry, in points (1/72 inch): A4, with margins wide enough for office printers.
const (
	pageW   = 595.28
	pageH   = 841.89
	marginX = 40.0
	gridTop = pageH - 64 // below the page header, outside every slip
	gridBot = 56.0       // above the page footer
)

// MaxSlips bounds one batch (the PDF is checked in memory before it is offered for download).
const MaxSlips = 200_000

// Layouts are the slips-per-page choices: columns × rows.
var Layouts = map[int][2]int{8: {2, 4}, 10: {2, 5}, 12: {3, 4}}

// DefaultPerPage is the layout used when none is chosen.
const DefaultPerPage = 10

// Errors.
var (
	ErrBatch    = errors.New("slips: the batch is not valid")
	ErrTooLarge = errors.New("slips: the batch has more slips than one PDF may hold")
	ErrNotOurs  = errors.New("slips: not a slip PDF written by this package")
)

// Batch is what a slip PDF is made from. Entries are the manifest's entry numbers in increasing order.
type Batch struct {
	DrawReference  string // DLY-20261215
	BatchReference string // PB-DLY-20261215-V1
	Version        int
	ManifestHash   string
	Width          int // digits of each entry number
	PerPage        int // 8, 10 or 12
	Sandbox        bool
	GeneratedAt    time.Time
	Entries        []int
}

// Info describes a written PDF.
type Info struct {
	Pages int   // the cover page included
	Slips int   // slips printed (exactly len(Entries))
	Bytes int64 // size of the file
}

// Pages is how many pages a batch takes: the cover, then the slip pages.
func Pages(slipCount, perPage int) int { return 1 + (slipCount+perPage-1)/perPage }

func (b Batch) validate() error {
	if _, ok := Layouts[b.PerPage]; !ok || b.Width < 1 || b.Width > 8 || len(b.Entries) == 0 || b.Version < 1 {
		return ErrBatch
	}
	if len(b.Entries) > MaxSlips {
		return ErrTooLarge
	}
	for _, s := range []string{b.DrawReference, b.BatchReference, b.ManifestHash} {
		if s == "" || !printable(s) {
			return ErrBatch
		}
	}
	prev := 0
	for _, n := range b.Entries {
		if n <= prev || len(strconv.Itoa(n)) > b.Width {
			return ErrBatch
		}
		prev = n
	}
	return nil
}

func printable(s string) bool {
	for _, c := range s {
		if c < 32 || c > 126 {
			return false
		}
	}
	return true
}

// Number writes n zero-padded to width (never cut).
func Number(n, width int) string {
	s := strconv.Itoa(n)
	if len(s) >= width {
		return s
	}
	return strings.Repeat("0", width-len(s)) + s
}

// counter counts what is written through it, for the cross-reference offsets.
type counter struct {
	w *bufio.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// f formats a coordinate with two decimals and no trailing zeros, the same way every time.
func f(x float64) string {
	s := strconv.FormatFloat(x, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

// esc escapes a PDF literal string (ASCII only: anything else becomes '?').
func esc(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == '(' || c == ')' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c < 32 || c > 126:
			b.WriteByte('?')
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// text draws s with its left end at x.
func text(b *strings.Builder, font string, size, x, y float64, s string) {
	fmt.Fprintf(b, "BT /%s %s Tf %s %s Td (%s) Tj ET\n", font, f(size), f(x), f(y), esc(s))
}

// centred draws s centred on cx.
func centred(b *strings.Builder, font string, size, cx, y float64, s string) {
	text(b, font, size, cx-width(font, s)*size/2000, y, s)
}

// Write writes the batch's PDF to w.
func Write(w io.Writer, b Batch) (Info, error) {
	if err := b.validate(); err != nil {
		return Info{}, err
	}
	cols, rows := Layouts[b.PerPage][0], Layouts[b.PerPage][1]
	cellW := (pageW - 2*marginX) / float64(cols)
	cellH := (gridTop - gridBot) / float64(rows)
	pages := Pages(len(b.Entries), b.PerPage)

	bw := bufio.NewWriterSize(w, 64<<10)
	out := &counter{w: bw}
	// objects: 1 catalog, 2 pages, 3 Helvetica, 4 Helvetica-Bold, 5 the slip form, 6 info; page i (0 = cover) is
	// 7+2i with its content 8+2i
	total := 6 + 2*pages
	offsets := make([]int64, total+1)
	obj := func(n int, body string) error {
		offsets[n] = out.n
		_, err := fmt.Fprintf(out, "%d 0 obj\n%s\nendobj\n", n, body)
		return err
	}
	stream := func(n int, dict, content string) error {
		offsets[n] = out.n
		_, err := fmt.Fprintf(out, "%d 0 obj\n<< /Length %d%s >>\nstream\n%s\nendstream\nendobj\n", n, len(content), dict, content)
		return err
	}
	if _, err := io.WriteString(out, "%PDF-1.4\n%\xe2\xe3\xcf\xd3\n"); err != nil {
		return Info{}, err
	}
	if err := obj(1, "<< /Type /Catalog /Pages 2 0 R >>"); err != nil {
		return Info{}, err
	}
	kids := make([]string, pages)
	for i := range pages {
		kids[i] = strconv.Itoa(7+2*i) + " 0 R"
	}
	if err := obj(2, "<< /Type /Pages /Kids ["+strings.Join(kids, " ")+"] /Count "+strconv.Itoa(pages)+" >>"); err != nil {
		return Info{}, err
	}
	if err := obj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"); err != nil {
		return Info{}, err
	}
	if err := obj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>"); err != nil {
		return Info{}, err
	}
	if err := stream(5, " /Type /XObject /Subtype /Form /BBox [0 0 "+f(cellW)+" "+f(cellH)+"] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >>",
		slipForm(b, cellW, cellH)); err != nil {
		return Info{}, err
	}
	title := "4DRAWS physical draw slips " + b.DrawReference + " " + b.BatchReference
	if err := obj(6, "<< /Title ("+esc(title)+") /Producer (4draws slips pm1) >>"); err != nil {
		return Info{}, err
	}
	resources := "/Resources << /Font << /F1 3 0 R /F2 4 0 R >> /XObject << /Slip 5 0 R >> >>"
	for i := range pages {
		if err := obj(7+2*i, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 "+f(pageW)+" "+f(pageH)+"] "+resources+" /Contents "+strconv.Itoa(8+2*i)+" 0 R >>"); err != nil {
			return Info{}, err
		}
		var content string
		if i == 0 {
			content = cover(b, pages)
		} else {
			from := (i - 1) * b.PerPage
			content = slipPage(b, i+1, pages, b.Entries[from:min(from+b.PerPage, len(b.Entries))], cols, rows, cellW, cellH)
		}
		if err := stream(8+2*i, " /FourDrawsPage "+strconv.Itoa(i+1), content); err != nil {
			return Info{}, err
		}
	}
	xref := out.n
	var x strings.Builder
	fmt.Fprintf(&x, "xref\n0 %d\n0000000000 65535 f \n", total+1)
	for n := 1; n <= total; n++ {
		fmt.Fprintf(&x, "%010d 00000 n \n", offsets[n])
	}
	fmt.Fprintf(&x, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", total+1, xref)
	if _, err := io.WriteString(out, x.String()); err != nil {
		return Info{}, err
	}
	if err := bw.Flush(); err != nil {
		return Info{}, err
	}
	return Info{Pages: pages, Slips: len(b.Entries), Bytes: out.n}, nil
}

// slipForm is what every slip has besides its number, drawn once and placed in each cell.
func slipForm(b Batch, w, h float64) string {
	var s strings.Builder
	s.WriteString("0 g\n")
	centred(&s, "F2", 9, w/2, h-20, "4DRAWS - OFFICIAL PHYSICAL RAFFLE")
	centred(&s, "F1", 8, w/2, h-33, "ENTRY NUMBER")
	centred(&s, "F1", 8.5, w/2, 14, "DRAW REF: "+b.DrawReference)
	if b.Sandbox {
		centred(&s, "F2", 7, w/2, 26, "SANDBOX PRACTICE - NOT VALID")
	}
	return strings.TrimRight(s.String(), "\n")
}

// numberSize is the largest type for an entry number that fits its slip with room to fold.
func numberSize(width int, w, h float64) float64 {
	return min(0.8*w/(float64(width)*0.556), 0.42*h, 64)
}

func slipPage(b Batch, page, pages int, entries []int, cols, rows int, w, h float64) string {
	var s strings.Builder
	header := "DRAW " + b.DrawReference + " | BATCH " + b.BatchReference + " | MANIFEST " + b.ManifestHash[:12] + " | PAGE " + strconv.Itoa(page) + " OF " + strconv.Itoa(pages)
	if b.Sandbox {
		header = "SANDBOX | " + header
	}
	s.WriteString("0 g\n")
	text(&s, "F1", 7.5, marginX, pageH-36, header)
	first, last := Number(entries[0], b.Width), Number(entries[len(entries)-1], b.Width)
	text(&s, "F1", 7.5, marginX, 30, "Cut along the dashed lines only. This page: entries "+first+" to "+last+", "+strconv.Itoa(len(entries))+" slips.")
	size := numberSize(b.Width, w, h)
	for i := range cols * rows {
		col, row := i%cols, i/cols
		x, y := marginX+float64(col)*w, gridTop-float64(row+1)*h
		if i >= len(entries) {
			// no slip here: greyed and crossed so that nobody cuts a blank slip out of it
			fmt.Fprintf(&s, "q 0.85 g %s %s %s %s re f Q\n", f(x), f(y), f(w), f(h))
			fmt.Fprintf(&s, "q 0.6 G 0.5 w %s %s m %s %s l S %s %s m %s %s l S Q\n", f(x), f(y), f(x+w), f(y+h), f(x), f(y+h), f(x+w), f(y))
			centred(&s, "F2", 9, x+w/2, y+h/2-3, "UNUSED - NO SLIP - DO NOT CUT")
			continue
		}
		fmt.Fprintf(&s, "q 1 0 0 1 %s %s cm /Slip Do Q\n", f(x), f(y))
		n := Number(entries[i], b.Width)
		centred(&s, "F2", size, x+w/2, y+h/2-size*0.36, n)
	}
	// the cut lines: every edge of every slip, dashed; none crosses a number
	used := len(entries)
	s.WriteString("q 0 G 0.6 w [4 3] 0 d\n")
	for i := range used {
		col, row := i%cols, i/cols
		x, y := marginX+float64(col)*w, gridTop-float64(row+1)*h
		fmt.Fprintf(&s, "%s %s %s %s re S\n", f(x), f(y), f(w), f(h))
	}
	s.WriteString("Q")
	return s.String()
}

func cover(b Batch, pages int) string {
	var s strings.Builder
	s.WriteString("0 g\n")
	y := pageH - 80
	line := func(font string, size float64, str string, gap float64) {
		text(&s, font, size, 56, y, str)
		y -= gap
	}
	line("F2", 18, "4DRAWS - OFFICIAL PHYSICAL RAFFLE", 26)
	line("F2", 13, "Print batch: slips for the physical draw", 30)
	if b.Sandbox {
		line("F2", 13, "SANDBOX PRACTICE BATCH - NOT VALID FOR A REAL DRAW", 26)
	}
	first, last := Number(b.Entries[0], b.Width), Number(b.Entries[len(b.Entries)-1], b.Width)
	for _, kv := range [][2]string{
		{"Draw reference", b.DrawReference},
		{"Batch reference", b.BatchReference},
		{"Batch version", "v" + strconv.Itoa(b.Version)},
		{"Slips in this batch", strconv.Itoa(len(b.Entries)) + " slips"},
		{"Entry numbers", first + " to " + last + " (" + strconv.Itoa(b.Width) + " digits)"},
		{"Slips per page", strconv.Itoa(b.PerPage) + " per page"},
		{"Pages", strconv.Itoa(pages) + " (this cover and " + strconv.Itoa(pages-1) + " pages of slips)"},
		{"Generated (UTC)", b.GeneratedAt.UTC().Format("2006-01-02 15:04:05")},
		{"Manifest SHA-256", b.ManifestHash[:32]},
		{"", b.ManifestHash[32:]},
	} {
		if kv[0] != "" {
			text(&s, "F1", 10.5, 56, y, kv[0])
		}
		text(&s, "F2", 10.5, 200, y, kv[1])
		y -= 17
	}
	y -= 14
	line("F2", 12, "Printing and handling", 20)
	for _, l := range []string{
		"1. Print this file once, single-sided, on plain white A4, at 100% scale (turn off \"fit to page\").",
		"   Then record the printing in the back office. Never print it again: a reprint needs a new batch,",
		"   and the old paper is destroyed before two witnesses.",
		"2. Cut along the dashed lines only. Grey cells marked UNUSED are not slips: do not cut them out.",
		"3. Count the slips with a second official. There must be exactly " + strconv.Itoa(len(b.Entries)) + ", each number once.",
		"   Numbers may skip (a refunded ticket keeps its number unused); the entry register lists every one.",
		"4. Record the count in the back office. Missing, damaged, misprinted or extra slips are never fixed",
		"   by hand: record them, and the batch is revoked and replaced.",
		"5. Fold every slip the same way, in half and in half again, with the number inside.",
		"6. Keep the slips sealed and in a draw official's custody until they go into the drum.",
		"7. The draw cannot start until this batch is approved and the drum has been prepared and witnessed.",
	} {
		line("F1", 9.5, l, 14)
	}
	y -= 10
	line("F1", 8.5, "Slips carry the entry number and the draw reference only: no ticket number, name or phone number.", 12)
	line("F1", 8.5, "The manifest hash above ties this batch to the frozen entry list; it does not prove how the paper was handled.", 12)
	return strings.TrimRight(s.String(), "\n")
}

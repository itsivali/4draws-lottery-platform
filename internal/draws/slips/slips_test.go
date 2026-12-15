package slips

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
)

func batch(entries []int, perPage int) Batch {
	return Batch{DrawReference: "DLY-20261215", BatchReference: "PB-DLY-20261215-V1", Version: 1,
		ManifestHash: strings.Repeat("ab", 32), Width: 6, PerPage: perPage,
		GeneratedAt: time.Date(2026, 12, 16, 6, 0, 0, 0, time.UTC), Entries: entries}
}

func seq(from, to int, skip ...int) []int {
	gone := map[int]bool{}
	for _, s := range skip {
		gone[s] = true
	}
	var out []int
	for n := from; n <= to; n++ {
		if !gone[n] {
			out = append(out, n)
		}
	}
	return out
}

func write(t *testing.T, b Batch) ([]byte, Info) {
	t.Helper()
	var buf bytes.Buffer
	info, err := Write(&buf, b)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if info.Bytes != int64(buf.Len()) {
		t.Fatalf("Info.Bytes %d, wrote %d", info.Bytes, buf.Len())
	}
	return buf.Bytes(), info
}

func TestEverySlipOnceInOrderWithPartialLastPage(t *testing.T) {
	for _, per := range []int{8, 10, 12} {
		entries := seq(1, 47, 5, 6, 30) // refunded tickets leave gaps: 44 slips
		b := batch(entries, per)
		pdf, info := write(t, b)
		if info.Slips != 44 || info.Pages != Pages(44, per) {
			t.Fatalf("per page %d: info %+v", per, info)
		}
		if err := Check(pdf, b); err != nil {
			t.Fatalf("per page %d: Check: %v", per, err)
		}
		pages, err := Extract(pdf)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for i, p := range pages[1:] {
			nums := EntryNumbers(p, 6)
			if i < len(pages)-2 && len(nums) != per {
				t.Fatalf("per page %d: page %d has %d slips", per, p.Number, len(nums))
			}
			got = append(got, nums...)
		}
		if len(got) != len(entries) {
			t.Fatalf("per page %d: %d slips, want %d", per, len(got), len(entries))
		}
		seen := map[int]bool{}
		for i, n := range got {
			if n != entries[i] || seen[n] {
				t.Fatalf("per page %d: slip %d is %d, want %d (or repeated)", per, i, n, entries[i])
			}
			seen[n] = true
		}
		last := pages[len(pages)-1]
		unused := 0
		for _, s := range last.Strings {
			if s == "UNUSED - NO SLIP - DO NOT CUT" {
				unused++
			}
		}
		if want := (per - 44%per) % per; unused != want {
			t.Fatalf("per page %d: %d unused cells on the last page, want %d", per, unused, want)
		}
	}
}

func TestNumbersAreZeroPaddedAndNeverCut(t *testing.T) {
	if Number(1247, 6) != "001247" || Number(12345678, 6) != "12345678" || Number(7, 8) != "00000007" {
		t.Fatal("Number pads wrongly")
	}
	b := batch([]int{1, 99999, 123456}, 8)
	pdf, _ := write(t, b)
	pages, _ := Extract(pdf)
	got := EntryNumbers(pages[1], 6)
	if len(got) != 3 || got[0] != 1 || got[2] != 123456 {
		t.Fatalf("numbers %v", got)
	}
	var found bool
	for _, s := range pages[1].Strings {
		found = found || s == "000001"
	}
	if !found {
		t.Fatal("entry 1 is not printed as 000001")
	}
}

func TestSlipsCarryNothingPersonal(t *testing.T) {
	b := batch(seq(1, 15), 10)
	pdf, _ := write(t, b)
	// the slip form (object 5) and the slip pages draw only the header, the number, the draw reference, the page
	// header and footer, and the unused-cell marker
	form := pdf[bytes.Index(pdf, []byte("5 0 obj")):]
	form = form[:bytes.Index(form, []byte("endobj"))]
	formStrings, err := literals(form)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"4DRAWS - OFFICIAL PHYSICAL RAFFLE", "ENTRY NUMBER", "DRAW REF: DLY-20261215"}
	if strings.Join(formStrings, "|") != strings.Join(want, "|") {
		t.Fatalf("the slip says %q", formStrings)
	}
	pages, _ := Extract(pdf)
	for _, p := range pages[1:] {
		for _, s := range p.Strings {
			ok := len(EntryNumbers(Page{Strings: []string{s}}, 6)) == 1 || strings.HasPrefix(s, "DRAW DLY-20261215 | BATCH ") ||
				strings.HasPrefix(s, "Cut along the dashed lines only.") || s == "UNUSED - NO SLIP - DO NOT CUT"
			if !ok {
				t.Fatalf("page %d draws %q", p.Number, s)
			}
		}
	}
}

func TestDeterministic(t *testing.T) {
	b := batch(seq(1, 123), 12)
	a, _ := write(t, b)
	c, _ := write(t, b)
	if sha256.Sum256(a) != sha256.Sum256(c) {
		t.Fatal("the same batch wrote different bytes")
	}
	b.Version = 2
	d, _ := write(t, b)
	if bytes.Equal(a, d) {
		t.Fatal("a different batch wrote the same bytes")
	}
}

func TestSandboxBatchesSayso(t *testing.T) {
	b := batch(seq(1, 3), 8)
	b.Sandbox = true
	pdf, _ := write(t, b)
	if !bytes.Contains(pdf, []byte("SANDBOX PRACTICE - NOT VALID")) || !bytes.Contains(pdf, []byte("SANDBOX | DRAW")) {
		t.Fatal("a sandbox batch is not marked on its slips and pages")
	}
}

func TestCheckCatchesTampering(t *testing.T) {
	b := batch(seq(1, 30), 10)
	pdf, _ := write(t, b)
	for name, mutate := range map[string]func([]byte) []byte{
		"a number changed": func(p []byte) []byte { return bytes.Replace(p, []byte("(000017)"), []byte("(000071)"), 1) },
		"a number doubled": func(p []byte) []byte { return bytes.Replace(p, []byte("(000017)"), []byte("(000016)"), 1) },
		"truncated":        func(p []byte) []byte { return p[:len(p)/2] },
	} {
		if err := Check(mutate(bytes.Clone(pdf)), b); err == nil {
			t.Fatalf("%s: Check accepted it", name)
		}
	}
	other := b
	other.Entries = seq(1, 31)
	if err := Check(pdf, other); err == nil {
		t.Fatal("Check accepted a PDF missing a manifest entry")
	}
}

func TestRefusesBadBatches(t *testing.T) {
	for name, b := range map[string]Batch{
		"no entries":      batch(nil, 10),
		"out of order":    batch([]int{1, 3, 2}, 10),
		"repeated":        batch([]int{1, 2, 2}, 10),
		"too wide":        batch([]int{1234567}, 10),
		"bad layout":      batch([]int{1}, 9),
		"not ascii":       func() Batch { b := batch([]int{1}, 8); b.DrawReference = "DLY—1"; return b }(),
		"zero is no slip": batch([]int{0, 1}, 8),
	} {
		if _, err := Write(&bytes.Buffer{}, b); err == nil {
			t.Fatalf("%s: written", name)
		}
	}
}

func TestEscapesStrings(t *testing.T) {
	if esc(`a(b)c\d`) != `a\(b\)c\\d` || esc("é") != "?" {
		t.Fatal("esc")
	}
	if width("F2", "000000") != 6*556 {
		t.Fatal("digit widths")
	}
}

// Every entry number sits inside its own slip, clear of the cut lines (a number crossing a cut would be cut in half).
func TestNumbersSitInsideTheirSlips(t *testing.T) {
	for per, grid := range Layouts {
		for _, width := range []int{6, 8} {
			b := batch(seq(1, per), per)
			b.Width = width
			pdf, _ := write(t, b)
			cols, rows := grid[0], grid[1]
			cellW, cellH := (pageW-2*marginX)/float64(cols), (gridTop-gridBot)/float64(rows)
			body := string(pdf[bytes.Index(pdf, []byte("/FourDrawsPage 2")):])
			k := 0
			for _, line := range strings.Split(body, "\n") {
				var size, x, y float64
				var s string
				if n, _ := fmt.Sscanf(line, "BT /F2 %g Tf %g %g Td (%s", &size, &x, &y, &s); n != 4 || len(strings.TrimSuffix(s, ")")) != width {
					continue
				}
				col, row := k%cols, k/cols
				left, bottom := marginX+float64(col)*cellW, gridTop-float64(row+1)*cellH
				right := x + float64(width)*556*size/1000
				if x < left+4 || right > left+cellW-4 || y < bottom+4 || y+size*0.75 > bottom+cellH-4 {
					t.Fatalf("%d per page, %d digits: number %d at (%.1f..%.1f, %.1f) outside its slip (%.1f..%.1f, %.1f..%.1f)",
						per, width, k, x, right, y, left, left+cellW, bottom, bottom+cellH)
				}
				k++
			}
			if k != per {
				t.Fatalf("%d per page: found %d numbers", per, k)
			}
		}
	}
}

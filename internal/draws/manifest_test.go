package draws

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEntryNumbersArePaddedNeverCut(t *testing.T) {
	for _, c := range []struct {
		n, w int
		want string
	}{{1, 6, "000001"}, {1247, 6, "001247"}, {999999, 6, "999999"}, {1234567, 6, "1234567"}, {42, 8, "00000042"}} {
		if got := FormatEntryNo(c.n, c.w); got != c.want {
			t.Fatalf("FormatEntryNo(%d, %d) = %q, want %q", c.n, c.w, got, c.want)
		}
	}
	for last, want := range map[int]int{0: 6, 1: 6, 999999: 6, 1000000: 7, 99999999: 8} {
		if w, err := EntryWidth(last); err != nil || w != want {
			t.Fatalf("EntryWidth(%d) = %d, %v; want %d", last, w, err, want)
		}
	}
	if _, err := EntryWidth(MaxEntryNo + 1); !errors.Is(err, ErrTooMany) {
		t.Fatal("a number past the maximum must be refused, not truncated")
	}
}

func TestParseEntryNoIsStrict(t *testing.T) {
	if n, err := ParseEntryNo(" 001247 ", 6); err != nil || n != 1247 {
		t.Fatalf("ParseEntryNo: %d, %v", n, err)
	}
	for _, bad := range []string{"", "1247", "0001247", "00124a", "-01247", "+01247", "000000", "001 47", "００１２４７", "1e3456"} {
		if _, err := ParseEntryNo(bad, 6); !errors.Is(err, ErrEntryNumber) {
			t.Fatalf("ParseEntryNo(%q) accepted", bad)
		}
	}
	if _, err := ParseEntryNo("0000001", 7); err != nil {
		t.Fatal("a seven-digit draw takes seven digits")
	}
}

func TestReference(t *testing.T) {
	d := func(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }
	for _, c := range []struct {
		typ   string
		start string
		rerun int
		want  string
	}{{"daily", "2026-12-15", 0, "DLY-20261215"}, {"weekly", "2026-12-14", 0, "WKY-20261214"}, {"monthly", "2026-12-01", 0, "MTH-202612"},
		{"quarterly", "2026-10-01", 0, "QTR-2026Q4"}, {"quarterly", "2026-01-01", 2, "QTR-2026Q1-R2"}} {
		if got := Reference(c.typ, d(c.start), c.rerun); got != c.want {
			t.Fatalf("Reference(%s, %s, %d) = %q, want %q", c.typ, c.start, c.rerun, got, c.want)
		}
	}
}

func manifestFixture() (ManifestHeader, []ManifestEntry) {
	at := time.Date(2026, 12, 15, 7, 30, 0, 123456789, time.FixedZone("EAT", 3*3600))
	return ManifestHeader{DrawID: "d1", DrawType: "daily", PeriodStart: "2026-12-15", PeriodEnd: "2026-12-15", Reference: "DLY-20261215", Width: 6},
		[]ManifestEntry{
			{EntryNo: 1, EntryID: "e1", TicketNumber: "4D7K-M2QX-8P3R", TicketID: "t1", UserID: "u1", PaidAt: at},
			{EntryNo: 3, EntryID: "e3", TicketNumber: "4D7K-M2QX-8P3S", TicketID: "t3", UserID: "u2", PaidAt: at.Add(time.Second)},
		}
}

func TestManifestIsCanonicalAndDeterministic(t *testing.T) {
	h, e := manifestFixture()
	var b strings.Builder
	if err := WriteManifest(&b, h, e); err != nil {
		t.Fatal(err)
	}
	want := "pm1|d1|daily|2026-12-15|2026-12-15|DLY-20261215|width=6|count=2\n" +
		"000001|e1|4D7K-M2QX-8P3R|t1|u1|2026-12-15T04:30:00.123456Z|eligible\n" +
		"000003|e3|4D7K-M2QX-8P3S|t3|u2|2026-12-15T04:30:01.123456Z|eligible\n"
	if b.String() != want {
		t.Fatalf("manifest:\n%s\nwant:\n%s", b.String(), want)
	}
	h1, _ := ManifestHash(h, e)
	h2, _ := ManifestHash(h, e)
	if h1 != h2 || len(h1) != 64 {
		t.Fatal("the same manifest must hash the same")
	}
	// any change to any field changes the hash
	for name, mutate := range map[string]func(*ManifestHeader, []ManifestEntry){
		"entry number": func(_ *ManifestHeader, e []ManifestEntry) { e[1].EntryNo = 2 },
		"ticket":       func(_ *ManifestHeader, e []ManifestEntry) { e[0].TicketNumber = "4D7K-M2QX-8P3T" },
		"player":       func(_ *ManifestHeader, e []ManifestEntry) { e[1].UserID = "u3" },
		"time":         func(_ *ManifestHeader, e []ManifestEntry) { e[0].PaidAt = e[0].PaidAt.Add(time.Microsecond) },
		"draw":         func(h *ManifestHeader, _ []ManifestEntry) { h.DrawID = "d2" },
		"width":        func(h *ManifestHeader, _ []ManifestEntry) { h.Width = 7 },
	} {
		h, e := manifestFixture()
		mutate(&h, e)
		if got, err := ManifestHash(h, e); err != nil || got == h1 {
			t.Fatalf("%s: hash unchanged (%v)", name, err)
		}
	}
}

func TestManifestRefusesWhatIsNotCanonical(t *testing.T) {
	for name, mutate := range map[string]func(*ManifestHeader, []ManifestEntry) []ManifestEntry{
		"out of order": func(_ *ManifestHeader, e []ManifestEntry) []ManifestEntry { return []ManifestEntry{e[1], e[0]} },
		"repeated":     func(_ *ManifestHeader, e []ManifestEntry) []ManifestEntry { return []ManifestEntry{e[0], e[0]} },
		"empty":        func(_ *ManifestHeader, _ []ManifestEntry) []ManifestEntry { return nil },
		"separator":    func(_ *ManifestHeader, e []ManifestEntry) []ManifestEntry { e[0].TicketNumber = "A|B"; return e },
		"newline":      func(h *ManifestHeader, e []ManifestEntry) []ManifestEntry { h.Reference = "X\nY"; return e },
		"too wide":     func(_ *ManifestHeader, e []ManifestEntry) []ManifestEntry { e[1].EntryNo = 1234567; return e },
	} {
		h, e := manifestFixture()
		e = mutate(&h, e)
		if _, err := ManifestHash(h, e); !errors.Is(err, ErrManifest) {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestPublishedOnlyAfterApprovalForPhysical(t *testing.T) {
	d := Draw{SelectionMethod: MethodPhysical, Status: "conducted", Results: []Result{{Rank: 1}}, CertificateHash: "x", Certificate: []byte("{}")}
	if d.Published() || len(d.Public().Results) != 0 || d.Public().Certificate != nil {
		t.Fatal("an unapproved physical draw's results are public")
	}
	d.Status = "approved"
	if !d.Published() || len(d.Public().Results) != 1 {
		t.Fatal("an approved physical draw's results are hidden")
	}
	g := Draw{SelectionMethod: MethodDrand, Status: "conducted", Results: []Result{{Rank: 1}}}
	if !g.Published() || len(g.Public().Results) != 1 {
		t.Fatal("a conducted drand draw's results must stay public (its certificate fixes them)")
	}
}

func TestMaskMSISDN(t *testing.T) {
	if got := MaskMSISDN("254712345678"); got != "254••••••678" {
		t.Fatalf("MaskMSISDN = %q", got)
	}
	if got := MaskMSISDN("123"); strings.ContainsAny(got, "0123456789") {
		t.Fatalf("a short number leaks: %q", got)
	}
}

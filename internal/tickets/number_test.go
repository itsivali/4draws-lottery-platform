package tickets_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/tickets"
)

var shape = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

func TestNewNumber_IsWellFormedAndUnique(t *testing.T) {
	seen := map[string]bool{}
	start := time.Date(2026, 12, 11, 0, 0, 0, 0, eat)
	for i := range 100_000 { // a hundred thousand tickets over about a year: 1 in 3,000,000 chance of a repeat
		n, err := tickets.NewNumberAt(start.Add(time.Duration(i) * 5 * time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if !shape.MatchString(n) {
			t.Fatalf("number %q has the wrong shape (the database would refuse it)", n)
		}
		if seen[n] {
			t.Fatalf("repeat %s within 100,000 numbers", n)
		}
		seen[n] = true
	}
}

func TestNewNumber_EveryCharacterIsEquallyLikely(t *testing.T) {
	const draws = 20_000
	at := time.Date(2026, 12, 11, 14, 58, 0, 0, eat) // all in one hour: the time must not show in any character
	chiSquare := func() float64 {
		counts := map[rune]int{}
		for range draws {
			n, _ := tickets.NewNumberAt(at)
			for _, r := range n {
				if r != '-' {
					counts[r]++
				}
			}
		}
		if len(counts) != 32 {
			t.Fatalf("%d distinct characters, want 32", len(counts))
		}
		exp := float64(draws*tickets.NumberLen) / 32
		var x2 float64
		for _, c := range counts {
			d := float64(c) - exp
			x2 += d * d / exp
		}
		return x2
	}
	// 31 degrees of freedom, p = 0.001. A fair generator exceeds it once in a thousand samples, so one sample over it
	// is drawn again: two independent samples over it (one in a million for a fair generator) fail. A real bias fails
	// both.
	const limit = 61.1
	if x2 := chiSquare(); x2 > limit {
		if again := chiSquare(); again > limit {
			t.Fatalf("not uniform: chi-square %.1f, then %.1f", x2, again)
		}
	}
}

func TestNormalizeNumber_AcceptsWhatPeopleType(t *testing.T) {
	for in, want := range map[string]string{
		"4d7k-m2qx-9h3a": "4D7K-M2QX-9H3A",
		"4D7KM2QX9H3A":   "4D7K-M2QX-9H3A",
		"4d7k m2qx 9h3a": "4D7K-M2QX-9H3A",
		"OIL0-0000-0000": "0110-0000-0000", // O reads as 0, I and L as 1
		"4D7K-M2QX-9H3":  "",
		"4D7K-M2QX-9H3U": "", // U is not in the alphabet
		"":               "",
	} {
		if got := tickets.NormalizeNumber(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

var eat = time.FixedZone("EAT", 3*3600)

// A number says when it was issued (ADR 0059): the year, month, day and hour, Nairobi time.
func TestDecodeNumber_ReadsWhenANumberWasIssued(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(2026, 12, 11, 14, 58, 41, 0, eat),
		time.Date(2026, 1, 1, 0, 0, 0, 0, eat),
		time.Date(2027, 2, 28, 23, 59, 59, 0, eat),
		time.Date(2057, 12, 31, 12, 1, 0, 0, eat),
		time.Date(2026, 12, 11, 11, 58, 0, 0, time.UTC), // 14:58 in Nairobi
	} {
		for range 200 {
			n, err := tickets.NewNumberAt(at)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := tickets.DecodeNumber(n)
			want := at.In(eat).Truncate(time.Hour)
			if !ok || !got.Equal(want) {
				t.Fatalf("%s from %v decodes to %v %v, want %v", n, at, got, ok, want)
			}
			if got, ok := tickets.DecodeNumber(strings.ToLower(strings.ReplaceAll(n, "-", ""))); !ok || !got.Equal(want) {
				t.Fatalf("as typed: %v %v", got, ok)
			}
		}
	}
}

// Two numbers from the same hour share nothing visible: no position repeats more than chance allows.
func TestNewNumberAt_NumbersFromTheSameMinuteLookUnrelated(t *testing.T) {
	at := time.Date(2026, 12, 11, 14, 58, 0, 0, eat)
	a, _ := tickets.NewNumberAt(at)
	same := 0
	for range 1000 {
		b, _ := tickets.NewNumberAt(at)
		for i := range a {
			if a[i] != '-' && a[i] == b[i] {
				same++
			}
		}
	}
	// 12 positions, 1 in 32 each: about 375 matches in 1,000 numbers
	if same > 500 {
		t.Fatalf("%d matching characters in 1,000 numbers from one minute: the time shows", same)
	}
}

// Every mistyped single character is caught by the check character; malformed input never decodes.
func TestDecodeNumber_CatchesATypoAndRefusesWhatIsNotAnIssuedNumber(t *testing.T) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	n, _ := tickets.NewNumberAt(time.Date(2026, 12, 11, 14, 58, 0, 0, eat))
	missed := 0
	for i := range n {
		if n[i] == '-' {
			continue
		}
		for _, r := range alphabet {
			if byte(r) == n[i] {
				continue
			}
			typo := n[:i] + string(r) + n[i+1:]
			if _, ok := tickets.DecodeNumber(typo); ok {
				missed++
			}
		}
	}
	if missed > 0 {
		t.Fatalf("%d single-character typos decoded", missed)
	}
	for _, bad := range []string{"", "4D7K-M2QX-9H3", "0000-0000-000U"} {
		if _, ok := tickets.DecodeNumber(bad); ok {
			t.Errorf("%q decoded", bad)
		}
	}
}

// craft writes a number from its twelve values, computing the check character as the generator does, so tests can
// build numbers that name impossible dates.
func craft(v [tickets.NumberLen]int) string {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	sum := 0
	for i := range tickets.NumberLen - 1 {
		sum += (2*i + 1) * v[i]
	}
	v[11] = sum & 31
	var b strings.Builder
	for i, x := range v {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[x])
	}
	return b.String()
}

// fields lays out year (less 2026), month, day and hour with zero random characters (positions as in number.go).
func fields(year, month, day, hour int) [tickets.NumberLen]int {
	return [tickets.NumberLen]int{0, year & 31, 0, day & 31, 0, hour & 31, month & 31, 0, 0, 0, 0, 0}
}

// The number names the Nairobi hour whatever zone the instant is given in; the weekday follows from the date.
func TestInspectNumber_NairobiDateHourAndWeekday(t *testing.T) {
	lagos := time.FixedZone("WAT", 1*3600)
	la := time.FixedZone("PST", -8*3600)
	for _, c := range []struct {
		at                     time.Time
		year, month, day, hour int
		weekday                time.Weekday
	}{
		{time.Date(2026, 12, 16, 15, 34, 12, 0, eat), 2026, 12, 16, 15, time.Wednesday},
		{time.Date(2026, 12, 16, 12, 34, 12, 0, time.UTC), 2026, 12, 16, 15, time.Wednesday},
		{time.Date(2026, 12, 16, 20, 59, 59, 0, time.UTC), 2026, 12, 16, 23, time.Wednesday}, // last second of the day in Nairobi
		{time.Date(2026, 12, 16, 21, 0, 0, 0, time.UTC), 2026, 12, 17, 0, time.Thursday},     // midnight in Nairobi, still the 16th in UTC
		{time.Date(2026, 12, 16, 13, 0, 0, 0, la), 2026, 12, 17, 0, time.Thursday},           // 21:00 UTC from Los Angeles
		{time.Date(2026, 12, 16, 13, 59, 59, 0, lagos), 2026, 12, 16, 15, time.Wednesday},    // hour boundary
		{time.Date(2026, 12, 16, 14, 0, 0, 0, lagos), 2026, 12, 16, 16, time.Wednesday},
		{time.Date(2027, 1, 31, 21, 0, 0, 0, time.UTC), 2027, 2, 1, 0, time.Monday},   // month boundary
		{time.Date(2026, 12, 31, 21, 30, 0, 0, time.UTC), 2027, 1, 1, 0, time.Friday}, // year boundary
		{time.Date(2028, 2, 29, 9, 0, 0, 0, eat), 2028, 2, 29, 9, time.Tuesday},       // leap day
		{time.Date(2057, 12, 31, 23, 0, 0, 0, eat), 2057, 12, 31, 23, time.Monday},    // the last year the field holds
	} {
		n, err := tickets.NewNumberAt(c.at)
		if err != nil {
			t.Fatal(err)
		}
		got := tickets.InspectNumber(n)
		if !got.Valid() || got.Reason() != "" || got.Number != n {
			t.Fatalf("%v: %s inspected as %+v", c.at, n, got)
		}
		at := got.Issued
		if at.Year() != c.year || int(at.Month()) != c.month || at.Day() != c.day || at.Hour() != c.hour || at.Minute() != 0 ||
			at.Weekday() != c.weekday || at.Location().String() != "Africa/Nairobi" {
			t.Fatalf("%v: %s names %v (%s), want %d-%02d-%02d %02d:00 %s", c.at, n, at, at.Weekday(), c.year, c.month, c.day, c.hour, c.weekday)
		}
	}
}

// Each way a number can fail is told apart, so support can say why: its shape, its check character, or its date.
func TestInspectNumber_SaysWhyANumberIsRefused(t *testing.T) {
	good := craft(fields(0, 12, 16, 15))
	if c := tickets.InspectNumber(good); !c.Valid() || c.Issued.Weekday() != time.Wednesday {
		t.Fatalf("crafted Wednesday 16 December 2026: %+v", c)
	}
	for in, want := range map[string]string{
		"":                                 tickets.NumberBadFormat,
		"7K2M-9P4X-3D8":                    tickets.NumberBadFormat, // a character missing
		"7K2M-9P4X-3D8QQ":                  tickets.NumberBadFormat, // one too many
		"7K2M-9P4X-3D8U":                   tickets.NumberBadFormat, // U is not in the alphabet
		"7K2M-9P4X-3D8Q!":                  tickets.NumberBadFormat,
		craft(fields(0, 2, 30, 10)):        tickets.NumberBadDate, // 30 February
		craft(fields(1, 2, 29, 10)):        tickets.NumberBadDate, // 29 February 2027, not a leap year
		craft(fields(0, 4, 31, 10)):        tickets.NumberBadDate, // 31 April
		craft(fields(0, 0, 10, 10)):        tickets.NumberBadDate, // month 0
		craft(fields(0, 13, 10, 10)):       tickets.NumberBadDate, // month 13
		craft(fields(0, 12, 0, 10)):        tickets.NumberBadDate, // day 0
		craft(fields(0, 12, 16, 24)):       tickets.NumberBadDate, // hour 24
		craft(fields(0, 12, 16, 31)):       tickets.NumberBadDate, // hour 31
		good[:13] + other(good[13]):        tickets.NumberBadChecksum,
		strings.ToLower(good):              "",
		strings.ReplaceAll(good, "-", " "): "",
	} {
		c := tickets.InspectNumber(in)
		if c.Reason() != want || c.Valid() != (want == "") {
			t.Errorf("%q: reason %q valid %v, want %q", in, c.Reason(), c.Valid(), want)
		}
		if want == tickets.NumberBadChecksum && (!c.Format || c.Checksum || c.Date) {
			t.Errorf("%q: %+v", in, c)
		}
		if want == tickets.NumberBadDate && (!c.Format || !c.Checksum || c.Date || !c.Issued.IsZero()) {
			t.Errorf("%q: %+v", in, c)
		}
	}
	// O, I and L typed for 0, 1 and 1 are read as those
	n := craft(fields(0, 12, 16, 15))
	typed := strings.NewReplacer("0", "O", "1", "l").Replace(n)
	if c := tickets.InspectNumber(typed); !c.Valid() || c.Number != n {
		t.Fatalf("%q typed as %q: %+v", n, typed, c)
	}
}

func other(b byte) string {
	if b == '0' {
		return "1"
	}
	return "0"
}

// A number from before ADR 0059 was 60 random bits: it keeps working as a ticket number, but most do not decode, and
// the few that pass by chance are no more common than the odds allow (about 1 in 120).
func TestInspectNumber_OlderRandomNumbersMostlyDoNotDecode(t *testing.T) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	decoded := 0
	const n = 20_000
	for i := range n {
		var v [tickets.NumberLen]int
		x := uint64(i)*0x9E3779B97F4A7C15 + 12345
		for j := range v {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			v[j] = int(x & 31)
		}
		var b strings.Builder
		for j, c := range v {
			if j > 0 && j%4 == 0 {
				b.WriteByte('-')
			}
			b.WriteByte(alphabet[c])
		}
		c := tickets.InspectNumber(b.String())
		if !c.Format {
			t.Fatalf("%s: an older number is still a well-formed ticket number", b.String())
		}
		if c.Valid() {
			decoded++
		}
	}
	if decoded > n/60 { // expected about n/120
		t.Fatalf("%d of %d random numbers decoded", decoded, n)
	}
}

// The year and day a number carries are Nairobi's, read from the instant of issue in UTC; and the format refuses a year
// it cannot carry instead of naming the wrong one (ADR 0063).
func TestNewNumberAt_NairobiBoundariesAndTheYearRange(t *testing.T) {
	for _, c := range []struct {
		utc  time.Time
		want time.Time // the Nairobi hour the number names
	}{
		{time.Date(2026, 12, 31, 20, 59, 0, 0, time.UTC), time.Date(2026, 12, 31, 23, 0, 0, 0, time.FixedZone("EAT", 3*3600))},
		{time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.FixedZone("EAT", 3*3600))},     // the year turns at 21:00 UTC
		{time.Date(2028, 2, 28, 21, 30, 0, 0, time.UTC), time.Date(2028, 2, 29, 0, 0, 0, 0, time.FixedZone("EAT", 3*3600))},    // leap day, from UTC
		{time.Date(2057, 12, 31, 20, 59, 0, 0, time.UTC), time.Date(2057, 12, 31, 23, 0, 0, 0, time.FixedZone("EAT", 3*3600))}, // the last hour it carries
	} {
		n, err := tickets.NewNumberAt(c.utc)
		if err != nil {
			t.Fatalf("%s: %v", c.utc, err)
		}
		got, ok := tickets.DecodeNumber(n)
		if !ok || !got.Equal(c.want) {
			t.Errorf("%s: %s names %s (%v), want %s", c.utc, n, got, ok, c.want)
		}
	}
	for _, at := range []time.Time{
		time.Date(2057, 12, 31, 21, 0, 0, 0, time.UTC), // 00:00 on 1 January 2058 in Nairobi
		time.Date(2060, 6, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2025, 12, 31, 20, 59, 0, 0, time.UTC), // still 2025 in Nairobi
	} {
		if n, err := tickets.NewNumberAt(at); !errors.Is(err, tickets.ErrNumberYear) {
			t.Errorf("%s: issued %q (%v); want ErrNumberYear", at, n, err)
		}
	}
	if tickets.LastNumberYear != 2057 {
		t.Fatalf("last year %d", tickets.LastNumberYear)
	}
}

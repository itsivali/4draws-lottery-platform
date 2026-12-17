package tickets

import (
	"crypto/rand"
	"errors"
	"strings"
	"time"
)

// alphabet is Crockford's base32: no I, L, O or U, so a number read aloud or copied by hand is not misread.
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NumberLen is the count of base32 characters in a ticket number.
const NumberLen = 12

// Ticket numbers (ADR 0059) look entirely random, but like an M-Pesa receipt they carry when they were issued: the
// year, month, day and hour (Nairobi time), and a check character. Each of the four time fields is
// added (mod 32) to one of the number's random characters before it is written, so every character is uniformly
// distributed and two tickets issued in the same minute share no visible pattern; anyone holding the layout below
// reads the time back by subtracting. Seven characters are random: 35 bits, about 34 billion numbers for each hour; a
// collision is drawn again, as before.
//
// Positions (0-based) of the 12 characters, shown as XXXX-XXXX-XXXX:
//
//	0 r0   1 year+r0   2 r1   3 day+r1   |   4 r2   5 hour+r2   6 month+r3   7 r3   |   8 r4   9 r5   10 r6   11 check
//
// year is the year less 2026, so it reads correctly from 2026 to 2057; a later year would wrap to 2026 (ADR 0059 notes
// how to extend it without invalidating issued numbers). check is the sum of (2×position+1) times
// each of the first 11 values, mod 32. The weights are odd, so every mistyped single character changes it, and the
// check character is as uniformly distributed as the rest.
const epochYear = 2026

var nairobi = func() *time.Location {
	loc, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		return time.FixedZone("EAT", 3*3600)
	}
	return loc
}()

// LastNumberYear is the last Nairobi year this format's 5-bit year field can carry (epochYear + 31). From
// LastNumberYear+1 a number would read as 32 years earlier: NewNumberAt refuses instead (ADR 0063 describes the
// versioned extension to put in place before then).
const LastNumberYear = epochYear + 31

// ErrNumberYear refuses to issue a number in a year the format cannot carry.
var ErrNumberYear = errors.New("tickets: the Unique Ticket Number format carries years 2026 to 2057 only (ADR 0063)")

// NewNumberAt draws a ticket number issued at the given instant, from the operating system's secure generator, as
// XXXX-XXXX-XXXX. It refuses an instant whose Nairobi year the format cannot carry, rather than issue a number that
// names the wrong year.
func NewNumberAt(at time.Time) (string, error) {
	if y := at.In(nairobi).Year(); y < epochYear || y > LastNumberYear {
		return "", ErrNumberYear
	}
	var raw [7]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var r [7]int
	for i, x := range raw {
		r[i] = int(x & 31) // 256 is a multiple of 32: every value equally likely
	}
	return encode(at, r), nil
}

func encode(at time.Time, r [7]int) string {
	t := at.In(nairobi)
	v := [NumberLen]int{
		r[0], (t.Year() - epochYear + r[0]) & 31, r[1], (t.Day() + r[1]) & 31,
		r[2], (t.Hour() + r[2]) & 31, (int(t.Month()) + r[3]) & 31, r[3],
		r[4], r[5], r[6], 0,
	}
	v[11] = check(v)
	var b strings.Builder
	for i, x := range v {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[x])
	}
	return b.String()
}

func check(v [NumberLen]int) int {
	sum := 0
	for i := range NumberLen - 1 {
		sum += (2*i + 1) * v[i]
	}
	return sum & 31
}

// NumbersCarryTimeSince is an instant by which every server issued numbers that carry their time (ADR 0059; deployed
// with v1.2.0 by 2026-12-13). It is deliberately late: a ticket bought before it may hold an older, fully random
// number, which by chance (about 1 in 120) passes the check character and names some hour, so staff tools must not
// read a mismatch on such a ticket as a sign of fraud.
var NumbersCarryTimeSince = time.Date(2026, 12, 14, 0, 0, 0, 0, nairobi)

// Why a number does not say when it was issued.
const (
	NumberBadFormat   = "format"   // not 12 characters of the alphabet
	NumberBadChecksum = "checksum" // a mistyped character, an older number, or not one of ours
	NumberBadDate     = "date"     // the check character agrees but the fields are not a real date and hour
)

// NumberCheck is what a ticket number says about itself (ADR 0059), for staff. Issued is the start of the hour it names
// in Nairobi time, not the exact purchase time: that is only in the ticket's purchase record.
type NumberCheck struct {
	Number   string    // as stored (XXXX-XXXX-XXXX); "" when the input cannot be a number
	Format   bool      // 12 characters of Crockford's base32
	Checksum bool      // the check character agrees with the other eleven
	Date     bool      // the year, month, day and hour fields name a real hour
	Issued   time.Time // when all three hold
}

// Valid reports whether the number names the hour it was issued.
func (c NumberCheck) Valid() bool { return c.Format && c.Checksum && c.Date }

// Reason is NumberBadFormat, NumberBadChecksum or NumberBadDate, or "" for a valid number.
func (c NumberCheck) Reason() string {
	switch {
	case !c.Format:
		return NumberBadFormat
	case !c.Checksum:
		return NumberBadChecksum
	case !c.Date:
		return NumberBadDate
	}
	return ""
}

// InspectNumber checks a number as a person typed it: its shape, its check character and the date and hour it names.
// The weekday is not stored in the number; it follows from the date (Issued.Weekday()).
func InspectNumber(number string) NumberCheck {
	n := NormalizeNumber(number)
	out := NumberCheck{Number: n}
	if n == "" {
		return out
	}
	out.Format = true
	var v [NumberLen]int
	i := 0
	for _, r := range n {
		if r == '-' {
			continue
		}
		v[i] = strings.IndexRune(alphabet, r)
		i++
	}
	if check(v) != v[11] {
		return out
	}
	out.Checksum = true
	sub := func(a, b int) int { return (a - b + 32) & 31 }
	year := epochYear + sub(v[1], v[0])
	day := sub(v[3], v[2])
	hour := sub(v[5], v[4])
	month := sub(v[6], v[7])
	if month < 1 || month > 12 || day < 1 || hour > 23 {
		return out
	}
	t := time.Date(year, time.Month(month), day, hour, 0, 0, 0, nairobi)
	if t.Day() != day { // 31 February and the like
		return out
	}
	out.Date, out.Issued = true, t
	return out
}

// DecodeNumber reads when a ticket number says it was issued: the start of its hour, in Nairobi time. ok is
// false when the number is malformed, its check character is wrong, or its fields are not a real time (a number issued
// before ADR 0059, or mistyped).
func DecodeNumber(number string) (issued time.Time, ok bool) {
	c := InspectNumber(number)
	return c.Issued, c.Valid()
}

// NormalizeNumber turns what a person typed into the stored form: upper case, the hyphens restored, and the
// characters Crockford reads as others mapped (O→0, I and L→1). It returns "" if the input cannot be a number.
func NormalizeNumber(s string) string {
	var out []byte
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(alphabet, r) {
			return ""
		}
		out = append(out, byte(r))
	}
	if len(out) != NumberLen {
		return ""
	}
	return string(out[0:4]) + "-" + string(out[4:8]) + "-" + string(out[8:12])
}

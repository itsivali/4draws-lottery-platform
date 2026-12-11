package tickets

import (
	"crypto/rand"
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
// year is the year less 2026 (until 2057). check is the sum of (2×position+1) times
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

// NewNumberAt draws a ticket number issued at the given instant, from the operating system's secure generator, as
// XXXX-XXXX-XXXX.
func NewNumberAt(at time.Time) (string, error) {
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

// DecodeNumber reads when a ticket number says it was issued: the start of its hour, in Nairobi time. ok is
// false when the number is malformed, its check character is wrong, or its fields are not a real time (a number issued
// before ADR 0059, or mistyped).
func DecodeNumber(number string) (issued time.Time, ok bool) {
	n := NormalizeNumber(number)
	if n == "" {
		return time.Time{}, false
	}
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
		return time.Time{}, false
	}
	sub := func(a, b int) int { return (a - b + 32) & 31 }
	year := epochYear + sub(v[1], v[0])
	day := sub(v[3], v[2])
	hour := sub(v[5], v[4])
	month := sub(v[6], v[7])
	if month < 1 || month > 12 || day < 1 || hour > 23 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, 0, 0, 0, nairobi)
	if t.Day() != day { // 31 February and the like
		return time.Time{}, false
	}
	return t, true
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

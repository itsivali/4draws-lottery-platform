package tickets

import (
	"crypto/rand"
	"strings"
)

// alphabet is Crockford's base32: no I, L, O or U, so a number read aloud or copied by hand is not misread.
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NumberLen is the count of base32 characters in a ticket number (60 random bits).
const NumberLen = 12

// NewNumber draws a ticket number from the operating system's secure generator, as XXXX-XXXX-XXXX. It carries no
// sequence, time or row id: knowing one number says nothing about any other.
func NewNumber() (string, error) {
	var raw [NumberLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var b strings.Builder
	for i, x := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[x&31]) // 256 is a multiple of 32: every character equally likely
	}
	return b.String(), nil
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

// Package totp implements time-based one-time passwords (RFC 6238 over RFC 4226): six digits from HMAC-SHA1 of a
// 30-second step, the codes authenticator apps show. Staff use them as their second factor (ADR 0047).
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238's default, the one every authenticator app supports; HMAC-SHA1 is not broken
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Period is the length of a step; Digits the length of a code.
const (
	Period = 30 * time.Second
	Digits = 6
)

// Skew is how many steps either side of now a code is still taken, for a phone whose clock is a little off.
const Skew = 1

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit secret.
func NewSecret() ([]byte, error) {
	s := make([]byte, 20)
	if _, err := rand.Read(s); err != nil {
		return nil, err
	}
	return s, nil
}

// Encode is the secret as authenticator apps take it typed in: base32 without padding.
func Encode(secret []byte) string { return b32.EncodeToString(secret) }

// Decode reads a secret as Encode writes it.
func Decode(s string) ([]byte, error) { return b32.DecodeString(strings.ToUpper(strings.TrimSpace(s))) }

// Step is the step that contains t.
func Step(t time.Time) int64 { return t.Unix() / int64(Period/time.Second) }

// Code is the code for a step.
func Code(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) //nolint:gosec // steps since 1970 are positive
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	c := strconv.FormatUint(uint64(n%1_000_000), 10)
	return strings.Repeat("0", Digits-len(c)) + c
}

// Verify finds the step, within Skew of now, whose code is code and that comes after last (the step of the code used
// before, so a code works once). It returns that step, or ok false. Spaces in what was typed are ignored.
func Verify(secret []byte, code string, now time.Time, last int64) (step int64, ok bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != Digits {
		return 0, false
	}
	at := Step(now)
	for s := at - Skew; s <= at+Skew; s++ {
		if s > last && subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// URI is the otpauth:// link an authenticator app reads from a QR code: the issuer and the account name label the
// entry in the app.
func URI(secret []byte, issuer, account string) string {
	v := url.Values{"secret": {Encode(secret)}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + v.Encode()
}

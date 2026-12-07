package totp

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1 key "12345678901234567890", truncated to six digits.
func TestCode_MatchesTheRFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := Code(secret, Step(time.Unix(unix, 0))); got != want {
			t.Errorf("at %d: %s, want %s", unix, got, want)
		}
	}
}

func TestVerify_TakesANeighbouringStepOnceAndNothingElse(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	at := Step(now)
	if s, ok := Verify(secret, Code(secret, at), now, 0); !ok || s != at {
		t.Fatalf("now: %d %v", s, ok)
	}
	if s, ok := Verify(secret, " "+Code(secret, at-1)[:3]+" "+Code(secret, at-1)[3:], now, 0); !ok || s != at-1 {
		t.Fatalf("the step before, typed with spaces: %d %v", s, ok)
	}
	if _, ok := Verify(secret, Code(secret, at+1), now, 0); !ok {
		t.Fatal("the step after")
	}
	if _, ok := Verify(secret, Code(secret, at-2), now, 0); ok {
		t.Fatal("two steps old")
	}
	if _, ok := Verify(secret, Code(secret, at), now, at); ok {
		t.Fatal("a code used before worked again")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := Verify(secret, bad, now, 0); ok {
			t.Fatalf("%q", bad)
		}
	}
}

func TestSecretAndURI(t *testing.T) {
	a, err := NewSecret()
	if err != nil || len(a) != 20 {
		t.Fatal(err)
	}
	b, _ := NewSecret()
	if Encode(a) == Encode(b) || len(Encode(a)) != 32 {
		t.Fatal("secrets are not random 160-bit values")
	}
	if back, err := Decode(strings.ToLower(Encode(a))); err != nil || string(back) != string(a) {
		t.Fatalf("decode %v", err)
	}
	u := URI(a, "4draws back office", "amina@4draws.co.ke")
	if !strings.HasPrefix(u, "otpauth://totp/4draws%20back%20office:amina@4draws.co.ke?") || !strings.Contains(u, "secret="+Encode(a)) ||
		!strings.Contains(u, "issuer=4draws+back+office") || !strings.Contains(u, "period=30") {
		t.Fatal(u)
	}
}

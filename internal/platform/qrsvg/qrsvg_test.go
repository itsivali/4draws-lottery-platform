package qrsvg

import (
	"strings"
	"testing"
)

func TestEncode_DrawsASquareSVGWithAQuietZone(t *testing.T) {
	s, err := Encode("otpauth://totp/4draws:amina@4draws.co.ke?secret=JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `) || !strings.HasSuffix(s, `"/></svg>`) ||
		!strings.Contains(s, `fill="#fff"`) || strings.Count(s, "h1v1h-1z") < 100 || strings.Contains(s, "M0 0") {
		t.Fatalf("svg %.200s", s)
	}
	if _, err := Encode(strings.Repeat("x", 5000)); err == nil {
		t.Fatal("text too long for a QR code was drawn")
	}
}

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The golden certificate the server's package builds from a real quicknet beacon (internal/draws/golden_test.go).
const (
	goldenCert    = "../../internal/draws/testdata/certificate.json"
	goldenEntries = "../../internal/draws/testdata/entries.jsonl"
)

func goldenHash(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(goldenCert)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestDraw_VerifiesTheGoldenCertificateWithItsEntryList(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"draw", "-certificate", goldenCert, "-hash", goldenHash(t), "-entries", goldenEntries}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{"certificate hash ok", "entry list ok: 14 entries", "beacon ok: quicknet round 1000000", "seed commitment ok",
		"pool and prizes ok: base 1250, prize fund 1000", "winners ok: 3 prizes", "0 unconfirmed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "skipped picks: 0 confirmed") {
		t.Errorf("the golden draw skips a repeat winner, none confirmed:\n%s", out.String())
	}
}

func TestDraw_WithoutTheEntryListSaysWhatItCouldNotCheck(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"draw", "-certificate", goldenCert}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "winners ok") || strings.Contains(out.String(), "certificate hash ok") {
		t.Fatalf("%s", out.String())
	}
}

// tampered writes the golden certificate with one change.
func tampered(t *testing.T, change func(map[string]any)) string {
	t.Helper()
	raw, err := os.ReadFile(goldenCert)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	change(c)
	out, _ := json.Marshal(c)
	path := filepath.Join(t.TempDir(), "cert.json")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func prize(c map[string]any, i int) map[string]any { return c["prizes"].([]any)[i].(map[string]any) }

func TestDraw_CertificatesNameNoPlayers(t *testing.T) {
	raw, err := os.ReadFile(goldenCert)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Prizes []map[string]any `json:"prizes"`
	}
	if err := json.Unmarshal(raw, &c); err != nil || len(c.Prizes) == 0 {
		t.Fatal(err)
	}
	for _, p := range c.Prizes {
		if _, ok := p["user_id"]; ok {
			t.Fatal("the certificate names its winners")
		}
	}
}

func TestDraw_RefusesEveryKindOfTampering(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"winner swapped":         func(c map[string]any) { p := prize(c, 0); p["entry_no"] = float64(int(p["entry_no"].(float64))%14 + 1) },
		"ranks reordered":        func(c map[string]any) { ps := c["prizes"].([]any); ps[0], ps[1] = ps[1], ps[0] },
		"prize inflated":         func(c map[string]any) { prize(c, 0)["amount_kes"] = float64(501) },
		"fund inflated":          func(c map[string]any) { c["prize_fund_kes"] = float64(1001) },
		"base changed":           func(c map[string]any) { c["pool_base_kes"] = float64(1300) },
		"company share taken":    func(c map[string]any) { c["company_share_kes"] = float64(300) },
		"weights changed":        func(c map[string]any) { c["weights"] = []any{float64(80), float64(50), float64(20)} },
		"ticket relabelled":      func(c map[string]any) { prize(c, 0)["ticket_number"] = "ZZZZ-ZZZZ-ZZZZ" },
		"other seed":             func(c map[string]any) { c["revealed_seed"] = strings.Repeat("ab", 32) },
		"other randomness":       func(c map[string]any) { c["beacon"].(map[string]any)["randomness"] = strings.Repeat("0", 64) },
		"relabelled round":       func(c map[string]any) { c["beacon"].(map[string]any)["round"] = float64(1000001) },
		"other chain":            func(c map[string]any) { c["drand_chain_hash"] = strings.Repeat("0", 64) },
		"other entry list":       func(c map[string]any) { c["entry_list_hash"] = strings.Repeat("1", 64) },
		"rank to another player": func(c map[string]any) { prize(c, 2)["entry_no"] = float64(14) },
		"fewer ranks awarded":    func(c map[string]any) { c["prizes"] = c["prizes"].([]any)[:1] }, // a structure with one rank: still the right pick
	} {
		path := tampered(t, change)
		err := run([]string{"draw", "-certificate", path, "-entries", goldenEntries}, &bytes.Buffer{})
		if name == "fewer ranks awarded" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "MISMATCH") {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	// without the entry list a pick on a later winner's entry still gives the reordering away
	swapped := tampered(t, func(c map[string]any) { ps := c["prizes"].([]any); ps[0], ps[1] = ps[1], ps[0] })
	if err := run([]string{"draw", "-certificate", swapped}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "MISMATCH") {
		t.Errorf("reordered ranks accepted without the entry list: %v", err)
	}
	// the downloaded bytes must be exactly the hashed ones
	if err := run([]string{"draw", "-certificate", tampered(t, func(map[string]any) {}), "-hash", goldenHash(t)}, &bytes.Buffer{}); err == nil {
		t.Error("re-encoded certificate matched the hash")
	}
}

func TestDraw_RefusesAnEntryListThatIsNotTheFrozenOne(t *testing.T) {
	raw, err := os.ReadFile(goldenEntries)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"an entry moved to another player": strings.Replace(string(raw), "00000000000a", "00000000000d", 1),
		"an entry missing":                 string(raw[bytes.IndexByte(raw, '\n')+1:]),
		"not json":                         "nope\n",
	} {
		path := filepath.Join(dir, "entries.jsonl")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"draw", "-certificate", goldenCert, "-entries", path}, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSplit_MatchesTheServer(t *testing.T) {
	for _, tc := range []struct {
		total int64
		w     []int64
		want  []int64
	}{
		{1000, []int64{75, 50, 25}, []int64{500, 333, 167}}, {1001, []int64{75, 50, 25}, []int64{500, 334, 167}},
		{2, []int64{1, 1, 1}, []int64{1, 1, 0}}, {1, []int64{75, 50, 25}, []int64{1, 0, 0}},
	} {
		got, err := split(tc.total, tc.w)
		if err != nil || fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%d by %v = %v %v, want %v", tc.total, tc.w, got, err, tc.want)
		}
	}
	if _, err := split(10, []int64{0}); err == nil {
		t.Error("a zero weight accepted")
	}
}

// A physical draw drawn digitally instead (ADR 0061): the golden fallback certificate and its manifest, whose entry
// numbers have gaps, so each prize names an entry number that is not its picked position.
const (
	fallbackCert     = "../../internal/draws/testdata/fallback_certificate.json"
	fallbackManifest = "../../internal/draws/testdata/fallback_manifest.txt"
)

func TestDraw_VerifiesAFallenBackPhysicalDrawWithItsManifest(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"draw", "-certificate", fallbackCert, "-manifest", fallbackManifest}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{"drawn digitally instead (fallback)", "manifest ok: 12 entries", "beacon ok", "seed commitment ok", "winners ok: 3 prizes",
		"0 unconfirmed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	// without the manifest the picks are still checked, by position
	out.Reset()
	if err := run([]string{"draw", "-certificate", fallbackCert}, &out); err != nil || !strings.Contains(out.String(), "winners ok") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	// its entries are its manifest, never a 1..n entry list
	if err := run([]string{"draw", "-certificate", fallbackCert, "-entries", goldenEntries}, &out); err == nil {
		t.Fatal("accepted an entry list for a fallen-back draw")
	}
}

func TestDraw_AFallenBackDrawsTamperedPrizesAreCaught(t *testing.T) {
	raw, err := os.ReadFile(fallbackCert)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(map[string]any){
		"another entry number at the same position": func(c map[string]any) {
			prize(c, 0)["entry_no"] = prize(c, 0)["entry_no"].(float64) + 1
		},
		"another position": func(c map[string]any) {
			p := prize(c, 0)["position"].(float64)
			prize(c, 0)["position"] = float64(int(p)%12 + 1)
		},
	} {
		var c map[string]any
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		change(c)
		b, _ := json.Marshal(c)
		path := filepath.Join(t.TempDir(), "cert.json")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := run([]string{"draw", "-certificate", path, "-manifest", fallbackManifest}, &out); err == nil || !strings.Contains(err.Error(), "MISMATCH") {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
	}
}

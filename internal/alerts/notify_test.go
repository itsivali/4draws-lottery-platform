package alerts_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/alerts"
)

var seen = time.Date(2026, 12, 8, 11, 37, 54, 0, time.UTC)

func page(event string) alerts.Message {
	v := alerts.View{ID: "01a251b1", Kind: "topup.unconfirmed", Subject: "p-1", Severity: alerts.Page,
		Summary: "A top-up of KES 50 from 254705***005 is not confirmed <18 h> after the player paid & waits",
		Details: json.RawMessage(`{"amount_kes":50,"msisdn":"254705***005"}`), FirstSeenAt: seen, LastSeenAt: seen, Occurrences: 3}
	return alerts.Message{Event: event, Alert: v, Text: alerts.Text(event, v)}
}

func TestDetectFormat_ByHost(t *testing.T) {
	for url, want := range map[string]string{
		"https://hooks.slack.com/services/T0/B0/x":                                   alerts.FormatSlack,
		"https://discord.com/api/webhooks/1/x":                                       alerts.FormatDiscord,
		"https://canary.discord.com/api/webhooks/1/x":                                alerts.FormatDiscord,
		"https://acme.webhook.office.com/webhookb2/x":                                alerts.FormatTeams,
		"https://prod-01.westeurope.logic.azure.com:443/workflows/x/triggers/manual": alerts.FormatTeams,
		"https://chat.googleapis.com/v1/spaces/AAA/messages?key=x":                   alerts.FormatGoogleChat,
		"https://alerts.example.com/hook":                                            alerts.FormatGeneric,
		"https://discord.com/channels/1/2":                                           alerts.FormatGeneric,
	} {
		if got := alerts.DetectFormat(url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

// Each format carries the title, the summary, the link into the back office and a colour by severity.
func TestWebhook_PayloadsFitEachService(t *testing.T) {
	m := page("raised")
	link := "https://backoffice.4draws.co.ke/alerts?alert=01a251b1"
	payload := func(format string) string {
		b, _ := json.Marshal(alerts.Webhook{Format: format, BackOfficeURL: "https://backoffice.4draws.co.ke/"}.Payload(m))
		return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(b))
	}
	for format, want := range map[string][]string{
		alerts.FormatSlack:      {`"color":"#c62828"`, `"title":"PAGE · topup.unconfirmed"`, `"title_link":"` + link},
		alerts.FormatDiscord:    {`"color":12986408`, `"url":"` + link, `"content":"Page: topup.unconfirmed"`, `"allowed_mentions":{"parse":[]}`},
		alerts.FormatTeams:      {`"AdaptiveCard"`, `"color":"Attention"`, `"Action.OpenUrl"`, link},
		alerts.FormatGoogleChat: {`*PAGE · topup.unconfirmed*`, `<` + link + `|Open in back office>`},
		alerts.FormatGeneric:    {`"event":"raised"`, `"text":"[PAGE]`, `"link":"` + link, `"alert":{"id":"01a251b1"`},
	} {
		got := payload(format)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s payload lacks %s:\n%s", format, w, got)
			}
		}
	}
	resolved := page("resolved")
	b, _ := json.Marshal(alerts.Webhook{Format: alerts.FormatSlack}.Payload(resolved))
	if !strings.Contains(string(b), `"color":"#2e7d32"`) || !strings.Contains(string(b), "Resolved: PAGE") {
		t.Fatalf("resolved: %s", b)
	}
}

// A generic receiver can check the payload came from us: an HMAC of the timestamp and the body.
func TestWebhook_GenericPayloadsAreSigned(t *testing.T) {
	alerts.FastRetries(t)
	var sig, ts, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sig, ts, body = r.Header.Get("X-4draws-Signature"), r.Header.Get("X-4draws-Timestamp"), string(raw)
	}))
	defer srv.Close()
	secret := strings.Repeat("k", 24) // built at runtime: no key-shaped literal
	hook := alerts.Webhook{URL: srv.URL, Client: srv.Client(), Format: alerts.FormatGeneric, Secret: secret}.WithNow(func() time.Time { return seen })
	if err := hook.Notify(context.Background(), page("raised")); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "." + body))
	if ts != "1796729874" || sig != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("timestamp %q signature %q", ts, sig)
	}
	slack := alerts.Webhook{URL: srv.URL, Client: srv.Client(), Format: alerts.FormatSlack, Secret: secret}
	if err := slack.Notify(context.Background(), page("raised")); err != nil || sig != "" {
		t.Fatalf("a chat service is not sent our signature: %q %v", sig, err)
	}
}

// A timeout or a 429/5xx is asked again within the delivery, honouring Retry-After; a 4xx is not.
func TestWebhook_TransientFailuresAreRetriedAndRefusalsAreNot(t *testing.T) {
	alerts.FastRetries(t)
	var calls atomic.Int32
	answers := []int{http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(answers[min(int(calls.Add(1))-1, len(answers)-1)])
	}))
	defer srv.Close()
	hook := alerts.Webhook{URL: srv.URL + "/secret", Client: srv.Client()}
	if err := hook.Notify(context.Background(), page("raised")); err != nil || calls.Load() != 3 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
	calls.Store(0)
	answers = []int{http.StatusNotFound}
	err := hook.Notify(context.Background(), page("raised"))
	if err == nil || calls.Load() != 1 || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a refusal: %v after %d calls", err, calls.Load())
	}
	calls.Store(0)
	answers = []int{http.StatusBadGateway}
	if err := hook.Notify(context.Background(), page("raised")); err == nil || calls.Load() != 3 {
		t.Fatalf("an outage: %v after %d calls, want 3 then left for the next watch", err, calls.Load())
	}
}

func TestWebhook_ALongRetryAfterIsLeftForTheNextWatch(t *testing.T) {
	alerts.FastRetries(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	if err := (alerts.Webhook{URL: srv.URL, Client: srv.Client()}).Notify(context.Background(), page("raised")); err == nil || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}

// Telegram: the bot's sendMessage with HTML (escaped), a button into the back office; pages ring, the rest are silent.
func TestTelegram_SendsEscapedHTMLWithAButtonAndRingsOnlyForPages(t *testing.T) {
	alerts.FastRetries(t)
	token := "123456789:" + strings.Repeat("A", 35)
	var path string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	tg := alerts.Telegram{Token: token, ChatID: "-1001234567890", Client: srv.Client(), BaseURL: srv.URL, BackOfficeURL: "https://backoffice.4draws.co.ke"}
	if err := tg.Notify(context.Background(), page("raised")); err != nil {
		t.Fatal(err)
	}
	text, _ := got["text"].(string)
	if path != "/bot"+token+"/sendMessage" || got["chat_id"] != "-1001234567890" || got["parse_mode"] != "HTML" || got["disable_notification"] != false {
		t.Fatalf("request %s %v", path, got)
	}
	if !strings.HasPrefix(text, "🔴 <b>PAGE · topup.unconfirmed</b>") || !strings.Contains(text, "&lt;18 h&gt;") || !strings.Contains(text, "&amp; waits") ||
		!strings.Contains(text, "• amount_kes: 50") || strings.Contains(text, "<18 h>") {
		t.Fatalf("text %q", text)
	}
	kb, _ := json.Marshal(got["reply_markup"])
	if !strings.Contains(string(kb), `"url":"https://backoffice.4draws.co.ke/alerts?alert=01a251b1"`) {
		t.Fatalf("button %s", kb)
	}
	for event, silent := range map[string]bool{"reminder": false, "escalated": false, "resolved": true} {
		_ = tg.Notify(context.Background(), page(event))
		if got["disable_notification"] != silent {
			t.Errorf("%s: silent %v, want %v", event, got["disable_notification"], silent)
		}
	}
	warn := page("raised")
	warn.Alert.Severity = alerts.Warn
	_ = tg.Notify(context.Background(), warn)
	if got["disable_notification"] != true || !strings.HasPrefix(got["text"].(string), "🟠") {
		t.Fatalf("a warning rang: %v", got)
	}
}

// Telegram's refusal is reported in its own words, never with the token.
func TestTelegram_ARefusalSaysWhyWithoutTheToken(t *testing.T) {
	alerts.FastRetries(t)
	token := "123456789:" + strings.Repeat("B", 35)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
	}))
	defer srv.Close()
	err := alerts.Telegram{Token: token, ChatID: "42", Client: srv.Client(), BaseURL: srv.URL}.Notify(context.Background(), page("raised"))
	if err == nil || !strings.Contains(err.Error(), "chat not found") || strings.Contains(err.Error(), token) || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}

func TestTelegram_FloodControlIsWaitedOut(t *testing.T) {
	alerts.FastRetries(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	token := "123456789:" + strings.Repeat("C", 35)
	start := time.Now()
	if err := (alerts.Telegram{Token: token, ChatID: "42", Client: srv.Client(), BaseURL: srv.URL}).Notify(context.Background(), page("raised")); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("%d calls in %v: Telegram's retry_after was not honoured", calls.Load(), time.Since(start))
	}
}

func TestTelegram_AVeryLongAlertStaysUnderTheLimit(t *testing.T) {
	m := page("raised")
	m.Alert.Summary = strings.Repeat("x", 5000)
	if n := len([]rune(alerts.Telegram{}.Text(m))); n > 4096 {
		t.Fatalf("%d characters", n)
	}
}

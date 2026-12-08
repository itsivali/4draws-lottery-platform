package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Message is one alert event to send: raised, reminder or resolved.
type Message struct {
	Event string `json:"event"`
	Text  string `json:"text"`
	Alert View   `json:"alert"`
}

// Notifier sends alert events to people.
type Notifier interface {
	Notify(ctx context.Context, m Message) error
}

// LogNotifier only logs (alerts are also kept in audit.alerts and listed by lotteryctl alerts list).
type LogNotifier struct{}

// Notify implements Notifier.
func (LogNotifier) Notify(ctx context.Context, m Message) error {
	slog.WarnContext(ctx, "alert event (no alert channel configured: logged only; set ALERT_TELEGRAM_BOT_TOKEN and ALERT_TELEGRAM_CHAT_ID, ALERT_WEBHOOK_URL or ALERT_EMAILS)", "event", m.Event, "alert", m.Alert.ID, "text", m.Text)
	return nil
}

// Webhook formats: what the receiving service expects. FormatAuto picks by the URL's host.
const (
	FormatAuto       = ""
	FormatSlack      = "slack"      // hooks.slack.com: a coloured attachment with a link button
	FormatDiscord    = "discord"    // discord.com/api/webhooks: an embed
	FormatTeams      = "teams"      // a Teams workflow (Power Automate) webhook: an Adaptive Card
	FormatGoogleChat = "googlechat" // chat.googleapis.com: text
	FormatGeneric    = "generic"    // anything else: {event, text, alert, link}, signed when a secret is set
)

// WebhookFormats lists the formats ALERT_WEBHOOK_FORMAT may name.
var WebhookFormats = []string{FormatSlack, FormatDiscord, FormatTeams, FormatGoogleChat, FormatGeneric}

// Webhook posts each event to a chat service's incoming webhook, in the shape that service expects (Format, or chosen
// by the URL's host), with a link into the back office. A generic receiver also gets the event and the alert, and an
// HMAC-SHA256 signature when Secret is set. Transient failures are retried (post). The URL is a secret, never logged.
type Webhook struct {
	URL    string
	Client *http.Client
	Format string
	// Secret signs generic payloads: X-4draws-Signature is "sha256=" + hex HMAC-SHA256 of "<timestamp>.<body>" with it,
	// and X-4draws-Timestamp the Unix seconds; receivers reject old timestamps to stop replays.
	Secret        string
	BackOfficeURL string
	// now stamps signatures (tests fix it).
	now func() time.Time
}

// DetectFormat chooses a format from a webhook URL's host.
func DetectFormat(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return FormatGeneric
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "hooks.slack.com":
		return FormatSlack
	case (host == "discord.com" || host == "discordapp.com" || strings.HasSuffix(host, ".discord.com")) && strings.HasPrefix(u.Path, "/api/webhooks/"):
		return FormatDiscord
	case strings.HasSuffix(host, ".webhook.office.com") || strings.HasSuffix(host, ".logic.azure.com") ||
		strings.HasSuffix(host, ".environment.api.powerplatform.com"):
		return FormatTeams
	case host == "chat.googleapis.com":
		return FormatGoogleChat
	}
	return FormatGeneric
}

func (w Webhook) format() string {
	if w.Format != FormatAuto {
		return w.Format
	}
	return DetectFormat(w.URL)
}

// Notify implements Notifier.
func (w Webhook) Notify(ctx context.Context, m Message) error {
	body, err := marshal(w.Payload(m))
	if err != nil {
		return err
	}
	return post(ctx, w.Client, "webhook", func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "4draws-alerts")
		if w.format() == FormatGeneric && w.Secret != "" {
			now := time.Now //nolint:forbidigo // a signature timestamp, not business time
			if w.now != nil {
				now = w.now
			}
			ts := strconv.FormatInt(now().Unix(), 10)
			mac := hmac.New(sha256.New, []byte(w.Secret))
			mac.Write([]byte(ts + "."))
			mac.Write(body)
			req.Header.Set("X-4draws-Timestamp", ts)
			req.Header.Set("X-4draws-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		return req, nil
	}, func(b []byte) string { return safeWords(string(b)) })
}

// marshal encodes JSON without escaping <, > and & (chat services show them as written).
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// Payload is the JSON body for the webhook's format.
func (w Webhook) Payload(m Message) any {
	link := Link(w.BackOfficeURL, m.Alert.ID)
	title := Title(m)
	switch w.format() {
	case FormatSlack:
		att := map[string]any{"color": hexColour(m), "title": title, "text": m.Alert.Summary, "footer": footer(m), "fallback": m.Text}
		if link != "" {
			att["title_link"] = link
		}
		return map[string]any{"text": title, "attachments": []any{att}}
	case FormatDiscord:
		embed := map[string]any{"title": truncate(title, 256), "description": truncate(m.Alert.Summary, 4000), "color": intColour(m),
			"footer": map[string]any{"text": truncate(footer(m), 2000)}}
		if link != "" {
			embed["url"] = link
		}
		content := ""
		if m.Alert.Severity == Page && m.Event != "resolved" {
			content = "Page: " + truncate(m.Alert.Kind, 100) // a content line notifies; the embed alone does not
		}
		return map[string]any{"username": "4draws alerts", "content": content, "embeds": []any{embed}, "allowed_mentions": map[string]any{"parse": []string{}}}
	case FormatTeams:
		card := map[string]any{"type": "AdaptiveCard", "version": "1.4", "$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
			"body": []any{
				map[string]any{"type": "TextBlock", "text": title, "weight": "Bolder", "wrap": true, "color": teamsColour(m)},
				map[string]any{"type": "TextBlock", "text": m.Alert.Summary, "wrap": true},
				map[string]any{"type": "TextBlock", "text": footer(m), "isSubtle": true, "size": "Small", "wrap": true},
			}}
		if link != "" {
			card["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": "Open in back office", "url": link}}
		}
		return map[string]any{"type": "message", "attachments": []any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": card}}}
	case FormatGoogleChat:
		text := "*" + title + "*\n" + m.Alert.Summary + "\n_" + footer(m) + "_"
		if link != "" {
			text += "\n<" + link + "|Open in back office>"
		}
		return map[string]any{"text": text}
	}
	out := map[string]any{"event": m.Event, "text": m.Text, "alert": m.Alert}
	if link != "" {
		out["link"] = link
	}
	return out
}

// Title is the alert's headline for chat channels: what happened, how bad, and the kind.
func Title(m Message) string {
	prefix := map[string]string{"resolved": "Resolved", "reminder": "Reminder", "escalated": "Escalated", "test": "Test"}[m.Event]
	sev := map[Severity]string{Page: "PAGE", Warn: "WARN"}[m.Alert.Severity]
	if sev == "" {
		sev = strings.ToUpper(string(m.Alert.Severity))
	}
	t := sev + " · " + m.Alert.Kind
	if prefix != "" {
		t = prefix + ": " + t
	}
	return t
}

// footer says when, how often, and what a person must do.
func footer(m Message) string {
	a := m.Alert
	parts := []string{"alert " + a.ID}
	if a.Occurrences > 0 {
		parts = append(parts, "seen "+strconv.Itoa(a.Occurrences)+"× since "+a.FirstSeenAt.UTC().Format("2 Jan 15:04 UTC"))
	}
	if m.Event != "resolved" && a.FreezesPayouts {
		parts = append(parts, "payouts are frozen until someone acknowledges it")
	} else if m.Event != "resolved" && a.Severity == Page && m.Event != "test" {
		parts = append(parts, "acknowledge it in the back office")
	}
	return strings.Join(parts, " · ")
}

// Colours by what the event means: resolved green, page red, warning amber, a test indigo (the back office's brand).
func intColour(m Message) int {
	switch {
	case m.Event == "test":
		return 0x4338CA
	case m.Event == "resolved":
		return 0x2E7D32
	case m.Alert.Severity == Page:
		return 0xC62828
	}
	return 0xB26A00
}

func hexColour(m Message) string { return "#" + strconv.FormatInt(int64(intColour(m)), 16) }

func teamsColour(m Message) string {
	switch {
	case m.Event == "test":
		return "Accent"
	case m.Event == "resolved":
		return "Good"
	case m.Alert.Severity == Page:
		return "Attention"
	}
	return "Warning"
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Heartbeat returns a ping of a dead man's switch: a GET of url, which pages someone when the pings stop.
func Heartbeat(url string, c *http.Client) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return errors.New("alerts: bad heartbeat URL")
		}
		return do(c, req, "heartbeat")
	}
}

func do(c *http.Client, req *http.Request, what string) error {
	_, err := once(c, req, what, nil)
	return err
}

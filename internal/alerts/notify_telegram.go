package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
)

// Telegram sends each event to a chat through a Telegram bot (ADR 0056): a short HTML message with the severity, the
// summary and a button into the back office. Pages ring; warnings, reminders of warnings, tests and resolutions arrive
// silently. The bot token is a secret: it is in the request URL, so neither the URL nor the token is ever logged;
// Telegram's own refusal ("chat not found") is, to help fix the configuration.
type Telegram struct {
	Token  string
	ChatID string // a numeric chat id (groups are negative) or @channelname
	Client *http.Client
	// BaseURL is Telegram's Bot API (tests point it at a stand-in); empty means https://api.telegram.org.
	BaseURL       string
	BackOfficeURL string
}

var (
	// TelegramTokenRE is the shape of a bot token from @BotFather.
	TelegramTokenRE = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,64}$`)
	// TelegramChatRE is a chat id or a public channel's @name.
	TelegramChatRE = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)
)

// telegramLimit is Telegram's longest message, in characters.
const telegramLimit = 4096

// Notify implements Notifier.
func (t Telegram) Notify(ctx context.Context, m Message) error {
	msg := map[string]any{"chat_id": t.ChatID, "text": t.Text(m), "parse_mode": "HTML", "disable_notification": t.Silent(m),
		"link_preview_options": map[string]any{"is_disabled": true}}
	if link := Link(t.BackOfficeURL, m.Alert.ID); link != "" && m.Event != "test" {
		msg["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]string{{{"text": "Open in back office", "url": link}}}}
	}
	body, err := marshal(msg)
	if err != nil {
		return err
	}
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := strings.TrimRight(base, "/") + "/bot" + t.Token + "/sendMessage"
	return post(ctx, t.Client, "telegram", func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	}, func(b []byte) string {
		var r struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(b, &r) != nil {
			return ""
		}
		return safeWords(strings.ReplaceAll(r.Description, t.Token, "…")) // never echo the token, should Telegram ever
	})
}

// Silent reports whether the message should arrive without a sound: only a page that is raised, reminded or
// escalated rings.
func (Telegram) Silent(m Message) bool {
	return m.Alert.Severity != Page || m.Event == "resolved" || m.Event == "test"
}

// Text is the HTML message: an icon and the title, the summary, then when and what to do.
func (Telegram) Text(m Message) string {
	icon := "🟠"
	switch {
	case m.Event == "test":
		icon = "🔷"
	case m.Event == "resolved":
		icon = "✅"
	case m.Alert.Severity == Page:
		icon = "🔴"
	}
	e := html.EscapeString
	var b strings.Builder
	b.WriteString(icon + " <b>" + e(Title(m)) + "</b>\n")
	b.WriteString(e(m.Alert.Summary) + "\n")
	if details := detailLines(m.Alert.Details); len(details) > 0 && m.Event != "resolved" {
		b.WriteString("\n")
		for _, l := range details {
			if len(details) > 8 {
				break
			}
			b.WriteString("• " + e(l) + "\n")
		}
	}
	b.WriteString("\n<i>" + e(footer(m)) + "</i>")
	out := b.String()
	if len([]rune(out)) > telegramLimit { // cut before the limit, never inside a tag: drop the details instead
		out = icon + " <b>" + e(Title(m)) + "</b>\n" + e(truncate(m.Alert.Summary, 3000)) + "\n\n<i>" + e(footer(m)) + "</i>"
	}
	return out
}

package alerts

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
)

// ChannelResult is what one channel did with a test message.
type ChannelResult struct {
	Channel string `json:"channel"` // telegram, webhook, email or log
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"` // why it was not delivered, in safe words (never a URL or token)
}

// ErrNoOperator is a test asked for without saying who asked.
var ErrNoOperator = errors.New("alerts: who sends the test must be named")

// SendTest sends a test message to every channel on its own, so a broken one shows beside the working ones, and
// records who asked and what came of it. With no channel configured the only one is the log, which never reaches a
// person: the result says so.
func (s *Service) SendTest(ctx context.Context, operator string) ([]ChannelResult, error) {
	if operator == "" {
		return nil, ErrNoOperator
	}
	now, err := s.clk.Now(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	m := Message{Event: "test", Alert: View{ID: "test", Kind: "alerts.test", Subject: "channels", Severity: Warn,
		Summary:     "Test from the back office, sent by " + operator + ": if you can read this, 4draws alerts reach you here.",
		FirstSeenAt: now, LastSeenAt: now}}
	m.Text = Text("test", m.Alert)
	channels := []Notifier{s.notify}
	if multi, ok := s.notify.(Multi); ok && len(multi) > 0 {
		channels = multi
	}
	out := make([]ChannelResult, 0, len(channels))
	for _, n := range channels {
		r := ChannelResult{Channel: name(n), OK: true}
		if _, log := n.(LogNotifier); log {
			r.OK, r.Error = false, "no channel is configured: alerts are only logged (set ALERT_TELEGRAM_BOT_TOKEN and ALERT_TELEGRAM_CHAT_ID, ALERT_WEBHOOK_URL or ALERT_EMAILS)"
		} else if err := n.Notify(ctx, m); err != nil {
			r.OK, r.Error = false, safeWords(err.Error())
		}
		out = append(out, r)
	}
	details := map[string]any{"results": out}
	return out, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.audit.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: "alert.test_sent",
			EntityType: "alert", EntityID: "test", Details: details})
	})
}

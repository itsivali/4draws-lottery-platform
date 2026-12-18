package config

import (
	"errors"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Alerts configures where alerts go and when the checks warn and page (internal/alerts, docs/runbooks/alerts.md).
// Every channel is optional: without any, alerts are logged (ERROR "alert") and kept in audit.alerts; without a
// heartbeat, nothing notices a worker that stopped running.
type Alerts struct {
	// WebhookURL receives each alert (ALERT_WEBHOOK_URL, a secret): Slack, Discord, a Teams workflow, Google Chat or any
	// receiver of JSON. WebhookFormat (ALERT_WEBHOOK_FORMAT) overrides the format chosen from the URL's host;
	// WebhookSecret (ALERT_WEBHOOK_SECRET, a secret) signs generic payloads (ADR 0056).
	WebhookURL    string
	WebhookFormat string
	WebhookSecret string
	// TelegramToken and TelegramChatID (ALERT_TELEGRAM_BOT_TOKEN, a secret, and ALERT_TELEGRAM_CHAT_ID) send each alert
	// to a Telegram chat through a bot; both or neither.
	TelegramToken  string
	TelegramChatID string
	// Emails are the on-call addresses (ALERT_EMAILS, comma-separated) that receive each alert as plain text through the
	// SMTP server of Mail; with no SMTP_HOST the emails are only logged.
	Emails []string
	// HeartbeatURL is requested after every watch that ran all its checks: a dead man's switch (healthchecks.io and
	// similar) that pages when the pings stop. It is a secret.
	HeartbeatURL string
	// Withheld tax not yet remitted to KRA warns after KRARemitWarnAfter and pages after KRARemitDueAfter (placeholders
	// until a tax adviser confirms the deadline).
	KRARemitWarnAfter time.Duration
	KRARemitDueAfter  time.Duration
	// Thresholds are the waits of the other checks (ADR 0025); the same fields as alerts.Thresholds.
	Thresholds AlertThresholds
}

// AlertThresholds mirrors alerts.Thresholds field for field (the app converts between them), read from the
// environment variables named in loadAlerts.
type AlertThresholds struct {
	TopUpUnconfirmedWarn time.Duration
	TopUpUnconfirmedPage time.Duration
	TopUpPendingGrace    time.Duration
	SuspenseWarn         time.Duration
	SuspensePage         time.Duration
	JobRetryWarnAttempts int
	KYCQueueWarn         time.Duration
	KYCQueuePage         time.Duration
	PayoutApprovalWarn   time.Duration
	PayoutApprovalPage   time.Duration
	B2CFloatFloorKES     int64
	ClosureWaitWarn      time.Duration
	DarajaThrottleWindow time.Duration
	DarajaThrottleCount  int
	StatementCheckDays   int
	PrizeUnpaidWarn      time.Duration
	PrizeUnpaidPage      time.Duration
}

// defaultAlertThresholds are alerts.DefaultThresholds (kept identical by TestLoad_AlertThresholdDefaults in internal/app).
func defaultAlertThresholds() AlertThresholds {
	return AlertThresholds{
		TopUpUnconfirmedWarn: 30 * time.Minute, TopUpUnconfirmedPage: 4 * time.Hour, TopUpPendingGrace: 10 * time.Minute,
		SuspenseWarn: time.Hour, SuspensePage: 24 * time.Hour,
		JobRetryWarnAttempts: 5,
		KYCQueueWarn:         24 * time.Hour, KYCQueuePage: 72 * time.Hour,
		PayoutApprovalWarn: 2 * time.Hour, PayoutApprovalPage: 24 * time.Hour,
		B2CFloatFloorKES:     0,
		ClosureWaitWarn:      7 * 24 * time.Hour,
		DarajaThrottleWindow: 15 * time.Minute, DarajaThrottleCount: 5,
		StatementCheckDays: 0,
		PrizeUnpaidWarn:    72 * time.Hour, PrizeUnpaidPage: 240 * time.Hour,
	}
}

var (
	telegramTokenRE = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,64}$`)
	telegramChatRE  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)
)

func loadAlerts() (Alerts, error) {
	a := Alerts{WebhookURL: os.Getenv("ALERT_WEBHOOK_URL"), HeartbeatURL: os.Getenv("ALERT_HEARTBEAT_URL"),
		KRARemitWarnAfter: 72 * time.Hour, KRARemitDueAfter: 120 * time.Hour, Thresholds: defaultAlertThresholds()}
	for _, u := range []string{a.WebhookURL, a.HeartbeatURL} {
		if u == "" {
			continue
		}
		p, err := url.Parse(u)
		if err != nil || p.Scheme != "https" || p.Host == "" {
			return Alerts{}, errors.New("config: ALERT_WEBHOOK_URL and ALERT_HEARTBEAT_URL must be https URLs")
		}
	}
	a.WebhookFormat = strings.ToLower(strings.TrimSpace(os.Getenv("ALERT_WEBHOOK_FORMAT")))
	if a.WebhookFormat == "auto" {
		a.WebhookFormat = ""
	}
	if a.WebhookFormat != "" && !slices.Contains([]string{"slack", "discord", "teams", "googlechat", "generic"}, a.WebhookFormat) {
		return Alerts{}, errors.New("config: ALERT_WEBHOOK_FORMAT must be auto, slack, discord, teams, googlechat or generic")
	}
	a.WebhookSecret = os.Getenv("ALERT_WEBHOOK_SECRET")
	if a.WebhookSecret != "" && len(a.WebhookSecret) < 16 {
		return Alerts{}, errors.New("config: ALERT_WEBHOOK_SECRET must be at least 16 random characters")
	}
	a.TelegramToken, a.TelegramChatID = strings.TrimSpace(os.Getenv("ALERT_TELEGRAM_BOT_TOKEN")), strings.TrimSpace(os.Getenv("ALERT_TELEGRAM_CHAT_ID"))
	switch {
	case (a.TelegramToken == "") != (a.TelegramChatID == ""):
		return Alerts{}, errors.New("config: set both ALERT_TELEGRAM_BOT_TOKEN and ALERT_TELEGRAM_CHAT_ID, or neither")
	case a.TelegramToken != "" && !telegramTokenRE.MatchString(a.TelegramToken):
		return Alerts{}, errors.New("config: ALERT_TELEGRAM_BOT_TOKEN is not a bot token from @BotFather (digits, a colon, then the secret)")
	case a.TelegramChatID != "" && !telegramChatRE.MatchString(a.TelegramChatID):
		return Alerts{}, errors.New("config: ALERT_TELEGRAM_CHAT_ID must be a chat id (such as -1001234567890) or @channelname")
	}
	for _, addr := range strings.Split(os.Getenv("ALERT_EMAILS"), ",") {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			continue
		}
		if _, err := mail.ParseAddress(addr); err != nil {
			return Alerts{}, errors.New("config: ALERT_EMAILS must be email addresses separated by commas")
		}
		a.Emails = append(a.Emails, addr)
	}
	th := &a.Thresholds
	durations := map[string]*time.Duration{
		"KRA_REMIT_WARN_AFTER": &a.KRARemitWarnAfter, "KRA_REMIT_DUE_AFTER": &a.KRARemitDueAfter,
		"TOPUP_UNCONFIRMED_WARN_AFTER": &th.TopUpUnconfirmedWarn, "TOPUP_UNCONFIRMED_PAGE_AFTER": &th.TopUpUnconfirmedPage,
		"TOPUP_PENDING_GRACE": &th.TopUpPendingGrace,
		"SUSPENSE_WARN_AFTER": &th.SuspenseWarn, "SUSPENSE_PAGE_AFTER": &th.SuspensePage,
		"KYC_QUEUE_WARN_AFTER": &th.KYCQueueWarn, "KYC_QUEUE_PAGE_AFTER": &th.KYCQueuePage,
		"PAYOUT_APPROVAL_WARN_AFTER": &th.PayoutApprovalWarn, "PAYOUT_APPROVAL_PAGE_AFTER": &th.PayoutApprovalPage,
		"CLOSURE_WAIT_WARN_AFTER": &th.ClosureWaitWarn, "DARAJA_THROTTLE_WINDOW": &th.DarajaThrottleWindow,
		"PRIZE_UNPAID_WARN_AFTER": &th.PrizeUnpaidWarn, "PRIZE_UNPAID_PAGE_AFTER": &th.PrizeUnpaidPage,
	}
	for env, d := range durations {
		if v := os.Getenv(env); v != "" {
			parsed, err := time.ParseDuration(v)
			if err != nil || parsed <= 0 {
				return Alerts{}, errors.New("config: " + env + " must be a positive duration such as 72h")
			}
			*d = parsed
		}
	}
	counts := map[string]*int{"JOB_RETRY_WARN_ATTEMPTS": &th.JobRetryWarnAttempts, "DARAJA_THROTTLE_COUNT": &th.DarajaThrottleCount}
	for env, n := range counts {
		if v := os.Getenv(env); v != "" {
			parsed, err := strconv.Atoi(v)
			if err != nil || parsed < 1 {
				return Alerts{}, errors.New("config: " + env + " must be a whole number of at least 1")
			}
			*n = parsed
		}
	}
	if v := os.Getenv("B2C_FLOAT_FLOOR_KES"); v != "" {
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil || parsed < 0 {
			return Alerts{}, errors.New("config: B2C_FLOAT_FLOOR_KES must be whole KES (0 switches the check off)")
		}
		th.B2CFloatFloorKES = parsed
	}
	if v := os.Getenv("STATEMENT_CHECK_DAYS"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 || parsed > 31 {
			return Alerts{}, errors.New("config: STATEMENT_CHECK_DAYS must be a whole number of days from 0 (off) to 31")
		}
		th.StatementCheckDays = parsed
	}
	for _, pair := range []struct {
		warn, page string
		w, p       time.Duration
	}{
		{"KRA_REMIT_WARN_AFTER", "KRA_REMIT_DUE_AFTER", a.KRARemitWarnAfter, a.KRARemitDueAfter},
		{"TOPUP_UNCONFIRMED_WARN_AFTER", "TOPUP_UNCONFIRMED_PAGE_AFTER", th.TopUpUnconfirmedWarn, th.TopUpUnconfirmedPage},
		{"SUSPENSE_WARN_AFTER", "SUSPENSE_PAGE_AFTER", th.SuspenseWarn, th.SuspensePage},
		{"KYC_QUEUE_WARN_AFTER", "KYC_QUEUE_PAGE_AFTER", th.KYCQueueWarn, th.KYCQueuePage},
		{"PAYOUT_APPROVAL_WARN_AFTER", "PAYOUT_APPROVAL_PAGE_AFTER", th.PayoutApprovalWarn, th.PayoutApprovalPage},
		{"PRIZE_UNPAID_WARN_AFTER", "PRIZE_UNPAID_PAGE_AFTER", th.PrizeUnpaidWarn, th.PrizeUnpaidPage},
	} {
		if pair.w > pair.p {
			return Alerts{}, errors.New("config: " + pair.warn + " must not be after " + pair.page)
		}
	}
	return a, nil
}

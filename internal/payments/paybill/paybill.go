// Package paybill registers the paybill's validation and confirmation addresses with Daraja from inside the API,
// which already holds the credentials, so an admin can move the paybill to a new host (a domain change) without anyone
// copying a secret into a shell. Each attempt, refused or not, is recorded in the audit log.
package paybill

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/config"
)

// Audit actions.
const (
	ActionRegistered = "paybill.urls_registered"
	ActionRefused    = "paybill.urls_register_failed"
)

var (
	// ErrNoOperator is a registration asked for without saying who asked.
	ErrNoOperator = errors.New("paybill: who registers must be named")
	// ErrConfirmationRequired is a production registration without the shortcode typed back: a production shortcode
	// registers once, and changing its addresses afterwards needs Safaricom.
	ErrConfirmationRequired = errors.New("paybill: type the shortcode to register production addresses")
)

// Registrar is the Daraja call (daraja.Client).
type Registrar interface {
	RegisterC2BURLs(ctx context.Context, validationURL, confirmationURL, responseType string) error
}

// Service registers the paybill addresses.
type Service struct {
	pool       *pgxpool.Pool
	client     Registrar
	aw         *audit.Writer
	shortCode  string
	validate   string
	confirm    string
	secret     string // the callback path segment: never shown or recorded
	production bool
}

// New returns the service, or nil when the paybill is not configured.
func New(pool *pgxpool.Pool, client Registrar, aw *audit.Writer, p config.Payments) *Service {
	if !p.C2BEnabled() || client == nil {
		return nil
	}
	u, _ := url.Parse(p.BaseURL)
	return &Service{pool: pool, client: client, aw: aw, shortCode: p.C2BShortCode,
		validate: p.C2BURL("validate"), confirm: p.C2BURL("confirm"), secret: p.CallbackPath,
		production: u != nil && u.Hostname() == "api.safaricom.co.ke"}
}

// Registration is one attempt.
type Registration struct {
	At              time.Time `json:"at"`
	Operator        string    `json:"operator"`
	OK              bool      `json:"ok"`
	Error           string    `json:"error,omitempty"` // Daraja's refusal in safe words
	ValidationURL   string    `json:"validation_url"`  // the callback secret replaced by "…"
	ConfirmationURL string    `json:"confirmation_url"`
}

// Status is what would be registered and the last attempt.
type Status struct {
	ShortCode       string        `json:"shortcode"`
	Environment     string        `json:"environment"` // sandbox or production
	ValidationURL   string        `json:"validation_url"`
	ConfirmationURL string        `json:"confirmation_url"`
	Last            *Registration `json:"last,omitempty"`
}

func (s *Service) environment() string {
	if s.production {
		return "production"
	}
	return "sandbox"
}

// mask hides the callback secret in an address.
func (s *Service) mask(u string) string {
	if s.secret == "" {
		return u
	}
	return strings.ReplaceAll(u, s.secret, "…")
}

// Status reports the addresses this API would register and the last attempt the audit log holds.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{ShortCode: s.shortCode, Environment: s.environment(), ValidationURL: s.mask(s.validate), ConfirmationURL: s.mask(s.confirm)}
	var (
		r       Registration
		action  string
		v, c, e *string
	)
	err := s.pool.QueryRow(ctx, `SELECT at, coalesce(actor_id, ''), action, details->>'validation_url', details->>'confirmation_url', details->>'error'
		FROM audit.audit_log WHERE entity_type = 'paybill' AND action IN ($1, $2) ORDER BY id DESC LIMIT 1`,
		ActionRegistered, ActionRefused).Scan(&r.At, &r.Operator, &action, &v, &c, &e)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return st, nil
	case err != nil:
		return Status{}, err
	}
	r.OK = action == ActionRegistered
	for p, d := range map[*string]*string{&r.ValidationURL: v, &r.ConfirmationURL: c, &r.Error: e} {
		if d != nil {
			*p = *d
		}
	}
	st.Last = &r
	return st, nil
}

// Register asks Daraja to send this shortcode's validations and confirmations to this API's public address. In
// production, confirm must be the shortcode. A refusal by Daraja is a result, not an error: it is recorded and shown.
func (s *Service) Register(ctx context.Context, operator, confirm string) (Registration, error) {
	if operator == "" {
		return Registration{}, ErrNoOperator
	}
	if s.production && strings.TrimSpace(confirm) != s.shortCode {
		return Registration{}, ErrConfirmationRequired
	}
	r := Registration{Operator: operator, OK: true, ValidationURL: s.mask(s.validate), ConfirmationURL: s.mask(s.confirm)}
	// cancel when our validation address cannot be reached: a payment we could not check is refused, not taken
	if err := s.client.RegisterC2BURLs(ctx, s.validate, s.confirm, daraja.C2BCancelOnTimeout); err != nil {
		r.OK, r.Error = false, safe(s.mask(err.Error()))
	}
	action, details := ActionRegistered, map[string]any{"shortcode": s.shortCode, "environment": s.environment(),
		"validation_url": r.ValidationURL, "confirmation_url": r.ConfirmationURL}
	if !r.OK {
		action, details["error"] = ActionRefused, r.Error
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.aw.Record(ctx, tx, audit.Event{ActorType: audit.Staff, ActorID: operator, Action: action,
			EntityType: "paybill", EntityID: s.shortCode, Details: details}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT now()`).Scan(&r.At)
	})
	return r, err
}

// safe keeps an error to one short line.
func safe(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}

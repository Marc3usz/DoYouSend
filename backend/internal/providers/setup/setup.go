// Package setup builds the concrete e-mail and SMS adapters from a Config. It
// lives apart from providers to break the import cycle: providers/email and
// providers/sms depend on providers, so the factory that imports them cannot
// live there.
//
// Usage (cmd/api): Live wraps the adapters built from the panel settings and
// hands the current ones to the outbox (outbox.Senders).
package setup

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/email"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms"
)

// ErrUnsupportedProvider is returned when a configured provider name has no
// matching implementation.
var ErrUnsupportedProvider = errors.New("unsupported provider")

// Config holds everything the factory needs to build the e-mail and SMS adapters.
type Config struct {
	// EmailProvider selects the e-mail adapter: "mailpit" (default) or "sendgrid".
	EmailProvider string

	// SMTP settings used by the mailpit adapter.
	SMTPHost     string
	SMTPPort     string
	SMTPUsername string
	SMTPPassword string
	EmailFrom    string

	// SendGrid settings (used when EmailProvider == "sendgrid").
	SendGridAPIKey           string
	SendGridSandbox          bool
	SendGridRegion           string
	SendGridWebhookPublicKey string

	// Postal address shown in SendGrid sender-verification e-mails
	// (SENDGRID_SENDER_*, ADR-0016). Optional in the API.
	SenderAddress string
	SenderCity    string
	SenderZip     string
	SenderCountry string

	// SMSProvider selects the SMS adapter: "fake" (default) or "smsplanet".
	SMSProvider string
	// SMSPlanet settings (used when SMSProvider == "smsplanet").
	SMSPlanetToken   string
	SMSPlanetBaseURL string // empty: production API; locally the smsplanet-mock
	// SMSSenderName is the alphanumeric sender of one-way SMS (no replies).
	SMSSenderName string
	// SMSTestMode makes the gateway validate without sending.
	SMSTestMode bool
	// SMSChunkSize is how many numbers one gateway request carries.
	SMSChunkSize int
	// SMSMaxParts limits the parts of one SMS; 0 means no limit.
	SMSMaxParts int

	// DryRun prevents any real outbound delivery when true: both adapters are
	// wrapped so they are never called (CLAUDE.md rule 3).
	DryRun bool
}

// ConfigFromEnv reads provider-related environment variables with safe
// defaults matching .env.example (DRY_RUN on, Mailpit, fake SMS).
func ConfigFromEnv() Config {
	return Config{
		EmailProvider:            envOr("EMAIL_PROVIDER", "mailpit"),
		SMTPHost:                 envOr("SMTP_HOST", "localhost"),
		SMTPPort:                 envOr("SMTP_PORT", "1025"),
		SMTPUsername:             envOr("SMTP_USERNAME", ""),
		SMTPPassword:             envOr("SMTP_PASSWORD", ""),
		EmailFrom:                envOr("EMAIL_FROM", "DoYouSend <no-reply@example.test>"),
		SendGridAPIKey:           envOr("SENDGRID_API_KEY", ""),
		SendGridSandbox:          envOr("SENDGRID_SANDBOX", "false") == "true",
		SendGridRegion:           envOr("SENDGRID_REGION", "global"),
		SendGridWebhookPublicKey: envOr("SENDGRID_WEBHOOK_PUBLIC_KEY", ""),
		SenderAddress:            envOr("SENDGRID_SENDER_ADDRESS", ""),
		SenderCity:               envOr("SENDGRID_SENDER_CITY", ""),
		SenderZip:                envOr("SENDGRID_SENDER_ZIP", ""),
		SenderCountry:            envOr("SENDGRID_SENDER_COUNTRY", ""),
		SMSProvider:              envOr("SMS_PROVIDER", "fake"),
		SMSPlanetToken:           envOr("SMSPLANET_API_TOKEN", ""),
		SMSPlanetBaseURL:         envOr("SMSPLANET_BASE_URL", ""),
		SMSSenderName:            envOr("SMS_SENDER_NAME", "SZKOLA-TEST"),
		SMSTestMode:              envOr("SMS_TEST_MODE", "false") == "true",
		DryRun:                   envOr("DRY_RUN", "true") == "true",
	}
}

// Providers groups the built adapters.
type Providers struct {
	Email  providers.EmailSender
	SMS    providers.SMSSender
	dryRun bool
}

// New builds the adapters selected by cfg and, with DryRun, wraps both so they
// are never called.
func New(cfg Config, logger *slog.Logger) (*Providers, error) {
	if logger == nil {
		logger = slog.Default()
	}
	em, err := newEmailProvider(cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("init email provider %q: %w", cfg.EmailProvider, err)
	}
	sm, err := newSMSProvider(cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("init sms provider %q: %w", cfg.SMSProvider, err)
	}
	if cfg.DryRun {
		em = providers.WrapDryRunEmail(em, logger)
		sm = providers.WrapDryRunSMS(sm, func(body string) int { return messaging.MeasureSMS(body).Parts }, logger)
	}
	return &Providers{Email: em, SMS: sm, dryRun: cfg.DryRun}, nil
}

// SMSProfiler returns the account profile of the SMS gateway, or nil. Under
// DRY_RUN only the in-memory fake answers: no real API is called
// (CLAUDE.md rule 3).
func (p *Providers) SMSProfiler() sms.Profiler {
	if p == nil || p.SMS == nil {
		return nil
	}
	inner := p.SMS
	if p.dryRun {
		u, ok := p.SMS.(interface{ Unwrap() providers.SMSSender })
		if !ok {
			return nil
		}
		if fake, ok := u.Unwrap().(*sms.Fake); ok {
			return fake
		}
		return nil
	}
	if prof, ok := inner.(sms.Profiler); ok {
		return prof
	}
	return nil
}

// SMSReporter returns the gateway to ask about missing delivery reports, or nil
// when it cannot be asked. Under DRY_RUN nothing is asked.
func (p *Providers) SMSReporter() providers.SMSReporter {
	if p == nil || p.dryRun {
		return nil
	}
	r, _ := p.SMS.(providers.SMSReporter)
	return r
}

// EmailProfiler returns the account profile of the e-mail provider, or nil.
// Under DRY_RUN only the local Mailpit answers.
func (p *Providers) EmailProfiler() email.Profiler {
	if p == nil || p.Email == nil {
		return nil
	}
	inner := p.Email
	if p.dryRun {
		u, ok := p.Email.(interface{ Unwrap() providers.EmailSender })
		if !ok {
			return nil
		}
		inner = u.Unwrap()
		if n, ok := inner.(interface{ Unwrap() providers.Provider }); ok {
			if mp, ok := n.Unwrap().(*email.Mailpit); ok {
				return mp
			}
		}
		return nil
	}
	if n, ok := inner.(interface{ Unwrap() providers.Provider }); ok {
		if prof, ok := n.Unwrap().(email.Profiler); ok {
			return prof
		}
	}
	return nil
}

// NewSenderVerifier returns the sender-identity manager for cfg (ADR-0016).
// With DryRun, or with an e-mail provider other than SendGrid, it is the
// in-memory email.FakeSenders. live is false in that case.
func NewSenderVerifier(cfg Config, logger *slog.Logger) (verifier email.SenderVerifier, live bool, err error) {
	if cfg.DryRun || cfg.EmailProvider != "sendgrid" {
		return email.NewFakeSenders(logger), false, nil
	}
	if cfg.SendGridAPIKey == "" {
		return nil, false, fmt.Errorf("SENDGRID_API_KEY is required when EMAIL_PROVIDER=sendgrid")
	}
	c, err := email.NewSendGridSenders(email.SendGridConfig{APIKey: cfg.SendGridAPIKey, Region: cfg.SendGridRegion}, logger)
	if err != nil {
		return nil, false, err
	}
	return c, true, nil
}

// named keeps the concrete adapter reachable (Unwrap) behind providers.Named.
type named struct {
	providers.EmailSender
	inner providers.Provider
}

func (n named) Unwrap() providers.Provider { return n.inner }

func withName(p providers.Provider, name string) providers.EmailSender {
	return named{EmailSender: providers.Named(p, name), inner: p}
}

func newEmailProvider(cfg Config, logger *slog.Logger) (providers.EmailSender, error) {
	switch cfg.EmailProvider {
	case "mailpit":
		return withName(email.NewMailpit(email.MailpitConfig{
			Host:     cfg.SMTPHost,
			Port:     cfg.SMTPPort,
			From:     cfg.EmailFrom,
			Username: cfg.SMTPUsername,
			Password: cfg.SMTPPassword,
			DryRun:   cfg.DryRun,
		}, logger), "mailpit"), nil
	case "sendgrid":
		if cfg.SendGridAPIKey == "" {
			return nil, fmt.Errorf("SENDGRID_API_KEY is required when EMAIL_PROVIDER=sendgrid")
		}
		sg, err := email.NewSendGrid(email.SendGridConfig{
			APIKey:  cfg.SendGridAPIKey,
			From:    cfg.EmailFrom,
			Sandbox: cfg.SendGridSandbox,
			Region:  cfg.SendGridRegion,
		}, logger)
		if err != nil {
			return nil, err
		}
		return withName(sg, "sendgrid"), nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedProvider, cfg.EmailProvider)
	}
}

func newSMSProvider(cfg Config, logger *slog.Logger) (providers.SMSSender, error) {
	switch cfg.SMSProvider {
	case "fake":
		return sms.NewFake(logger), nil
	case "smsplanet":
		if cfg.SMSPlanetToken == "" {
			return nil, fmt.Errorf("SMSPLANET_API_TOKEN is required when SMS_PROVIDER=smsplanet")
		}
		return sms.NewPlanet(sms.PlanetConfig{
			BaseURL: cfg.SMSPlanetBaseURL, Token: cfg.SMSPlanetToken,
			MaxBatch: cfg.SMSChunkSize, TestMode: cfg.SMSTestMode,
		}, logger)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedProvider, cfg.SMSProvider)
	}
}

// envOr reads an environment variable or returns the fallback.
func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

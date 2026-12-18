package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
)

// DryRunIDPrefix starts every provider message ID made up under DRY_RUN.
const DryRunIDPrefix = "dryrun-"

// LikePrefixSQL quotes prefix as an SQL LIKE pattern matching strings that
// start with it.
func LikePrefixSQL(prefix string) string {
	escaped := strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`, `'`, `''`).Replace(prefix)
	return "'" + escaped + "%'"
}

func dryRunID(kind string) (string, error) {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", TransientError(fmt.Errorf("dry run message id: %w", err))
	}
	return DryRunIDPrefix + kind + "-" + hex.EncodeToString(suffix[:]), nil
}

// dryRunEmail suppresses every e-mail (CLAUDE.md rule 3).
type dryRunEmail struct {
	inner  EmailSender
	logger *slog.Logger
}

// WrapDryRunEmail returns a sender that never calls inner and reports every
// message as simulated.
func WrapDryRunEmail(inner EmailSender, logger *slog.Logger) EmailSender {
	if logger == nil {
		logger = slog.Default()
	}
	return &dryRunEmail{inner: inner, logger: logger}
}

func (d *dryRunEmail) Send(ctx context.Context, msg Message) (Result, error) {
	if ctx.Err() != nil {
		return Result{}, TransientError(fmt.Errorf("send email: %w", ctx.Err()))
	}
	if msg.To == "" || strings.ContainsAny(msg.To, "\r\n") {
		return Result{}, PermanentError(fmt.Errorf("send email to recipient %s: %w", msg.RecipientID, ErrInvalidRecipient))
	}
	id, err := dryRunID("email")
	if err != nil {
		return Result{}, err
	}
	d.logger.Info("dry run: e-mail suppressed", "delivery_id", msg.DeliveryID, "provider_message_id", id)
	return Result{ProviderMessageID: id, Simulated: true}, nil
}

func (d *dryRunEmail) Channel() Channel { return ChannelEmail }
func (d *dryRunEmail) Name() string     { return d.inner.Name() }

// Unwrap returns the wrapped sender.
func (d *dryRunEmail) Unwrap() EmailSender { return d.inner }

// dryRunSMS suppresses every SMS (CLAUDE.md rule 3).
type dryRunSMS struct {
	inner  SMSSender
	logger *slog.Logger
	parts  func(body string) int
}

// WrapDryRunSMS returns a sender that never calls inner; parts measures a body
// so cost estimates stay right.
func WrapDryRunSMS(inner SMSSender, parts func(body string) int, logger *slog.Logger) SMSSender {
	if logger == nil {
		logger = slog.Default()
	}
	return &dryRunSMS{inner: inner, logger: logger, parts: parts}
}

func (d *dryRunSMS) SendSMS(ctx context.Context, b SMSBatch) (SMSResult, error) {
	if ctx.Err() != nil {
		return SMSResult{}, TransientError(fmt.Errorf("send sms: %w", ctx.Err()))
	}
	if len(b.To) == 0 {
		return SMSResult{}, PermanentError(fmt.Errorf("send sms: %w", ErrInvalidRecipient))
	}
	id, err := dryRunID("sms")
	if err != nil {
		return SMSResult{}, err
	}
	d.logger.Info("dry run: sms suppressed", "provider_message_id", id, "numbers", len(b.To))
	res := SMSResult{ProviderMessageID: id, Simulated: true}
	if d.parts != nil {
		res.Parts = d.parts(b.Body)
	}
	return res, nil
}

func (d *dryRunSMS) MaxBatch() int     { return d.inner.MaxBatch() }
func (d *dryRunSMS) Name() string      { return d.inner.Name() }
func (d *dryRunSMS) Unwrap() SMSSender { return d.inner }

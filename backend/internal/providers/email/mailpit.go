// Package email implements the e-mail channel. Locally it talks to Mailpit, so no message
// ever leaves the developer's machine. Owner: DEV C (MichalK252).
package email

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// MailpitConfig holds the SMTP connection details for Mailpit.
// Values come from the environment via platform/config (see .env.example).
type MailpitConfig struct {
	Host     string // SMTP_HOST, default "localhost"
	Port     string // SMTP_PORT, default "1025"
	From     string // EMAIL_FROM, e.g. "Szkola Testowa <no-reply@example.test>"
	Username string // SMTP_USERNAME (empty for Mailpit)
	Password string // SMTP_PASSWORD (empty for Mailpit)
	DryRun   bool   // DRY_RUN flag from config
}

// Mailpit sends e-mails via SMTP to a local Mailpit instance.
// In production this struct can be replaced by a different implementation
// behind the same providers.Provider interface.
//
// Safe for concurrent use.
type Mailpit struct {
	cfg    MailpitConfig
	logger *slog.Logger
}

// NewMailpit creates a Mailpit email provider.
// If logger is nil, slog.Default() is used.
func NewMailpit(cfg MailpitConfig, logger *slog.Logger) *Mailpit {
	if logger == nil {
		logger = slog.Default()
	}
	return &Mailpit{
		cfg:    cfg,
		logger: logger,
	}
}

// Send delivers an e-mail via SMTP with context-aware timeout and header validation.
//
// Errors are classified as:
//   - permanent: empty To, CRLF in headers (injection attempt), SMTP 5xx,
//   - transient: connection timeout, connection refused, SMTP 4xx.
func (m *Mailpit) Send(ctx context.Context, msg providers.Message) (providers.Result, error) {
	if ctx.Err() != nil {
		return providers.Result{}, providers.TransientError(
			fmt.Errorf("send email to recipient %s: %w", msg.RecipientID, ctx.Err()),
		)
	}

	if msg.To == "" {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send email to recipient %s: %w", msg.RecipientID, providers.ErrInvalidRecipient),
		)
	}

	// Guard against header injection via carriage returns or newlines.
	if strings.ContainsAny(msg.To, "\r\n") {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send email to recipient %s: recipient address contains newline", msg.RecipientID),
		)
	}
	if strings.ContainsAny(msg.Subject, "\r\n") {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send email to recipient %s: subject contains newline", msg.RecipientID),
		)
	}

	if strings.ContainsAny(msg.MessageID+msg.InReplyTo+strings.Join(msg.References, ""), "\r\n") {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send email to recipient %s: threading header contains newline", msg.RecipientID),
		)
	}

	msgID := msg.MessageID
	if msgID == "" {
		msgID = generateMessageID(m.cfg.Host)
	}

	// Short-circuit if DRY_RUN is active so no network transmission happens.
	if m.cfg.DryRun {
		m.logger.Info("dry run: email suppressed",
			"recipient_id", msg.RecipientID,
			"provider_message_id", msgID,
		)
		return providers.Result{ProviderMessageID: msgID, Simulated: true}, nil
	}

	envelopeFrom, headerFrom := senderAddress(m.cfg.From)
	if !msg.From.IsZero() {
		// A sender chosen for the batch (ADR-0021) replaces the configured one.
		chosen := netmail.Address{Name: msg.From.Name, Address: msg.From.Email}
		envelopeFrom, headerFrom = chosen.Address, chosen.String()
	}
	replyTo := ""
	if !msg.ReplyTo.IsZero() {
		replyTo = (&netmail.Address{Name: msg.ReplyTo.Name, Address: msg.ReplyTo.Email}).String()
	}
	body := buildRFC822(headerFrom, replyTo, msg.To, msg.Subject, msg.Body, msgID, msg.InReplyTo, msg.References)

	addr := net.JoinHostPort(m.cfg.Host, m.cfg.Port)

	// Connect with context support so hanging connections don't block indefinitely.
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}
	defer func() { _ = conn.Close() }()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	}

	// Ensure immediate unblocking if the context is cancelled during the SMTP exchange.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	client, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}
	defer func() { _ = client.Close() }()

	if m.cfg.Username != "" {
		auth := smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)
		if ok, _ := client.Extension("AUTH"); ok {
			if err := client.Auth(auth); err != nil {
				return providers.Result{}, classifySMTPError(msg.RecipientID, err)
			}
		}
	}

	if err := client.Mail(envelopeFrom); err != nil {
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}
	if err := client.Rcpt(msg.To); err != nil {
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}

	w, err := client.Data()
	if err != nil {
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		_ = w.Close()
		return providers.Result{}, classifySMTPError(msg.RecipientID, err)
	}
	if err := w.Close(); err != nil {
		// A reply code is a clear answer. Without one (timeout, dropped connection)
		// the server has the whole message and may have queued it: unclassified,
		// so it is not retried automatically and nobody gets it twice.
		var reply *textproto.Error
		if errors.As(err, &reply) {
			return providers.Result{}, classifySMTPError(msg.RecipientID, err)
		}
		return providers.Result{}, providers.UncertainError(fmt.Errorf("send email to recipient %s: no answer after the message was sent: %w", msg.RecipientID, err))
	}

	_ = client.Quit()

	// Never log the full e-mail address or body — only the recipient ID (backend/CLAUDE.md).
	m.logger.Info("email sent via mailpit",
		"recipient_id", msg.RecipientID,
		"provider_message_id", msgID,
	)

	return providers.Result{ProviderMessageID: msgID}, nil
}

// Channel returns providers.ChannelEmail.
func (m *Mailpit) Channel() providers.Channel {
	return providers.ChannelEmail
}

// senderAddress splits EMAIL_FROM into the bare address for the SMTP envelope
// (MAIL FROM accepts no display name) and the From header, where a non-ASCII
// display name such as "Szkoła" is RFC 2047 encoded. A value net/mail cannot
// parse is used as is for both.
func senderAddress(from string) (envelope, header string) {
	addr, err := netmail.ParseAddress(from)
	if err != nil {
		return from, from
	}
	return addr.Address, addr.String()
}

// buildRFC822 constructs an RFC 822/5322 compliant message with Q-encoded subject
// and a dedicated Message-ID header. An empty replyTo leaves out Reply-To;
// inReplyTo and references thread a reply under the message it answers.
func buildRFC822(from, replyTo, to, subject, body, msgID, inReplyTo string, references []string) string {
	encodedSubject := mime.QEncoding.Encode("utf-8", subject)

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from)
	if replyTo != "" {
		fmt.Fprintf(&b, "Reply-To: %s\r\n", replyTo)
	}
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", encodedSubject)
	fmt.Fprintf(&b, "Message-ID: %s\r\n", msgID)
	if inReplyTo != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\n", inReplyTo)
	}
	if len(references) > 0 {
		fmt.Fprintf(&b, "References: %s\r\n", strings.Join(references, " "))
	}
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	return b.String()
}

// generateMessageID produces a globally unique RFC 5322 Message-ID header.
func generateMessageID(host string) string {
	if host == "" {
		host = "localhost"
	}
	var randBytes [8]byte
	_, _ = rand.Read(randBytes[:])
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UnixNano(), hex.EncodeToString(randBytes[:]), host)
}

// classifySMTPError maps SMTP and network errors to permanent or transient errors.
func classifySMTPError(recipientID string, err error) error {
	wrap := func(err error) error {
		return fmt.Errorf("send email to recipient %s: %w", recipientID, err)
	}

	// Protocol-level SMTP response codes from textproto.
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		// 535: authentication credentials invalid; 530: the server requires a login
		// that is not configured; 534/538: it wants a stronger mechanism or TLS.
		if tpErr.Code == 535 || tpErr.Code == 530 || tpErr.Code == 534 || tpErr.Code == 538 {
			return providers.PermanentError(fmt.Errorf("%w: %w", providers.ErrCredentialsRejected, wrap(err)))
		}
		if tpErr.Code >= 500 && tpErr.Code < 600 {
			return providers.PermanentError(wrap(err))
		}
		if tpErr.Code >= 400 && tpErr.Code < 500 {
			return providers.TransientError(wrap(err))
		}
	}

	// Network errors (timeouts, connection refused) are transient.
	var netErr net.Error
	if errors.As(err, &netErr) {
		return providers.TransientError(wrap(err))
	}

	// Fallback to error text inspect if wrapped as raw text.
	errStr := err.Error()
	if len(errStr) >= 3 && errStr[0] == '5' {
		return providers.PermanentError(wrap(err))
	}
	if len(errStr) >= 3 && errStr[0] == '4' {
		return providers.TransientError(wrap(err))
	}

	// Default: treat unknown errors as transient to allow retry.
	return providers.TransientError(wrap(err))
}

// GetProfile implements Profiler for Mailpit (local development / testing).
func (m *Mailpit) GetProfile(_ context.Context) (Profile, error) {
	return Profile{
		Provider: "mailpit",
	}, nil
}

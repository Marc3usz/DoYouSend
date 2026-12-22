package inbound

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/conversations"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/email"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
)

// Store is what the processor needs of provider_events.
type Store interface {
	Claim(ctx context.Context, n int, lease time.Duration) ([]Event, error)
	Done(ctx context.Context, id int64, ref string) error
	Retry(ctx context.Context, id int64, reason string, next time.Time) error
	Dead(ctx context.Context, id int64, reason string) error
}

// StatusApplier is the outbox: it moves a delivery on a provider report.
type StatusApplier interface {
	ApplyStatus(ctx context.Context, ev providers.StatusEvent) (bool, error)
}

// Receiver is conversations: it stores an answer in its thread.
type Receiver interface {
	Receive(ctx context.Context, in conversations.Inbound, p conversations.ReceivePolicy) (conversations.ReceiveResult, error)
}

// Config is read before every event, so panel changes apply at once.
type Config struct {
	Receive conversations.ReceivePolicy
	// SpamThreshold drops e-mails SendGrid scored at or above it; 0 keeps all.
	SpamThreshold float64
}

// Processor works through stored events.
type Processor struct {
	store    Store
	status   StatusApplier
	receiver Receiver
	config   func() Config
	// sent is called after something was queued (copies, replies), to wake the outbox.
	sent        func()
	logger      *slog.Logger
	kick        chan struct{}
	MaxAttempts int
	Poll        time.Duration
	now         func() time.Time
}

// NewProcessor returns a processor; Run starts it.
func NewProcessor(store Store, status StatusApplier, receiver Receiver, config func() Config, sent func(), logger *slog.Logger) *Processor {
	if logger == nil {
		logger = slog.Default()
	}
	if sent == nil {
		sent = func() {}
	}
	return &Processor{
		store: store, status: status, receiver: receiver, config: config, sent: sent, logger: logger,
		kick: make(chan struct{}, 1), MaxAttempts: 12, Poll: 3 * time.Second, now: time.Now,
	}
}

// Kick wakes the processor: an event was just stored.
func (p *Processor) Kick() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// Run processes events until ctx is cancelled.
func (p *Processor) Run(ctx context.Context) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.kick:
		case <-t.C:
		}
		for ctx.Err() == nil {
			n, err := p.Once(ctx)
			if err != nil {
				p.logger.Error("inbound: process events", "err", err)
				break
			}
			if n == 0 {
				break
			}
		}
		t.Reset(p.Poll)
	}
}

// Once handles one round of due events and returns how many it took.
func (p *Processor) Once(ctx context.Context) (int, error) {
	events, err := p.store.Claim(ctx, 20, time.Minute)
	if err != nil || len(events) == 0 {
		return 0, err
	}
	work := context.WithoutCancel(ctx)
	for _, ev := range events {
		ref, err := p.handle(work, ev)
		if err == nil {
			err = p.store.Done(work, ev.ID, ref)
		} else {
			err = p.fail(work, ev, err)
		}
		if err != nil {
			return len(events), err
		}
	}
	return len(events), nil
}

// Outcome errors decide what happens to an event that was not processed.
var (
	// errUnmatched: the report is about a delivery we have not recorded yet.
	errUnmatched = errors.New("no matching delivery yet")
	// errIgnored: the event is fine but needs nothing (auto-replies, spam).
	errIgnored = errors.New("ignored")
)

// permanent wraps a reason that retrying cannot fix.
type permanent struct{ reason string }

func (e permanent) Error() string { return e.reason }

func (p *Processor) fail(ctx context.Context, ev Event, err error) error {
	var perm permanent
	switch {
	case errors.Is(err, errIgnored):
		return p.store.Done(ctx, ev.ID, err.Error())
	case errors.As(err, &perm):
		p.logger.Warn("inbound: event dead", "event_id", ev.ID, "provider", ev.Provider, "kind", ev.Kind, "reason", perm.reason)
		return p.store.Dead(ctx, ev.ID, perm.reason)
	case ev.Attempts >= p.MaxAttempts:
		p.logger.Warn("inbound: event dead after retries", "event_id", ev.ID, "provider", ev.Provider, "kind", ev.Kind, "reason", reasonOf(err))
		return p.store.Dead(ctx, ev.ID, reasonOf(err))
	default:
		wait := 15 * time.Second << min(ev.Attempts-1, 8)
		return p.store.Retry(ctx, ev.ID, reasonOf(err), p.now().Add(min(wait, time.Hour)))
	}
}

// reasonOf keeps stored reasons free of personal data: only our own sentinel
// texts, never a wrapped provider or database message with values in it.
func reasonOf(err error) string {
	switch {
	case errors.Is(err, errUnmatched):
		return errUnmatched.Error()
	default:
		return "processing failed (see API log)"
	}
}

func (p *Processor) handle(ctx context.Context, ev Event) (string, error) {
	switch {
	case ev.Provider == ProviderSimulator && !p.config().Receive.Defaults.DryRun:
		// A made-up answer (perhaps reprocessed) must never trigger real e-mails
		// or a staff reply to a parent once real sending is on.
		return "", permanent{"simulated answer outside DRY_RUN"}
	case ev.Provider == "smsplanet" && ev.Kind == KindStatus:
		n, err := smsplanet.ParseNotification(ev.Payload)
		if err != nil {
			return "", permanent{"malformed smsplanet notification"}
		}
		return p.apply(ctx, ev, sms.PlanetStatus(n))
	case ev.Provider == "sendgrid" && ev.Kind == KindStatus:
		events, err := email.ParseSendGridEvents(bytesReader(ev.Payload), p.logger)
		if err != nil {
			return "", permanent{"malformed sendgrid events"}
		}
		matched, foreign := 0, 0
		for _, se := range events {
			ok, err := p.status.ApplyStatus(ctx, se)
			if err != nil {
				p.logger.Error("inbound: apply status", "event_id", ev.ID, "err", err)
				return "", err
			}
			switch {
			case ok:
				matched++
			case se.DeliveryID == "":
				// Every outbox e-mail carries its delivery ID; one without it is
				// not ours to wait for (a test message from the panel, another
				// application on the account).
				foreign++
			}
		}
		if matched+foreign < len(events) {
			return "", errUnmatched
		}
		return fmt.Sprintf("statuses:%d", matched), nil
	case ev.Kind == KindInboundSMS:
		return p.inboundSMS(ctx, ev)
	case (ev.Provider == "sendgrid" || ev.Provider == ProviderSimulator) && ev.Kind == KindInboundEmail:
		return p.inboundEmail(ctx, ev)
	default:
		return "", permanent{"no parser for " + ev.Provider + "/" + ev.Kind}
	}
}

func (p *Processor) apply(ctx context.Context, ev Event, se providers.StatusEvent) (string, error) {
	ok, err := p.status.ApplyStatus(ctx, se)
	if err != nil {
		p.logger.Error("inbound: apply status", "event_id", ev.ID, "err", err)
		return "", err
	}
	if !ok {
		return "", errUnmatched
	}
	return "status:" + string(se.Status), nil
}

// smsEnvelope is how the intake stores an SMS forward: the gateway's format is
// not documented, so the query string and the body are both kept.
type smsEnvelope struct {
	Method string `json:"method"`
	Query  string `json:"query"`
	Body   string `json:"body"` // base64
}

func (p *Processor) inboundSMS(ctx context.Context, ev Event) (string, error) {
	var env smsEnvelope
	if err := json.Unmarshal(ev.Payload, &env); err != nil {
		return "", permanent{"malformed sms envelope"}
	}
	body, err := base64.StdEncoding.DecodeString(env.Body)
	if err != nil {
		return "", permanent{"malformed sms envelope"}
	}
	q, _ := url.ParseQuery(env.Query)
	m, err := smsplanet.ParseInbound(ev.ContentType, body, q)
	if err != nil {
		// Kept for an administrator to reprocess once the parser knows the format.
		return "", permanent{"sms forward not understood (format to confirm, docs/integracje.md)"}
	}
	cfg := p.config()
	res, err := p.receiver.Receive(ctx, conversations.Inbound{
		Channel: providers.ChannelSMS, From: m.From, To: m.To, EventID: ev.ID,
		Body: m.Text, BodyStripped: m.Text, ReceivedAt: m.ReceivedAt,
	}, cfg.Receive)
	if err != nil {
		p.logger.Error("inbound: receive sms", "event_id", ev.ID, "err", err)
		return "", err
	}
	p.logger.Info("inbound: sms answer stored", "event_id", ev.ID, "conversation_id", res.ConversationID,
		"opted_out", res.OptedOut, "unassigned", res.OwnerID == "")
	if res.Notified > 0 {
		p.sent()
	}
	return "message:" + res.MessageID, nil
}

func (p *Processor) inboundEmail(ctx context.Context, ev Event) (string, error) {
	in, err := ParseSendGridInbound(ev.ContentType, ev.Payload)
	if err != nil {
		return "", permanent{"malformed inbound e-mail"}
	}
	cfg := p.config()
	if cfg.SpamThreshold > 0 && in.SpamScore != nil && *in.SpamScore >= cfg.SpamThreshold {
		return "", fmt.Errorf("%w: spam score %.1f", errIgnored, *in.SpamScore)
	}
	if in.Email.AutoReply {
		return "", fmt.Errorf("%w: automatic reply", errIgnored)
	}
	atts := make([]conversations.Attachment, len(in.Email.Attachments))
	for i, a := range in.Email.Attachments {
		atts[i] = conversations.Attachment(a)
	}
	res, err := p.receiver.Receive(ctx, conversations.Inbound{
		Channel: providers.ChannelEmail, From: in.Email.From, EventID: ev.ID,
		Recipients: append(append([]string{}, in.Email.Recipients...), in.EnvelopeTo...),
		Subject:    in.Email.Subject, Body: in.Email.Text, BodyStripped: StripQuote(in.Email.Text),
		RFCMessageID: in.Email.MessageID, InReplyTo: in.Email.InReplyTo, References: in.Email.References,
		ReceivedAt: in.Email.Date, Attachments: atts, Authenticated: in.Authenticated(),
	}, cfg.Receive)
	if err != nil && res.Notified > 0 {
		p.sent() // the author was told that the reply did not go out
	}
	switch {
	case errors.Is(err, conversations.ErrStaffNotAuthenticated):
		return "", permanent{"staff reply failed SPF/DKIM"}
	case errors.Is(err, conversations.ErrOptedOut):
		return "", permanent{"staff reply: recipient opted out of the channel"}
	case errors.Is(err, conversations.ErrNoChannel):
		return "", permanent{"staff reply: recipient has no usable channel"}
	case errors.Is(err, conversations.ErrTooLong):
		return "", permanent{"staff reply: too long for an SMS"}
	case errors.Is(err, conversations.ErrEmptyBody):
		return "", permanent{"staff reply: empty body"}
	}
	if err != nil {
		p.logger.Error("inbound: receive e-mail", "event_id", ev.ID, "err", err)
		return "", err
	}
	if res.Duplicate {
		return "duplicate:" + res.MessageID, nil
	}
	p.logger.Info("inbound: e-mail answer stored", "event_id", ev.ID, "conversation_id", res.ConversationID,
		"staff_reply", res.StaffReply, "unassigned", res.OwnerID == "")
	if res.Notified > 0 || res.StaffReply {
		p.sent()
	}
	return "message:" + res.MessageID, nil
}

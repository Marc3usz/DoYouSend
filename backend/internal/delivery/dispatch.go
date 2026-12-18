package delivery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Retry defaults: a transient failure is tried up to 3 times, waiting 1s, then 2s.
const (
	DefaultMaxAttempts   = 3
	DefaultBaseBackoff   = time.Second
	DefaultMaxRetryAfter = 60 * time.Second
)

// ErrDuplicateChannel is returned when two senders serve the same channel.
var ErrDuplicateChannel = errors.New("more than one sender for a channel")

// errNoSender marks a delivery whose channel has no configured sender.
var errNoSender = errors.New("no sender configured for channel")

// Sender sends one message on one channel. providers.Provider satisfies it.
type Sender interface {
	Send(ctx context.Context, msg providers.Message) (providers.Result, error)
	Channel() providers.Channel
}

// RetryPolicy decides how often a transient failure is retried.
type RetryPolicy struct {
	// MaxAttempts is the total number of tries per delivery, at least 1.
	MaxAttempts int
	// BaseBackoff is the wait before the second try; it doubles before each next one.
	BaseBackoff time.Duration
	// MaxRetryAfter is the maximum duration the dispatcher is willing to pause or sleep
	// for a rate limit Retry-After header. Delays exceeding this limit fail the delivery
	// immediately as a transient error rather than blocking the batch worker indefinitely.
	MaxRetryAfter time.Duration
}

// DefaultRetryPolicy returns the policy used unless configured otherwise.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts:   DefaultMaxAttempts,
		BaseBackoff:   DefaultBaseBackoff,
		MaxRetryAfter: DefaultMaxRetryAfter,
	}
}

func (p RetryPolicy) backoff(attempt int) time.Duration {
	return p.BaseBackoff << (attempt - 1)
}

// Dispatcher sends a Plan, one recipient and one channel at a time.
type Dispatcher struct {
	senders map[providers.Channel]Sender
	policy  RetryPolicy
	logger  *slog.Logger
	// sleep waits between retries; tests replace it to run instantly.
	sleep func(ctx context.Context, d time.Duration) error
}

// NewDispatcher returns a Dispatcher sending through senders, at most one per channel.
func NewDispatcher(senders []Sender, policy RetryPolicy, logger *slog.Logger) (*Dispatcher, error) {
	byChannel := make(map[providers.Channel]Sender, len(senders))
	for _, s := range senders {
		if _, dup := byChannel[s.Channel()]; dup {
			return nil, fmt.Errorf("new dispatcher: %w: %s", ErrDuplicateChannel, s.Channel())
		}
		byChannel[s.Channel()] = s
	}
	if policy.MaxAttempts < 1 {
		policy.MaxAttempts = 1
	}
	if policy.MaxRetryAfter <= 0 {
		policy.MaxRetryAfter = DefaultMaxRetryAfter
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{senders: byChannel, policy: policy, logger: logger, sleep: sleepCtx}, nil
}

// Observer observes each delivery transition during dispatch.
type Observer interface {
	OnDelivery(ctx context.Context, recipientID string, del Delivery) error
}

// ObserverFunc adapts a function to Observer.
type ObserverFunc func(ctx context.Context, recipientID string, del Delivery) error

// OnDelivery calls f(ctx, recipientID, del).
func (f ObserverFunc) OnDelivery(ctx context.Context, recipientID string, del Delivery) error {
	return f(ctx, recipientID, del)
}

// DispatchWithObserver sends every pending delivery of plan and notifies observer
// on transitions (marking 'sending' before gateway call, and outcome after gateway call).
func (d *Dispatcher) DispatchWithObserver(ctx context.Context, plan Plan, obs Observer) (Plan, error) {
	out := plan.clone()
	var channelPause map[providers.Channel]time.Time
	for i := range out.Recipients {
		r := &out.Recipients[i]
		for j := range r.Deliveries {
			if r.Deliveries[j].Status != StatusPending {
				continue
			}
			ch := r.Deliveries[j].Channel
			if pauseUntil, paused := channelPause[ch]; paused {
				if wait := time.Until(pauseUntil); wait > 0 {
					if err := d.sleep(ctx, d.policy.clamp(wait)); err != nil {
						return out, fmt.Errorf("dispatch batch: %w", err)
					}
				}
				delete(channelPause, ch)
			}
			if obs != nil {
				sending := r.Deliveries[j]
				sending.Status = StatusSending
				if err := obs.OnDelivery(ctx, r.RecipientID, sending); err != nil {
					d.logger.Warn("delivery observer failed", "recipient_id", r.RecipientID, "channel", r.Deliveries[j].Channel, "err", err)
				}
			}
			var pauseDur time.Duration
			msg := providers.Message{
				RecipientID: r.RecipientID, To: r.Deliveries[j].To, Subject: out.Subject, Body: r.Body,
				From: out.From, ReplyTo: out.ReplyTo,
			}
			r.Deliveries[j], pauseDur = d.sendWithPause(ctx, msg, r.Deliveries[j])
			if pauseDur > 0 {
				if channelPause == nil {
					channelPause = make(map[providers.Channel]time.Time)
				}
				channelPause[ch] = time.Now().Add(pauseDur)
			}
			if obs != nil {
				if err := obs.OnDelivery(context.WithoutCancel(ctx), r.RecipientID, r.Deliveries[j]); err != nil {
					d.logger.Warn("delivery observer failed", "recipient_id", r.RecipientID, "channel", r.Deliveries[j].Channel, "err", err)
				}
			}
			if err := ctx.Err(); err != nil {
				return out, fmt.Errorf("dispatch batch: %w", err)
			}
		}
	}
	return out, nil
}

// Dispatch sends every pending delivery of plan and returns the updated copy; plan
// itself is not changed. Each delivery ends sent or failed on its own: one failure
// never stops the others (CLAUDE.md rule 5). Transient errors are retried under the
// RetryPolicy; permanent and unclassified errors are not, because a retry of a message
// the gateway may have accepted would reach the person twice.
//
// When ctx is cancelled, Dispatch stops and returns the plan so far together with the
// context error. Deliveries not yet tried stay pending and can be dispatched again. A
// delivery interrupted while its provider call was in flight is left sending: the
// gateway may already have accepted it, so it waits for a delivery report or a person
// instead of being sent again.
func (d *Dispatcher) Dispatch(ctx context.Context, plan Plan) (Plan, error) {
	return d.DispatchWithObserver(ctx, plan, nil)
}

func (d *Dispatcher) sendWithPause(ctx context.Context, msg providers.Message, del Delivery) (Delivery, time.Duration) {
	recipientID := msg.RecipientID
	sender, ok := d.senders[del.Channel]
	if !ok {
		// Certainly not sent: nothing could send it.
		return failed(del, providers.PermanentError(fmt.Errorf("%w: %s", errNoSender, del.Channel))), 0
	}

	// Attempts is cumulative over retries, for the history; the retry policy counts
	// the tries of this dispatch only.
	tries := 0
	for {
		tries++
		del.Attempts++
		res, err := sender.Send(ctx, msg)
		if err == nil {
			del.Status = StatusSent
			del.ProviderMessageID = res.ProviderMessageID
			del.Error = ""
			return del, 0
		}
		if ctx.Err() != nil {
			// Outcome unknown: the gateway may have the message already.
			del.Status = StatusSending
			del.Error = describe(err)
			return del, 0
		}
		next := d.policy.afterError(err, tries)
		switch next.step {
		case stepFailRetryAfterTooLong:
			retryAfter, _ := providers.RetryAfter(err)
			d.logger.Warn("delivery rate-limited with retry-after exceeding maximum backoff; failing for manual retry",
				"recipient_id", recipientID, "channel", del.Channel,
				"retry_after", retryAfter, "max_retry_after", d.policy.MaxRetryAfter)
			return failed(del, err), 0
		case stepFail:
			d.logger.Warn("delivery failed",
				"recipient_id", recipientID, "channel", del.Channel,
				"attempts", del.Attempts, "reason", describe(err))
			return failed(del, err), next.wait
		}
		if err := d.sleep(ctx, next.wait); err != nil {
			// The last try failed for sure; nothing is in flight, so it may be sent again.
			del.Error = describe(err)
			return del, 0
		}
	}
}

func failed(del Delivery, err error) Delivery {
	del.Status = StatusFailed
	del.Error = describe(err)
	return del
}

// knownCauses are the errors whose text is safe to store and show: none of them
// carries an address, a phone number or a gateway's free-text reply.
var knownCauses = []error{
	providers.ErrInvalidRecipient,
	providers.ErrGatewayTimeout,
	providers.ErrGatewayUnavailable,
	providers.ErrCredentialsRejected,
	providers.ErrSenderNotVerified,
	errNoSender,
	context.Canceled,
	context.DeadlineExceeded,
}

// describe turns a send error into the short reason stored in Delivery.Error. The raw
// text is not kept, because a gateway reply may quote the address or the number.
func describe(err error) string {
	kind := reasonUncertain
	switch {
	case providers.IsPermanent(err):
		kind = "permanent"
	case providers.IsTransient(err):
		kind = "transient"
	}
	if providers.IsRateLimit(err) {
		return "transient: rate limit exceeded"
	}
	for _, cause := range knownCauses {
		if errors.Is(err, cause) {
			return kind + ": " + cause.Error()
		}
	}
	return kind + " provider error"
}

// RetryClass says whether POST /batches/{id}/retry may send a failed delivery again.
type RetryClass int

// Retry classes of a failed delivery.
const (
	// RetrySafe: the message certainly did not reach the person: a transient or
	// permanent error before the gateway took it, or a failed delivery report. A
	// permanent error is worth retrying once the contact has been corrected.
	RetrySafe RetryClass = iota
	// RetryUncertain: the outcome is unknown and the gateway may have the message
	// (an unclassified error, a send cut off by a restart). Sent again only when
	// the sender accepts a possible duplicate.
	RetryUncertain
	// RetryNever: sending again cannot help (the body does not render for the person).
	RetryNever
)

// Failure reasons that do not come from a provider.
const (
	reasonRender      = "render body"
	reasonTooLong     = "sms over the part limit"
	reasonInterrupted = reasonUncertain + ": interrupted while sending (API restart)"
)

// reasonUncertain starts every reason whose outcome is unknown (describe).
const reasonUncertain = "unclassified"

// neverRetried start the reasons a retry cannot fix.
var neverRetried = []string{reasonRender, reasonTooLong}

// RetryClassOf classifies a failed delivery by its stored reason (see describe).
// PGStore.ResetFailedDeliveries applies the same rule in SQL (retriesSQL).
func RetryClassOf(reason string) RetryClass {
	for _, p := range neverRetried {
		if strings.HasPrefix(reason, p) {
			return RetryNever
		}
	}
	if strings.HasPrefix(reason, reasonUncertain) {
		return RetryUncertain
	}
	return RetrySafe
}

// retriesSQL is retries as an SQL condition: errorExpr is the stored reason
// (text, may be NULL) and includeUncertain an SQL boolean expression.
func retriesSQL(errorExpr, includeUncertain string) string {
	reason := "coalesce(" + errorExpr + ", '')"
	parts := make([]string, 0, len(neverRetried)+1)
	for _, p := range neverRetried {
		parts = append(parts, reason+" NOT LIKE "+providers.LikePrefixSQL(p))
	}
	parts = append(parts, "("+includeUncertain+" OR "+reason+" NOT LIKE "+providers.LikePrefixSQL(reasonUncertain)+")")
	return "(" + strings.Join(parts, " AND ") + ")"
}

// IsRetryableError reports whether a plain retry sends a failed delivery with this
// reason again (RetrySafe).
func IsRetryableError(reason string) bool {
	return RetryClassOf(reason) == RetrySafe
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

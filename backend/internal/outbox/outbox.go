// Package outbox sends queued deliveries. The deliveries table is the queue:
// workers claim rows with FOR UPDATE SKIP LOCKED, mark them sending with a lease
// and only call a provider after that claim is committed, so two workers (or
// two API processes) never send the same row. Campaigns and conversation
// replies enqueue rows the same way (Insert), so sending, retries, status
// reports and history are shared by both.
//
// Lifecycle (providers/status.go): queued -> sending -> sent -> delivered|failed;
// sending -> unknown when the outcome is uncertain (lease expired, timeout after
// the request went out); a late status report still resolves an unknown row.
// A failed recipient never stops the others (CLAUDE.md rule 5).
package outbox

import (
	"context"
	"errors"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Job is one claimed delivery with everything needed to send it.
type Job struct {
	DeliveryID     string
	MessageID      string
	ConversationID string
	CampaignID     string // empty for replies and notifications
	RecipientID    string // for logs; empty for staff notifications
	Channel        providers.Channel
	Provider       string
	To             string
	// From is an RFC 5322 address for e-mail ("Name <a@b>") and a 2WAY number
	// or sender name for SMS.
	From    string
	ReplyTo string
	Subject string
	// Body is the personalised text, identical on every channel (rule 4).
	Body         string
	RFCMessageID string
	InReplyTo    string
	Attempts     int
	// SendSeq numbers this send of the row; unlike Attempts it never starts over.
	SendSeq  int
	SendSolo bool
	Parts    int
	// DryRun rows were enqueued under DRY_RUN and are only ever simulated, even
	// when real sending was switched on while they waited.
	DryRun bool
}

// Outcome is what happened to one job.
type Outcome struct {
	DeliveryID string
	CampaignID string
	// Provider is the sender that handled the job (it may differ from the one
	// pinned at enqueue when an administrator switched providers meanwhile).
	Provider string
	// Status is sent, queued (retry later), failed or unknown.
	Status            providers.DeliveryStatus
	ProviderMessageID string
	Parts             int
	Simulated         bool
	Failure           providers.Failure
	// NextAttempt is when a queued outcome is tried again.
	NextAttempt time.Time
	// SendSolo re-queues an SMS on its own after its batch failed permanently.
	SendSolo bool
	// Pause stops the channel (config errors) until an administrator resumes it.
	Pause bool
}

// NewDelivery is a row to enqueue.
type NewDelivery struct {
	MessageID string
	Channel   providers.Channel
	Provider  string
	To        string
	From      string
	ReplyTo   string
	// RFCMessageID is the Message-ID of an e-mail, angle brackets included.
	RFCMessageID string
	Parts        int
	// Failed rows are recorded already failed (the body did not render, the SMS
	// is over the part limit): they show in the history but are never sent.
	Failed  bool
	Failure providers.Failure
	// DryRun pins simulation on the row: it never reaches a real provider.
	DryRun bool
}

// Unreported is one number of a sent SMS message that lacks delivery reports.
type Unreported struct {
	DeliveryID        string
	ProviderMessageID string
	To                string
	// Waiting is false for a number whose report has come; it only helps to
	// recognise the message in the gateway's answer.
	Waiting bool
}

// Pause is a stopped channel.
type Pause struct {
	Channel    providers.Channel `json:"channel"`
	Provider   string            `json:"provider"`
	ReasonCode string            `json:"reasonCode"`
	PausedAt   time.Time         `json:"pausedAt"`
}

// ErrNotFound means no delivery matched.
var ErrNotFound = errors.New("delivery not found")

// Store is the queue.
type Store interface {
	// Claim marks up to n due queued rows of channel as sending under a lease
	// owned by worker and returns them. A paused channel yields nothing.
	Claim(ctx context.Context, channel providers.Channel, n int, lease time.Duration, worker string) ([]Job, error)
	// Finish records outcomes, recomputes the status of the campaigns they
	// belong to and pauses the channel when an outcome asks for it.
	Finish(ctx context.Context, channel providers.Channel, outcomes []Outcome) error
	// ExpireLeases turns rows whose lease ran out into unknown: the process
	// sending them stopped and the provider may or may not have the message.
	ExpireLeases(ctx context.Context) (int, error)
	// Renew extends the lease of rows worker still holds, right before they go
	// to a provider, and returns the IDs it renewed. A row missing from the
	// result was taken away (its lease expired) and must not be sent.
	Renew(ctx context.Context, ids []string, lease time.Duration, worker string) ([]string, error)
	// Release puts rows worker holds but never handed to a provider back in the
	// queue (an error stopped the round before their turn).
	Release(ctx context.Context, ids []string, worker string) error
	// ApplyStatus applies a provider report. matched is false when no delivery
	// carries the report's IDs yet (the processor retries it later).
	ApplyStatus(ctx context.Context, ev providers.StatusEvent) (matched bool, err error)
	// Unreported returns the SMS of up to n message IDs sent through provider
	// between maxAge and after ago that still lack a delivery report, the longest
	// unchecked first. Numbers of those messages already settled are included.
	Unreported(ctx context.Context, provider string, after, maxAge time.Duration, n int) ([]Unreported, error)
	// MarkChecked records that the provider was asked about these rows.
	MarkChecked(ctx context.Context, ids []string) error
	Pauses(ctx context.Context) ([]Pause, error)
	Resume(ctx context.Context, channel providers.Channel) (bool, error)
	// Discard lifts a pause and fails every row still queued on the channel, for
	// when the waiting messages cannot go out as they are (their sender is
	// frozen on the row). They can be retried from the history later.
	Discard(ctx context.Context, channel providers.Channel) (paused bool, failed int, err error)
}

// Senders returns the providers in effect now; the settings panel swaps them.
type Senders interface {
	Email() providers.EmailSender
	SMS() providers.SMSSender
}

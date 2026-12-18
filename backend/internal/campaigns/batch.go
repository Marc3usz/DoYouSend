package campaigns

import (
	"context"
	"errors"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Sentinel errors for campaign operations.
var (
	// ErrBatchNotFound is returned when an ID matches no stored campaign.
	ErrBatchNotFound = errors.New("batch not found")
	// ErrDuplicateKey is returned by CreateBatch when the sender already has a
	// campaign with the same idempotency key.
	ErrDuplicateKey = errors.New("idempotency key already used")
	// ErrBatchRunning is returned when retrying a campaign that is still being sent.
	ErrBatchRunning = errors.New("batch is already running")
	// ErrNoFailedDeliveries is returned when a campaign has nothing to send again.
	ErrNoFailedDeliveries = errors.New("batch has no failed deliveries to retry")
)

// GroupRef is a selected group as it was named when the campaign was sent
// (campaigns.selected_groups): a class group disappears once its class is
// empty, and a custom group can be renamed or deleted.
type GroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ReplyRouting says where e-mail replies go (reply_routing enum).
type ReplyRouting string

// Reply routing modes (docs/integracje.md, "Odpowiedzi").
const (
	// RouteAppOnly: replies land in the app only.
	RouteAppOnly ReplyRouting = "app_only"
	// RouteAppAndMailbox: replies land in the app and a copy goes to the sender's mailbox.
	RouteAppAndMailbox ReplyRouting = "app_and_mailbox"
	// RouteMailboxOnly: Reply-To is the sender's mailbox; the app never sees replies.
	RouteMailboxOnly ReplyRouting = "mailbox_only"
)

// Valid reports whether r is a routing mode.
func (r ReplyRouting) Valid() bool {
	return r == RouteAppOnly || r == RouteAppAndMailbox || r == RouteMailboxOnly
}

// NotifyMode says whether the conversation owner gets an e-mail about a reply.
type NotifyMode string

// Notification modes.
const (
	NotifyNone     NotifyMode = "none"
	NotifyNotice   NotifyMode = "notice"
	NotifyFullCopy NotifyMode = "full_copy"
)

// Valid reports whether n is a notification mode.
func (n NotifyMode) Valid() bool {
	return n == NotifyNone || n == NotifyNotice || n == NotifyFullCopy
}

// ReplyPolicy is how replies to a campaign are handled, resolved when it is
// created (campaign -> user -> sender address -> global settings) and frozen.
type ReplyPolicy struct {
	AllowReplies bool
	Routing      ReplyRouting
	Notify       NotifyMode
	// ReplyDomain receives e-mail replies (r+<token>@ReplyDomain). Empty: inbound
	// e-mail is not set up, so Reply-To stays the sender's address.
	ReplyDomain string
	// SMSFrom is the 2WAY number (replies possible) or an alphanumeric name.
	SMSFrom string
	// SMSTwoWay tells which of the two SMSFrom is.
	SMSTwoWay bool
	// EmailProvider and SMSProvider are pinned on every delivery.
	EmailProvider, SMSProvider string
	// DryRun pins simulation on every delivery: a campaign queued under
	// DRY_RUN never reaches anyone, even if real sending is switched on before
	// its rows go out.
	DryRun bool
	// TwoWayNumber and SenderName are the two candidates for SMSFrom; the
	// service picks one once the campaign's own AllowReplies is known.
	TwoWayNumber, SenderName string
}

// withSMSFrom picks the SMS sender: the 2WAY number when answers are allowed
// and one is configured, else the sender name. A policy without candidates
// keeps the SMSFrom it has.
func (p ReplyPolicy) withSMSFrom() ReplyPolicy {
	switch {
	case p.AllowReplies && p.TwoWayNumber != "":
		p.SMSFrom, p.SMSTwoWay = p.TwoWayNumber, true
	case p.SenderName != "":
		p.SMSFrom, p.SMSTwoWay = p.SenderName, false
	case p.TwoWayNumber != "":
		// No sender name: the number is the only sender there is.
		p.SMSFrom, p.SMSTwoWay = p.TwoWayNumber, true
	}
	return p
}

// TokenReplies reports whether e-mails carry a per-conversation Reply-To.
func (p ReplyPolicy) TokenReplies() bool {
	return p.AllowReplies && p.Routing != RouteMailboxOnly && p.ReplyDomain != ""
}

// Batch is one campaign: what was sent, by whom, to whom, and how it went.
type Batch struct {
	ID string
	// Subject is the e-mail subject; Body is the template before personalisation.
	Subject   string
	Body      string
	CreatedBy string
	// CreatedByName is the author's current full name.
	CreatedByName string
	// IdempotencyKey is the client's Idempotency-Key, empty when there was none;
	// RequestHash fingerprints the request it came with (see requestHash).
	IdempotencyKey string
	RequestHash    string
	Groups         []GroupRef
	// RecipientIDs are the people picked by hand, outside any group.
	RecipientIDs []string
	// ExcludedRecipientIDs are the people explicitly excluded from this send.
	ExcludedRecipientIDs []string
	Status               BatchStatus
	// Channels are the channels the sender chose: both, or one of them.
	Channels []providers.Channel
	// RespectPreferences: Channels are the backup route for people without a preference.
	RespectPreferences bool
	// SMSParts and CostMilli are the SMS parts planned and their price in
	// thousandths of a złoty at the time of sending.
	SMSParts  int
	CostMilli int64
	// SenderKind is how the e-mail sender was chosen: shared, own or delegated.
	SenderKind string
	// Policy is the frozen reply policy and SMS sender.
	Policy ReplyPolicy
	// Plan carries the e-mail From and Reply-To and every recipient.
	Plan Plan
	// Counts summarises Plan; ListBatches fills it without loading the plan.
	Counts     Counts
	CreatedAt  time.Time
	FinishedAt time.Time
	// RetryCount is how many times failed deliveries were sent again.
	RetryCount  int
	LastRetryAt time.Time
	// Replies counts inbound messages in the conversations this campaign opened
	// or continued, since it was sent.
	Replies int
}

// Counts is the history summary of a campaign.
type Counts struct {
	Recipients int
	// Partial recipients were reachable on one channel only.
	Partial int
	// Failed recipients had a failed delivery or no usable channel at all.
	Failed int
}

// BatchFilter selects a page of history, newest first.
type BatchFilter struct {
	// CreatedBy limits the history to one sender; empty means everyone's.
	CreatedBy string
	Status    BatchStatus
	Limit     int
	Offset    int
}

// Store keeps campaigns.
type Store interface {
	// CreateBatch stores b in one transaction: the campaign, the conversation of
	// every recipient (an open one with the author is continued), one message per
	// recipient and one queued delivery per planned channel. It returns b with
	// IDs and CreatedAt set. A key the author already used fails with
	// ErrDuplicateKey and stores nothing.
	CreateBatch(ctx context.Context, b Batch) (Batch, error)
	// Batch returns one campaign with its plan and Counts, or ErrBatchNotFound.
	Batch(ctx context.Context, id string) (Batch, error)
	// BatchByKey returns the author's campaign created with an idempotency key.
	BatchByKey(ctx context.Context, createdBy, key string) (Batch, error)
	// ListBatches returns one page without plans, newest first, and the total.
	ListBatches(ctx context.Context, f BatchFilter) ([]Batch, int, error)
	// RequeueFailed puts the deliveries a retry sends again back in the queue,
	// with the recipient's current address, counts the retry and marks the
	// campaign running. ErrBatchRunning while it is being sent,
	// ErrNoFailedDeliveries when nothing qualifies.
	RequeueFailed(ctx context.Context, id string, includeUncertain bool) (Batch, error)
}

// Counts summarises the plan for the history list.
func (p Plan) Counts() Counts {
	c := Counts{Recipients: len(p.Recipients)}
	for _, r := range p.Recipients {
		if r.Partial {
			c.Partial++
		}
		failed := r.Unreachable
		for _, d := range r.Deliveries {
			failed = failed || d.Status == StatusFailed || d.Status == StatusUnknown
		}
		if failed {
			c.Failed++
		}
	}
	return c
}

// smsParts sums the SMS parts the plan will send; deliveries that failed while
// planning cost nothing.
func (p Plan) smsParts() int {
	total := 0
	for _, r := range p.Recipients {
		for _, d := range r.Deliveries {
			if d.Channel == providers.ChannelSMS && d.Status != StatusFailed {
				total += d.Parts
			}
		}
	}
	return total
}

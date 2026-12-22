package providers

import (
	"context"
	"errors"
	"slices"
	"time"
)

// DeliveryStatus is the state of one outbox row (deliveries.status).
type DeliveryStatus string

// Delivery statuses. The lifecycle lives here, in Go only: no trigger repeats it.
const (
	StatusQueued    DeliveryStatus = "queued"
	StatusSending   DeliveryStatus = "sending"
	StatusSent      DeliveryStatus = "sent"
	StatusDelivered DeliveryStatus = "delivered"
	StatusFailed    DeliveryStatus = "failed"
	// StatusUnknown: the send was cut off after the request went out; the
	// provider may have the message. A late status report still resolves it.
	StatusUnknown DeliveryStatus = "unknown"
)

// transitions are the moves a delivery may make on its own (worker results and
// status reports). A person's retry (failed or unknown back to queued) is the
// only other move and goes through Requeue.
var transitions = map[DeliveryStatus][]DeliveryStatus{
	StatusQueued:    {StatusSending, StatusFailed},
	StatusSending:   {StatusQueued, StatusSent, StatusDelivered, StatusFailed, StatusUnknown},
	StatusSent:      {StatusDelivered, StatusFailed},
	StatusUnknown:   {StatusSent, StatusDelivered, StatusFailed},
	StatusDelivered: nil,
	StatusFailed:    nil,
}

// Known reports whether s is a delivery status.
func (s DeliveryStatus) Known() bool {
	_, ok := transitions[s]
	return ok
}

// Final reports whether nothing moves s any more without a person.
func (s DeliveryStatus) Final() bool {
	next, ok := transitions[s]
	return ok && len(next) == 0
}

// Open reports whether the delivery still waits for the outbox.
func (s DeliveryStatus) Open() bool { return s == StatusQueued || s == StatusSending }

// CanMoveTo reports whether s may become next.
func (s DeliveryStatus) CanMoveTo(next DeliveryStatus) bool {
	return slices.Contains(transitions[s], next)
}

// ReportSources lists the statuses a provider report may move a delivery from,
// to "to". A report never moves a delivery
// backwards, and a failure report does not undo a delivered one.
func ReportSources(to DeliveryStatus) []DeliveryStatus {
	var from []DeliveryStatus
	for _, s := range []DeliveryStatus{StatusSending, StatusSent, StatusUnknown} {
		if s.CanMoveTo(to) {
			from = append(from, s)
		}
	}
	return from
}

// StatusEvent is a provider's report about one sent message, normalized.
type StatusEvent struct {
	Provider string
	Channel  Channel
	// ProviderMessageID with To identifies an SMS delivery (one ID per batch).
	ProviderMessageID string
	To                string
	// DeliveryID, when the provider echoes it (SendGrid custom_args), wins.
	DeliveryID string
	// SendSeq, when the provider echoes it, says which send of the row the
	// report is about (Message.SendSeq); 0 when unknown.
	SendSeq int
	Status  DeliveryStatus
	// ErrorCode is a stable, PII-free reason for a failure, e.g. "smsplanet_dlr_7".
	ErrorCode string
	// Detail is the short reason shown in the history.
	Detail string
	At     time.Time
	// From and SentAt are the sender and the send time the provider reports.
	// They find a delivery whose provider ID changed on the way (a buffered SMS).
	From   string
	SentAt time.Time
}

// SMSReport is what a gateway answers when asked about one sent SMS.
type SMSReport struct {
	// ProviderMessageID is a guess when several IDs were asked about at once:
	// the answer may not say which message a row belongs to. Match by To.
	ProviderMessageID string
	To                string // E.164
	// Status is delivered or failed; empty while the gateway does not know yet.
	Status    DeliveryStatus
	ErrorCode string
	Detail    string
	At        time.Time
}

// SMSReporter is an SMS gateway that can be asked about messages whose
// delivery report never came.
type SMSReporter interface {
	Name() string
	// SMSReports asks about up to 1000 message IDs at once. A number the
	// gateway skipped is missing from the answer.
	SMSReports(ctx context.Context, ids []string) ([]SMSReport, error)
}

// ErrAmbiguousReports means the gateway's answer cannot be matched to the IDs
// asked about; asking about fewer at a time can.
var ErrAmbiguousReports = errors.New("status answer does not match the message ids")

// ErrMalformedReport means a webhook body could not be parsed.
var ErrMalformedReport = errors.New("malformed delivery report")

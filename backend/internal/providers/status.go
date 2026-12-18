package providers

import (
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
	Status     DeliveryStatus
	// ErrorCode is a stable, PII-free reason for a failure, e.g. "smsplanet_dlr_7".
	ErrorCode string
	// Detail is the short reason shown in the history.
	Detail string
	At     time.Time
}

// ErrMalformedReport means a webhook body could not be parsed.
var ErrMalformedReport = errors.New("malformed delivery report")

package campaigns

import (
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Status is the status of one delivery (deliveries.status).
type Status = providers.DeliveryStatus

// Delivery statuses.
const (
	StatusQueued    = providers.StatusQueued
	StatusSending   = providers.StatusSending
	StatusSent      = providers.StatusSent
	StatusDelivered = providers.StatusDelivered
	StatusFailed    = providers.StatusFailed
	StatusUnknown   = providers.StatusUnknown
)

// apiStatus is the status the 1.x history API shows: queued is "pending" and an
// unknown outcome is a failure whose reason starts with "unclassified".
func apiStatus(s Status) string {
	switch s {
	case StatusQueued:
		return "pending"
	case StatusUnknown:
		return string(StatusFailed)
	default:
		return string(s)
	}
}

// BatchStatus is the status of a campaign (campaigns.status).
type BatchStatus string

// Campaign statuses. draft, scheduled and cancelled are accepted in filters for
// compatibility with the 1.x API but no code path produces them.
const (
	BatchDraft          BatchStatus = "draft"
	BatchScheduled      BatchStatus = "scheduled"
	BatchRunning        BatchStatus = "running"
	BatchDone           BatchStatus = "done"
	BatchDoneWithErrors BatchStatus = "done_with_errors"
	BatchCancelled      BatchStatus = "cancelled"
)

// Known reports whether s is a campaign status the API accepts.
func (s BatchStatus) Known() bool {
	switch s {
	case BatchDraft, BatchScheduled, BatchRunning, BatchDone, BatchDoneWithErrors, BatchCancelled:
		return true
	}
	return false
}

// Finished reports whether nothing of the campaign is waiting to be sent.
func (s BatchStatus) Finished() bool {
	return s == BatchDone || s == BatchDoneWithErrors || s == BatchCancelled
}

// Failure codes recorded while planning; a retry cannot fix them.
const (
	codeRender  = "render"
	codeTooLong = "too_long"
	// codeOptedOut: the recipient opted out of the channel after the campaign
	// was queued (outbox.PGStore.Claim); sending again would ignore that.
	codeOptedOut = "opted_out"
)

// Failure reasons shown in the history (frontend historia/format.ts).
const (
	reasonRender  = "render body"
	reasonTooLong = "sms over the part limit"
)

// RetryClass says whether POST /batches/{id}/retry sends a delivery again.
type RetryClass int

// Retry classes.
const (
	RetryNot       RetryClass = iota // not failed, or failed in a way a retry cannot fix
	RetrySafe                        // certainly did not reach the person
	RetryUncertain                   // may have reached them: only with includeUncertain
)

// RetryClassOf classifies one delivery.
func RetryClassOf(d Delivery) RetryClass {
	switch {
	case d.Status == StatusUnknown:
		return RetryUncertain
	case d.Status != StatusFailed:
		return RetryNot
	case d.ErrorCode == codeRender || d.ErrorCode == codeTooLong || d.ErrorCode == codeOptedOut:
		return RetryNot
	case d.ErrorClass == providers.ClassUnknown:
		return RetryUncertain
	default:
		return RetrySafe
	}
}

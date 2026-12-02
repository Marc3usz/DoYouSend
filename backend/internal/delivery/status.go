package delivery

import (
	"fmt"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Status is the state of one delivery: one recipient on one channel
// (deliveries.status, channel_status enum in 0001_init.sql). Its lifecycle is
// defined once, in providers/lifecycle.go.
type Status = providers.DeliveryStatus

// Delivery statuses re-exported from providers.
const (
	StatusPending   = providers.StatusPending
	StatusSending   = providers.StatusSending
	StatusSent      = providers.StatusSent
	StatusDelivered = providers.StatusDelivered
	StatusFailed    = providers.StatusFailed
)

// IsFinal reports whether s can no longer change through sending or reports.
func IsFinal(s Status) bool { return s.Final() }

// Advance returns the status a delivery in current should have after an update to
// next, e.g. from a delivery report: next when the lifecycle allows the move,
// otherwise current. A late or duplicate report never downgrades a delivery, a
// final status never changes and unknown statuses are ignored
// (providers.DeliveryReport contract).
func Advance(current, next Status) Status {
	if current.CanMoveTo(next) {
		return next
	}
	return current
}

// takesUpdate reports whether a stored delivery in current accepts a write of
// next: the same status again (new attempts, message ID or error) or a move
// forward. It is providers.SameOrForwardSQL for the in-memory store.
func takesUpdate(current, next Status) bool {
	return current == next || current.CanMoveTo(next)
}

// BatchStatus mirrors the batch_status enum in 0001_init.sql.
type BatchStatus string

// Batch statuses mirroring the batch_status enum.
const (
	BatchDraft          BatchStatus = "draft"
	BatchScheduled      BatchStatus = "scheduled"
	BatchRunning        BatchStatus = "running"
	BatchDone           BatchStatus = "done"
	BatchDoneWithErrors BatchStatus = "done_with_errors"
	BatchCancelled      BatchStatus = "cancelled"
)

// The life of a batch (ADR-0015):
//
//	create ──> running ──(every delivery settled)──> done | done_with_errors
//	           running <──(retry of failed deliveries)── done | done_with_errors
//	                                                     done ──(late failure report)──> done_with_errors
//
// A batch is running while any delivery is pending or sending, and then
// finished: done, or done_with_errors when a delivery failed or a recipient
// was unreachable (Plan.Status). A finished batch returns to running only
// through a retry (ResetFailedDeliveries). Reports that arrive after it
// finished never reopen it; a late failure only turns done into
// done_with_errors (a database trigger, migration 0007). Draft, scheduled and cancelled exist in the enum for the
// spec's future scheduling but no code path enters them.
var batchStatuses = map[BatchStatus]batchStatusInfo{
	BatchDraft:          {},
	BatchScheduled:      {},
	BatchRunning:        {inUse: true},
	BatchDone:           {inUse: true, finished: true},
	BatchDoneWithErrors: {inUse: true, finished: true},
	BatchCancelled:      {finished: true},
}

type batchStatusInfo struct {
	inUse    bool // some code path puts a batch in this status
	finished bool // no delivery of the batch will be sent any more
}

// Known reports whether s is a value of the batch_status enum, e.g. for a
// filter in the history list.
func (s BatchStatus) Known() bool {
	_, ok := batchStatuses[s]
	return ok
}

// Finished reports whether the batch has ended: its finished_at is set and it
// may be retried.
func (s BatchStatus) Finished() bool { return batchStatuses[s].finished }

// canRetry returns nil when a batch in s may be sent again, or why not:
// ErrBatchRunning while it is being sent. Statuses no code path enters
// (draft, scheduled, cancelled) have nothing that failed.
func canRetry(s BatchStatus) error {
	switch {
	case s == BatchRunning:
		return ErrBatchRunning
	case !batchStatuses[s].inUse || !s.Finished():
		return fmt.Errorf("%w (batch is %s)", ErrNoFailedDeliveries, s)
	}
	return nil
}

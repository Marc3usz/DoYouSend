package delivery

import (
	"errors"
	"testing"
)

func TestBatchLifecycle(t *testing.T) {
	tests := []struct {
		status          BatchStatus
		known, finished bool
		retry           error // nil: may be retried
	}{
		{BatchRunning, true, false, ErrBatchRunning},
		{BatchDone, true, true, nil},
		{BatchDoneWithErrors, true, true, nil},
		// In the enum for future scheduling; nothing enters them, nothing retries them.
		{BatchDraft, true, false, ErrNoFailedDeliveries},
		{BatchScheduled, true, false, ErrNoFailedDeliveries},
		{BatchCancelled, true, true, ErrNoFailedDeliveries},
		{"paused", false, false, ErrNoFailedDeliveries},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if got := tt.status.Known(); got != tt.known {
				t.Errorf("Known() = %v, want %v", got, tt.known)
			}
			if got := tt.status.Finished(); got != tt.finished {
				t.Errorf("Finished() = %v, want %v", got, tt.finished)
			}
			err := canRetry(tt.status)
			if tt.retry == nil && err != nil || tt.retry != nil && !errors.Is(err, tt.retry) {
				t.Errorf("canRetry() = %v, want %v", err, tt.retry)
			}
		})
	}
}

// Every status Plan.Status can return is one the lifecycle says is in use, and
// only running is unfinished.
func TestPlanStatusStaysInLifecycle(t *testing.T) {
	for _, s := range []BatchStatus{BatchRunning, BatchDone, BatchDoneWithErrors} {
		if !batchStatuses[s].inUse {
			t.Errorf("%s is returned by Plan.Status but not marked in use", s)
		}
		if s.Finished() == (s == BatchRunning) {
			t.Errorf("%s.Finished() = %v", s, s.Finished())
		}
	}
}

func TestTakesUpdate(t *testing.T) {
	tests := []struct {
		current, next Status
		want          bool
	}{
		{StatusSending, StatusSending, true}, // same status, new attempts
		{StatusSending, StatusSent, true},
		{StatusPending, StatusFailed, true},
		{StatusSent, StatusSending, false}, // late report
		{StatusDelivered, StatusFailed, false},
		{StatusFailed, StatusFailed, true},
		{StatusPending, "deferred", false},
	}
	for _, tt := range tests {
		if got := takesUpdate(tt.current, tt.next); got != tt.want {
			t.Errorf("takesUpdate(%s, %s) = %v, want %v", tt.current, tt.next, got, tt.want)
		}
	}
}

func TestRetriesSQL(t *testing.T) {
	want := "(coalesce(d.error, '') NOT LIKE 'render body%'" +
		" AND coalesce(d.error, '') NOT LIKE 'sms over the part limit%'" +
		" AND ($2 OR coalesce(d.error, '') NOT LIKE 'unclassified%'))"
	if got := retriesSQL("d.error", "$2"); got != want {
		t.Errorf("retriesSQL() =\n%s\nwant\n%s", got, want)
	}
}

// RetryClassOf and retriesSQL read the same lists; spot-check the reasons the
// worker actually stores.
func TestRetryClassOfStoredReasons(t *testing.T) {
	tests := []struct {
		reason string
		want   RetryClass
	}{
		{"transient: gateway timeout", RetrySafe},
		{"permanent: invalid recipient", RetrySafe},
		{"delivery failed", RetrySafe}, // a failed report from the operator
		{reasonRender + ": missing first name", RetryNever},
		{reasonTooLong + ": 7 parts, at most 6 allowed", RetryNever},
		{"unclassified provider error", RetryUncertain},
		{reasonInterrupted, RetryUncertain},
	}
	for _, tt := range tests {
		if got := RetryClassOf(tt.reason); got != tt.want {
			t.Errorf("RetryClassOf(%q) = %d, want %d", tt.reason, got, tt.want)
		}
	}
}

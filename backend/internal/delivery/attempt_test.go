package delivery

import (
	"errors"
	"testing"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

func TestAfterError(t *testing.T) {
	policy := RetryPolicy{MaxAttempts: 3, BaseBackoff: time.Second, MaxRetryAfter: 30 * time.Second}
	gateway := errors.New("gateway said no")
	tests := []struct {
		name  string
		err   error
		tries int
		want  decision
	}{
		{"transient, first try: backoff", providers.TransientError(gateway), 1, decision{stepRetry, time.Second}},
		{"transient, second try: doubled", providers.TransientError(gateway), 2, decision{stepRetry, 2 * time.Second}},
		{"transient, out of tries", providers.TransientError(gateway), 3, decision{stepFail, 0}},
		{"permanent: no retry", providers.PermanentError(gateway), 1, decision{stepFail, 0}},
		{"unclassified: no retry, may be a duplicate", gateway, 1, decision{stepFail, 0}},
		{"rate limit longer than backoff wins", providers.RateLimitError(gateway, 10*time.Second), 1, decision{stepRetry, 10 * time.Second}},
		{"rate limit shorter than backoff: backoff", providers.RateLimitError(gateway, time.Millisecond), 2, decision{stepRetry, 2 * time.Second}},
		{"rate limit, out of tries: channel pauses", providers.RateLimitError(gateway, 20*time.Second), 3, decision{stepFail, 20 * time.Second}},
		{"rate limit beyond the policy: fail now", providers.RateLimitError(gateway, time.Minute), 1, decision{stepFailRetryAfterTooLong, 0}},
		{"rate limit exactly at the limit: still waits", providers.RateLimitError(gateway, 30*time.Second), 1, decision{stepRetry, 30 * time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policy.afterError(tt.err, tt.tries); got != tt.want {
				t.Errorf("afterError() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBackoffIsClamped(t *testing.T) {
	policy := RetryPolicy{MaxAttempts: 10, BaseBackoff: 10 * time.Second, MaxRetryAfter: 30 * time.Second}
	// 10s, 20s, then 40s which the policy caps at 30s.
	for tries, want := range map[int]time.Duration{1: 10 * time.Second, 2: 20 * time.Second, 3: 30 * time.Second, 6: 30 * time.Second} {
		got := policy.afterError(providers.TransientError(errors.New("busy")), tries)
		if got != (decision{stepRetry, want}) {
			t.Errorf("tries %d: afterError() = %+v, want retry after %s", tries, got, want)
		}
	}
}

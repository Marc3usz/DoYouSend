package delivery

import (
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// One delivery inside Dispatch, try by try:
//
//	pending ──try──> provider ──accepted──────────────────────> sent
//	                    ├──cancelled during the call───────────> sending (outcome unknown, never re-sent)
//	                    ├──transient error, tries left─────────> wait (backoff or Retry-After) ──> try again
//	                    ├──Retry-After longer than allowed─────> failed (manual retry later)
//	                    └──permanent error or out of tries─────> failed (the channel pauses on Retry-After)
//
// afterError is the decision after a failed call, kept free of sleeping and
// logging so every branch is tested on its own (attempt_test.go).

// step is what the worker does after a failed provider call.
type step int

const (
	// stepRetry: wait, then call the provider again.
	stepRetry step = iota
	// stepFail: the delivery fails. A non-zero wait pauses its channel, so the
	// next recipient does not hit the same rate limit at once.
	stepFail
	// stepFailRetryAfterTooLong: the provider asked to wait longer than the
	// policy allows; the delivery fails now and is retried by a person.
	stepFailRetryAfterTooLong
)

// decision is afterError's answer: the step and how long to wait before it
// (the retry backoff, or the pause of the channel).
type decision struct {
	step step
	wait time.Duration
}

// afterError decides what follows a provider error on the tries-th call of
// this dispatch (1 for the first). The caller has already ruled out a
// cancelled context, whose outcome is unknown and never retried.
func (p RetryPolicy) afterError(err error, tries int) decision {
	retryAfter, hasRetryAfter := providers.RetryAfter(err)
	if hasRetryAfter && retryAfter > p.MaxRetryAfter {
		return decision{step: stepFailRetryAfterTooLong}
	}
	if !providers.IsTransient(err) || tries >= p.MaxAttempts {
		var pause time.Duration
		if hasRetryAfter {
			pause = p.clamp(retryAfter)
		}
		return decision{step: stepFail, wait: pause}
	}
	wait := p.backoff(tries)
	if hasRetryAfter && retryAfter > wait {
		wait = retryAfter
	}
	return decision{step: stepRetry, wait: p.clamp(wait)}
}

// clamp caps a wait at MaxRetryAfter, the longest the worker ever sleeps.
func (p RetryPolicy) clamp(d time.Duration) time.Duration {
	return min(d, p.MaxRetryAfter)
}

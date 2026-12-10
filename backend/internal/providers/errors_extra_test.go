package providers

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAddressIsZero(t *testing.T) {
	tests := []struct {
		name string
		addr Address
		want bool
	}{
		{"empty", Address{}, true},
		{"name without an e-mail is still unset", Address{Name: "Szkoła"}, true},
		{"e-mail only", Address{Email: "a@example.test"}, false},
		{"e-mail and name", Address{Email: "a@example.test", Name: "Szkoła"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.addr.IsZero(); got != tt.want {
				t.Errorf("IsZero() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClassifiedErrorMessagesAndUnwrap(t *testing.T) {
	cause := errors.New("gateway said no")

	perm := PermanentError(cause)
	trans := TransientError(cause)

	if got := perm.Error(); got != "permanent: gateway said no" {
		t.Errorf("permanent Error() = %q", got)
	}
	if got := trans.Error(); got != "transient: gateway said no" {
		t.Errorf("transient Error() = %q", got)
	}
	for name, err := range map[string]error{"permanent": perm, "transient": trans} {
		if !errors.Is(err, cause) {
			t.Errorf("%s error does not unwrap to its cause", name)
		}
	}
	if IsPermanent(trans) || IsTransient(perm) {
		t.Error("an error is classified as both permanent and transient")
	}
}

func TestIsRateLimit(t *testing.T) {
	cause := errors.New("HTTP 429")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"rate limit with retry-after", RateLimitError(cause, 30*time.Second), true},
		{"rate limit without retry-after", RateLimitError(cause, 0), true},
		{"rate limit further wrapped", fmt.Errorf("send: %w", RateLimitError(cause, time.Second)), true},
		{"plain transient error", TransientError(cause), false},
		{"permanent error", PermanentError(cause), false},
		{"unclassified error", cause, false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsRateLimit(tt.err); got != tt.want {
				t.Errorf("IsRateLimit() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRateLimitErrorMessage(t *testing.T) {
	cause := errors.New("HTTP 429")

	if got := RateLimitError(cause, 0).Error(); !strings.Contains(got, "rate limited: HTTP 429") || strings.Contains(got, "retry after") {
		t.Errorf("message without retry-after = %q", got)
	}
	if got := RateLimitError(cause, 2*time.Minute).Error(); !strings.Contains(got, "retry after 2m0s") {
		t.Errorf("message with retry-after = %q, want the delay in it", got)
	}
}

func TestDryRunProviderUnwrap(t *testing.T) {
	inner := &mockProvider{channel: ChannelSMS}

	wrapped := WrapDryRun(inner, nil)

	u, ok := wrapped.(interface{ Unwrap() Provider })
	if !ok {
		t.Fatalf("%T has no Unwrap() Provider", wrapped)
	}
	if u.Unwrap() != Provider(inner) {
		t.Error("Unwrap() did not return the wrapped provider")
	}
	if wrapped.Channel() != ChannelSMS {
		t.Errorf("Channel() = %q, want it delegated to the inner provider", wrapped.Channel())
	}
}

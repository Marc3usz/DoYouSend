package providers

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrorClass tells the outbox what to do after a failed send. It matches the
// error_class enum in the database.
type ErrorClass string

// Error classes (backend/migrations/0001_init.sql).
const (
	// ClassTransient: nothing was sent; the outbox retries on its own.
	ClassTransient ErrorClass = "transient"
	// ClassPermanent: sending the same thing again fails again (bad address,
	// rejected content). A person may retry after fixing the contact.
	ClassPermanent ErrorClass = "permanent"
	// ClassUnknown: the provider may have the message. Retrying risks a
	// duplicate, so only a person decides.
	ClassUnknown ErrorClass = "unknown"
	// ClassConfig: the account or its settings are wrong (key, sender, funds).
	// Every further send fails the same way, so the channel pauses until an
	// administrator resumes it.
	ClassConfig ErrorClass = "config"
)

// ClassifiedError is a provider failure that already knows its class and a
// short, PII-free code. Adapters return it when the vendor's error says more
// than permanent or transient (SMSPlanet's numbered API errors).
type ClassifiedError struct {
	Class ErrorClass
	// Code is stable and safe to store and show, e.g. "smsplanet_funds".
	Code string
	// RetryAfter is how long the provider asked to wait, zero when it did not.
	RetryAfter time.Duration
	Err        error
}

func (e *ClassifiedError) Error() string {
	return fmt.Sprintf("%s: %s: %v", e.Class, e.Code, e.Err)
}

func (e *ClassifiedError) Unwrap() error { return e.Err }

// Classified wraps err with an explicit class and code.
func Classified(class ErrorClass, code string, err error) error {
	return &ClassifiedError{Class: class, Code: code, Err: err}
}

// uncertainError marks an error after which the provider may have the message.
type uncertainError struct{ err error }

func (e *uncertainError) Error() string { return fmt.Sprintf("unclassified: %s", e.err) }
func (e *uncertainError) Unwrap() error { return e.err }

// UncertainError marks err as one after which the message may have been
// accepted: a timeout or broken connection after the request went out.
func UncertainError(err error) error { return &uncertainError{err: err} }

// Failure is a classified send error, ready to store on a delivery.
type Failure struct {
	Class ErrorClass
	// Code is a stable machine name (deliveries.error_code).
	Code string
	// Detail is the short English reason shown in the history (deliveries.error_detail),
	// e.g. "permanent: invalid recipient". It never carries an address, a number or
	// a provider's free-text reply.
	Detail string
	// RetryAfter is the wait the provider asked for, zero when none.
	RetryAfter time.Duration
}

// knownCauses are the errors whose text is safe to store and show.
var knownCauses = []error{
	ErrInvalidRecipient,
	ErrGatewayTimeout,
	ErrGatewayUnavailable,
	ErrCredentialsRejected,
	ErrSenderNotVerified,
	context.Canceled,
	context.DeadlineExceeded,
}

// codes names the known causes for deliveries.error_code.
var codes = map[error]string{
	ErrInvalidRecipient:      "invalid_recipient",
	ErrGatewayTimeout:        "timeout",
	ErrGatewayUnavailable:    "unavailable",
	ErrCredentialsRejected:   "credentials",
	ErrSenderNotVerified:     "sender",
	context.Canceled:         "canceled",
	context.DeadlineExceeded: "timeout",
}

// Classify turns a send error into what the outbox stores and acts on. An error
// no adapter classified is unknown: the safe default is not to resend on our own.
func Classify(err error) Failure {
	if err == nil {
		return Failure{}
	}
	retryAfter, _ := RetryAfter(err)
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		if ce.RetryAfter > retryAfter {
			retryAfter = ce.RetryAfter
		}
		return Failure{Class: ce.Class, Code: ce.Code, Detail: detailFor(ce.Class, ce.Code), RetryAfter: retryAfter}
	}

	class := ClassUnknown
	switch {
	case errors.Is(err, ErrCredentialsRejected):
		class = ClassConfig
	case errors.Is(err, ErrSenderNotVerified):
		// One address the operator refuses (a teacher's own sender whose
		// verification was withdrawn) must not stop everyone else's e-mail:
		// the row fails and can be retried after the sender is fixed.
		class = ClassPermanent
	case IsPermanent(err):
		class = ClassPermanent
	case IsTransient(err):
		class = ClassTransient
	}
	if IsRateLimit(err) {
		return Failure{Class: ClassTransient, Code: "rate_limit", Detail: "transient: rate limit exceeded", RetryAfter: retryAfter}
	}
	f := Failure{Class: class, Code: "provider_error", RetryAfter: retryAfter}
	for _, cause := range knownCauses {
		if errors.Is(err, cause) {
			f.Code = codes[cause]
			f.Detail = detailPrefix(class) + ": " + cause.Error()
			return f
		}
	}
	f.Detail = detailPrefix(class) + " provider error"
	return f
}

// detailPrefix is the first word of a stored reason. "unclassified" is what the
// history shows for an unknown outcome (frontend historia/format.ts).
func detailPrefix(c ErrorClass) string {
	switch c {
	case ClassUnknown:
		return "unclassified"
	case ClassConfig:
		return "permanent"
	default:
		return string(c)
	}
}

func detailFor(c ErrorClass, code string) string {
	return detailPrefix(c) + ": " + code
}

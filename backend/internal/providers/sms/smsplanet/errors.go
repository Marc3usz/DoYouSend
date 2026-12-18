package smsplanet

import (
	"errors"
	"fmt"
	"time"
)

// Class says what the caller may do after a failed call. It mirrors the outbox
// error classes but the package does not import them: the adapter maps them.
type Class int

const (
	// ClassTransient means nothing was sent; the same call may be retried later.
	ClassTransient Class = iota + 1
	// ClassPermanent means the request is wrong for this content or these recipients;
	// retrying it unchanged will fail again.
	ClassPermanent
	// ClassUnknown means the gateway may have accepted the message. Retrying risks a
	// duplicate SMS, so only a person may decide.
	ClassUnknown
	// ClassConfig means the account or its configuration is wrong (token, sender,
	// funds, IP allowlist). Every further call fails the same way until an
	// administrator fixes it, so the whole channel should pause.
	ClassConfig
)

func (c Class) String() string {
	switch c {
	case ClassTransient:
		return "transient"
	case ClassPermanent:
		return "permanent"
	case ClassUnknown:
		return "unknown"
	case ClassConfig:
		return "config"
	default:
		return "invalid"
	}
}

// Reasons are stable, PII-free names for the failures the panel can explain.
const (
	ReasonCredentials   = "credentials"    // 101, 102, 200-203
	ReasonSender        = "sender"         // 103, 113: sender name or 2WAY number not allowed
	ReasonLimit         = "limit"          // 105: account sending limit used up
	ReasonFunds         = "funds"          // 109: no money on the account
	ReasonIP            = "ip"             // 110: caller not on the IP allowlist
	ReasonTooLong       = "too_long"       // 104: more than 6 parts
	ReasonNoRecipients  = "no_recipients"  // 106: empty list or all numbers blacklisted
	ReasonBadRequest    = "bad_request"    // 100, 108, 111 and other client mistakes
	ReasonRateLimit     = "rate_limit"     // the API blocks callers over the limit for 60 s
	ReasonUnavailable   = "unavailable"    // 5xx before the request could be processed
	ReasonTransport     = "transport"      // network failure
	ReasonBadResponse   = "bad_response"   // a reply we cannot interpret
	ReasonInfoTooSoon   = "info_too_soon"  // getMessageInfo called more often than every 3 minutes
	ReasonAmbiguousInfo = "ambiguous_info" // getMessageInfo reply cannot be split per message
)

// apiBlockDuration is how long the gateway blocks a caller that exceeded its rate limit.
const apiBlockDuration = 60 * time.Second

// Error is every failure the client returns. Error() never includes the
// gateway's message text, which may quote numbers or content; Msg keeps it for
// debugging only and must not be logged.
type Error struct {
	Op         string // client method, e.g. "send"
	Class      Class
	Reason     string
	Code       int // SMSPlanet errorCode, 0 when the failure is not an API error
	HTTPStatus int
	RetryAfter time.Duration
	Msg        string
	Err        error
}

func (e *Error) Error() string {
	s := fmt.Sprintf("smsplanet %s: %s (%s)", e.Op, e.Reason, e.Class)
	if e.Code != 0 {
		s += fmt.Sprintf(", api error %d", e.Code)
	}
	if e.HTTPStatus != 0 {
		s += fmt.Sprintf(", http %d", e.HTTPStatus)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// ClassOf returns the class of err, or ClassUnknown when err did not come from
// this package (the safe default: do not resend automatically).
func ClassOf(err error) Class {
	var e *Error
	if errors.As(err, &e) {
		return e.Class
	}
	return ClassUnknown
}

// apiError classifies an errorCode from the documented list (API v2.3.0).
// Codes we do not know are permanent: retrying an unexplained rejection
// unchanged is pointless, and permanent is safe (nothing was sent).
func apiError(op string, code int, msg string) *Error {
	e := &Error{Op: op, Code: code, Msg: msg, Class: ClassPermanent, Reason: ReasonBadRequest}
	switch code {
	case 101, 102, 200, 201, 202, 203:
		e.Class, e.Reason = ClassConfig, ReasonCredentials
	case 103, 113:
		e.Class, e.Reason = ClassConfig, ReasonSender
	case 105:
		e.Class, e.Reason = ClassConfig, ReasonLimit
	case 109:
		e.Class, e.Reason = ClassConfig, ReasonFunds
	case 110:
		e.Class, e.Reason = ClassConfig, ReasonIP
	case 104:
		e.Reason = ReasonTooLong
	case 106:
		e.Reason = ReasonNoRecipients
	}
	return e
}

// DeliveryErrorText names the documented non-delivery codes (deliveryError in a
// notification, reason in getMessageInfo). Unknown codes return "".
func DeliveryErrorText(code int) string {
	switch code {
	case 1:
		return "wstępnie odrzucony"
	case 2:
		return "nieprawidłowy operator"
	case 3:
		return "brak kanału do wysłania SMS"
	case 4:
		return "niedozwolona treść (wulgaryzmy)"
	case 5:
		return "niedozwolona treść (Premium)"
	case 6:
		return "niedozwolona treść pola nadawcy"
	case 7:
		return "wygasł"
	case 8:
		return "usunięty"
	case 9:
		return "niedostarczony"
	case 10:
		return "nieznany błąd"
	case 11:
		return "odrzucony"
	default:
		return ""
	}
}

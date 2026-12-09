package smsplanet

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	// The gateway's dates are Polish local time; the API image may have no zoneinfo.
	_ "time/tzdata"
)

// WebhookStatus is the only documented webhook type: delivery notifications.
const WebhookStatus = "MESSAGE_NOTIFICATION_WEBHOOK"

// SignatureHeader carries Base64(HMAC-SHA256(raw body, Signature Key)).
const SignatureHeader = "Signature"

// dateLayout is dd-MM-yyyy HH:mm:ss, the gateway's date format.
const dateLayout = "02-01-2006 15:04:05"

// Warsaw returns the time zone of the gateway's dates.
func Warsaw() *time.Location {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		// Unreachable with time/tzdata embedded; keep a sane fallback anyway.
		return time.FixedZone("CET", 3600)
	}
	return loc
}

// Webhook is one registered webhook.
type Webhook struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

// Webhooks lists the registered webhooks.
func (c *Client) Webhooks(ctx context.Context) ([]Webhook, error) {
	const op = "webhooks_list"
	raw, err := c.do(ctx, op, http.MethodGet, "/webhooks/list", nil, false)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Webhooks []Webhook `json:"webhooks"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, badResponse(op, false, err)
	}
	return reply.Webhooks, nil
}

// CreateStatusWebhook registers the delivery-notification URL. Only one webhook
// per type is allowed, so an existing one must be removed first.
func (c *Client) CreateStatusWebhook(ctx context.Context, target string) error {
	const op = "webhooks_create"
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" || u.Host == "" {
		return &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: errors.New("webhook URL must be https")}
	}
	raw, err := c.do(ctx, op, http.MethodPost, "/webhooks/create", url.Values{"url": {target}, "type": {WebhookStatus}}, false)
	if err != nil {
		return err
	}
	return resultOK(op, raw)
}

// RemoveStatusWebhook removes the delivery-notification webhook.
func (c *Client) RemoveStatusWebhook(ctx context.Context) error {
	const op = "webhooks_remove"
	raw, err := c.do(ctx, op, http.MethodPost, "/webhooks/remove", url.Values{"type": {WebhookStatus}}, false)
	if err != nil {
		return err
	}
	return resultOK(op, raw)
}

// Sign returns the Signature header value for body. Exported for the mock and tests.
func Sign(body []byte, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifySignature checks header against the raw request body, in constant time.
// The signature covers the bytes as sent, so the body must not be re-encoded.
func VerifySignature(body []byte, header, key string) bool {
	if key == "" || header == "" {
		return false
	}
	got, err := base64.StdEncoding.DecodeString(strings.TrimSpace(header))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// Notification is one delivery notification, normalised.
type Notification struct {
	MessageID MessageID
	From      string
	// To is E.164 (the gateway sends national numbers such as 600700800).
	To          string
	Delivered   bool
	Parts       int
	SentAt      time.Time // zero when missing or unparseable
	DeliveredAt time.Time
	// ErrorCode is the documented non-delivery code (1-11), 0 when none.
	ErrorCode int
}

// ErrMalformedNotification means the body is not a notification we can use.
var ErrMalformedNotification = errors.New("smsplanet: malformed notification")

// ParseNotification reads a delivery notification. The documented example has
// every value as a string ("delivered":"true", "parts":"1") and, in one copy,
// a trailing comma; both are tolerated. MessageID and To are required.
func ParseNotification(body []byte) (Notification, error) {
	var env struct {
		Notification map[string]json.RawMessage `json:"notification"`
	}
	if err := json.Unmarshal(stripTrailingCommas(body), &env); err != nil || env.Notification == nil {
		return Notification{}, fmt.Errorf("%w: %v", ErrMalformedNotification, err)
	}
	f := env.Notification
	str := func(k string) string {
		raw, ok := f[k]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return strings.TrimSpace(s)
		}
		return strings.TrimSpace(string(raw)) // a bare number or boolean
	}
	n := Notification{
		MessageID: MessageID(str("messageId")),
		From:      str("from"),
		To:        NormalizeMSISDN(str("to")),
	}
	if n.MessageID == "" || n.To == "" {
		return Notification{}, fmt.Errorf("%w: messageId and to are required", ErrMalformedNotification)
	}
	n.Delivered = parseBool(str("delivered"))
	if p, err := strconv.Atoi(str("parts")); err == nil && p > 0 {
		n.Parts = p
	}
	if code, err := strconv.Atoi(str("deliveryError")); err == nil {
		n.ErrorCode = code
	}
	n.SentAt = parseDate(str("sentDate"))
	n.DeliveredAt = parseDate(str("deliveryDate"))
	return n, nil
}

func parseBool(s string) bool {
	switch strings.ToLower(s) {
	case "true", "1", "tak", "yes":
		return true
	}
	return false
}

func parseDate(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation(dateLayout, s, Warsaw())
	if err != nil {
		return time.Time{}
	}
	return t
}

// stripTrailingCommas removes a comma directly before a closing brace or
// bracket (outside strings), as in the documented example payload.
func stripTrailingCommas(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inString, escaped := false, false
	for i := 0; i < len(b); i++ {
		ch := b[i]
		if inString {
			out = append(out, ch)
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
		}
		if ch == ',' {
			rest := bytes.TrimLeft(b[i+1:], " \t\r\n")
			if len(rest) > 0 && (rest[0] == '}' || rest[0] == ']') {
				continue
			}
		}
		out = append(out, ch)
	}
	return out
}

// NormalizeMSISDN turns a number in any of the gateway's formats (600111222,
// 48600111222, +48600111222, with spaces or dashes) into E.164. A 9-digit
// number is Polish. Anything that is not digits is returned trimmed, unchanged.
func NormalizeMSISDN(s string) string {
	s = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	digits := strings.TrimPrefix(s, "+")
	if strings.HasPrefix(digits, "00") {
		digits = digits[2:]
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return s
		}
	}
	switch {
	case strings.HasPrefix(s, "+"):
		return "+" + digits
	case len(digits) == 9:
		return "+48" + digits
	default:
		return "+" + digits
	}
}

// NationalNumber is the inverse for Polish numbers: +48600111222 -> 600111222.
// Other numbers lose only the plus sign. The mock uses it to mimic the gateway.
func NationalNumber(e164 string) string {
	if strings.HasPrefix(e164, "+48") && len(e164) == 12 {
		return e164[3:]
	}
	return strings.TrimPrefix(e164, "+")
}

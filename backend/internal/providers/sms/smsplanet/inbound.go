package smsplanet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strings"
	"time"
)

// InboundSMS is a reply received on a 2WAY number.
type InboundSMS struct {
	// ProviderID is the gateway's identifier of the received message, when the
	// forward carries one; empty otherwise.
	ProviderID string
	From       string // E.164
	To         string // E.164 of our 2WAY number, when the forward carries it
	Text       string
	ReceivedAt time.Time // zero when the forward carries no date
}

// DedupKey identifies the message for idempotent storage: the gateway's ID when
// present, otherwise a hash of the fields (a resent forward is byte-identical).
func (m InboundSMS) DedupKey() string {
	if m.ProviderID != "" {
		return "id:" + m.ProviderID
	}
	sum := sha256.Sum256([]byte(m.From + "\x00" + m.To + "\x00" + m.Text + "\x00" + m.ReceivedAt.UTC().Format(time.RFC3339)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ErrMalformedInbound means a forward without a sender number or text.
var ErrMalformedInbound = errors.New("smsplanet: malformed inbound message")

// Field names we accept, in order of preference.
//
// ASSUMED FORMAT. SMSPlanet documents that replies to a 2WAY number can be
// forwarded to a URL (panel: Odbieranie wiadomości -> Ustawienia) but not what
// that request looks like. Until a real forward has been captured, the parser
// accepts a form body, a query string or a JSON object (optionally wrapped in
// "message" or "sms") with any of these common names. The local mock sends the
// first name of each list. Replace this guess with the captured format
// (docs/integracje.md, "Odbieranie SMS").
var (
	inboundFromKeys = []string{"from", "sender", "msisdn", "phone", "number"}
	inboundToKeys   = []string{"to", "recipient", "receiver", "twoWayNumber"}
	inboundTextKeys = []string{"text", "msg", "message", "content", "body"}
	inboundDateKeys = []string{"date", "receivedDate", "receiveDate", "received_at", "timestamp"}
	inboundIDKeys   = []string{"id", "messageId", "smsId"}
)

// ParseInbound reads a forwarded reply from its content type, raw body and query.
func ParseInbound(contentType string, body []byte, query url.Values) (InboundSMS, error) {
	fields := map[string]string{}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch {
	case mediaType == "application/json" || (mediaType == "" && len(body) > 0 && (body[0] == '{')):
		if err := jsonFields(body, fields); err != nil {
			return InboundSMS{}, fmt.Errorf("%w: %v", ErrMalformedInbound, err)
		}
	case len(body) > 0:
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return InboundSMS{}, fmt.Errorf("%w: %v", ErrMalformedInbound, err)
		}
		addValues(form, fields)
	}
	addValues(query, fields) // body wins; the query fills gaps (GET forwards)

	pick := func(keys []string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(fields[strings.ToLower(k)]); v != "" {
				return v
			}
		}
		return ""
	}
	m := InboundSMS{
		ProviderID: pick(inboundIDKeys),
		From:       NormalizeMSISDN(pick(inboundFromKeys)),
		To:         NormalizeMSISDN(pick(inboundToKeys)),
	}
	// The text is kept exactly as received apart from the surrounding whitespace.
	for _, k := range inboundTextKeys {
		if v, ok := fields[strings.ToLower(k)]; ok && strings.TrimSpace(v) != "" {
			m.Text = strings.TrimSpace(v)
			break
		}
	}
	if d := pick(inboundDateKeys); d != "" {
		m.ReceivedAt = parseInboundDate(d)
	}
	if m.From == "" || m.Text == "" {
		return InboundSMS{}, fmt.Errorf("%w: sender number and text are required", ErrMalformedInbound)
	}
	return m, nil
}

func addValues(v url.Values, fields map[string]string) {
	for k, vals := range v {
		key := strings.ToLower(k)
		if _, seen := fields[key]; !seen && len(vals) > 0 {
			fields[key] = vals[0]
		}
	}
}

func jsonFields(body []byte, fields map[string]string) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return err
	}
	for _, wrapper := range []string{"message", "sms", "data"} {
		if inner, ok := obj[wrapper]; ok && len(inner) > 0 && inner[0] == '{' {
			var nested map[string]json.RawMessage
			if json.Unmarshal(inner, &nested) == nil {
				obj = nested
				break
			}
		}
	}
	for k, raw := range obj {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			s = strings.Trim(string(raw), `"`)
		}
		fields[strings.ToLower(k)] = s
	}
	return nil
}

func parseInboundDate(s string) time.Time {
	if t := parseDate(s); !t.IsZero() {
		return t
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, Warsaw()); err == nil {
			return t
		}
	}
	return time.Time{}
}

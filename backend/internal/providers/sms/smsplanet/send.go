package smsplanet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// MaxRecipientsPerRequest is the documented limit of "to" values in one POST /sms.
const MaxRecipientsPerRequest = 10000

// MaxParts is the documented longest message (error 104 above it).
const MaxParts = 6

// MessageID identifies one send request (all its recipients share it). The API
// shows it as a string, sometimes as a number; a "B-" prefix marks a request
// held in the send buffer, usable only with MessageInfo.
type MessageID string

// IsBuffered reports whether the request went to the send buffer.
func (id MessageID) IsBuffered() bool { return strings.HasPrefix(string(id), "B-") }

// UnmarshalJSON accepts a string or a number.
func (id *MessageID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*id = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*id = MessageID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("messageId: %w", err)
	}
	*id = MessageID(n.String())
	return nil
}

// SendRequest is one POST /sms. All recipients get exactly Text.
type SendRequest struct {
	// From is an approved sender name or, for replies to be possible, the 2WAY number.
	From string
	// Text is sent byte for byte. The client never sets clear_polish, which would
	// replace Polish letters and break the rule that SMS and e-mail bodies match.
	Text string
	// To holds the recipients. The gateway accepts 500100101, 48500100101 and
	// +48500100101, and silently skips invalid numbers and duplicates.
	To []string
	// Test asks the gateway to validate the request without sending (test=1).
	Test bool
	// Transactional uses the transactional channel (needs operator approval).
	Transactional bool
	// Name is an optional campaign name shown in the SMSPlanet panel.
	Name string
}

// Send submits one request and returns its message ID. On error the returned
// *Error says whether the request may have been accepted (ClassUnknown).
func (c *Client) Send(ctx context.Context, r SendRequest) (MessageID, error) {
	const op = "send"
	if strings.TrimSpace(r.From) == "" || r.Text == "" || len(r.To) == 0 {
		return "", &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: errors.New("from, text and at least one recipient are required")}
	}
	if len(r.To) > MaxRecipientsPerRequest {
		return "", &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: fmt.Errorf("%d recipients, limit %d", len(r.To), MaxRecipientsPerRequest)}
	}
	form := url.Values{}
	form.Set("from", r.From)
	form.Set("msg", r.Text)
	for _, to := range r.To {
		form.Add("to", to)
	}
	if r.Test {
		form.Set("test", "1")
	}
	if r.Transactional {
		form.Set("transactional", "1")
	}
	if r.Name != "" {
		form.Set("name", r.Name)
	}

	raw, err := c.do(ctx, op, http.MethodPost, "/sms", form, true)
	if err != nil {
		return "", err
	}
	var reply struct {
		MessageID MessageID `json:"messageId"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", badResponse(op, true, err)
	}
	if reply.MessageID == "" {
		// A 2xx without an ID: the gateway may or may not have taken the request.
		return "", badResponse(op, true, errors.New("reply without messageId"))
	}
	return reply.MessageID, nil
}

// Cancel cancels a scheduled send. Buffered (B-) IDs cannot be cancelled.
func (c *Client) Cancel(ctx context.Context, id MessageID) error {
	const op = "cancel"
	if id.IsBuffered() {
		return &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: errors.New("buffered message IDs cannot be cancelled")}
	}
	raw, err := c.do(ctx, op, http.MethodPost, "/cancelMessage", url.Values{"messageId": {string(id)}}, false)
	if err != nil {
		return err
	}
	return resultOK(op, raw)
}

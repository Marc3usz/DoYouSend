// Package smsplanet is a client for the SMSPlanet API v2 (https://smsplanet.pl/doc/slate/index.html,
// API 2.3.0). SMSPlanet publishes no Go SDK, so this package covers what DoYouSend
// needs with the standard library only: sending SMS (one or many recipients per
// request), delivery status (webhook notifications and getMessageInfo), account
// information, the blacklist and webhook registration.
//
// The package knows nothing about the database or the outbox: it returns typed
// errors (*Error with a Class) and plain values, and the adapter maps them.
//
// Documentation gaps the client deals with on purpose:
//   - HTTP status codes are not documented, so every reply body is parsed for
//     errorCode regardless of the status;
//   - messageId is shown both as a string and as a number;
//   - getMessageInfo may be called at most once every 3 minutes;
//   - receiving SMS (2WAY) has no API: replies are forwarded to a URL set in the
//     panel, in an undocumented format (see inbound.go).
package smsplanet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the production API host.
const DefaultBaseURL = "https://api2.smsplanet.pl"

// InfoMinInterval is the documented minimum gap between getMessageInfo calls.
const InfoMinInterval = 3 * time.Minute

const maxResponseBytes = 4 << 20

// Config configures a Client.
type Config struct {
	// BaseURL defaults to DefaultBaseURL; a local mock or httptest server in tests.
	BaseURL string
	// Token is the API token from the panel (sent as Authorization: Bearer).
	// The legacy key/password parameters are not supported.
	Token string
	// HTTPClient defaults to a client with a 30 s timeout and normal TLS checks.
	HTTPClient *http.Client
	// Now defaults to time.Now.
	Now func() time.Time
	// InfoMinInterval overrides the getMessageInfo throttle (tests, the mock).
	// Zero means InfoMinInterval; a negative value disables the throttle.
	InfoMinInterval time.Duration
}

// Client calls the SMSPlanet API. It is safe for concurrent use.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	now     func() time.Time
	infoGap time.Duration

	mu       sync.Mutex
	lastInfo time.Time
}

// New returns a client. It fails only on an invalid base URL or an empty token.
func New(cfg Config) (*Client, error) {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	if u, err := url.Parse(base); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("smsplanet: invalid base URL %q", cfg.BaseURL)
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("smsplanet: empty API token")
	}
	c := &Client{
		baseURL: base,
		token:   cfg.Token,
		http:    cfg.HTTPClient,
		now:     cfg.Now,
		infoGap: cfg.InfoMinInterval,
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.infoGap == 0 {
		c.infoGap = InfoMinInterval
	}
	return c, nil
}

// apiReply is the part of every JSON reply the client checks first.
type apiReply struct {
	ErrorCode json.RawMessage `json:"errorCode"`
	ErrorMsg  string          `json:"errorMsg"`
}

// do sends a request and returns the reply body once it is known not to be an
// API error. form is sent as the query for GET and as the body for POST.
//
// sends marks calls that may cause an SMS to go out: for them, any failure after
// the request may have reached the gateway is ClassUnknown, never transient.
func (c *Client) do(ctx context.Context, op, method, path string, form url.Values, sends bool) ([]byte, error) {
	endpoint := c.baseURL + path
	var body io.Reader
	if method == http.MethodGet {
		if len(form) > 0 {
			endpoint += "?" + form.Encode()
		}
	} else {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// Nothing left this machine when dialing failed; any later failure may
		// have happened after the gateway accepted the request.
		if isDialError(err) || !sends {
			return nil, &Error{Op: op, Class: ClassTransient, Reason: ReasonTransport, Err: err}
		}
		return nil, &Error{Op: op, Class: ClassUnknown, Reason: ReasonTransport, Err: err}
	}
	defer func() { _ = resp.Body.Close() }()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &Error{Op: op, Class: ClassTransient, Reason: ReasonRateLimit, HTTPStatus: resp.StatusCode, RetryAfter: apiBlockDuration}
	}
	// An API error wins over the HTTP status: the documentation shows errors as
	// JSON and does not say which status comes with them.
	if readErr == nil {
		var reply apiReply
		if json.Unmarshal(bytes.TrimSpace(raw), &reply) == nil && len(reply.ErrorCode) > 0 && string(reply.ErrorCode) != "null" {
			code, convErr := strconv.Atoi(strings.Trim(string(reply.ErrorCode), `"`))
			if convErr == nil {
				e := apiError(op, code, reply.ErrorMsg)
				e.HTTPStatus = resp.StatusCode
				return nil, e
			}
		}
	}
	switch {
	case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout:
		// A proxy in front of the API answered: the request was not processed.
		return nil, &Error{Op: op, Class: ClassTransient, Reason: ReasonUnavailable, HTTPStatus: resp.StatusCode}
	case resp.StatusCode >= 500:
		return nil, &Error{Op: op, Class: unknownIf(sends, ClassTransient), Reason: ReasonUnavailable, HTTPStatus: resp.StatusCode}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, &Error{Op: op, Class: ClassConfig, Reason: ReasonCredentials, HTTPStatus: resp.StatusCode}
	case resp.StatusCode >= 400:
		return nil, &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, HTTPStatus: resp.StatusCode}
	}
	if readErr != nil {
		return nil, &Error{Op: op, Class: unknownIf(sends, ClassTransient), Reason: ReasonBadResponse, HTTPStatus: resp.StatusCode, Err: readErr}
	}
	return raw, nil
}

// unknownIf returns ClassUnknown for calls that may have sent an SMS, otherwise other.
func unknownIf(sends bool, other Class) Class {
	if sends {
		return ClassUnknown
	}
	return other
}

func isDialError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr)
}

// badResponse is returned when a 2xx reply cannot be interpreted.
func badResponse(op string, sends bool, err error) error {
	return &Error{Op: op, Class: unknownIf(sends, ClassTransient), Reason: ReasonBadResponse, Err: err}
}

// resultOK checks the {"result":"OK"} reply of management calls.
func resultOK(op string, raw []byte) error {
	var r struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return badResponse(op, false, err)
	}
	if !strings.EqualFold(r.Result, "OK") {
		return badResponse(op, false, fmt.Errorf("result %q", r.Result))
	}
	return nil
}

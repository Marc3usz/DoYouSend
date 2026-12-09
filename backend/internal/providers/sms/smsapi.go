package sms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// DefaultSMSAPIBaseURL is the production SMSAPI endpoint (ADR-0003).
const DefaultSMSAPIBaseURL = "https://api.smsapi.pl"

// APIConfig holds configuration details for the SMSAPI REST adapter.
// Values come from the environment via setup.ConfigFromEnv.
type APIConfig struct {
	// APIKey is the OAuth token / API key (Bearer token). Required.
	APIKey string

	// SenderName is the registered alphanumeric sender name (field "from").
	// If empty, SMSAPI uses default ECO/2Way or account default.
	SenderName string

	// TestMode simulates sending without charging or dispatching to GSM network
	// (SMSAPI parameter test=1). Useful for integration tests and sandbox.
	TestMode bool

	// MaxParts limits the maximum number of SMS parts (SMSAPI parameter max_parts).
	// If 0, uses SMSAPI account default.
	MaxParts int

	// BaseURL overrides the default endpoint (https://api.smsapi.pl).
	// Useful for unit tests with httptest.Server or fallback endpoint.
	BaseURL string

	// HTTPClient is the client used for API calls. If nil, a client with a
	// 15-second timeout is created.
	HTTPClient *http.Client
}

// API delivers SMS messages via the SMSAPI REST API (POST /sms.do).
//
// It implements providers.Provider and is safe for concurrent use.
// No vendor SDKs are used (pure net/http).
type API struct {
	cfg        APIConfig
	client     *http.Client
	url        string
	profileURL string
	logger     *slog.Logger
}

// NewAPI creates an SMSAPI SMS provider.
// If logger is nil, slog.Default() is used.
//
// Returns an error if APIKey is empty.
func NewAPI(cfg APIConfig, logger *slog.Logger) (*API, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("SMSAPI APIKey is required")
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	base := cfg.BaseURL
	if base == "" {
		base = DefaultSMSAPIBaseURL
	}
	base = strings.TrimRight(base, "/")

	return &API{
		cfg:        cfg,
		client:     client,
		url:        base + "/sms.do",
		profileURL: base + "/profile",
		logger:     logger,
	}, nil
}

// Profile contains account profile details and available points balance from SMSAPI GET /profile.
type Profile struct {
	Points   float64 `json:"points"`
	Name     string  `json:"name"`
	UserType string  `json:"user_type"`
}

// Profiler provides access to provider profile and balance details.
type Profiler interface {
	GetProfile(ctx context.Context) (Profile, error)
}

// GetProfile fetches account profile and balance details from SMSAPI GET /profile.
func (s *API) GetProfile(ctx context.Context) (Profile, error) {
	if ctx.Err() != nil {
		return Profile{}, ctx.Err()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.profileURL, nil)
	if err != nil {
		return Profile{}, fmt.Errorf("smsapi get profile: create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("smsapi get profile: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return Profile{}, fmt.Errorf("smsapi get profile: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Error   int    `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Error != 0 {
			return Profile{}, fmt.Errorf("smsapi get profile: api error %d: %s", apiErr.Error, apiErr.Message)
		}
		return Profile{}, fmt.Errorf("smsapi get profile: unexpected status %d", resp.StatusCode)
	}

	var raw struct {
		Points   *float64 `json:"points"`
		Name     string   `json:"name"`
		UserType string   `json:"user_type"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Profile{}, fmt.Errorf("smsapi get profile: parse json: %w", err)
	}
	if raw.Points == nil {
		return Profile{}, fmt.Errorf("smsapi get profile: missing points in response")
	}
	return Profile{
		Points:   *raw.Points,
		Name:     raw.Name,
		UserType: raw.UserType,
	}, nil
}

// Channel returns providers.ChannelSMS.
func (s *API) Channel() providers.Channel {
	return providers.ChannelSMS
}

// Send delivers a single SMS to a single recipient via SMSAPI POST /sms.do.
//
// Error classification (ADR-0003, SMSAPI docs section 19):
//   - Transient errors: system errors (8, 201, 999), gateway rate limit (202, 429),
//     insufficient credits (103), 5xx HTTP statuses, timeouts, network errors.
//   - Permanent errors: validation (11, 12, 18, 26), invalid recipient/blacklisted (13),
//     invalid sender name (14), auth failure (101, 102), IP filter whitelist (105),
//     unknown error codes, and 4xx HTTP statuses.
func (s *API) Send(ctx context.Context, msg providers.Message) (providers.Result, error) {
	if ctx.Err() != nil {
		return providers.Result{}, providers.TransientError(
			fmt.Errorf("send sms to recipient %s: %w", msg.RecipientID, ctx.Err()),
		)
	}

	trimmedTo := strings.TrimSpace(msg.To)
	if trimmedTo == "" {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send sms to recipient %s: %w", msg.RecipientID, providers.ErrInvalidRecipient),
		)
	}

	if strings.ContainsAny(trimmedTo, "\r\n") {
		return providers.Result{}, providers.PermanentError(
			fmt.Errorf("send sms to recipient %s: phone number contains newline", msg.RecipientID),
		)
	}

	// Prepare form data
	form := url.Values{}
	// Normalize recipient number: strip leading plus for SMSAPI compatibility
	form.Set("to", strings.TrimPrefix(trimmedTo, "+"))
	form.Set("message", msg.Body)
	form.Set("format", "json")
	form.Set("encoding", "utf-8")
	// Note: We deliberately do not send details=1 to prevent SMSAPI from echoing
	// the phone number and message body back in the response (backend/CLAUDE.md).

	if s.cfg.SenderName != "" {
		form.Set("from", s.cfg.SenderName)
	}
	if s.cfg.TestMode {
		form.Set("test", "1")
	}
	if s.cfg.MaxParts > 0 {
		form.Set("max_parts", strconv.Itoa(s.cfg.MaxParts))
	}
	if msg.RecipientID != "" {
		form.Set("param1", msg.RecipientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, strings.NewReader(form.Encode()))
	if err != nil {
		return providers.Result{}, providers.TransientError(
			fmt.Errorf("send sms to recipient %s: create request: %w", msg.RecipientID, err),
		)
	}

	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.client.Do(req)
	if err != nil {
		err = fmt.Errorf("send sms to recipient %s: %w", msg.RecipientID, err)
		// Only a failed connection proves SMSAPI never saw the request. After that
		// (a timeout while waiting for the answer) it may have sent the SMS, so the
		// error stays unclassified: a retry could reach the person twice.
		if isDialError(err) {
			return providers.Result{}, providers.TransientError(err)
		}
		return providers.Result{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		// SMSAPI answered, so it may have accepted the message: unclassified.
		return providers.Result{}, fmt.Errorf("send sms to recipient %s: read response: %w", msg.RecipientID, err)
	}

	var apiResp smsapiResponse
	jsonErr := json.Unmarshal(respBody, &apiResp)

	// If SMSAPI returned an error object in JSON (can occur with HTTP 200 or 4xx)
	if jsonErr == nil && apiResp.Error != 0 {
		return providers.Result{}, classifySMSAPIError(msg.RecipientID, apiResp.Error, apiResp.Message)
	}

	// Non-2xx HTTP status without a parsed JSON error
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return providers.Result{}, classifyHTTPStatus(msg.RecipientID, resp.StatusCode, resp.Header)
	}

	// Successful response
	if jsonErr == nil && len(apiResp.List) > 0 {
		msgID := apiResp.List[0].ID
		if msgID == "" && s.cfg.TestMode {
			msgID = syntheticSMSMessageID()
		}
		// Never log full phone number or message content (backend/CLAUDE.md)
		s.logger.Info("sms sent via smsapi",
			"recipient_id", msg.RecipientID,
			"provider_message_id", msgID,
			"test_mode", s.cfg.TestMode,
		)
		return providers.Result{ProviderMessageID: msgID}, nil
	}

	// In test mode, SMSAPI might return count without list items
	if s.cfg.TestMode {
		msgID := syntheticSMSMessageID()
		s.logger.Info("sms sent via smsapi test mode",
			"recipient_id", msg.RecipientID,
			"provider_message_id", msgID,
		)
		return providers.Result{ProviderMessageID: msgID}, nil
	}

	// A 2xx we cannot read may still mean the SMS went out: unclassified, not retried.
	return providers.Result{}, fmt.Errorf("send sms to recipient %s: empty or unexpected response from smsapi (HTTP %d)", msg.RecipientID, resp.StatusCode)
}

// isDialError reports whether err happened while connecting (DNS lookup,
// connection refused), before any byte of the request reached the gateway.
func isDialError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr)
}

// classifySMSAPIError maps numerical SMSAPI error codes to permanent or transient errors.
// Reference: https://www.smsapi.pl/docs (section 19. Kody błędów).
//
// By design, only an explicit list of codes representing temporary system/gateway
// conditions or replenishable credits are transient. All other codes (validation,
// recipient issues, auth, IP whitelist filtering, or unknown codes) are permanent
// to prevent endless retries.
func classifySMSAPIError(recipientID string, code int, message string) error {
	err := fmt.Errorf("send sms to recipient %s: smsapi error %d: %s", recipientID, code, message)

	switch code {
	// Transient errors:
	// 8: Internal system reference error (błąd w odwołaniu - do zgłoszenia do wsparcia)
	// 103: Insufficient credits (brak środków na koncie - retryable once topped up)
	// 201: Internal system error (wewnętrzny błąd systemu)
	// 202: Too many simultaneous requests (zbyt wiele jednoczesnych zapytań / rate limit)
	// 999: Internal system error (wewnętrzny błąd systemu)
	case 202:
		return providers.RateLimitError(err, 0)
	case 8, 103, 201, 999:
		return providers.TransientError(err)
	case 101, 102:
		return providers.PermanentError(fmt.Errorf("%w: %w", providers.ErrCredentialsRejected, err))

	// Permanent errors (all other codes, including unknown codes):
	// 7: Short links disabled on account (skrócone linki wyłączone na koncie)
	// 11: Message too long, empty or invalid characters with nounicode (zbyt długa lub brak treści wiadomości)
	// 12: Exceeded maximum message parts / max_parts (przekroczona liczba części wiadomości)
	// 13: Invalid recipient phone number, landline or blacklisted (brak prawidłowych numerów)
	// 14: Invalid sender name (nieprawidłowe pole nadawcy)
	// 17: FLASH message with special characters not allowed (błędna wiadomość FLASH)
	// 18: Invalid number of parameters (nieprawidłowa liczba parametrów)
	// 25: normalize and datacoding parameters cannot be combined
	// 26: Subject too long - max 30 characters (za długi temat wiadomości)
	// 30: Invalid UDH (niepoprawny UDH)
	// 40: Group not found (brak grupy o podanej nazwie)
	// 53: Duplicate message index (wiadomość z danym idx już wysłana w ciągu 24h)
	// 101: Invalid authorization info / OAuth token (niepoprawny token autoryzacyjny)
	// 102: Invalid login or password (niepoprawny login lub hasło)
	// 104: Template not found / test account restriction (brak szablonu)
	// 105: IP address filtered out by whitelist (adres IP odfiltrowany)
	// 110: Action not allowed for account (akcja niedozwolona)
	default:
		return providers.PermanentError(err)
	}
}

// classifyHTTPStatus maps HTTP status codes (when no JSON error code was returned)
// to permanent or transient errors.
func classifyHTTPStatus(recipientID string, status int, header http.Header) error {
	err := fmt.Errorf("send sms to recipient %s: smsapi returned HTTP %d", recipientID, status)

	switch {
	case status == http.StatusTooManyRequests:
		retryAfter, _ := providers.ParseRetryAfter(header.Get("Retry-After"), time.Now())
		if ra := header.Get("Retry-After"); ra != "" {
			err = fmt.Errorf("%w (Retry-After: %s)", err, ra)
		}
		return providers.RateLimitError(err, retryAfter)
	case status == http.StatusUnauthorized:
		return providers.PermanentError(fmt.Errorf("%w: %w", providers.ErrCredentialsRejected, err))
	case status >= 400 && status < 500:
		return providers.PermanentError(err)
	case status >= 500:
		return providers.TransientError(err)
	default:
		return providers.PermanentError(err)
	}
}

func syntheticSMSMessageID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s%d-%s", providers.SMSAPITestIDPrefix, time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

// --- SMSAPI JSON response structures ---

type smsapiResponse struct {
	Count   int             `json:"count"`
	List    []smsapiMsgItem `json:"list"`
	Error   int             `json:"error"`
	Message string          `json:"message"`
}

type smsapiMsgItem struct {
	ID              string  `json:"id"`
	Points          float64 `json:"points"`
	Number          string  `json:"number"`
	DateSent        int64   `json:"date_sent"`
	SubmittedNumber string  `json:"submitted_number"`
	Status          string  `json:"status"`
}

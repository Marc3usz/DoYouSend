package inbound

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/platform/httpx"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/email"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
)

// Body limits of the public webhooks.
const (
	maxStatusBody = 2 << 20
	maxSMSBody    = 64 << 10
	// SendGrid Inbound Parse posts up to 30 MB; a parent's photos must not
	// make the text of the answer bounce.
	maxEmailBody = 30 << 20
)

// Secrets returns the current webhook secrets from the settings; an empty one
// turns its endpoint off (404).
type Secrets struct {
	SMSPlanetSignatureKey func() string
	SMSPlanetInboundToken func() string
	SendGridEventsKey     func() string
	SendGridInboundToken  func() string
}

// Intake serves the public /providers/* webhooks.
type Intake struct {
	store   *PGStore
	secrets Secrets
	kick    func()
	logger  *slog.Logger
}

// NewIntake returns the webhook handlers; kick wakes the processor.
func NewIntake(store *PGStore, secrets Secrets, kick func(), logger *slog.Logger) *Intake {
	if logger == nil {
		logger = slog.Default()
	}
	return &Intake{store: store, secrets: secrets, kick: kick, logger: logger}
}

// Register adds the webhook routes. They sit outside the session middleware;
// each checks its own signature or token.
func (h *Intake) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /providers/sms/smsplanet/status", h.smsplanetStatus)
	mux.HandleFunc("GET /providers/sms/smsplanet/inbound/{token}", h.smsplanetInbound)
	mux.HandleFunc("POST /providers/sms/smsplanet/inbound/{token}", h.smsplanetInbound)
	mux.HandleFunc("POST /providers/email/sendgrid/events", h.sendgridEvents)
	mux.HandleFunc("POST /providers/email/events", h.sendgridEvents) // 1.x URL, still configured in SendGrid
	mux.HandleFunc("POST /providers/email/sendgrid/inbound/{token}", h.sendgridInbound)
}

func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "cannot read body", http.StatusBadRequest)
		}
		return nil, false
	}
	return body, true
}

func sum(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func tokenOK(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (h *Intake) save(w http.ResponseWriter, r *http.Request, provider, kind, dedup, ctype string, payload []byte) {
	id, inserted, err := h.store.Insert(r.Context(), provider, kind, dedup, ctype, payload)
	if err != nil {
		h.logger.Error("webhook not stored", "provider", provider, "kind", kind, "err", err)
		// 5xx makes the provider deliver it again.
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if inserted {
		h.logger.Info("webhook stored", "provider", provider, "kind", kind, "event_id", id, "bytes", len(payload))
		h.kick()
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "OK")
}

func (h *Intake) smsplanetStatus(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(h.secrets.SMSPlanetSignatureKey())
	if key == "" {
		http.NotFound(w, r)
		return
	}
	body, ok := readBody(w, r, maxStatusBody)
	if !ok {
		return
	}
	if !smsplanet.VerifySignature(body, r.Header.Get(smsplanet.SignatureHeader), key) {
		h.logger.Warn("smsplanet notification with a bad signature rejected")
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	// A repeated notification is byte-identical.
	h.save(w, r, "smsplanet", KindStatus, sum(body), r.Header.Get("Content-Type"), body)
}

func (h *Intake) smsplanetInbound(w http.ResponseWriter, r *http.Request) {
	if !tokenOK(r.PathValue("token"), strings.TrimSpace(h.secrets.SMSPlanetInboundToken())) {
		http.NotFound(w, r)
		return
	}
	body, ok := readBody(w, r, maxSMSBody)
	if !ok {
		return
	}
	env, err := json.Marshal(smsEnvelope{Method: r.Method, Query: r.URL.RawQuery, Body: base64.StdEncoding.EncodeToString(body)})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// A forward with the gateway's message ID or a date repeats byte for byte,
	// so its content identifies it. Without either, the same parent answering
	// "TAK" again a week later would look like a repeat and be dropped: then
	// the minute it arrived is part of the key (a repeat within that minute is
	// still caught; one later shows twice rather than getting lost).
	m, perr := smsplanet.ParseInbound(r.Header.Get("Content-Type"), body, r.URL.Query())
	var dedup string
	switch {
	case perr == nil && (m.ProviderID != "" || !m.ReceivedAt.IsZero()):
		dedup = m.DedupKey()
	case perr == nil:
		dedup = m.DedupKey() + "@" + time.Now().UTC().Format("2006-01-02T15:04")
	default:
		dedup = sum([]byte(r.URL.RawQuery), body, []byte(time.Now().UTC().Format("2006-01-02T15:04")))
	}
	h.save(w, r, "smsplanet", KindInboundSMS, dedup, r.Header.Get("Content-Type"), env)
}

func (h *Intake) sendgridEvents(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(h.secrets.SendGridEventsKey())
	if key == "" {
		http.NotFound(w, r)
		return
	}
	body, ok := readBody(w, r, maxStatusBody)
	if !ok {
		return
	}
	if err := email.VerifySendGridWebhookSignature(key, body,
		r.Header.Get("X-Twilio-Email-Event-Webhook-Signature"),
		r.Header.Get("X-Twilio-Email-Event-Webhook-Timestamp")); err != nil {
		h.logger.Warn("sendgrid events with a bad signature rejected")
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	h.save(w, r, "sendgrid", KindStatus, sum(body), r.Header.Get("Content-Type"), body)
}

func (h *Intake) sendgridInbound(w http.ResponseWriter, r *http.Request) {
	if !tokenOK(r.PathValue("token"), strings.TrimSpace(h.secrets.SendGridInboundToken())) {
		http.NotFound(w, r)
		return
	}
	body, ok := readBody(w, r, maxEmailBody)
	if !ok {
		return
	}
	ctype := r.Header.Get("Content-Type")
	dedup := sum(body)
	if in, err := ParseSendGridInbound(ctype, body); err == nil && in.Email.MessageID != "" {
		dedup = "msgid:" + in.Email.MessageID
	}
	h.save(w, r, "sendgrid", KindInboundEmail, dedup, ctype, body)
}

// Admin serves the administrator's view of stored events.
type Admin struct {
	store  *PGStore
	kick   func()
	logger *slog.Logger
	audit  func(ctx context.Context, action, entityID string)
	// DryRun enables the answer simulator (nothing real is sent then).
	DryRun func() bool
	// Addresses finds, for a simulated answer in a conversation, the
	// recipient's address or number and where they would answer to.
	Addresses func(ctx context.Context, conversationID, channel string) (from, to string, err error)
}

// NewAdmin returns the admin handlers; audit records a reprocess.
func NewAdmin(store *PGStore, kick func(), audit func(ctx context.Context, action, entityID string), logger *slog.Logger) *Admin {
	if logger == nil {
		logger = slog.Default()
	}
	if audit == nil {
		audit = func(context.Context, string, string) {}
	}
	return &Admin{store: store, kick: kick, audit: audit, logger: logger}
}

// Register adds the admin routes; the caller guards them with the admin check.
func (a *Admin) Register(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/inbound-events", guard(a.list))
	mux.HandleFunc("POST /api/admin/inbound-events/{id}/reprocess", guard(a.reprocess))
	mux.HandleFunc("POST /api/admin/simulate/inbound", guard(a.simulate))
}

type simulateJSON struct {
	// ConversationID answers as the conversation's recipient: from and to are
	// filled in from it.
	ConversationID string `json:"conversationId"`
	Channel        string `json:"channel"`
	From           string `json:"from"`
	To             string `json:"to"`
	Subject        string `json:"subject"`
	Text           string `json:"text"`
}

// simulate stores a made-up answer as if a provider had sent it, so the whole
// path (processor, correlation, notifications) can be tried without a gateway.
// Only under DRY_RUN: a simulated answer could otherwise trigger real e-mails.
func (a *Admin) simulate(w http.ResponseWriter, r *http.Request) {
	if a.DryRun == nil || !a.DryRun() {
		http.NotFound(w, r)
		return
	}
	var req simulateJSON
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_request", Message: "expected JSON"})
		return
	}
	if req.ConversationID != "" && a.Addresses != nil {
		from, to, err := a.Addresses(r.Context(), req.ConversationID, req.Channel)
		if err != nil {
			httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found",
				Message: "conversation not found or the recipient has no contact on this channel"})
			return
		}
		req.From, req.To = from, to
	}
	req.From, req.To, req.Text = strings.TrimSpace(req.From), strings.TrimSpace(req.To), strings.TrimSpace(req.Text)
	if strings.ContainsAny(req.From+req.To+req.Subject, "\r\n") {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_input", Message: "addresses and subject are single lines"})
		return
	}
	if req.From == "" || req.Text == "" {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_input", Message: "from and text are required",
			Fields: []httpx.FieldError{{Field: "from", Message: "required"}, {Field: "text", Message: "required"}}})
		return
	}
	nonce := strconv.FormatInt(time.Now().UnixNano(), 36)
	var (
		kind, ctype string
		payload     []byte
	)
	switch req.Channel {
	case "sms":
		form := url.Values{"from": {req.From}, "to": {req.To}, "text": {req.Text}}
		env, err := json.Marshal(smsEnvelope{Method: http.MethodPost,
			Body: base64.StdEncoding.EncodeToString([]byte(form.Encode()))})
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
			return
		}
		kind, ctype, payload = KindInboundSMS, "application/x-www-form-urlencoded", env
	case "email":
		subject := req.Subject
		if subject == "" {
			subject = "Re: wiadomość"
		}
		raw := strings.Join([]string{
			"From: " + req.From,
			"To: " + req.To,
			"Subject: " + mime.QEncoding.Encode("utf-8", subject),
			"Message-ID: <sim-" + nonce + "@doyousend.invalid>",
			"MIME-Version: 1.0",
			"Content-Type: text/plain; charset=utf-8",
			"Content-Transfer-Encoding: 8bit",
			"",
			req.Text, "",
		}, "\r\n")
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("email", raw)
		_ = mw.WriteField("SPF", "pass")
		envJSON, _ := json.Marshal(map[string]any{"to": []string{req.To}, "from": req.From})
		_ = mw.WriteField("envelope", string(envJSON))
		if err := mw.Close(); err != nil {
			httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
			return
		}
		kind, ctype, payload = KindInboundEmail, mw.FormDataContentType(), buf.Bytes()
	default:
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_input", Message: "channel is email or sms",
			Fields: []httpx.FieldError{{Field: "channel", Message: "email or sms"}}})
		return
	}
	id, _, err := a.store.Insert(r.Context(), ProviderSimulator, kind, "sim:"+nonce, ctype, payload)
	if err != nil {
		a.logger.Error("store simulated answer", "err", err)
		httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
		return
	}
	a.audit(r.Context(), "inbound_simulated", strconv.FormatInt(id, 10))
	a.kick()
	httpx.JSON(w, http.StatusAccepted, map[string]int64{"eventId": id})
}

// ProviderSimulator marks answers made up in the admin panel (DRY_RUN only).
const ProviderSimulator = "simulator"

func (a *Admin) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	switch state {
	case "", "pending", "retry", "done", "dead":
	default:
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_request", Message: "invalid state"})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := a.store.List(r.Context(), state, limit, offset)
	if err != nil {
		a.logger.Error("list inbound events", "err", err)
		httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
		return
	}
	retry, dead, _ := a.store.Counts(r.Context())
	if items == nil {
		items = []Event{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "retryCount": retry, "deadCount": dead})
}

func (a *Admin) reprocess(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: ErrNotFound.Error()})
		return
	}
	if err := a.store.Reprocess(r.Context(), id); errors.Is(err, ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: "event not found or not dead/retry"})
		return
	} else if err != nil {
		a.logger.Error("reprocess event", "err", err)
		httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
		return
	}
	a.audit(r.Context(), "inbound_reprocessed", strconv.FormatInt(id, 10))
	a.kick()
	w.WriteHeader(http.StatusNoContent)
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

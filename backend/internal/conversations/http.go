package conversations

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/Marc3usz/DoYouSend/backend/internal/platform/httpx"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Caller is the signed-in user of a request.
type Caller struct {
	ID      string
	IsAdmin bool
}

// HandlerOptions wires the handler to the rest of the app.
type HandlerOptions struct {
	// Caller returns the signed-in user; main adapts iam.UserFrom.
	Caller func(ctx context.Context) (Caller, bool)
	// Defaults are read per request, so panel changes apply at once.
	Defaults func() SendDefaults
	// Queued wakes the outbox after a reply was stored.
	Queued func()
	// Audit records an administrator's change (reassignment, opt-out).
	Audit func(ctx context.Context, action, entityType, entityID string, details map[string]any)
	// Composer tells the message composer what replies will do by default.
	Composer func() ComposerSettings
	Logger   *slog.Logger
}

// ComposerSettings is what the composer shows about replies.
type ComposerSettings struct {
	// AllowRepliesDefault preselects "recipients may answer".
	AllowRepliesDefault bool `json:"allowRepliesDefault"`
	// EmailReplies: answers to e-mails reach the app (an inbound domain is set up).
	EmailReplies bool `json:"emailReplies"`
	// SMSReplies: SMS go from a 2WAY number, so answers reach the app.
	SMSReplies bool `json:"smsReplies"`
}

// Handler serves /api/conversations and the opt-out of a recipient.
type Handler struct {
	store *PGStore
	o     HandlerOptions
}

// NewHandler returns the conversation endpoints.
func NewHandler(store *PGStore, o HandlerOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Queued == nil {
		o.Queued = func() {}
	}
	if o.Audit == nil {
		o.Audit = func(context.Context, string, string, string, map[string]any) {}
	}
	if o.Defaults == nil {
		o.Defaults = func() SendDefaults { return SendDefaults{} }
	}
	return &Handler{store: store, o: o}
}

// Register adds the routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/conversations", h.list)
	mux.HandleFunc("GET /api/conversations/unread-count", h.unread)
	mux.HandleFunc("GET /api/conversations/settings", h.composer)
	mux.HandleFunc("GET /api/conversations/{id}", h.get)
	mux.HandleFunc("PATCH /api/conversations/{id}", h.update)
	mux.HandleFunc("POST /api/conversations/{id}/read", h.read)
	mux.HandleFunc("DELETE /api/conversations/{id}/read", h.markUnread)
	mux.HandleFunc("POST /api/conversations/{id}/messages", h.reply)
	mux.HandleFunc("PATCH /api/recipients/{id}/opt-out", h.optOut)
}

func (h *Handler) caller(w http.ResponseWriter, r *http.Request) (Caller, bool) {
	c, ok := h.o.Caller(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, httpx.ErrorBody{Code: "unauthenticated", Message: "sign in first"})
	}
	return c, ok
}

func notFound(w http.ResponseWriter) {
	httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: ErrNotFound.Error()})
}

func (h *Handler) internal(w http.ResponseWriter, what string, err error) {
	h.o.Logger.Error(what, "err", err)
	httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
}

func invalid(w http.ResponseWriter, field, msg string) {
	httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{
		Code: "invalid_input", Message: "invalid request",
		Fields: []httpx.FieldError{{Field: field, Message: msg}},
	})
}

// redact hides what the caller may not see: an unknown sender's address is
// for administrators only (a sender never sees addresses, ADR-0013).
func redact(s *Summary, c Caller) {
	if !c.IsAdmin {
		s.UnknownAddress = ""
	}
}

// visible loads a conversation the caller may open: its owner or an administrator.
// Anyone else gets 404, so IDs cannot be probed.
func (h *Handler) visible(w http.ResponseWriter, r *http.Request, c Caller) (Summary, bool) {
	s, err := h.store.Summary(r.Context(), r.PathValue("id"), c.ID)
	if errors.Is(err, ErrNotFound) || (err == nil && !c.IsAdmin && s.OwnerID != c.ID) {
		notFound(w)
		return Summary{}, false
	}
	if err != nil {
		h.internal(w, "read conversation", err)
		return Summary{}, false
	}
	return s, true
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := Filter{ViewerID: c.ID, ViewerIsAdmin: c.IsAdmin, Owner: q.Get("owner"), State: q.Get("state"),
		UnreadOnly: q.Get("unread") == "true", IncludeQuiet: q.Get("quiet") == "true", Query: q.Get("q")}
	switch f.Owner {
	case "", "me", "unassigned", "all":
	default:
		invalid(w, "owner", "one of me, unassigned, all")
		return
	}
	switch f.State {
	case "", StateOpen, StateClosed, StateArchived:
	default:
		invalid(w, "state", "one of open, closed, archived")
		return
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	items, total, err := h.store.List(r.Context(), f)
	if err != nil {
		h.internal(w, "list conversations", err)
		return
	}
	if items == nil {
		items = []Summary{}
	}
	for i := range items {
		redact(&items[i], c)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (h *Handler) unread(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	n, err := h.store.UnreadCount(r.Context(), c.ID, c.IsAdmin)
	if err != nil {
		h.internal(w, "count unread", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"count": n})
}

func (h *Handler) composer(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.caller(w, r); !ok {
		return
	}
	var cs ComposerSettings
	if h.o.Composer != nil {
		cs = h.o.Composer()
	}
	httpx.JSON(w, http.StatusOK, cs)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	if _, ok := h.visible(w, r, c); !ok {
		return
	}
	t, err := h.store.Thread(r.Context(), r.PathValue("id"), c.ID)
	if errors.Is(err, ErrNotFound) {
		notFound(w)
		return
	}
	if err != nil {
		h.internal(w, "read thread", err)
		return
	}
	redact(&t.Summary, c)
	if t.Messages == nil {
		t.Messages = []Message{}
	}
	httpx.JSON(w, http.StatusOK, t)
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	if _, ok := h.visible(w, r, c); !ok {
		return
	}
	if err := h.store.MarkRead(r.Context(), c.ID, r.PathValue("id")); err != nil {
		h.internal(w, "mark read", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) markUnread(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	if _, ok := h.visible(w, r, c); !ok {
		return
	}
	changed, err := h.store.MarkUnread(r.Context(), c.ID, r.PathValue("id"))
	if err != nil {
		h.internal(w, "mark unread", err)
		return
	}
	if !changed {
		httpx.Error(w, http.StatusConflict, httpx.ErrorBody{Code: "conflict", Message: "nobody has answered in this conversation yet"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateJSON struct {
	State *string `json:"state"`
	// OwnerID moves the thread; "" leaves it unassigned. Administrators only.
	OwnerID *string `json:"ownerId"`
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	before, ok := h.visible(w, r, c)
	if !ok {
		return
	}
	var req updateJSON
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_request", Message: "expected JSON"})
		return
	}
	if req.State != nil {
		switch *req.State {
		case StateOpen, StateClosed, StateArchived:
		default:
			invalid(w, "state", "one of open, closed, archived")
			return
		}
	}
	if req.OwnerID != nil && !c.IsAdmin {
		httpx.Error(w, http.StatusForbidden, httpx.ErrorBody{Code: "forbidden", Message: "only an administrator assigns conversations"})
		return
	}
	if req.OwnerID != nil && *req.OwnerID != "" && !isUUID(*req.OwnerID) {
		invalid(w, "ownerId", "unknown user")
		return
	}
	err := h.store.Update(r.Context(), before.ID, req.State, req.OwnerID)
	switch {
	case errors.Is(err, ErrNotFound):
		notFound(w)
		return
	case errors.Is(err, ErrConflict):
		httpx.Error(w, http.StatusConflict, httpx.ErrorBody{Code: "conflict", Message: err.Error()})
		return
	case errors.Is(err, ErrUnknownUser):
		invalid(w, "ownerId", "unknown user")
		return
	case err != nil:
		h.internal(w, "update conversation", err)
		return
	}
	if req.OwnerID != nil && *req.OwnerID != before.OwnerID {
		h.o.Audit(r.Context(), "conversation_reassigned", "conversation", before.ID,
			map[string]any{"from": before.OwnerID, "to": *req.OwnerID})
	}
	after, err := h.store.Summary(r.Context(), before.ID, c.ID)
	if err != nil {
		h.internal(w, "read conversation", err)
		return
	}
	redact(&after, c)
	httpx.JSON(w, http.StatusOK, after)
}

type replyJSON struct {
	Subject  string   `json:"subject"`
	Body     string   `json:"body"`
	Channels []string `json:"channels"`
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	conv, ok := h.visible(w, r, c)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !isUUID(key) {
		invalid(w, "Idempotency-Key", "a new UUID is required for every reply")
		return
	}
	var req replyJSON
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_request", Message: "expected JSON"})
		return
	}
	var channels []providers.Channel
	for _, ch := range req.Channels {
		switch providers.Channel(ch) {
		case providers.ChannelEmail, providers.ChannelSMS:
			channels = append(channels, providers.Channel(ch))
		default:
			invalid(w, "channels", "email or sms")
			return
		}
	}
	msg, replayed, err := h.store.Reply(r.Context(), ReplyInput{
		ConversationID: conv.ID, AuthorID: c.ID, AuthorIsAdmin: c.IsAdmin, IdempotencyKey: key,
		Subject: req.Subject, Body: req.Body, Channels: channels, Defaults: h.o.Defaults(),
	})
	switch {
	case errors.Is(err, ErrNotFound):
		notFound(w)
		return
	case errors.Is(err, ErrEmptyBody):
		invalid(w, "body", "write a reply")
		return
	case errors.Is(err, ErrNoChannel):
		httpx.Error(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Code: "no_channel", Message: err.Error()})
		return
	case errors.Is(err, ErrOptedOut):
		httpx.Error(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Code: "opted_out", Message: err.Error()})
		return
	case errors.Is(err, ErrTooLong):
		httpx.Error(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Code: "too_long", Message: err.Error()})
		return
	case errors.Is(err, ErrIdempotencyConflict):
		httpx.Error(w, http.StatusConflict, httpx.ErrorBody{Code: "idempotency_conflict", Message: err.Error()})
		return
	case err != nil:
		h.internal(w, "reply", err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	} else {
		h.o.Queued()
	}
	httpx.JSON(w, status, msg)
}

type optOutJSON struct {
	Channel  string `json:"channel"`
	OptedOut bool   `json:"optedOut"`
}

// optOut lets an administrator record or lift an opt-out (e.g. a parent asked
// by phone, or sent STOP by mistake).
func (h *Handler) optOut(w http.ResponseWriter, r *http.Request) {
	c, ok := h.caller(w, r)
	if !ok {
		return
	}
	if !c.IsAdmin {
		httpx.Error(w, http.StatusForbidden, httpx.ErrorBody{Code: "forbidden", Message: "administrators only"})
		return
	}
	var req optOutJSON
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, httpx.ErrorBody{Code: "invalid_request", Message: "expected JSON"})
		return
	}
	ch := providers.Channel(req.Channel)
	if ch != providers.ChannelEmail && ch != providers.ChannelSMS {
		invalid(w, "channel", "email or sms")
		return
	}
	id := r.PathValue("id")
	err := h.store.SetOptOut(r.Context(), id, ch, req.OptedOut, "admin")
	if errors.Is(err, ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: "recipient not found"})
		return
	}
	if err != nil {
		h.internal(w, "opt-out", err)
		return
	}
	h.o.Audit(r.Context(), "recipient_opt_out", "recipient", id, map[string]any{"channel": req.Channel, "optedOut": req.OptedOut})
	w.WriteHeader(http.StatusNoContent)
}

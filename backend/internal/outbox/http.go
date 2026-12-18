package outbox

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/Marc3usz/DoYouSend/backend/internal/platform/httpx"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// PauseHandler lets an administrator see and lift channel pauses: a channel
// stops when its operator refuses the credentials or the sender, so a whole
// queue does not fail on a configuration mistake.
type PauseHandler struct {
	store  Store
	kick   func()
	audit  func(ctx context.Context, channel string)
	logger *slog.Logger
}

// NewPauseHandler returns the handler; kick wakes the workers after a resume.
func NewPauseHandler(store Store, kick func(), audit func(ctx context.Context, channel string), logger *slog.Logger) *PauseHandler {
	if logger == nil {
		logger = slog.Default()
	}
	if audit == nil {
		audit = func(context.Context, string) {}
	}
	return &PauseHandler{store: store, kick: kick, audit: audit, logger: logger}
}

// Register adds the routes; guard restricts them to administrators.
func (h *PauseHandler) Register(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/channel-pauses", guard(h.list))
	mux.HandleFunc("POST /api/admin/channel-pauses/{channel}/resume", guard(h.resume))
}

func (h *PauseHandler) list(w http.ResponseWriter, r *http.Request) {
	ps, err := h.store.Pauses(r.Context())
	if err != nil {
		h.logger.Error("list channel pauses", "err", err)
		httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
		return
	}
	if ps == nil {
		ps = []Pause{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": ps})
}

func (h *PauseHandler) resume(w http.ResponseWriter, r *http.Request) {
	ch := providers.Channel(r.PathValue("channel"))
	if ch != providers.ChannelEmail && ch != providers.ChannelSMS {
		httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: "unknown channel"})
		return
	}
	resumed, err := h.store.Resume(r.Context(), ch)
	if err != nil {
		h.logger.Error("resume channel", "channel", ch, "err", err)
		httpx.Error(w, http.StatusInternalServerError, httpx.ErrorBody{Code: "internal", Message: "internal error"})
		return
	}
	if !resumed {
		httpx.Error(w, http.StatusNotFound, httpx.ErrorBody{Code: "not_found", Message: "channel is not paused"})
		return
	}
	h.audit(r.Context(), string(ch))
	h.kick()
	w.WriteHeader(http.StatusNoContent)
}

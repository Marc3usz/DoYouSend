package outbox

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// ReconcileConfig tunes the reconciler. Zero values take the defaults.
type ReconcileConfig struct {
	// Every is the pause between questions (default 3 min 5 s: SMSPlanet allows
	// one every 3 minutes).
	Every time.Duration
	// After is how long a delivery report may take before we ask (default 15 min).
	After time.Duration
	// MaxAge is when we stop asking and leave the SMS as sent (default 72 h).
	MaxAge time.Duration
	// MaxIDs is how many message IDs go in one question (default 1000).
	MaxIDs int
}

func (c ReconcileConfig) withDefaults() ReconcileConfig {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&c.Every, 3*time.Minute+5*time.Second)
	def(&c.After, 15*time.Minute)
	def(&c.MaxAge, 72*time.Hour)
	if c.MaxIDs <= 0 {
		c.MaxIDs = 1000
	}
	return c
}

// Reconciler asks the SMS gateway about sent messages whose delivery report
// never came: the webhook was down, the gateway skipped the number, or the
// report carried an ID we could not match.
type Reconciler struct {
	store    Store
	reporter func() providers.SMSReporter
	cfg      ReconcileConfig
	logger   *slog.Logger
	// limit is how many IDs to ask about next. It halves when an answer cannot
	// be matched to the IDs and grows back after a good one.
	limit int
}

// NewReconciler returns a reconciler; Run starts it. reporter is read before
// every question and returns nil when there is nobody to ask (DRY_RUN).
func NewReconciler(store Store, reporter func() providers.SMSReporter, cfg ReconcileConfig, logger *slog.Logger) *Reconciler {
	if logger == nil {
		logger = slog.Default()
	}
	cfg = cfg.withDefaults()
	return &Reconciler{store: store, reporter: reporter, cfg: cfg, logger: logger, limit: cfg.MaxIDs}
}

// Run asks at every interval until ctx is cancelled.
func (r *Reconciler) Run(ctx context.Context) {
	t := time.NewTicker(r.cfg.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := r.Once(ctx); err != nil && ctx.Err() == nil {
				r.logger.Warn("outbox: ask about missing sms reports", "err", err)
			}
		}
	}
}

// Once asks one question and returns how many deliveries it settled.
func (r *Reconciler) Once(ctx context.Context) (int, error) {
	gw := r.reporter()
	if gw == nil {
		return 0, nil
	}
	waiting, err := r.store.Unreported(ctx, gw.Name(), r.cfg.After, r.cfg.MaxAge, r.limit)
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	var ids, rows []string
	seen := map[string]bool{}
	for _, u := range waiting {
		rows = append(rows, u.DeliveryID)
		if !seen[u.ProviderMessageID] {
			seen[u.ProviderMessageID] = true
			ids = append(ids, u.ProviderMessageID)
		}
	}
	reports, err := gw.SMSReports(ctx, ids)
	if err != nil {
		if !errors.Is(err, providers.ErrAmbiguousReports) && providers.Classify(err).Class != providers.ClassPermanent {
			return 0, err // the gateway or the account: ask the same again later
		}
		if len(ids) > 1 {
			// One bad ID can spoil the whole answer; ask about fewer.
			r.limit = max(len(ids)/2, 1)
			return 0, err
		}
		// This one message cannot be asked about: let the others have their turn.
		return 0, errors.Join(err, r.store.MarkChecked(ctx, rows))
	}
	r.limit = min(r.limit*2, r.cfg.MaxIDs)

	type key struct{ id, to string }
	found := make(map[key]providers.SMSReport, len(reports))
	known := map[string]bool{}
	for _, rep := range reports {
		found[key{rep.ProviderMessageID, rep.To}] = rep
		known[rep.ProviderMessageID] = true
	}
	settled, skipped := 0, 0
	for _, u := range waiting {
		rep, ok := found[key{u.ProviderMessageID, u.To}]
		if !ok {
			if !known[u.ProviderMessageID] {
				continue // nothing about the message yet (still buffered)
			}
			// The gateway lists the message's other numbers but not this one: it
			// skipped it without a word (invalid, repeated or blacklisted).
			rep = providers.SMSReport{Status: providers.StatusFailed, ErrorCode: gw.Name() + "_skipped", Detail: "number skipped by the gateway"}
			skipped++
		}
		if rep.Status == "" {
			continue
		}
		if _, err := r.store.ApplyStatus(ctx, providers.StatusEvent{
			Provider: gw.Name(), Channel: providers.ChannelSMS, ProviderMessageID: u.ProviderMessageID, To: u.To,
			Status: rep.Status, ErrorCode: rep.ErrorCode, Detail: rep.Detail, At: rep.At,
		}); err != nil {
			return settled, err
		}
		settled++
	}
	if settled > 0 {
		r.logger.Info("outbox: sms reports collected", "asked", len(waiting), "settled", settled, "skipped_by_gateway", skipped)
	}
	return settled, r.store.MarkChecked(ctx, rows)
}

package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// saveTimeout bounds recording the outcome after dispatch.
const saveTimeout = 10 * time.Second

var (
	// ErrEmptySubject means the e-mail subject is empty.
	ErrEmptySubject = errors.New("e-mail subject is empty")
	// ErrInvalidUser means the sender user ID is not valid.
	ErrInvalidUser = errors.New("sender user ID is not valid")
	// ErrUnknownPlaceholders means the body uses a placeholder no recipient can fill.
	ErrUnknownPlaceholders = errors.New("body uses unknown placeholders")
	// ErrSelectionChanged means a selected group or person no longer exists.
	ErrSelectionChanged = errors.New("selection refers to groups or recipients that no longer exist")
	// ErrNoRecipients means the selection resolved to nobody.
	ErrNoRecipients = errors.New("selection has no recipients")
	// ErrInvalidKey means the idempotency key is not a UUID.
	ErrInvalidKey = errors.New("idempotency key is not a valid UUID")
	// ErrIdempotencyConflict means the idempotency key was already used for a
	// different message or selection.
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
	// ErrShuttingDown means the server is stopping and takes no new batches.
	ErrShuttingDown = errors.New("server is shutting down")
)

// SelectionChangedError lists what disappeared since the sender made the selection.
// The batch is refused rather than sent to a smaller list without the sender knowing.
// It matches ErrSelectionChanged with errors.Is.
type SelectionChangedError struct {
	UnknownGroupIDs     []string
	UnknownRecipientIDs []string
}

func (e *SelectionChangedError) Error() string {
	return fmt.Sprintf("%v: %d groups, %d recipients", ErrSelectionChanged,
		len(e.UnknownGroupIDs), len(e.UnknownRecipientIDs))
}

// Is makes errors.Is(err, ErrSelectionChanged) match a SelectionChangedError.
func (e *SelectionChangedError) Is(target error) bool { return target == ErrSelectionChanged }

// Resolver expands a selection into the final recipient list. *groups.Resolver satisfies it.
type Resolver interface {
	Resolve(ctx context.Context, sel groups.Selection) (groups.Resolution, error)
}

// GroupLookup returns one group by ID. *groups.Service satisfies it.
type GroupLookup interface {
	Get(ctx context.Context, id string) (groups.Group, error)
}

// PlanDispatcher sends a plan. *Dispatcher satisfies it.
type PlanDispatcher interface {
	Dispatch(ctx context.Context, plan Plan) (Plan, error)
}

// ObservablePlanDispatcher sends a plan while notifying an observer of delivery progress.
// *Dispatcher satisfies it.
type ObservablePlanDispatcher interface {
	DispatchWithObserver(ctx context.Context, plan Plan, obs Observer) (Plan, error)
}

// Draft is the message the sender confirms in the composer.
type Draft struct {
	Subject  string
	Body     string
	Channels []providers.Channel
	// RespectPreferences sends everyone with a contact preference on that
	// channel; Channels are the backup route for the others.
	RespectPreferences bool
	Selection          groups.Selection
	// CreatedBy is the ID of the signed-in user confirming the send.
	CreatedBy     string
	CreatedByName string
	// IdempotencyKey, when set, makes a repeated confirmation return the batch it
	// created the first time instead of sending again.
	IdempotencyKey string
	// SenderID picks the e-mail sender among the options of the signed-in user
	// (ADR-0021); empty means their default option.
	SenderID string
}

// EmailSender is the e-mail From and Reply-To of a batch.
type EmailSender struct {
	From, ReplyTo providers.Address
}

// SenderResolver turns the sender a user picked into the address the batch is
// sent from, refusing one the user may not use with an error matching
// ErrSenderNotAllowed (ADR-0021). main adapts the senders package to it.
type SenderResolver interface {
	ResolveSender(ctx context.Context, userID, senderID string) (EmailSender, error)
	// CheckSender fails with an error matching ErrSenderNotAllowed when the
	// batch author may no longer send from the address the batch recorded.
	CheckSender(ctx context.Context, authorID string, from providers.Address) error
}

// ErrSenderNotAllowed means the user may not send from the chosen address.
var ErrSenderNotAllowed = errors.New("sender address not allowed for this user")

// BatchAuditor records who confirmed a batch in the audit log (description.md:
// the system records who prepared and launched each send). main adapts the
// iam audit log to it, so delivery does not depend on iam.
type BatchAuditor interface {
	BatchConfirmed(ctx context.Context, b Batch)
	BatchRetried(ctx context.Context, b Batch)
}

// Service turns a confirmed draft into a sent, recorded batch.
type Service struct {
	resolver          Resolver
	groups            GroupLookup
	dispatcher        PlanDispatcher
	store             Store
	pricePerPartMilli atomic.Int64 // changed from the settings panel (ADR-0018)
	smsMaxParts       atomic.Int64 // 0: no limit
	logger            *slog.Logger
	auditor           BatchAuditor
	senders           SenderResolver
	// running tracks Start calls and the dispatches they leave in the background, for
	// Wait. closing, guarded by mu, stops new ones once Wait has begun.
	mu      sync.Mutex
	closing bool
	running sync.WaitGroup
	// dispatching counts dispatches in progress in this process (ADR-0018: the
	// settings panel refuses to switch to real sending while it is above zero).
	dispatching atomic.Int64
}

// NewService returns a Service pricing every SMS part at pricePerPartMilli thousandths
// of a złoty.
func NewService(resolver Resolver, lookup GroupLookup, dispatcher PlanDispatcher, store Store,
	pricePerPartMilli int64, logger *slog.Logger,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		resolver: resolver, groups: lookup, dispatcher: dispatcher, store: store, logger: logger,
	}
	s.pricePerPartMilli.Store(pricePerPartMilli)
	return s
}

// SetSMSPrice changes the price of one SMS part for batches recorded from now
// on; recorded batches keep the cost they were saved with.
func (s *Service) SetSMSPrice(pricePerPartMilli int64) { s.pricePerPartMilli.Store(pricePerPartMilli) }

// SetSMSMaxParts sets the operator's limit of parts per SMS for new batches
// (0: none); a longer SMS fails at planning instead of at the gateway.
func (s *Service) SetSMSMaxParts(n int) { s.smsMaxParts.Store(int64(n)) }

// SetAuditor makes every newly recorded batch reach a. A repeated idempotency key
// records nothing: the confirmation was logged the first time.
func (s *Service) SetAuditor(a BatchAuditor) {
	s.auditor = a
}

// SetSenderResolver makes every new batch go out from the sender its author picked
// (ADR-0021). Without one, batches use the provider's configured sender.
func (s *Service) SetSenderResolver(r SenderResolver) {
	s.senders = r
}

// Send checks the draft, resolves its recipients, records the batch and dispatches it.
// Before anything is recorded it refuses a draft that would fail as a whole: no
// subject, an empty body, an unknown placeholder, a selection that changed, or nobody
// to send to. After that, problems are per recipient and end up in the batch.
//
// Once recorded, the batch is sent to the end even if ctx is cancelled (the sender
// closing the tab must not leave half the school unmessaged, CLAUDE.md rule 5);
// ctx still carries its values. The returned batch holds the outcome. An error together
// with a batch that has an ID means the batch was recorded but its outcome was not saved.
// A repeated idempotency key returns the batch recorded the first time and sends nothing.
func (s *Service) Send(ctx context.Context, d Draft) (Batch, error) {
	batch, replayed, err := s.record(ctx, d)
	if err != nil || replayed {
		return batch, err
	}
	return s.dispatch(context.WithoutCancel(ctx), batch)
}

// Start does what Send does but returns as soon as the batch is recorded, with its
// deliveries still pending; the dispatch goes on in the background (POST /batches
// answers 202). replayed reports a repeated idempotency key: the batch is the one
// recorded the first time and nothing is sent again. Wait blocks until every
// background dispatch has finished.
func (s *Service) Start(ctx context.Context, d Draft) (Batch, bool, error) {
	if !s.enter() {
		return Batch{}, false, fmt.Errorf("send batch: %w", ErrShuttingDown)
	}
	batch, replayed, err := s.record(ctx, d)
	if err != nil || replayed {
		s.running.Done()
		return batch, replayed, err
	}
	go func(b Batch) {
		defer s.running.Done()
		if _, err := s.dispatch(context.WithoutCancel(ctx), b); err != nil {
			s.logger.Error("batch dispatch", "batch_id", b.ID, "err", err)
		}
	}(batch)
	return batch, false, nil
}

// Dispatching reports how many batches this process is sending right now, first
// sends and retries alike. A batch left running by a crashed process is not counted.
func (s *Service) Dispatching() int { return int(s.dispatching.Load()) }

// enter registers a Start call, unless Wait has begun.
func (s *Service) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.running.Add(1)
	return true
}

// Wait refuses new Start calls and blocks until every batch already started has been
// dispatched and saved.
func (s *Service) Wait() {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	s.running.Wait()
}

// record checks the draft and saves the batch, or finds the one recorded under the
// same idempotency key.
func (s *Service) record(ctx context.Context, d Draft) (Batch, bool, error) {
	d.IdempotencyKey = strings.ToLower(strings.TrimSpace(d.IdempotencyKey))
	if err := checkDraft(d); err != nil {
		return Batch{}, false, fmt.Errorf("send batch: %w", err)
	}
	hash, err := requestHash(d)
	if err != nil {
		return Batch{}, false, fmt.Errorf("send batch: %w", err)
	}
	if d.IdempotencyKey != "" {
		if b, err := s.replay(ctx, d, hash); !errors.Is(err, ErrBatchNotFound) {
			return b, err == nil, err
		}
	}

	res, err := s.resolver.Resolve(ctx, d.Selection)
	if err != nil {
		return Batch{}, false, fmt.Errorf("send batch: %w", err)
	}
	if len(res.UnknownGroupIDs) > 0 || len(res.UnknownRecipientIDs) > 0 {
		return Batch{}, false, fmt.Errorf("send batch: %w", &SelectionChangedError{
			UnknownGroupIDs: res.UnknownGroupIDs, UnknownRecipientIDs: res.UnknownRecipientIDs,
		})
	}
	if len(res.Recipients) == 0 {
		return Batch{}, false, fmt.Errorf("send batch: %w", ErrNoRecipients)
	}
	refs, err := s.groupRefs(ctx, d.Selection.Normalize().GroupIDs)
	if err != nil {
		return Batch{}, false, fmt.Errorf("send batch: %w", err)
	}

	targets := normalizeChannels(d.Channels)
	var sender EmailSender
	plan := NewPreferencePlan(d.Subject, d.Body, res.Recipients, d.RespectPreferences, targets...)
	// Following preferences, whether anyone gets an e-mail depends on who prefers
	// what, so the sender is needed only when the plan holds an e-mail.
	needsSender := slices.Contains(targets, providers.ChannelEmail)
	if d.RespectPreferences {
		needsSender = plan.hasChannel(providers.ChannelEmail)
	}
	if s.senders != nil && needsSender {
		sender, err = s.senders.ResolveSender(ctx, d.CreatedBy, d.SenderID)
		if err != nil {
			return Batch{}, false, fmt.Errorf("send batch: %w", err)
		}
	}
	plan.From, plan.ReplyTo = sender.From, sender.ReplyTo
	plan.limitSMSParts(int(s.smsMaxParts.Load()))
	parts := plan.smsParts()
	batch, err := s.store.CreateBatch(ctx, Batch{
		Subject:              d.Subject,
		Body:                 d.Body,
		CreatedBy:            d.CreatedBy,
		CreatedByName:        d.CreatedByName,
		IdempotencyKey:       d.IdempotencyKey,
		RequestHash:          hash,
		Groups:               refs,
		RecipientIDs:         d.Selection.Normalize().RecipientIDs,
		ExcludedRecipientIDs: d.Selection.Normalize().ExcludedRecipientIDs,
		Status:               BatchRunning,
		Channels:             targets,
		RespectPreferences:   d.RespectPreferences,
		SMSParts:             parts,
		CostMilli:            int64(parts) * s.pricePerPartMilli.Load(),
		Plan:                 plan,
	})
	if errors.Is(err, ErrDuplicateKey) {
		// A concurrent request with the same key won the race.
		b, err := s.replay(ctx, d, hash)
		return b, err == nil, err
	}
	if err != nil {
		return Batch{}, false, fmt.Errorf("send batch: record: %w", err)
	}
	if s.auditor != nil {
		s.auditor.BatchConfirmed(ctx, batch)
	}
	return batch, false, nil
}

// replay returns the batch recorded under the draft's idempotency key, provided it
// came from the same request; ErrBatchNotFound when the key is new.
func (s *Service) replay(ctx context.Context, d Draft, hash string) (Batch, error) {
	b, err := s.store.BatchByKey(ctx, d.CreatedBy, d.IdempotencyKey)
	if err != nil {
		return Batch{}, fmt.Errorf("send batch: find key: %w", err)
	}
	if b.RequestHash != hash {
		return Batch{}, fmt.Errorf("send batch %s: %w", b.ID, ErrIdempotencyConflict)
	}
	return b, nil
}

// requestHash fingerprints what a sender confirmed, to tell a repeated request from a
// key reused for another message. Selection order and repeats do not matter.
func requestHash(d Draft) (string, error) {
	sel := d.Selection.Normalize()
	channels := make([]string, len(d.Channels))
	for i, c := range d.Channels {
		channels[i] = string(c)
	}
	slices.Sort(channels)
	fields := []any{d.Subject, d.Body,
		channels,
		slices.Sorted(slices.Values(sel.GroupIDs)),
		slices.Sorted(slices.Values(sel.RecipientIDs)),
		slices.Sorted(slices.Values(sel.ExcludedRecipientIDs))}
	// Appended only when set, so batches confirmed before senders existed keep
	// their fingerprint.
	if d.SenderID != "" {
		fields = append(fields, d.SenderID)
	}
	if d.RespectPreferences {
		fields = append(fields, "respect-preferences")
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("hash request: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// dispatch sends a recorded batch and saves the outcome. ctx must not be cancelled
// by the caller going away.
func (s *Service) dispatch(ctx context.Context, batch Batch) (Batch, error) {
	s.dispatching.Add(1)
	defer s.dispatching.Add(-1)
	// Each delivery is saved as soon as it is sent (ADR-0011): a delivery report that
	// arrives mid-batch finds its provider_message_id, and a restart keeps the progress.
	obs := ObserverFunc(func(obsCtx context.Context, recipientID string, del Delivery) error {
		return s.store.SaveDelivery(context.WithoutCancel(obsCtx), batch.ID, recipientID, del)
	})
	var (
		sent        Plan
		dispatchErr error
	)
	if observable, ok := s.dispatcher.(ObservablePlanDispatcher); ok {
		sent, dispatchErr = observable.DispatchWithObserver(ctx, batch.Plan, obs)
	} else {
		sent, dispatchErr = s.dispatcher.Dispatch(ctx, batch.Plan)
	}
	batch.Plan = sent
	batch.Status = sent.Status()
	batch.Counts = sent.Counts()

	saveCtx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	if err := s.store.SaveOutcome(saveCtx, batch.ID, sent); err != nil {
		s.logger.Error("batch outcome not saved", "batch_id", batch.ID, "err", err)
		return batch, fmt.Errorf("send batch %s: save outcome: %w", batch.ID, errors.Join(err, dispatchErr))
	}
	if dispatchErr != nil {
		return batch, fmt.Errorf("send batch %s: %w", batch.ID, dispatchErr)
	}
	s.logger.Info("batch sent", "batch_id", batch.ID, "status", batch.Status,
		"recipients", len(sent.Recipients))
	return batch, nil
}

// RetryBatch sends the failed deliveries of batchID again (Plan.RetryPlan). Sent and
// delivered deliveries are never sent again, so nobody gets a duplicate and nothing is
// paid twice (CLAUDE.md rule 5); uncertain ones only with includeUncertain. It fails
// while the batch is running or when there is nothing to send again.
func (s *Service) RetryBatch(ctx context.Context, batchID string, includeUncertain bool) (Batch, error) {
	if err := s.checkRetrySender(ctx, batchID, includeUncertain); err != nil {
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	batch, err := s.store.ResetFailedDeliveries(ctx, batchID, includeUncertain)
	if err != nil {
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	if s.auditor != nil {
		s.auditor.BatchRetried(ctx, batch)
	}
	return s.dispatch(context.WithoutCancel(ctx), batch)
}

// StartRetry does what RetryBatch does but returns as soon as the deliveries are reset
// (POST /batches/{id}/retry answers 202); the dispatch goes on in the background.
func (s *Service) StartRetry(ctx context.Context, batchID string, includeUncertain bool) (Batch, error) {
	if err := s.checkRetrySender(ctx, batchID, includeUncertain); err != nil {
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	if !s.enter() {
		return Batch{}, fmt.Errorf("retry batch: %w", ErrShuttingDown)
	}
	batch, err := s.store.ResetFailedDeliveries(ctx, batchID, includeUncertain)
	if err != nil {
		s.running.Done()
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	if fresh, err := s.store.Batch(ctx, batchID); err == nil {
		batch = fresh
	}
	if s.auditor != nil {
		s.auditor.BatchRetried(ctx, batch)
	}
	go func(b Batch) {
		defer s.running.Done()
		if _, err := s.dispatch(context.WithoutCancel(ctx), b); err != nil {
			s.logger.Error("batch retry dispatch", "batch_id", b.ID, "err", err)
		}
	}(batch)
	return batch, nil
}

// checkRetrySender refuses a retry that would send e-mail from an address the
// batch author may no longer use (ADR-0021). Batches without a recorded sender
// and retries that send no e-mail pass.
func (s *Service) checkRetrySender(ctx context.Context, batchID string, includeUncertain bool) error {
	if s.senders == nil {
		return nil
	}
	b, err := s.store.Batch(ctx, batchID)
	if err != nil {
		return err
	}
	if b.Plan.From.IsZero() {
		return nil
	}
	sendsEmail := false
	for _, r := range b.Plan.Recipients {
		for _, d := range r.Deliveries {
			if d.Channel == providers.ChannelEmail && d.Status == StatusFailed && retries(d.Error, includeUncertain) {
				sendsEmail = true
			}
		}
	}
	if !sendsEmail {
		return nil
	}
	return s.senders.CheckSender(ctx, b.CreatedBy, b.Plan.From)
}

// Recover finishes the batches a stopped process left running. It must run once at
// startup, before this process starts sending anything, and assumes a single API
// instance. Deliveries cut off mid-send become failed with an uncertain reason (the
// gateway may have them, so they are not sent again without a person deciding);
// deliveries never tried are sent now, in the background. It returns how many
// batches it resumed.
func (s *Service) Recover(ctx context.Context) (int, error) {
	ids, err := s.store.RunningBatchIDs(ctx)
	if err != nil {
		return 0, fmt.Errorf("recover batches: %w", err)
	}
	resumed := 0
	for _, id := range ids {
		if err := s.store.InterruptSending(ctx, id); err != nil {
			return resumed, fmt.Errorf("recover batch %s: %w", id, err)
		}
		batch, err := s.store.Batch(ctx, id)
		if err != nil {
			return resumed, fmt.Errorf("recover batch %s: %w", id, err)
		}
		if !s.enter() {
			return resumed, fmt.Errorf("recover batch %s: %w", id, ErrShuttingDown)
		}
		resumed++
		s.logger.Warn("resuming a batch left running by a stopped process", "batch_id", id)
		go func(b Batch) {
			defer s.running.Done()
			// dispatch sends only pending deliveries and then saves the batch status,
			// which also finishes a batch that has nothing left to send.
			if _, err := s.dispatch(context.WithoutCancel(ctx), b); err != nil {
				s.logger.Error("recovered batch dispatch", "batch_id", b.ID, "err", err)
			}
		}(batch)
	}
	return resumed, nil
}

// normalizeChannels returns the channels in a fixed order (e-mail, SMS) without
// repeats; none means both.
func normalizeChannels(in []providers.Channel) []providers.Channel {
	var out []providers.Channel
	for _, c := range []providers.Channel{providers.ChannelEmail, providers.ChannelSMS} {
		if len(in) == 0 || slices.Contains(in, c) {
			out = append(out, c)
		}
	}
	return out
}

func checkDraft(d Draft) error {
	requiresSubject := len(d.Channels) == 0 || d.RespectPreferences ||
		slices.Contains(d.Channels, providers.ChannelEmail)
	switch {
	case requiresSubject && strings.TrimSpace(d.Subject) == "":
		return ErrEmptySubject
	case strings.TrimSpace(d.Body) == "":
		return messaging.ErrEmptyBody
	case !groups.IsValidID(d.CreatedBy):
		return ErrInvalidUser
	case d.IdempotencyKey != "" && !groups.IsValidID(d.IdempotencyKey):
		return ErrInvalidKey
	}
	if unknown := messaging.UnknownPlaceholders(d.Body); len(unknown) > 0 {
		return fmt.Errorf("%w: %s", ErrUnknownPlaceholders, strings.Join(unknown, ", "))
	}
	return nil
}

// groupRefs snapshots the names of the selected groups, in selection order.
func (s *Service) groupRefs(ctx context.Context, ids []string) ([]GroupRef, error) {
	refs := make([]GroupRef, 0, len(ids))
	for _, id := range ids {
		g, err := s.groups.Get(ctx, id)
		if errors.Is(err, groups.ErrNotFound) {
			// Deleted after Resolve: same answer as if Resolve had missed it.
			return nil, &SelectionChangedError{UnknownGroupIDs: []string{id}}
		}
		if err != nil {
			return nil, fmt.Errorf("name group %s: %w", id, err)
		}
		refs = append(refs, GroupRef{ID: id, Name: g.Name})
	}
	return refs, nil
}

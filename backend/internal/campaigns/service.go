package campaigns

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

// Notifier wakes the outbox after a campaign or a retry was queued.
type Notifier interface{ Kick() }

// PolicyResolver returns the reply policy for a new campaign of userID sent
// from the given e-mail sender (zero when the campaign has no e-mail). main
// combines the user's, the sender address's and the global settings.
type PolicyResolver interface {
	ReplyPolicy(ctx context.Context, userID string, sender EmailSender) (ReplyPolicy, error)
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
	// AllowReplies and ReplyRouting override the resolved reply policy for this
	// campaign; nil and "" keep it.
	AllowReplies *bool
	ReplyRouting ReplyRouting
}

// EmailSender is the e-mail From and Reply-To of a campaign.
type EmailSender struct {
	From, ReplyTo providers.Address
	// Kind is shared, own or delegated; AddressID the delegated mailbox.
	Kind      string
	AddressID string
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

// Service turns a confirmed draft into a queued campaign.
type Service struct {
	resolver          Resolver
	groups            GroupLookup
	store             Store
	notify            Notifier
	policy            PolicyResolver
	pricePerPartMilli atomic.Int64 // changed from the settings panel (ADR-0018)
	smsMaxParts       atomic.Int64 // 0: no limit
	logger            *slog.Logger
	auditor           BatchAuditor
	senders           SenderResolver
}

// Options are the optional collaborators of a Service.
type Options struct {
	Auditor BatchAuditor
	Senders SenderResolver
	Policy  PolicyResolver
	Notify  Notifier
	Logger  *slog.Logger
}

// NewService returns a Service pricing every SMS part at pricePerPartMilli
// thousandths of a złoty.
func NewService(resolver Resolver, lookup GroupLookup, store Store, pricePerPartMilli int64, o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	s := &Service{
		resolver: resolver, groups: lookup, store: store, logger: o.Logger,
		auditor: o.Auditor, senders: o.Senders, policy: o.Policy, notify: o.Notify,
	}
	s.pricePerPartMilli.Store(pricePerPartMilli)
	return s
}

// SetSMSPrice changes the price of one SMS part for campaigns recorded from now on.
func (s *Service) SetSMSPrice(pricePerPartMilli int64) { s.pricePerPartMilli.Store(pricePerPartMilli) }

// SetSMSMaxParts sets the limit of parts per SMS for new campaigns (0: none); a
// longer SMS fails at planning instead of at the gateway.
func (s *Service) SetSMSMaxParts(n int) { s.smsMaxParts.Store(int64(n)) }

// Start checks the draft, resolves its recipients and records the campaign with
// its deliveries queued; the outbox sends them (POST /batches answers 202).
// It refuses a draft that would fail as a whole: no subject, an empty body, an
// unknown placeholder, a selection that changed, or nobody to send to. After
// that, problems are per recipient and end up in the history. replayed reports
// a repeated idempotency key: the campaign is the one recorded the first time.
func (s *Service) Start(ctx context.Context, d Draft) (Batch, bool, error) {
	b, replayed, err := s.record(ctx, d)
	if err == nil && !replayed && s.notify != nil {
		s.notify.Kick()
	}
	return b, replayed, err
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
	policy := ReplyPolicy{Routing: RouteMailboxOnly, Notify: NotifyNone}
	if s.policy != nil {
		if policy, err = s.policy.ReplyPolicy(ctx, d.CreatedBy, sender); err != nil {
			return Batch{}, false, fmt.Errorf("send batch: reply policy: %w", err)
		}
	}
	if d.AllowReplies != nil {
		policy.AllowReplies = *d.AllowReplies
	}
	if d.ReplyRouting.Valid() {
		policy.Routing = d.ReplyRouting
	}
	policy = policy.withSMSFrom()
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
		SenderKind:           senderKind(sender),
		Policy:               policy,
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
	if d.AllowReplies != nil {
		fields = append(fields, fmt.Sprintf("allow-replies=%t", *d.AllowReplies))
	}
	if d.ReplyRouting != "" {
		fields = append(fields, "routing="+string(d.ReplyRouting))
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("hash request: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// StartRetry queues the deliveries of a campaign that a retry sends again (see
// RetryClassOf): sent and delivered ones never, so nobody gets a duplicate and
// nothing is paid twice (CLAUDE.md rule 5); uncertain ones only with
// includeUncertain. It fails while the campaign is running or when there is
// nothing to send again.
func (s *Service) StartRetry(ctx context.Context, batchID string, includeUncertain bool) (Batch, error) {
	if err := s.checkRetrySender(ctx, batchID, includeUncertain); err != nil {
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	b, err := s.store.RequeueFailed(ctx, batchID, includeUncertain)
	if err != nil {
		return Batch{}, fmt.Errorf("retry batch: %w", err)
	}
	if s.auditor != nil {
		s.auditor.BatchRetried(ctx, b)
	}
	if s.notify != nil {
		s.notify.Kick()
	}
	return b, nil
}

// checkRetrySender refuses a retry that would send e-mail from an address the
// author may no longer use (ADR-0021).
func (s *Service) checkRetrySender(ctx context.Context, batchID string, includeUncertain bool) error {
	b, err := s.store.Batch(ctx, batchID)
	if err != nil {
		return err
	}
	if b.Status == BatchRunning {
		return ErrBatchRunning
	}
	if s.senders == nil || b.Plan.From.IsZero() {
		return nil
	}
	sendsEmail := false
	for _, r := range b.Plan.Recipients {
		for _, d := range r.Deliveries {
			c := RetryClassOf(d)
			if d.Channel == providers.ChannelEmail && (c == RetrySafe || (c == RetryUncertain && includeUncertain)) {
				sendsEmail = true
			}
		}
	}
	if !sendsEmail {
		return nil
	}
	return s.senders.CheckSender(ctx, b.CreatedBy, b.Plan.From)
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

// senderKind names how the e-mail sender was chosen (campaigns.sender_kind).
func senderKind(e EmailSender) string {
	switch e.Kind {
	case "own", "delegated":
		return e.Kind
	default:
		return "shared"
	}
}

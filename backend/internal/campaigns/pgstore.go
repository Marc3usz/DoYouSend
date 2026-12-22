package campaigns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/conversations"
	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// PGStore keeps campaigns in Postgres.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// fallbackMessageDomain is the right-hand side of our Message-IDs when neither
// a reply domain nor a sender address is known.
const fallbackMessageDomain = "doyousend.invalid"

// CreateBatch implements Store.
func (s *PGStore) CreateBatch(ctx context.Context, b Batch) (Batch, error) {
	groupsJSON, err := json.Marshal(nonNilGroups(b.Groups))
	if err != nil {
		return Batch{}, fmt.Errorf("encode groups: %w", err)
	}
	var key *string
	if b.IdempotencyKey != "" {
		key = &b.IdempotencyKey
	}
	var smsFrom *string
	if b.Policy.SMSFrom != "" {
		smsFrom = &b.Policy.SMSFrom
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO campaigns (subject, body, channels, created_by, sender_kind, from_email, from_name, sms_from,
			                       allow_replies, reply_routing, notify_on_reply, selected_groups,
			                       selected_recipient_ids, excluded_recipient_ids, respect_preferences,
			                       recipient_count, sms_part_count, estimated_cost, idempotency_key, request_hash)
			VALUES ($1, $2, $3::channel[], $4, $5, $6, $7, $8, $9, $10::reply_routing, $11::notify_mode, $12,
			        $13::uuid[], $14::uuid[], $15, $16, $17, $18::numeric / 1000, $19, $20)
			RETURNING id::text, created_at, status::text`,
			b.Subject, b.Body, channelNames(b.Channels), b.CreatedBy, b.SenderKind,
			nullable(b.Plan.From.Email), nullable(b.Plan.From.Name), smsFrom,
			b.Policy.AllowReplies, string(b.Policy.Routing), string(b.Policy.Notify), groupsJSON,
			nonNil(b.RecipientIDs), nonNil(b.ExcludedRecipientIDs), b.RespectPreferences,
			len(b.Plan.Recipients), b.SMSParts, b.CostMilli, key, nullable(b.RequestHash),
		).Scan(&b.ID, &b.CreatedAt, (*string)(&b.Status))
		if c, ok := database.UniqueViolation(err); ok && c == "campaigns_idempotency_key" {
			return ErrDuplicateKey
		}
		if err != nil {
			return fmt.Errorf("insert campaign: %w", err)
		}
		return s.storePlan(ctx, tx, &b)
	})
	if err != nil {
		return Batch{}, fmt.Errorf("create campaign: %w", err)
	}
	b.Counts = b.Plan.Counts()
	return b, nil
}

// storePlan stores the conversations, messages and deliveries of a new campaign.
func (s *PGStore) storePlan(ctx context.Context, tx pgx.Tx, b *Batch) error {
	recipients := make([]string, len(b.Plan.Recipients))
	for i, r := range b.Plan.Recipients {
		recipients[i] = r.RecipientID
	}
	convByRecipient, err := conversations.EnsureOpen(ctx, tx, b.CreatedBy, recipients, b.ID)
	if err != nil {
		return err
	}
	n := len(b.Plan.Recipients)
	var (
		convIDs  = make([]string, n)
		bodies   = make([]*string, n)
		emails   = make([]*string, n)
		phones   = make([]*string, n)
		partial  = make([]bool, n)
		position = make([]int32, n)
		hasEmail = false
	)
	for i := range b.Plan.Recipients {
		r := &b.Plan.Recipients[i]
		r.ConversationID = convByRecipient[r.RecipientID]
		convIDs[i] = r.ConversationID
		bodies[i], emails[i], phones[i] = nullable(r.Body), nullable(r.Email), nullable(r.Phone)
		partial[i], position[i] = r.Partial, int32(i)
		for _, d := range r.Deliveries {
			hasEmail = hasEmail || d.Channel == providers.ChannelEmail
		}
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO messages (conversation_id, direction, kind, campaign_id, author_user_id, subject, body,
		                      email_snapshot, phone_snapshot, is_partial, position)
		SELECT c, 'out', 'campaign', $1, $2, $3, body, email, phone, partial, pos
		FROM unnest($4::uuid[], $5::text[], $6::text[], $7::text[], $8::bool[], $9::int[])
		     AS x(c, body, email, phone, partial, pos)
		RETURNING conversation_id::text, id::text`,
		b.ID, b.CreatedBy, b.Subject, convIDs, bodies, emails, phones, partial, position)
	if err != nil {
		return fmt.Errorf("insert messages: %w", err)
	}
	msgByConv := make(map[string]string, n)
	var cid, mid string
	if _, err := pgx.ForEachRow(rows, []any{&cid, &mid}, func() error {
		msgByConv[cid] = mid
		return nil
	}); err != nil {
		return fmt.Errorf("insert messages: %w", err)
	}

	tokens := map[string]string{}
	if hasEmail && b.Policy.TokenReplies() {
		if tokens, err = conversations.ReplyTokens(ctx, tx, convIDs); err != nil {
			return err
		}
	}
	from := formatAddress(b.Plan.From)
	domain := messageDomain(b.Policy.ReplyDomain, b.Plan.From.Email)
	var queue []outbox.NewDelivery
	for _, r := range b.Plan.Recipients {
		msgID := msgByConv[r.ConversationID]
		for _, d := range r.Deliveries {
			nd := outbox.NewDelivery{MessageID: msgID, Channel: d.Channel, To: d.To, Parts: d.Parts, DryRun: b.Policy.DryRun}
			if d.Status == StatusFailed {
				nd.Failed = true
				nd.Failure = providers.Failure{Class: d.ErrorClass, Code: d.ErrorCode, Detail: d.Error}
			}
			switch d.Channel {
			case providers.ChannelEmail:
				nd.Provider, nd.From = b.Policy.EmailProvider, from
				nd.RFCMessageID = "<m-" + msgID + "@" + domain + ">"
				if tok, ok := tokens[r.ConversationID]; ok {
					nd.ReplyTo = ReplyToAddress(b.Plan.From, conversations.ReplyAddress(tok, b.Policy.ReplyDomain))
				} else {
					nd.ReplyTo = formatAddress(b.Plan.ReplyTo)
				}
			case providers.ChannelSMS:
				nd.Provider, nd.From = b.Policy.SMSProvider, b.Policy.SMSFrom
			}
			queue = append(queue, nd)
		}
	}
	if err := outbox.Insert(ctx, tx, queue); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE conversations SET last_message_at = now() WHERE id = ANY($1::uuid[])`, convIDs); err != nil {
		return fmt.Errorf("touch conversations: %w", err)
	}
	// A campaign where nothing is queued (everyone unreachable) is finished now.
	return outbox.RefreshCampaigns(ctx, tx, []string{b.ID})
}

// ReplyToAddress keeps the sender's name next to the reply address, so the
// parent's mail client shows who they answer.
func ReplyToAddress(from providers.Address, addr string) string {
	return (&netmail.Address{Name: from.Name, Address: addr}).String()
}

func formatAddress(a providers.Address) string {
	if a.IsZero() {
		return ""
	}
	return (&netmail.Address{Name: a.Name, Address: a.Email}).String()
}

// messageDomain is the domain of our Message-IDs: the reply domain, else the
// sender's domain.
func messageDomain(replyDomain, fromEmail string) string {
	if replyDomain != "" {
		return replyDomain
	}
	if i := strings.LastIndexByte(fromEmail, '@'); i >= 0 && i < len(fromEmail)-1 {
		return strings.ToLower(fromEmail[i+1:])
	}
	return fallbackMessageDomain
}

const campaignColumns = `c.id::text, c.subject, c.body, c.created_by::text, coalesce(u.full_name, ''),
	coalesce(c.idempotency_key::text, ''), coalesce(c.request_hash, ''), c.selected_groups,
	c.selected_recipient_ids::text[], c.excluded_recipient_ids::text[], c.status::text, c.channels::text[],
	c.respect_preferences, c.sms_part_count, round(c.estimated_cost * 1000)::bigint, c.sender_kind,
	coalesce(c.from_email, ''), coalesce(c.from_name, ''), coalesce(c.sms_from, ''), c.allow_replies,
	c.reply_routing::text, c.notify_on_reply::text, c.created_at, c.finished_at, c.retry_count, c.last_retry_at,
	(SELECT count(*) FROM messages m WHERE m.campaign_id = c.id)::int,
	(SELECT count(*) FROM messages m WHERE m.campaign_id = c.id AND m.is_partial)::int,
	(SELECT count(*) FROM messages m WHERE m.campaign_id = c.id AND (
	     NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id = m.id)
	     OR EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id = m.id AND d.status IN ('failed', 'unknown'))))::int,
	(SELECT count(*) FROM messages i
	  WHERE i.direction = 'in' AND i.created_at >= c.created_at
	    AND i.conversation_id IN (SELECT m.conversation_id FROM messages m WHERE m.campaign_id = c.id))::int`

func scanCampaign(row pgx.CollectableRow) (Batch, error) {
	var (
		b                     Batch
		groupsJSON            []byte
		status, routing, note string
		channels              []string
		fromEmail, fromName   string
		finished, retried     *time.Time
	)
	err := row.Scan(&b.ID, &b.Subject, &b.Body, &b.CreatedBy, &b.CreatedByName, &b.IdempotencyKey, &b.RequestHash,
		&groupsJSON, &b.RecipientIDs, &b.ExcludedRecipientIDs, &status, &channels, &b.RespectPreferences,
		&b.SMSParts, &b.CostMilli, &b.SenderKind, &fromEmail, &fromName, &b.Policy.SMSFrom, &b.Policy.AllowReplies,
		&routing, &note, &b.CreatedAt, &finished, &b.RetryCount, &retried,
		&b.Counts.Recipients, &b.Counts.Partial, &b.Counts.Failed, &b.Replies)
	if err != nil {
		return Batch{}, err
	}
	if err := json.Unmarshal(groupsJSON, &b.Groups); err != nil {
		return Batch{}, fmt.Errorf("decode groups: %w", err)
	}
	b.Status = BatchStatus(status)
	b.Policy.Routing, b.Policy.Notify = ReplyRouting(routing), NotifyMode(note)
	b.Policy.SMSTwoWay = strings.HasPrefix(b.Policy.SMSFrom, "+")
	for _, c := range channels {
		b.Channels = append(b.Channels, providers.Channel(c))
	}
	b.Plan.Subject = b.Subject
	b.Plan.From = providers.Address{Email: fromEmail, Name: fromName}
	if finished != nil {
		b.FinishedAt = *finished
	}
	if retried != nil {
		b.LastRetryAt = *retried
	}
	return b, nil
}

// Batch implements Store.
func (s *PGStore) Batch(ctx context.Context, id string) (Batch, error) {
	if !groups.IsValidID(id) {
		return Batch{}, ErrBatchNotFound
	}
	return s.one(ctx, `WHERE c.id = $1`, id)
}

// BatchByKey implements Store.
func (s *PGStore) BatchByKey(ctx context.Context, createdBy, key string) (Batch, error) {
	if !groups.IsValidID(createdBy) || !groups.IsValidID(key) {
		return Batch{}, ErrBatchNotFound
	}
	return s.one(ctx, `WHERE c.created_by = $1 AND c.idempotency_key = $2`, createdBy, key)
}

func (s *PGStore) one(ctx context.Context, where string, args ...any) (Batch, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+campaignColumns+` FROM campaigns c LEFT JOIN users u ON u.id = c.created_by `+where, args...)
	if err != nil {
		return Batch{}, fmt.Errorf("read campaign: %w", err)
	}
	b, err := pgx.CollectExactlyOneRow(rows, scanCampaign)
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, ErrBatchNotFound
	}
	if err != nil {
		return Batch{}, fmt.Errorf("read campaign: %w", err)
	}
	if b.Plan.Recipients, err = s.recipients(ctx, b.ID); err != nil {
		return Batch{}, err
	}
	b.Counts = b.Plan.Counts()
	return b, nil
}

func (s *PGStore) recipients(ctx context.Context, campaignID string) ([]PlannedRecipient, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id::text, m.conversation_id::text, coalesce(cv.recipient_id::text, ''),
		       coalesce(r.first_name, ''), coalesce(r.last_name, ''), coalesce(m.body, ''), m.is_partial,
		       d.channel::text, d.status::text, d.parts, d.attempts, d.provider_message_id, d.error_detail,
		       d.error_class::text, d.error_code, d.simulated, coalesce(d.to_address, '')
		FROM messages m
		JOIN conversations cv ON cv.id = m.conversation_id
		LEFT JOIN recipients r ON r.id = cv.recipient_id
		LEFT JOIN deliveries d ON d.message_id = m.id
		WHERE m.campaign_id = $1
		ORDER BY m.position, m.id, d.channel`, campaignID)
	if err != nil {
		return nil, fmt.Errorf("read campaign recipients: %w", err)
	}
	defer rows.Close()
	var out []PlannedRecipient
	lastMsg := ""
	for rows.Next() {
		var (
			msgID, convID, recID, first, last, body string
			partial                                 bool
			channel, status, pmid, detail, class    *string
			code                                    *string
			parts, attempts                         *int
			simulated                               *bool
			to                                      string
		)
		if err := rows.Scan(&msgID, &convID, &recID, &first, &last, &body, &partial,
			&channel, &status, &parts, &attempts, &pmid, &detail, &class, &code, &simulated, &to); err != nil {
			return nil, fmt.Errorf("read campaign recipients: %w", err)
		}
		if msgID != lastMsg {
			lastMsg = msgID
			out = append(out, PlannedRecipient{
				RecipientID: recID, ConversationID: convID, FirstName: first, LastName: last,
				Body: body, Partial: partial,
			})
		}
		if channel == nil {
			continue
		}
		cur := &out[len(out)-1]
		cur.Deliveries = append(cur.Deliveries, Delivery{
			Channel: providers.Channel(*channel), To: to, Status: Status(deref(status)),
			Parts: derefInt(parts), Attempts: derefInt(attempts), ProviderMessageID: deref(pmid),
			Error: deref(detail), ErrorClass: providers.ErrorClass(deref(class)), ErrorCode: deref(code),
			Simulated: simulated != nil && *simulated,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read campaign recipients: %w", err)
	}
	for i := range out {
		out[i].Unreachable = len(out[i].Deliveries) == 0
	}
	return out, nil
}

// ListBatches implements Store.
func (s *PGStore) ListBatches(ctx context.Context, f BatchFilter) ([]Batch, int, error) {
	var conds []string
	var args []any
	if f.CreatedBy != "" {
		if !groups.IsValidID(f.CreatedBy) {
			return nil, 0, nil
		}
		args = append(args, f.CreatedBy)
		conds = append(conds, fmt.Sprintf("c.created_by = $%d", len(args)))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		conds = append(conds, fmt.Sprintf("c.status::text = $%d", len(args)))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM campaigns c`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count campaigns: %w", err)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit, f.Offset)
	rows, err := s.pool.Query(ctx, `SELECT `+campaignColumns+` FROM campaigns c LEFT JOIN users u ON u.id = c.created_by`+where+
		fmt.Sprintf(` ORDER BY c.created_at DESC, c.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list campaigns: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanCampaign)
	if err != nil {
		return nil, 0, fmt.Errorf("list campaigns: %w", err)
	}
	return out, total, nil
}

// RequeueFailed implements Store.
func (s *PGStore) RequeueFailed(ctx context.Context, id string, includeUncertain bool) (Batch, error) {
	if !groups.IsValidID(id) {
		return Batch{}, ErrBatchNotFound
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT status::text FROM campaigns WHERE id = $1 FOR UPDATE`, id).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBatchNotFound
		}
		if err != nil {
			return err
		}
		if BatchStatus(status) == BatchRunning {
			return ErrBatchRunning
		}
		// The old provider ID goes: a late report about the previous try must not
		// land on the new one. Parts already billed stay counted. The attempt
		// count starts over, so a retry gets its own transient retries. A channel
		// the recipient opted out of since is not sent again.
		tag, err := tx.Exec(ctx, `
			UPDATE deliveries d SET status = 'queued', next_attempt_at = now(), provider_message_id = NULL,
			       send_solo = false, simulated = false, attempts = 0,
			       billed_parts_before_retry = d.billed_parts_before_retry + coalesce(d.billed_parts, 0),
			       billed_parts = NULL, sent_at = NULL, delivered_at = NULL, report_checked_at = NULL,
			       to_address = CASE d.channel WHEN 'email' THEN coalesce(r.email, d.to_address)
			                                   ELSE coalesce(r.phone, d.to_address) END,
			       updated_at = now()
			FROM messages m
			JOIN conversations cv ON cv.id = m.conversation_id
			LEFT JOIN recipients r ON r.id = cv.recipient_id
			WHERE d.message_id = m.id AND m.campaign_id = $1
			  AND NOT CASE WHEN d.channel = 'email' THEN r.email_opted_out_at IS NOT NULL
			               ELSE r.sms_opted_out_at IS NOT NULL END IS TRUE
			  AND (
			      (d.status = 'failed' AND coalesce(d.error_code, '') NOT IN ('render', 'too_long', 'opted_out')
			       AND coalesce(d.error_class::text, '') <> 'unknown')
			   OR ($2 AND (d.status = 'unknown' OR (d.status = 'failed' AND d.error_class = 'unknown'))))`,
			id, includeUncertain)
		if err != nil {
			return fmt.Errorf("requeue deliveries: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNoFailedDeliveries
		}
		_, err = tx.Exec(ctx, `
			UPDATE campaigns SET status = 'running', retry_count = retry_count + 1, last_retry_at = now()
			WHERE id = $1`, id)
		return err
	})
	if err != nil {
		return Batch{}, fmt.Errorf("retry campaign %s: %w", id, err)
	}
	return s.Batch(ctx, id)
}

func channelNames(cs []providers.Channel) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return out
}

func nonNilGroups(g []GroupRef) []GroupRef {
	if g == nil {
		return []GroupRef{}
	}
	return g
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

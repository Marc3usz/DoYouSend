package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// PGStore keeps conversations in Postgres.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// threadKinds are the messages a thread shows; copies and notices sent to
// staff mailboxes are delivery plumbing, not part of the exchange.
const threadKinds = `('campaign', 'reply', 'inbound')`

const summaryColumns = `c.id::text, coalesce(c.recipient_id::text, ''),
	coalesce(r.first_name || ' ' || r.last_name, ''), coalesce(r.type::text, ''),
	coalesce(c.owner_user_id::text, ''), coalesce(u.full_name, ''), c.state, coalesce(c.unknown_address, ''),
	c.auto_assigned, c.last_message_at, c.last_inbound_at,
	coalesce(lm.preview, ''), coalesce(lm.direction, ''),
	(c.last_inbound_at IS NOT NULL AND c.last_inbound_at > coalesce(cr.last_read_at, '-infinity'::timestamptz)),
	CASE WHEN c.recipient_id IS NOT NULL THEN r.email IS NOT NULL ELSE coalesce(c.unknown_address LIKE '%@%', false) END,
	CASE WHEN c.recipient_id IS NOT NULL THEN r.phone IS NOT NULL ELSE coalesce(c.unknown_address LIKE '+%', false) END,
	coalesce(r.email_opted_out_at IS NOT NULL, false), coalesce(r.sms_opted_out_at IS NOT NULL, false),
	coalesce(li.channel::text, '')`

const summaryFrom = ` FROM conversations c
	LEFT JOIN recipients r ON r.id = c.recipient_id
	LEFT JOIN users u ON u.id = c.owner_user_id
	LEFT JOIN conversation_reads cr ON cr.conversation_id = c.id AND cr.user_id = $1
	LEFT JOIN LATERAL (
		SELECT left(coalesce(nullif(m.body_stripped, ''), m.body, ''), 160) AS preview, m.direction
		FROM messages m WHERE m.conversation_id = c.id AND m.kind IN ` + threadKinds + `
		ORDER BY m.created_at DESC, m.id DESC LIMIT 1) lm ON true
	LEFT JOIN LATERAL (
		SELECT m.channel FROM messages m WHERE m.conversation_id = c.id AND m.direction = 'in'
		ORDER BY m.created_at DESC, m.id DESC LIMIT 1) li ON true`

func scanSummary(row pgx.CollectableRow) (Summary, error) {
	var s Summary
	err := row.Scan(&s.ID, &s.RecipientID, &s.RecipientName, &s.RecipientType, &s.OwnerID, &s.OwnerName,
		&s.State, &s.UnknownAddress, &s.AutoAssigned, &s.LastMessageAt, &s.LastInboundAt,
		&s.LastPreview, &s.LastDirection, &s.Unread, &s.CanEmail, &s.CanSMS, &s.EmailOptedOut, &s.SMSOptedOut,
		&s.LastInboundChannel)
	if s.RecipientName == "" && s.RecipientID == "" && s.UnknownAddress == "" {
		s.RecipientName = "Odbiorca usunięty"
	}
	return s, err
}

// viewerID turns an empty viewer into a UUID no row has, so $1 stays typed.
func viewerID(id string) string {
	if id == "" {
		return "00000000-0000-0000-0000-000000000000"
	}
	return id
}

// List returns one page of the inbox, newest first, and the total.
func (s *PGStore) List(ctx context.Context, f Filter) ([]Summary, int, error) {
	args := []any{viewerID(f.ViewerID)}
	var conds []string
	owner := f.Owner
	if !f.ViewerIsAdmin || owner == "" {
		owner = "me"
	}
	switch owner {
	case "unassigned":
		conds = append(conds, "c.owner_user_id IS NULL")
	case "all":
	default:
		conds = append(conds, "c.owner_user_id = $1")
	}
	if f.State == "" {
		conds = append(conds, "c.state <> 'archived'")
	} else {
		args = append(args, f.State)
		conds = append(conds, fmt.Sprintf("c.state = $%d", len(args)))
	}
	if f.UnreadOnly {
		conds = append(conds, "c.last_inbound_at > coalesce(cr.last_read_at, '-infinity'::timestamptz)")
	}
	if !f.IncludeQuiet {
		conds = append(conds, `(c.last_inbound_at IS NOT NULL OR EXISTS (
			SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.kind = 'reply'))`)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+escapeLike(q)+"%")
		n := len(args)
		cond := fmt.Sprintf("(r.first_name || ' ' || r.last_name ILIKE $%d OR r.last_name || ' ' || r.first_name ILIKE $%d", n, n)
		if f.ViewerIsAdmin {
			cond += fmt.Sprintf(" OR c.unknown_address ILIKE $%d", n)
		}
		conds = append(conds, cond+")")
	}
	where := " WHERE " + strings.Join(conds, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+summaryFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count conversations: %w", err)
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args = append(args, limit, max(f.Offset, 0))
	rows, err := s.pool.Query(ctx, `SELECT `+summaryColumns+summaryFrom+where+
		fmt.Sprintf(` ORDER BY c.last_message_at DESC, c.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list conversations: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanSummary)
	if err != nil {
		return nil, 0, fmt.Errorf("list conversations: %w", err)
	}
	return out, total, nil
}

// Summary returns one conversation as viewer sees it in the inbox.
func (s *PGStore) Summary(ctx context.Context, id, viewer string) (Summary, error) {
	if !isUUID(id) {
		return Summary{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `SELECT `+summaryColumns+summaryFrom+` WHERE c.id = $2`, viewerID(viewer), id)
	if err != nil {
		return Summary{}, fmt.Errorf("read conversation: %w", err)
	}
	out, err := pgx.CollectExactlyOneRow(rows, scanSummary)
	if errors.Is(err, pgx.ErrNoRows) {
		return Summary{}, ErrNotFound
	}
	if err != nil {
		return Summary{}, fmt.Errorf("read conversation: %w", err)
	}
	return out, nil
}

// Thread returns a conversation with its messages.
func (s *PGStore) Thread(ctx context.Context, id, viewer string) (Thread, error) {
	sum, err := s.Summary(ctx, id, viewer)
	if err != nil {
		return Thread{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT m.id::text, m.direction, m.kind, coalesce(m.campaign_id::text, ''), coalesce(m.author_user_id::text, ''),
		       coalesce(u.full_name, ''), coalesce(m.channel::text, ''), coalesce(m.subject, ''), coalesce(m.body, ''),
		       coalesce(m.body_stripped, ''), coalesce(m.attachments, '[]'::jsonb), m.created_at, m.redacted_at IS NOT NULL,
		       coalesce((SELECT json_agg(json_build_object('channel', d.channel, 'status', d.status,
		                     'error', coalesce(d.error_detail, ''), 'simulated', d.simulated) ORDER BY d.channel)
		                 FROM deliveries d WHERE d.message_id = m.id), '[]'::json)
		FROM messages m LEFT JOIN users u ON u.id = m.author_user_id
		WHERE m.conversation_id = $1 AND m.kind IN `+threadKinds+`
		ORDER BY m.created_at, m.id`, id)
	if err != nil {
		return Thread{}, fmt.Errorf("read messages: %w", err)
	}
	msgs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		var atts, dels []byte
		if err := r.Scan(&m.ID, &m.Direction, &m.Kind, &m.CampaignID, &m.AuthorID, &m.AuthorName, &m.Channel,
			&m.Subject, &m.Body, &m.BodyStripped, &atts, &m.CreatedAt, &m.Redacted, &dels); err != nil {
			return m, err
		}
		_ = json.Unmarshal(atts, &m.Attachments)
		_ = json.Unmarshal(dels, &m.Deliveries)
		return m, nil
	})
	if err != nil {
		return Thread{}, fmt.Errorf("read messages: %w", err)
	}
	return Thread{Summary: sum, Messages: msgs}, nil
}

// MarkRead records that userID has seen everything in the conversation.
func (s *PGStore) MarkRead(ctx context.Context, userID, convID string) error {
	if !isUUID(convID) {
		return ErrNotFound
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO conversation_reads (user_id, conversation_id, last_read_at) VALUES ($1, $2, now())
		ON CONFLICT (user_id, conversation_id) DO UPDATE SET last_read_at = now()`, userID, convID)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

// MarkUnread puts the latest answer back among the unread ones for userID. It
// reports false when nobody has answered in the conversation yet.
func (s *PGStore) MarkUnread(ctx context.Context, userID, convID string) (bool, error) {
	if !isUUID(convID) {
		return false, ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO conversation_reads (user_id, conversation_id, last_read_at)
		SELECT $1, id, last_inbound_at - interval '1 microsecond' FROM conversations
		WHERE id = $2 AND last_inbound_at IS NOT NULL
		ON CONFLICT (user_id, conversation_id) DO UPDATE SET last_read_at = excluded.last_read_at`, userID, convID)
	if err != nil {
		return false, fmt.Errorf("mark unread: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// UnreadCount counts conversations with an unread answer: the user's own and,
// for administrators, the unassigned ones.
func (s *PGStore) UnreadCount(ctx context.Context, userID string, admin bool) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM conversations c
		LEFT JOIN conversation_reads cr ON cr.conversation_id = c.id AND cr.user_id = $1
		WHERE c.state <> 'archived' AND c.last_inbound_at IS NOT NULL
		  AND c.last_inbound_at > coalesce(cr.last_read_at, '-infinity'::timestamptz)
		  AND (c.owner_user_id = $1 OR ($2 AND c.owner_user_id IS NULL))`, viewerID(userID), admin).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count unread: %w", err)
	}
	return n, nil
}

// Update changes the state and/or the owner. Assigning a thread whose pair
// already has an open thread fails with ErrConflict.
func (s *PGStore) Update(ctx context.Context, id string, state, owner *string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	var ownerArg *string
	setOwner := owner != nil
	if setOwner && *owner != "" {
		ownerArg = owner
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE conversations SET state = coalesce($2, state),
		       owner_user_id = CASE WHEN $3 THEN $4::uuid ELSE owner_user_id END,
		       auto_assigned = CASE WHEN $3 THEN false ELSE auto_assigned END
		WHERE id = $1`, id, state, setOwner, ownerArg)
	if _, ok := database.UniqueViolation(err); ok {
		return ErrConflict
	}
	if _, ok := database.ForeignKeyViolation(err); ok {
		return ErrUnknownUser
	}
	if err != nil {
		return fmt.Errorf("update conversation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// More errors of Update.
var (
	ErrConflict    = errors.New("the recipient already has an open conversation with this owner")
	ErrUnknownUser = errors.New("unknown user")
)

// SetOptOut records or clears an opt-out of a recipient from a channel.
func (s *PGStore) SetOptOut(ctx context.Context, recipientID string, ch providers.Channel, optedOut bool, source string) error {
	if !isUUID(recipientID) {
		return ErrNotFound
	}
	var sql string
	switch ch {
	case providers.ChannelSMS:
		sql = `UPDATE recipients SET sms_opted_out_at = CASE WHEN $2 THEN coalesce(sms_opted_out_at, now()) END,
		       sms_opt_out_source = CASE WHEN $2 THEN $3 END, updated_at = now() WHERE id = $1`
	case providers.ChannelEmail:
		sql = `UPDATE recipients SET email_opted_out_at = CASE WHEN $2 THEN coalesce(email_opted_out_at, now()) END,
		       updated_at = now() WHERE id = $1 AND $3 = $3`
	default:
		return fmt.Errorf("opt-out: unknown channel %q", ch)
	}
	tag, err := s.pool.Exec(ctx, sql, recipientID, optedOut, source)
	if err != nil {
		return fmt.Errorf("opt-out: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Reply stores a 1:1 reply and queues it. replayed is true for a repeated
// idempotency key: nothing new is sent.
func (s *PGStore) Reply(ctx context.Context, in ReplyInput) (Message, bool, error) {
	var (
		msg      Message
		replayed bool
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		msg, replayed, err = reply(ctx, tx, in)
		return err
	})
	if err != nil {
		return Message{}, false, err
	}
	return msg, replayed, nil
}

// contact is what a reply needs to know about the other side.
type contact struct {
	recipientID, owner, state, unknown string
	email, phone                       string
	emailOut, smsOut                   bool
	name                               string
}

func loadContact(ctx context.Context, tx pgx.Tx, convID string) (contact, error) {
	var c contact
	err := tx.QueryRow(ctx, `
		SELECT coalesce(c.recipient_id::text, ''), coalesce(c.owner_user_id::text, ''), c.state,
		       coalesce(c.unknown_address, ''), coalesce(r.email, ''), coalesce(r.phone, ''),
		       r.email_opted_out_at IS NOT NULL, r.sms_opted_out_at IS NOT NULL,
		       coalesce(r.first_name || ' ' || r.last_name, c.unknown_address, '')
		FROM conversations c LEFT JOIN recipients r ON r.id = c.recipient_id
		WHERE c.id = $1 FOR UPDATE OF c`, convID).Scan(
		&c.recipientID, &c.owner, &c.state, &c.unknown, &c.email, &c.phone, &c.emailOut, &c.smsOut, &c.name)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if c.recipientID == "" && c.unknown != "" {
		if strings.Contains(c.unknown, "@") {
			c.email = c.unknown
		} else {
			c.phone = c.unknown
		}
	}
	return c, err
}

func reply(ctx context.Context, tx pgx.Tx, in ReplyInput) (Message, bool, error) {
	// Sent exactly as written, like a campaign: only an empty one is refused.
	body := in.Body
	if strings.TrimSpace(body) == "" {
		return Message{}, false, ErrEmptyBody
	}
	if !isUUID(in.ConversationID) {
		return Message{}, false, ErrNotFound
	}
	if in.IdempotencyKey != "" {
		var id, conv, prev string
		var sent []string
		err := tx.QueryRow(ctx, `SELECT m.id::text, m.conversation_id::text, coalesce(m.body, ''),
				ARRAY(SELECT d.channel::text FROM deliveries d WHERE d.message_id = m.id)
			FROM messages m WHERE m.author_user_id = $1 AND m.idempotency_key = $2`,
			in.AuthorID, in.IdempotencyKey).Scan(&id, &conv, &prev, &sent)
		switch {
		case err == nil && conv == in.ConversationID && prev == body && sameChannels(in.Channels, sent):
			return Message{ID: id, Direction: "out", Kind: "reply", Body: prev}, true, nil
		case err == nil:
			return Message{}, false, ErrIdempotencyConflict
		case !errors.Is(err, pgx.ErrNoRows):
			return Message{}, false, fmt.Errorf("find reply by key: %w", err)
		}
	}
	c, err := loadContact(ctx, tx, in.ConversationID)
	if err != nil {
		return Message{}, false, err
	}

	// What the thread says: the latest answer (channel, Message-ID, subject),
	// the 2WAY number we last wrote from and the e-mail sender of its campaign.
	var lastChannel, lastRFC, lastSubject, smsFrom, fromEmail, fromName string
	_ = tx.QueryRow(ctx, `SELECT coalesce(channel::text, ''), coalesce(rfc_message_id, ''), coalesce(subject, '')
		FROM messages WHERE conversation_id = $1 AND direction = 'in' ORDER BY created_at DESC LIMIT 1`,
		in.ConversationID).Scan(&lastChannel, &lastRFC, &lastSubject)
	_ = tx.QueryRow(ctx, `SELECT d.from_address FROM deliveries d JOIN messages m ON m.id = d.message_id
		WHERE m.conversation_id = $1 AND d.channel = 'sms' AND m.kind IN ('campaign', 'reply')
		ORDER BY d.queued_at DESC LIMIT 1`, in.ConversationID).Scan(&smsFrom)
	var campaignSubject string
	_ = tx.QueryRow(ctx, `SELECT coalesce(c.from_email, ''), coalesce(c.from_name, ''), c.subject
		FROM messages m JOIN campaigns c ON c.id = m.campaign_id
		WHERE m.conversation_id = $1 ORDER BY m.created_at DESC LIMIT 1`, in.ConversationID).Scan(&fromEmail, &fromName, &campaignSubject)
	if lastSubject == "" {
		lastSubject = campaignSubject
	}
	if !strings.HasPrefix(smsFrom, "+") {
		smsFrom = in.Defaults.SMSFrom
	}

	channels := in.Channels
	if len(channels) == 0 {
		switch {
		case lastChannel == "sms" && c.phone != "" && !c.smsOut:
			channels = []providers.Channel{providers.ChannelSMS}
		case lastChannel == "email" && c.email != "" && !c.emailOut:
			channels = []providers.Channel{providers.ChannelEmail}
		default:
			if c.email != "" && !c.emailOut {
				channels = append(channels, providers.ChannelEmail)
			}
			if c.phone != "" && !c.smsOut {
				channels = append(channels, providers.ChannelSMS)
			}
		}
	}
	if len(channels) == 0 {
		if (c.email != "" && c.emailOut) || (c.phone != "" && c.smsOut) {
			return Message{}, false, ErrOptedOut
		}
		return Message{}, false, ErrNoChannel
	}
	for _, ch := range channels {
		switch {
		case ch == providers.ChannelEmail && c.email == "", ch == providers.ChannelSMS && c.phone == "":
			return Message{}, false, ErrNoChannel
		case ch == providers.ChannelEmail && c.emailOut, ch == providers.ChannelSMS && c.smsOut:
			return Message{}, false, ErrOptedOut
		}
	}

	smsParts := messaging.MeasureSMS(body).Parts
	if limit := in.Defaults.SMSMaxParts; limit > 0 && smsParts > limit && slices.Contains(channels, providers.ChannelSMS) {
		return Message{}, false, ErrTooLong
	}

	subject := strings.TrimSpace(in.Subject)
	if subject == "" && slices.Contains(channels, providers.ChannelEmail) {
		subject = replySubject(lastSubject)
	}
	var key *string
	if in.IdempotencyKey != "" {
		key = &in.IdempotencyKey
	}
	var msg Message
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (conversation_id, direction, kind, author_user_id, subject, body, idempotency_key,
		                      email_snapshot, phone_snapshot, in_reply_to, provider_event_id)
		VALUES ($1, 'out', 'reply', $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id::text, created_at`,
		in.ConversationID, in.AuthorID, nullable(subject), body, key,
		nullable(c.email), nullable(c.phone), nullable(lastRFC), eventRef(in.EventID)).Scan(&msg.ID, &msg.CreatedAt)
	if err != nil {
		return Message{}, false, fmt.Errorf("insert reply: %w", err)
	}
	msg.Direction, msg.Kind, msg.AuthorID, msg.Subject, msg.Body = "out", "reply", in.AuthorID, subject, body

	from := providers.Address{Email: fromEmail, Name: fromName}
	if from.IsZero() {
		from = in.Defaults.EmailFrom
	}
	var queue []outbox.NewDelivery
	for _, ch := range channels {
		nd := outbox.NewDelivery{MessageID: msg.ID, Channel: ch, DryRun: in.Defaults.DryRun}
		switch ch {
		case providers.ChannelEmail:
			nd.Provider, nd.To, nd.From = in.Defaults.EmailProvider, c.email, formatAddress(from)
			nd.RFCMessageID = "<m-" + msg.ID + "@" + messageDomain(in.Defaults.ReplyDomain, from.Email) + ">"
			if in.Defaults.ReplyDomain != "" {
				toks, err := ReplyTokens(ctx, tx, []string{in.ConversationID})
				if err != nil {
					return Message{}, false, err
				}
				nd.ReplyTo = (&netmail.Address{Name: from.Name, Address: ReplyAddress(toks[in.ConversationID], in.Defaults.ReplyDomain)}).String()
			}
			nd.Parts = 1
		case providers.ChannelSMS:
			nd.Provider, nd.To, nd.From = in.Defaults.SMSProvider, c.phone, smsFrom
			nd.Parts = smsParts
		}
		queue = append(queue, nd)
		msg.Deliveries = append(msg.Deliveries, DeliveryState{Channel: string(ch), Status: string(providers.StatusQueued)})
	}
	if err := outbox.Insert(ctx, tx, queue); err != nil {
		return Message{}, false, err
	}

	newOwner := c.owner
	if c.owner == "" || (in.AuthorIsAdmin && in.Defaults.ReassignOnAdminReply && c.owner != in.AuthorID) {
		newOwner = in.AuthorID
	}
	if err := touch(ctx, tx, in.ConversationID, newOwner, false); err != nil {
		return Message{}, false, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_reads (user_id, conversation_id, last_read_at) VALUES ($1, $2, now())
		ON CONFLICT (user_id, conversation_id) DO UPDATE SET last_read_at = now()`, in.AuthorID, in.ConversationID); err != nil {
		return Message{}, false, fmt.Errorf("mark read: %w", err)
	}
	return msg, false, nil
}

// sameChannels reports whether a repeated reply asks for the channels the first
// one went by; none asked for means "pick one", which the first one did.
func sameChannels(asked []providers.Channel, sent []string) bool {
	if len(asked) == 0 {
		return true
	}
	for _, ch := range asked {
		if !slices.Contains(sent, string(ch)) {
			return false
		}
	}
	return !slices.ContainsFunc(sent, func(s string) bool { return !slices.Contains(asked, providers.Channel(s)) })
}

func replySubject(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Odpowiedź"
	}
	l := strings.ToLower(s)
	if strings.HasPrefix(l, "re:") || strings.HasPrefix(l, "odp:") {
		return s
	}
	return "Re: " + s
}

// touch bumps the conversation and reopens it. Reopening is skipped when the
// same pair already has another open thread (the unique index would refuse it).
func touch(ctx context.Context, tx pgx.Tx, convID, owner string, inbound bool) error {
	var ownerArg *string
	if owner != "" {
		ownerArg = &owner
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	_, err = sp.Exec(ctx, `
		UPDATE conversations SET state = 'open', owner_user_id = $2::uuid, last_message_at = now(),
		       last_inbound_at = CASE WHEN $3 THEN now() ELSE last_inbound_at END
		WHERE id = $1`, convID, ownerArg, inbound)
	if _, dup := database.UniqueViolation(err); dup {
		_ = sp.Rollback(ctx)
		_, err = tx.Exec(ctx, `
			UPDATE conversations SET last_message_at = now(),
			       last_inbound_at = CASE WHEN $2 THEN now() ELSE last_inbound_at END
			WHERE id = $1`, convID, inbound)
		return err
	}
	if err != nil {
		_ = sp.Rollback(ctx)
		return fmt.Errorf("touch conversation: %w", err)
	}
	return sp.Commit(ctx)
}

func formatAddress(a providers.Address) string {
	if a.IsZero() {
		return ""
	}
	return (&netmail.Address{Name: a.Name, Address: a.Email}).String()
}

func messageDomain(replyDomain, fromEmail string) string {
	if replyDomain != "" {
		return replyDomain
	}
	if i := strings.LastIndexByte(fromEmail, '@'); i >= 0 && i < len(fromEmail)-1 {
		return strings.ToLower(fromEmail[i+1:])
	}
	return "doyousend.invalid"
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
		default:
			return false
		}
	}
	return true
}

// SimulationAddresses returns, for the DRY_RUN answer simulator, the
// recipient's contact on channel and the address they would answer to: the
// conversation's reply address for e-mail, the 2WAY number for SMS.
func (s *PGStore) SimulationAddresses(ctx context.Context, convID string, ch providers.Channel, d SendDefaults) (from, to string, err error) {
	if !isUUID(convID) {
		return "", "", ErrNotFound
	}
	var email, phone, token, sentFrom *string
	err = s.pool.QueryRow(ctx, `
		SELECT r.email, r.phone, (SELECT t.token FROM reply_tokens t WHERE t.conversation_id = c.id
		                          ORDER BY t.created_at DESC LIMIT 1),
		       (SELECT d.from_address FROM deliveries d JOIN messages m ON m.id = d.message_id
		        WHERE m.conversation_id = c.id AND d.channel = 'sms' ORDER BY d.queued_at DESC LIMIT 1)
		FROM conversations c JOIN recipients r ON r.id = c.recipient_id WHERE c.id = $1`, convID).Scan(&email, &phone, &token, &sentFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("simulation addresses: %w", err)
	}
	switch {
	case ch == providers.ChannelEmail && email != nil:
		if token != nil && d.ReplyDomain != "" {
			to = ReplyAddress(*token, d.ReplyDomain)
		}
		return *email, to, nil
	case ch == providers.ChannelSMS && phone != nil:
		// The answer comes to the number the last SMS went from. A sender name is
		// not a number: without a 2WAY number the answer names none.
		to = d.SMSFrom
		if sentFrom != nil {
			to = *sentFrom
		}
		if !strings.HasPrefix(to, "+") {
			to = ""
		}
		return *phone, to, nil
	}
	return "", "", ErrNoChannel
}

// eventRef is a provider event ID for SQL: NULL when there is none.
func eventRef(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

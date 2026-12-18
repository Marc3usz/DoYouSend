package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"golang.org/x/text/unicode/norm"
)

// Receive stores an answer in its conversation (creating one when nothing
// matches), applies an opt-out keyword, and queues the copy or notice the
// owner asked for. A staff member answering a copy from their own mailbox is
// passed on to the recipient as a reply. Everything happens in one transaction.
func (s *PGStore) Receive(ctx context.Context, in Inbound, p ReceivePolicy) (ReceiveResult, error) {
	var res ReceiveResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		res, err = receive(ctx, tx, in, p)
		return err
	})
	if err != nil {
		return ReceiveResult{}, fmt.Errorf("receive %s: %w", in.Channel, err)
	}
	return res, nil
}

func receive(ctx context.Context, tx pgx.Tx, in Inbound, p ReceivePolicy) (ReceiveResult, error) {
	var res ReceiveResult
	if in.EventID != 0 {
		// The same event processed again (its "done" was not recorded): what it
		// made is there already, nothing is stored or sent twice.
		var kind string
		err := tx.QueryRow(ctx, `SELECT id::text, conversation_id::text, kind FROM messages WHERE provider_event_id = $1`,
			in.EventID).Scan(&res.MessageID, &res.ConversationID, &kind)
		if err == nil {
			res.Duplicate, res.StaffReply = true, kind == "reply"
			return res, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return res, err
		}
	}
	if in.Channel == providers.ChannelEmail && in.RFCMessageID != "" {
		err := tx.QueryRow(ctx, `SELECT id::text, conversation_id::text FROM messages
			WHERE direction = 'in' AND rfc_message_id = $1`, in.RFCMessageID).Scan(&res.MessageID, &res.ConversationID)
		if err == nil {
			res.Duplicate = true
			return res, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return res, err
		}
	}

	tokenConv := ""
	if in.Channel == providers.ChannelEmail {
		var err error
		if tokenConv, err = tokenConversation(ctx, tx, in.Recipients); err != nil {
			return res, err
		}
		if tokenConv != "" {
			staff, admin, err := staffByEmail(ctx, tx, in.From)
			if err != nil {
				return res, err
			}
			if staff != "" {
				c, err := loadContact(ctx, tx, tokenConv)
				if err != nil {
					return res, err
				}
				// Only the owner (or an administrator) answers a copy on the
				// recipient's behalf. Another staff member writing to the thread
				// address, e.g. a teacher who is also a parent, is an answer like
				// any other and must not be lost.
				if c.owner == staff || admin {
					return staffReply(ctx, tx, in, p, tokenConv, staff, admin)
				}
			}
		}
	}

	convID, auto, err := correlate(ctx, tx, in, p, tokenConv)
	if err != nil {
		return res, err
	}
	c, err := loadContact(ctx, tx, convID)
	if err != nil {
		return res, err
	}
	if c.state != StateOpen {
		// An answer reopens the thread; when the pair meanwhile has another
		// open one, the answer goes there.
		if other := openPair(ctx, tx, c.recipientID, c.owner, convID); other != "" {
			convID = other
		}
	}

	atts, _ := json.Marshal(in.Attachments)
	if len(in.Attachments) == 0 {
		atts = nil
	}
	at := in.ReceivedAt
	if at.IsZero() || at.After(time.Now().Add(time.Minute)) {
		at = time.Now()
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (conversation_id, direction, kind, channel, subject, body, body_stripped,
		                      rfc_message_id, in_reply_to, attachments, created_at, provider_event_id)
		VALUES ($1, 'in', 'inbound', $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id::text`,
		convID, string(in.Channel), nullable(in.Subject), in.Body, nullable(in.BodyStripped),
		nullable(in.RFCMessageID), nullable(in.InReplyTo), atts, at, eventRef(in.EventID)).Scan(&res.MessageID)
	if err != nil {
		return res, fmt.Errorf("insert answer: %w", err)
	}
	res.ConversationID = convID
	if err := touch(ctx, tx, convID, c.owner, true); err != nil {
		return res, err
	}
	if auto {
		if _, err := tx.Exec(ctx, `UPDATE conversations SET auto_assigned = true WHERE id = $1`, convID); err != nil {
			return res, err
		}
	}
	res.OwnerID = c.owner

	if in.Channel == providers.ChannelSMS && c.recipientID != "" && IsOptOut(in.Body, p.OptOutKeywords) {
		tag, err := tx.Exec(ctx, `UPDATE recipients SET sms_opted_out_at = now(), sms_opt_out_source = 'keyword',
			updated_at = now() WHERE id = $1 AND sms_opted_out_at IS NULL`, c.recipientID)
		if err != nil {
			return res, fmt.Errorf("opt out: %w", err)
		}
		res.OptedOut = tag.RowsAffected() > 0
	}

	n, err := notifyOwner(ctx, tx, convID, in, c, p)
	if err != nil {
		return res, err
	}
	res.Notified = n
	return res, nil
}

// tokenConversation finds the conversation of an r+<token>@ address.
func tokenConversation(ctx context.Context, tx pgx.Tx, addrs []string) (string, error) {
	for _, a := range addrs {
		local, _, ok := strings.Cut(strings.ToLower(a), "@")
		if !ok || !strings.HasPrefix(local, "r+") {
			continue
		}
		var conv string
		err := tx.QueryRow(ctx, `SELECT conversation_id::text FROM reply_tokens
			WHERE token = $1 AND (expires_at IS NULL OR expires_at > now())`, strings.TrimPrefix(local, "r+")).Scan(&conv)
		if err == nil {
			return conv, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("find reply token: %w", err)
		}
	}
	return "", nil
}

func staffByEmail(ctx context.Context, tx pgx.Tx, addr string) (id string, admin bool, err error) {
	if addr == "" {
		return "", false, nil
	}
	var role string
	err = tx.QueryRow(ctx, `SELECT id::text, role::text FROM users WHERE lower(email) = lower($1) AND disabled_at IS NULL`,
		addr).Scan(&id, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, role == "admin", err
}

// staffReply passes on what a teacher wrote back from their mailbox to a copy
// of an answer: the copy's Reply-To is the conversation's token.
func staffReply(ctx context.Context, tx pgx.Tx, in Inbound, p ReceivePolicy, convID, staff string, admin bool) (ReceiveResult, error) {
	if !in.Authenticated {
		return ReceiveResult{}, ErrStaffNotAuthenticated
	}
	c, err := loadContact(ctx, tx, convID)
	if err != nil {
		return ReceiveResult{}, err
	}
	if c.owner != staff && !admin {
		return ReceiveResult{}, fmt.Errorf("%w: not the owner of the conversation", ErrStaffNotAuthenticated)
	}
	body := in.BodyStripped
	if strings.TrimSpace(body) == "" {
		body = in.Body
	}
	msg, _, err := reply(ctx, tx, ReplyInput{
		// No subject: the reply takes "Re:" the recipient's last subject, not
		// the internal one of the copy the staff member answered.
		ConversationID: convID, AuthorID: staff, AuthorIsAdmin: admin, EventID: in.EventID,
		Body: body, Defaults: p.Defaults,
	})
	if err != nil {
		return ReceiveResult{}, err
	}
	return ReceiveResult{MessageID: msg.ID, ConversationID: convID, OwnerID: c.owner, StaffReply: true}, nil
}

// correlate picks the conversation of an answer; auto reports that an
// ambiguous SMS was assigned to the latest sender.
func correlate(ctx context.Context, tx pgx.Tx, in Inbound, p ReceivePolicy, tokenConv string) (string, bool, error) {
	if in.Channel == providers.ChannelEmail {
		if tokenConv != "" {
			return tokenConv, false, nil
		}
		refs := slices.DeleteFunc(append([]string{in.InReplyTo}, in.References...), func(s string) bool { return s == "" })
		if len(refs) > 0 {
			var conv string
			err := tx.QueryRow(ctx, `
				SELECT conversation_id::text FROM (
					SELECT m.conversation_id, d.queued_at AS at FROM deliveries d JOIN messages m ON m.id = d.message_id
					WHERE d.rfc_message_id = ANY($1)
					UNION ALL
					SELECT m.conversation_id, m.created_at FROM messages m WHERE m.direction = 'in' AND m.rfc_message_id = ANY($1)
				) x ORDER BY at DESC LIMIT 1`, refs).Scan(&conv)
			if err == nil {
				return conv, false, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return "", false, fmt.Errorf("match references: %w", err)
			}
		}
		recipient, err := recipientBy(ctx, tx, `lower(email) = lower($1)`, in.From)
		if err != nil {
			return "", false, err
		}
		if recipient == "" {
			conv, err := unknownConversation(ctx, tx, in.From)
			return conv, false, err
		}
		var conv string
		err = tx.QueryRow(ctx, `
			SELECT c.id::text FROM conversations c JOIN messages m ON m.conversation_id = c.id
			WHERE c.recipient_id = $1 AND c.owner_user_id IS NOT NULL AND m.direction = 'out'
			  AND m.kind IN ('campaign', 'reply') AND m.created_at > now() - make_interval(days => $2)
			ORDER BY m.created_at DESC LIMIT 1`, recipient, max(p.ReplyWindowDays, 1)).Scan(&conv)
		if err == nil {
			return conv, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", false, fmt.Errorf("match sender: %w", err)
		}
		conv, err = adminConversation(ctx, tx, recipient)
		return conv, false, err
	}

	recipient, err := recipientBy(ctx, tx, `phone = $1`, in.From)
	if err != nil {
		return "", false, err
	}
	if recipient == "" {
		conv, err := unknownConversation(ctx, tx, in.From)
		return conv, false, err
	}
	// The latest SMS each staff member sent to this number (from the same 2WAY
	// number, when the gateway says which one the answer came to).
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (c.owner_user_id) c.id::text, coalesce(d.sent_at, d.queued_at) AS at
		FROM deliveries d JOIN messages m ON m.id = d.message_id JOIN conversations c ON c.id = m.conversation_id
		WHERE d.channel = 'sms' AND d.to_address = $1 AND ($2 = '' OR d.from_address = $2)
		  AND c.owner_user_id IS NOT NULL AND m.kind IN ('campaign', 'reply')
		  AND coalesce(d.sent_at, d.queued_at) > now() - make_interval(days => $3)
		ORDER BY c.owner_user_id, at DESC`, in.From, in.To, max(p.SMSReplyWindowDays, 1))
	if err != nil {
		return "", false, fmt.Errorf("match sms: %w", err)
	}
	type cand struct {
		conv string
		at   time.Time
	}
	cands, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cand, error) {
		var c cand
		return c, r.Scan(&c.conv, &c.at)
	})
	if err != nil {
		return "", false, fmt.Errorf("match sms: %w", err)
	}
	slices.SortFunc(cands, func(a, b cand) int { return b.at.Compare(a.at) })
	switch {
	case len(cands) == 1:
		return cands[0].conv, false, nil
	case len(cands) > 1 && p.SMSAmbiguous != "admin_queue":
		return cands[0].conv, true, nil
	}
	conv, err := adminConversation(ctx, tx, recipient)
	return conv, false, err
}

func recipientBy(ctx context.Context, tx pgx.Tx, cond, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM recipients WHERE `+cond, value).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find recipient: %w", err)
	}
	return id, nil
}

// adminConversation is the open, unassigned thread of a known recipient.
func adminConversation(ctx context.Context, tx pgx.Tx, recipient string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM conversations
		WHERE recipient_id = $1 AND owner_user_id IS NULL AND state = 'open'
		ORDER BY last_message_at DESC LIMIT 1`, recipient).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	err = tx.QueryRow(ctx, `INSERT INTO conversations (recipient_id) VALUES ($1) RETURNING id::text`, recipient).Scan(&id)
	return id, err
}

// unknownConversation is the open thread of an address nobody in the base has.
func unknownConversation(ctx context.Context, tx pgx.Tx, addr string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM conversations
		WHERE recipient_id IS NULL AND unknown_address = $1 AND state <> 'archived'
		ORDER BY last_message_at DESC LIMIT 1`, addr).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	err = tx.QueryRow(ctx, `INSERT INTO conversations (unknown_address) VALUES ($1) RETURNING id::text`, addr).Scan(&id)
	return id, err
}

// openPair returns another open thread of the same pair, if there is one.
func openPair(ctx context.Context, tx pgx.Tx, recipient, owner, except string) string {
	if recipient == "" || owner == "" {
		return ""
	}
	var id string
	_ = tx.QueryRow(ctx, `SELECT id::text FROM conversations
		WHERE recipient_id = $1 AND owner_user_id = $2 AND state = 'open' AND id <> $3`, recipient, owner, except).Scan(&id)
	return id
}

// IsOptOut reports whether an SMS is just an opt-out keyword.
func IsOptOut(text string, keywords []string) bool {
	t := foldKeyword(text)
	if t == "" {
		return false
	}
	for _, k := range keywords {
		if foldKeyword(k) == t {
			return true
		}
	}
	return false
}

// foldKeyword trims, upper-cases and strips diacritics and punctuation, so
// "Rezygnuję." matches REZYGNUJE.
func foldKeyword(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.TrimSpace(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == 'ł' || r == 'Ł':
			b.WriteRune('L')
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToUpper(r))
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// notifyOwner queues what the owner asked for about a new answer: a full copy
// in their mailbox (e-mail answers with routing app_and_mailbox, or notify
// full_copy) or a short notice. The copy's Reply-To is the conversation token,
// so answering it from the mailbox comes back through the app.
func notifyOwner(ctx context.Context, tx pgx.Tx, convID string, in Inbound, c contact, p ReceivePolicy) (int, error) {
	if c.owner == "" {
		return 0, nil
	}
	var ownerEmail, ownerRouting, ownerNotify string
	if err := tx.QueryRow(ctx, `SELECT email, coalesce(reply_routing::text, ''), coalesce(notify_on_reply::text, '')
		FROM users WHERE id = $1 AND disabled_at IS NULL`, c.owner).Scan(&ownerEmail, &ownerRouting, &ownerNotify); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("read owner: %w", err)
	}
	var campRouting, campNotify, subject string
	_ = tx.QueryRow(ctx, `SELECT c.reply_routing::text, c.notify_on_reply::text, c.subject
		FROM messages m JOIN campaigns c ON c.id = m.campaign_id
		WHERE m.conversation_id = $1 ORDER BY m.created_at DESC LIMIT 1`, convID).Scan(&campRouting, &campNotify, &subject)
	routing := firstNonEmpty(campRouting, ownerRouting, p.DefaultRouting)
	notify := firstNonEmpty(campNotify, ownerNotify, p.DefaultNotify)

	kind := ""
	switch {
	case in.Channel == providers.ChannelEmail && routing == "app_and_mailbox":
		kind = "forward"
	case notify == "full_copy":
		kind = "forward"
	case notify == "notice":
		kind = "notice"
	default:
		return 0, nil
	}
	name := c.name
	if name == "" {
		name = "nieznany nadawca"
	}
	channelName := "e-mail"
	if in.Channel == providers.ChannelSMS {
		channelName = "SMS"
	}
	if in.Subject != "" {
		subject = in.Subject
	}
	link := ""
	if p.AppURL != "" {
		link = strings.TrimRight(p.AppURL, "/") + "/skrzynka/" + convID
	}
	var mailSubject, body string
	if kind == "forward" {
		mailSubject = fmt.Sprintf("Odpowiedź od %s (%s)", name, channelName)
		if subject != "" {
			mailSubject += ": " + subject
		}
		text := in.BodyStripped
		if strings.TrimSpace(text) == "" {
			text = in.Body
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s odpowiada (%s):\n\n%s\n\n--\n", name, channelName, text)
		if p.Defaults.ReplyDomain != "" {
			fmt.Fprintf(&b, "Odpowiedz na tę wiadomość, a odpowiedź trafi do: %s (przez DoYouSend).\n", name)
		}
		if link != "" {
			fmt.Fprintf(&b, "Wątek w DoYouSend: %s\n", link)
		}
		body = b.String()
	} else {
		mailSubject = fmt.Sprintf("Nowa odpowiedź od %s (%s)", name, channelName)
		body = fmt.Sprintf("W DoYouSend czeka nowa odpowiedź od: %s (%s).\n", name, channelName)
		if link != "" {
			body += "Otwórz wątek: " + link + "\n"
		}
	}

	var msgID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (conversation_id, direction, kind, subject, body, email_snapshot)
		VALUES ($1, 'out', $2, $3, $4, $5) RETURNING id::text`,
		convID, kind, mailSubject, body, ownerEmail).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert %s: %w", kind, err)
	}
	from := p.Defaults.EmailFrom
	nd := outbox.NewDelivery{
		MessageID: msgID, Channel: providers.ChannelEmail, Provider: p.Defaults.EmailProvider, DryRun: p.Defaults.DryRun,
		To: ownerEmail, From: formatAddress(from), Parts: 1,
		RFCMessageID: "<m-" + msgID + "@" + messageDomain(p.Defaults.ReplyDomain, from.Email) + ">",
	}
	if kind == "forward" && p.Defaults.ReplyDomain != "" {
		toks, err := ReplyTokens(ctx, tx, []string{convID})
		if err != nil {
			return 0, err
		}
		nd.ReplyTo = formatAddress(providers.Address{Name: "DoYouSend: " + name, Email: ReplyAddress(toks[convID], p.Defaults.ReplyDomain)})
	}
	if err := outbox.Insert(ctx, tx, []outbox.NewDelivery{nd}); err != nil {
		return 0, err
	}
	return 1, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

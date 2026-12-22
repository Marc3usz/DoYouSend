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

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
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
		var refused *staffReplyError
		if errors.As(err, &refused) {
			// The staff member believes the reply went out; tell them it did not.
			n, nerr := s.notifyRefused(ctx, refused, in.EventID, p)
			if nerr != nil {
				// Without the reason in the chain: the event is retried, not given up.
				return ReceiveResult{}, fmt.Errorf("receive %s: tell the author about a refused reply: %w", in.Channel, nerr)
			}
			return ReceiveResult{ConversationID: refused.convID, StaffReply: true, Notified: n}, fmt.Errorf("receive %s: %w", in.Channel, err)
		}
		return ReceiveResult{}, fmt.Errorf("receive %s: %w", in.Channel, err)
	}
	return res, nil
}

// staffReplyError is a reply written in a staff mailbox that cannot be passed on
// for a reason retrying does not change.
type staffReplyError struct {
	convID, staff, name string
	reason              error
}

func (e *staffReplyError) Error() string { return "staff reply: " + e.reason.Error() }
func (e *staffReplyError) Unwrap() error { return e.reason }

// notifyRefused e-mails the author of a refused reply why it was not sent. The
// text of the reply is not repeated. The same event processed again sends no
// second notice; it returns how many were queued.
func (s *PGStore) notifyRefused(ctx context.Context, e *staffReplyError, eventID int64, p ReceivePolicy) (int, error) {
	reason := "nie udało się jej przekazać"
	switch {
	case errors.Is(e.reason, ErrOptedOut):
		reason = "ta osoba zrezygnowała z wiadomości tym kanałem"
	case errors.Is(e.reason, ErrNoChannel):
		reason = "tej osoby nie ma już w bazie odbiorców albo nie ma do niej kontaktu"
	case errors.Is(e.reason, ErrTooLong):
		reason = "jest za długa na SMS, a treści nigdy nie skracamy"
	case errors.Is(e.reason, ErrEmptyBody):
		reason = "nie ma w niej nowego tekstu nad cytatem"
	}
	n := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if eventID != 0 {
			var told bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE provider_event_id = $1)`, eventID).Scan(&told); err != nil || told {
				return err
			}
		}
		var to string
		if err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, e.staff).Scan(&to); err != nil {
			return fmt.Errorf("read staff address: %w", err)
		}
		body := fmt.Sprintf("Twoja odpowiedź do: %s nie została wysłana, bo %s.\n", e.name, reason)
		if link := threadLink(p.AppURL, e.convID); link != "" {
			body += "Otwórz wątek i odpowiedz z aplikacji: " + link + "\n"
		}
		var err error
		n, err = queueStaffMail(ctx, tx, e.convID, "notice", "Odpowiedź niewysłana: "+e.name, body, to, eventID, p)
		return err
	})
	return n, err
}

func threadLink(appURL, convID string) string {
	if appURL == "" {
		return ""
	}
	return strings.TrimRight(appURL, "/") + "/skrzynka/" + convID
}

func receive(ctx context.Context, tx pgx.Tx, in Inbound, p ReceivePolicy) (ReceiveResult, error) {
	var res ReceiveResult
	if in.EventID != 0 {
		// The same event processed again (its "done" was not recorded): what it
		// made is there already, nothing is stored or sent twice.
		var kind string
		err := tx.QueryRow(ctx, `SELECT id::text, conversation_id::text, kind FROM messages WHERE provider_event_id = $1`,
			in.EventID).Scan(&res.MessageID, &res.ConversationID, &kind)
		if err == nil && kind == "notice" {
			// Refused before, and its author was told. An administrator tries again
			// after fixing the reason: the reply takes the event over (rolled back
			// when it is refused again, so no second notice goes out).
			_, err = tx.Exec(ctx, `UPDATE messages SET provider_event_id = NULL WHERE provider_event_id = $1`, in.EventID)
			res = ReceiveResult{}
			if err != nil {
				return res, err
			}
		} else if err == nil {
			res.Duplicate, res.StaffReply = true, kind == "reply"
			return res, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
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
	if res.OptedOut && strings.TrimSpace(p.OptOutConfirmation) != "" {
		if err := confirmOptOut(ctx, tx, convID, in, p); err != nil {
			return res, err
		}
		res.Notified++
	}

	n, err := notifyOwner(ctx, tx, convID, in, c, p)
	if err != nil {
		return res, err
	}
	res.Notified += n
	return res, nil
}

// confirmOptOut queues the one SMS that answers an opt-out keyword. It is a
// notice, not a reply: the outbox holds back campaigns and replies to somebody
// who opted out, and this message must still go.
func confirmOptOut(ctx context.Context, tx pgx.Tx, convID string, in Inbound, p ReceivePolicy) error {
	body := strings.TrimSpace(p.OptOutConfirmation)
	from := in.To
	if from == "" {
		from = p.Defaults.SMSFrom
	}
	var msgID string
	if err := tx.QueryRow(ctx, `INSERT INTO messages (conversation_id, direction, kind, body, phone_snapshot)
		VALUES ($1, 'out', 'notice', $2, $3) RETURNING id::text`, convID, body, in.From).Scan(&msgID); err != nil {
		return fmt.Errorf("insert opt-out confirmation: %w", err)
	}
	return outbox.Insert(ctx, tx, []outbox.NewDelivery{{
		MessageID: msgID, Channel: providers.ChannelSMS, Provider: p.Defaults.SMSProvider, DryRun: p.Defaults.DryRun,
		To: in.From, From: from, Parts: messaging.MeasureSMS(body).Parts,
	}})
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
	msg, _, err := reply(ctx, tx, ReplyInput{
		// No subject: the reply takes "Re:" the recipient's last subject, not
		// the internal one of the copy the staff member answered.
		ConversationID: convID, AuthorID: staff, AuthorIsAdmin: admin, EventID: in.EventID,
		// Only what was written above the quote. An answer that is all quote is
		// refused: the copy's text and link are for staff, not for the recipient.
		Body: strings.TrimSpace(in.BodyStripped), Defaults: p.Defaults,
	})
	for _, refusal := range []error{ErrOptedOut, ErrNoChannel, ErrTooLong, ErrEmptyBody} {
		if errors.Is(err, refusal) {
			return ReceiveResult{}, &staffReplyError{convID: convID, staff: staff, name: nameOf(c), reason: err}
		}
	}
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
	name := nameOf(c)
	channelName := "e-mail"
	if in.Channel == providers.ChannelSMS {
		channelName = "SMS"
	}
	if in.Subject != "" {
		subject = in.Subject
	}
	link := threadLink(p.AppURL, convID)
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

	return queueStaffMail(ctx, tx, convID, kind, mailSubject, body, ownerEmail, 0, p)
}

func nameOf(c contact) string {
	if c.name == "" {
		return "nieznany nadawca"
	}
	return c.name
}

// queueStaffMail stores and queues an e-mail to a staff mailbox: a copy of an
// answer (kind forward, answered through the conversation token) or a notice.
func queueStaffMail(ctx context.Context, tx pgx.Tx, convID, kind, subject, body, to string, eventID int64, p ReceivePolicy) (int, error) {
	var msgID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (conversation_id, direction, kind, subject, body, email_snapshot, provider_event_id)
		VALUES ($1, 'out', $2, $3, $4, $5, $6) RETURNING id::text`,
		convID, kind, subject, body, to, eventRef(eventID)).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert %s: %w", kind, err)
	}
	from := p.Defaults.EmailFrom
	nd := outbox.NewDelivery{
		MessageID: msgID, Channel: providers.ChannelEmail, Provider: p.Defaults.EmailProvider, DryRun: p.Defaults.DryRun,
		To: to, From: formatAddress(from), Parts: 1,
		RFCMessageID: "<m-" + msgID + "@" + messageDomain(p.Defaults.ReplyDomain, from.Email) + ">",
	}
	if kind == "forward" && p.Defaults.ReplyDomain != "" {
		c, err := loadContact(ctx, tx, convID)
		if err != nil {
			return 0, err
		}
		toks, err := ReplyTokens(ctx, tx, []string{convID})
		if err != nil {
			return 0, err
		}
		nd.ReplyTo = formatAddress(providers.Address{Name: "DoYouSend: " + nameOf(c), Email: ReplyAddress(toks[convID], p.Defaults.ReplyDomain)})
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

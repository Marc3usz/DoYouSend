//go:build integration

package conversations_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/campaigns"
	"github.com/Marc3usz/DoYouSend/backend/internal/conversations"
	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/recipients"
)

const (
	twoWay      = "+48500100199"
	replyDomain = "odp.szkola.example.test"
)

type world struct {
	pool              *pgxpool.Pool
	conv              *conversations.PGStore
	camp              *campaigns.PGStore
	teacher, teacher2 string
	admin             string
	parent            recipients.Recipient
}

func setup(t *testing.T) world {
	t.Helper()
	pool := dbtest.New(t)
	ctx := context.Background()
	w := world{pool: pool, conv: conversations.NewPGStore(pool), camp: campaigns.NewPGStore(pool)}
	for _, u := range []struct {
		dst         *string
		email, role string
	}{
		{&w.teacher, "nauczyciel@szkola.example.test", "sender"},
		{&w.teacher2, "wychowawca@szkola.example.test", "sender"},
		{&w.admin, "admin@szkola.example.test", "admin"},
	} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, full_name, role, password_hash)
			VALUES ($1, 'Osoba Testowa', $2, 'x') RETURNING id::text`, u.email, u.role).Scan(u.dst); err != nil {
			t.Fatal(err)
		}
	}
	w.parent = recipients.Recipient{FirstName: "Jan", LastName: "Kowalski", Type: recipients.TypeParent,
		Email: "rodzic1@example.test", Phone: "+48500100101"}
	if err := pool.QueryRow(ctx, `INSERT INTO recipients (first_name, last_name, email, phone, type)
		VALUES ($1, $2, $3, $4, 'parent') RETURNING id::text`, w.parent.FirstName, w.parent.LastName,
		w.parent.Email, w.parent.Phone).Scan(&w.parent.ID); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w world) campaign(t *testing.T, author string) campaigns.Batch {
	t.Helper()
	plan := campaigns.NewPlan("Zebranie", "Zebranie w piątek.", []groups.Resolved{{Recipient: w.parent}})
	plan.From = providers.Address{Email: "sekretariat@szkola.example.test", Name: "Szkoła"}
	b, err := w.camp.CreateBatch(context.Background(), campaigns.Batch{
		Subject: "Zebranie", Body: "Zebranie w piątek.", CreatedBy: author, SenderKind: "shared",
		Channels: []providers.Channel{providers.ChannelEmail, providers.ChannelSMS},
		Policy: campaigns.ReplyPolicy{AllowReplies: true, Routing: campaigns.RouteAppAndMailbox, Notify: campaigns.NotifyNone,
			ReplyDomain: replyDomain, SMSFrom: twoWay, SMSTwoWay: true, EmailProvider: "fake", SMSProvider: "fake"},
		Plan: plan,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pretend the outbox sent everything.
	if _, err := w.pool.Exec(context.Background(), `UPDATE deliveries SET status = 'sent', sent_at = clock_timestamp() WHERE status = 'queued'`); err != nil {
		t.Fatal(err)
	}
	return b
}

func (w world) policy() conversations.ReceivePolicy {
	return conversations.ReceivePolicy{
		ReplyWindowDays: 30, SMSReplyWindowDays: 14, SMSAmbiguous: "last_sender",
		OptOutKeywords: []string{"STOP", "NIE", "REZYGNUJE"},
		DefaultRouting: "app_and_mailbox", DefaultNotify: "notice", AppURL: "https://szkola.example.test",
		Defaults: conversations.SendDefaults{
			EmailFrom:   providers.Address{Email: "no-reply@szkola.example.test", Name: "DoYouSend"},
			ReplyDomain: replyDomain, SMSFrom: twoWay, EmailProvider: "fake", SMSProvider: "fake",
		},
	}
}

func token(t *testing.T, w world, conv string) string {
	t.Helper()
	var tok string
	if err := w.pool.QueryRow(context.Background(), `SELECT token FROM reply_tokens WHERE conversation_id = $1`, conv).Scan(&tok); err != nil {
		t.Fatalf("token: %v", err)
	}
	return tok
}

func TestAnswersFindTheirConversation(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	conv := stored.Plan.Recipients[0].ConversationID
	p := w.policy()

	// 1. E-mail to the token address: lands in the thread, a copy goes to the teacher.
	res, err := w.conv.Receive(ctx, conversations.Inbound{
		Channel: providers.ChannelEmail, From: "rodzic1@example.test",
		Recipients: []string{"r+" + token(t, w, conv) + "@" + replyDomain},
		Subject:    "Re: Zebranie", Body: "Będę.\n\n> Zebranie w piątek.", BodyStripped: "Będę.",
		RFCMessageID: "<a1@example.test>",
	}, p)
	if err != nil {
		t.Fatalf("Receive(token) error = %v", err)
	}
	if res.ConversationID != conv || res.Notified != 1 || res.OwnerID != w.teacher {
		t.Errorf("Receive(token) = %+v, want conversation %s, one copy to the teacher", res, conv)
	}
	var copyTo, copyReplyTo string
	if err := w.pool.QueryRow(ctx, `SELECT d.to_address, coalesce(d.reply_to, '') FROM deliveries d
		JOIN messages m ON m.id = d.message_id WHERE m.kind = 'forward'`).Scan(&copyTo, &copyReplyTo); err != nil {
		t.Fatal(err)
	}
	if copyTo != "nauczyciel@szkola.example.test" || !strings.Contains(copyReplyTo, "r+") {
		t.Errorf("copy to %q reply-to %q", copyTo, copyReplyTo)
	}
	// The same e-mail again is a duplicate.
	if again, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelEmail, From: "rodzic1@example.test",
		RFCMessageID: "<a1@example.test>", Body: "Będę."}, p); err != nil || !again.Duplicate {
		t.Errorf("repeated Receive() = %+v, %v; want duplicate", again, err)
	}

	// 2. E-mail without the token, threaded by In-Reply-To on our Message-ID.
	var ourID string
	_ = w.pool.QueryRow(ctx, `SELECT rfc_message_id FROM deliveries WHERE channel = 'email' AND rfc_message_id LIKE '<m-%' LIMIT 1`).Scan(&ourID)
	res, err = w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelEmail, From: "inny@example.test",
		InReplyTo: ourID, Body: "Pytanie", RFCMessageID: "<a2@example.test>"}, p)
	if err != nil || res.ConversationID != conv {
		t.Errorf("Receive(In-Reply-To) = %+v, %v; want %s", res, err, conv)
	}

	// 3. SMS from the parent's number to our 2WAY number.
	res, err = w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: "Ok"}, p)
	if err != nil || res.ConversationID != conv {
		t.Errorf("Receive(sms) = %+v, %v; want %s", res, err, conv)
	}

	// The teacher sees one unread conversation; reading clears it.
	if n, _ := w.conv.UnreadCount(ctx, w.teacher, false); n != 1 {
		t.Errorf("UnreadCount() = %d, want 1", n)
	}
	list, total, err := w.conv.List(ctx, conversations.Filter{ViewerID: w.teacher})
	if err != nil || total != 1 || list[0].LastInboundChannel != "sms" || !list[0].Unread || list[0].UnknownAddress != "" {
		t.Errorf("List() = %+v, %d, %v", list, total, err)
	}
	if err := w.conv.MarkRead(ctx, w.teacher, conv); err != nil {
		t.Fatal(err)
	}
	if n, _ := w.conv.UnreadCount(ctx, w.teacher, false); n != 0 {
		t.Errorf("UnreadCount() after read = %d", n)
	}

	// 4. A reply from the app goes by SMS (the channel of the last answer) from the 2WAY number.
	msg, _, err := w.conv.Reply(ctx, conversations.ReplyInput{ConversationID: conv, AuthorID: w.teacher,
		IdempotencyKey: "3b1d2c3e-4b5a-4c6d-8e7f-001122334455", Body: "Dziękuję!", Defaults: p.Defaults})
	if err != nil || len(msg.Deliveries) != 1 || msg.Deliveries[0].Channel != "sms" {
		t.Fatalf("Reply() = %+v, %v; want one sms", msg, err)
	}
	var from string
	_ = w.pool.QueryRow(ctx, `SELECT from_address FROM deliveries WHERE message_id = $1`, msg.ID).Scan(&from)
	if from != twoWay {
		t.Errorf("reply sms from %q, want the 2WAY number", from)
	}
	again, replayed, err := w.conv.Reply(ctx, conversations.ReplyInput{ConversationID: conv, AuthorID: w.teacher,
		IdempotencyKey: "3b1d2c3e-4b5a-4c6d-8e7f-001122334455", Body: "Dziękuję!", Defaults: p.Defaults})
	if err != nil || !replayed || again.ID != msg.ID {
		t.Errorf("repeated Reply() = %+v, %v, %v; want replayed", again, replayed, err)
	}

	// 5. The teacher answers the copy from the mailbox: passed on to the parent.
	res, err = w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelEmail, From: "nauczyciel@szkola.example.test",
		Recipients: []string{"r+" + token(t, w, conv) + "@" + replyDomain}, Body: "Do zobaczenia.", BodyStripped: "Do zobaczenia.",
		Authenticated: true, RFCMessageID: "<t1@example.test>"}, p)
	if err != nil || !res.StaffReply {
		t.Fatalf("Receive(staff) = %+v, %v; want staff reply", res, err)
	}
	if _, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelEmail, From: "nauczyciel@szkola.example.test",
		Recipients: []string{"r+" + token(t, w, conv) + "@" + replyDomain}, Body: "x", RFCMessageID: "<t2@example.test>"}, p); !errors.Is(err, conversations.ErrStaffNotAuthenticated) {
		t.Errorf("unauthenticated staff reply error = %v", err)
	}

	th, err := w.conv.Thread(ctx, conv, w.teacher)
	if err != nil {
		t.Fatal(err)
	}
	kinds := ""
	for _, m := range th.Messages {
		kinds += m.Direction + "/" + m.Kind + " "
	}
	if kinds != "out/campaign in/inbound in/inbound in/inbound out/reply out/reply " {
		t.Errorf("thread = %s", kinds)
	}
}

func TestOptOutUnknownSenderAndAmbiguity(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	p := w.policy()
	b1 := w.campaign(t, w.teacher)
	b2 := w.campaign(t, w.teacher2) // later: the latest sender

	res, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: " Rezygnuję. "}, p)
	if err != nil || !res.OptedOut {
		t.Fatalf("Receive(STOP) = %+v, %v; want opted out", res, err)
	}
	s2, _ := w.camp.Batch(ctx, b2.ID)
	if res.ConversationID != s2.Plan.Recipients[0].ConversationID || res.OwnerID != w.teacher2 {
		t.Errorf("ambiguous sms went to %s (owner %s), want the latest sender's thread", res.ConversationID, res.OwnerID)
	}
	sum, _ := w.conv.Summary(ctx, res.ConversationID, w.teacher2)
	if !sum.AutoAssigned || !sum.SMSOptedOut {
		t.Errorf("summary = %+v, want auto-assigned and opted out", sum)
	}
	if _, _, err := w.conv.Reply(ctx, conversations.ReplyInput{ConversationID: res.ConversationID, AuthorID: w.teacher2,
		Body: "x", Channels: []providers.Channel{providers.ChannelSMS}, Defaults: p.Defaults}); !errors.Is(err, conversations.ErrOptedOut) {
		t.Errorf("Reply(sms to opted out) error = %v", err)
	}
	_ = b1

	// With admin_queue the same ambiguity goes to the administrators.
	p.SMSAmbiguous = "admin_queue"
	res, err = w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: "Pytanie"}, p)
	if err != nil || res.OwnerID != "" {
		t.Errorf("Receive(admin_queue) = %+v, %v; want unassigned", res, err)
	}

	// An unknown number: unassigned, address visible to administrators only.
	res, err = w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: "+48500100188", Body: "Kto to?"}, p)
	if err != nil || res.OwnerID != "" {
		t.Fatalf("Receive(unknown) = %+v, %v", res, err)
	}
	list, _, err := w.conv.List(ctx, conversations.Filter{ViewerID: w.admin, ViewerIsAdmin: true, Owner: "unassigned"})
	if err != nil || len(list) != 2 {
		t.Fatalf("unassigned list = %+v, %v", list, err)
	}
	if n, _ := w.conv.UnreadCount(ctx, w.admin, true); n != 2 {
		t.Errorf("admin UnreadCount() = %d, want 2", n)
	}
	// The administrator takes the unknown thread and answers: it becomes theirs.
	var unknown string
	for _, s := range list {
		if s.UnknownAddress != "" {
			unknown = s.ID
		}
	}
	if _, _, err := w.conv.Reply(ctx, conversations.ReplyInput{ConversationID: unknown, AuthorID: w.admin, AuthorIsAdmin: true,
		Body: "To szkoła.", Defaults: p.Defaults}); err != nil {
		t.Fatalf("Reply(unknown) error = %v", err)
	}
	sum, _ = w.conv.Summary(ctx, unknown, w.admin)
	if sum.OwnerID != w.admin {
		t.Errorf("owner after admin reply = %q", sum.OwnerID)
	}
	if err := w.conv.Update(ctx, unknown, ptr(conversations.StateClosed), ptr(w.teacher)); err != nil {
		t.Errorf("Update() error = %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestIsOptOut(t *testing.T) {
	kw := []string{"STOP", "NIE", "REZYGNUJE"}
	for in, want := range map[string]bool{
		"stop": true, " Stop! ": true, "Rezygnuję": true, "nie": true,
		"Nie wiem": false, "stop please": false, "": false,
	} {
		if got := conversations.IsOptOut(in, kw); got != want {
			t.Errorf("IsOptOut(%q) = %v, want %v", in, got, want)
		}
	}
}

func (w world) event(t *testing.T, kind string) int64 {
	t.Helper()
	var id int64
	if err := w.pool.QueryRow(context.Background(), `INSERT INTO provider_events (provider, kind, dedup_key, payload, payload_size)
		VALUES ('test', $1, gen_random_uuid()::text, '', 0) RETURNING id`, kind).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// The processor may handle one event twice (its "done" was not recorded): the
// answer, the staff reply and what they queue exist once.
func TestSameEventIsReceivedOnce(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.campaign(t, w.teacher)
	p := w.policy()

	sms := conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: "Będę", EventID: w.event(t, "inbound_sms")}
	first, err := w.conv.Receive(ctx, sms, p)
	if err != nil || first.Duplicate {
		t.Fatalf("Receive() = %+v, %v", first, err)
	}
	again, err := w.conv.Receive(ctx, sms, p)
	if err != nil || !again.Duplicate || again.MessageID != first.MessageID {
		t.Fatalf("repeated Receive() = %+v, %v; want the same message, duplicate", again, err)
	}

	staff := conversations.Inbound{Channel: providers.ChannelEmail, From: "nauczyciel@szkola.example.test",
		Recipients: []string{"r+" + token(t, w, first.ConversationID) + "@" + replyDomain}, Subject: "Odpowiedź od Jan Kowalski (SMS)",
		Body: "Dziękuję.", BodyStripped: "Dziękuję.", Authenticated: true, EventID: w.event(t, "inbound_email")}
	r1, err := w.conv.Receive(ctx, staff, p)
	if err != nil || !r1.StaffReply {
		t.Fatalf("Receive(staff) = %+v, %v", r1, err)
	}
	r2, err := w.conv.Receive(ctx, staff, p)
	if err != nil || !r2.Duplicate || !r2.StaffReply || r2.MessageID != r1.MessageID {
		t.Fatalf("repeated Receive(staff) = %+v, %v", r2, err)
	}
	var replies, deliveries int
	var subject string
	if err := w.pool.QueryRow(ctx, `SELECT count(DISTINCT m.id), count(d.id), coalesce(max(m.subject), '') FROM messages m
		LEFT JOIN deliveries d ON d.message_id = m.id WHERE m.kind = 'reply'`).Scan(&replies, &deliveries, &subject); err != nil {
		t.Fatal(err)
	}
	if replies != 1 || deliveries != 1 {
		t.Errorf("replies = %d with %d deliveries, want 1 and 1", replies, deliveries)
	}
	if strings.Contains(subject, "Odpowiedź od") {
		t.Errorf("reply subject %q leaks the internal copy's subject", subject)
	}
}

// A staff member who does not own the thread (a teacher who is also a parent)
// writing to its reply address is an answer, not a reply on the owner's behalf.
func TestOtherStaffWritingToThreadIsAnAnswer(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.campaign(t, w.teacher)
	p := w.policy()
	var conv string
	if err := w.pool.QueryRow(ctx, `SELECT id::text FROM conversations WHERE owner_user_id = $1`, w.teacher).Scan(&conv); err != nil {
		t.Fatal(err)
	}
	res, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelEmail, From: "wychowawca@szkola.example.test",
		Recipients: []string{"r+" + token(t, w, conv) + "@" + replyDomain}, Body: "Pytanie o wycieczkę.",
		BodyStripped: "Pytanie o wycieczkę.", RFCMessageID: "<o1@example.test>"}, p)
	if err != nil || res.StaffReply || res.ConversationID != conv {
		t.Fatalf("Receive() = %+v, %v; want an answer in the thread", res, err)
	}
	var dir string
	_ = w.pool.QueryRow(ctx, `SELECT direction FROM messages WHERE id = $1`, res.MessageID).Scan(&dir)
	if dir != "in" {
		t.Errorf("message direction = %q, want in", dir)
	}
}

// staffMail is what the teacher writes back to the copy of an answer.
func (w world) staffMail(t *testing.T, conv, text string) conversations.Inbound {
	t.Helper()
	return conversations.Inbound{Channel: providers.ChannelEmail, From: "nauczyciel@szkola.example.test",
		Recipients: []string{conversations.ReplyAddress(token(t, w, conv), replyDomain)},
		Body:       text + "\n\n> cytat", BodyStripped: text, Authenticated: true}
}

func TestRefusedStaffReplyIsReportedToItsAuthor(t *testing.T) {
	tests := []struct {
		name, prepare, text, reason string
		maxParts                    int
		want                        error
	}{
		{"opted out", `UPDATE recipients SET sms_opted_out_at = now(), email_opted_out_at = now()`, "Dziękuję", "zrezygnowała", 0, conversations.ErrOptedOut},
		{"recipient deleted", `DELETE FROM recipients`, "Dziękuję", "nie ma już w bazie", 0, conversations.ErrNoChannel},
		{"too long", `UPDATE recipients SET email = NULL`, strings.Repeat("a", 400), "za długa", 2, conversations.ErrTooLong},
		{"only a quote", ``, "", "nowego tekstu", 0, conversations.ErrEmptyBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := setup(t)
			ctx := context.Background()
			b := w.campaign(t, w.teacher)
			stored, _ := w.camp.Batch(ctx, b.ID)
			conv := stored.Plan.Recipients[0].ConversationID
			if tt.prepare != "" {
				if _, err := w.pool.Exec(ctx, tt.prepare); err != nil {
					t.Fatal(err)
				}
			}
			p := w.policy()
			p.Defaults.SMSMaxParts = tt.maxParts
			res, err := w.conv.Receive(ctx, w.staffMail(t, conv, tt.text), p)
			if !errors.Is(err, tt.want) || res.Notified != 1 {
				t.Fatalf("Receive() = %+v, %v; want %v and one notice", res, err, tt.want)
			}
			var to, body string
			if err := w.pool.QueryRow(ctx, `SELECT d.to_address, m.body FROM messages m JOIN deliveries d ON d.message_id = m.id
				WHERE m.kind = 'notice' AND d.status = 'queued'`).Scan(&to, &body); err != nil {
				t.Fatal(err)
			}
			if to != "nauczyciel@szkola.example.test" || !strings.Contains(body, tt.reason) {
				t.Errorf("notice to %s: %q, want the reason %q", to, body, tt.reason)
			}
			var replies int
			_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE kind = 'reply'`).Scan(&replies)
			if replies != 0 {
				t.Errorf("%d replies stored, want none", replies)
			}
		})
	}
}

func TestForgedStaffReplyGetsNoNotice(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	in := w.staffMail(t, stored.Plan.Recipients[0].ConversationID, "")
	in.Authenticated = false
	if res, err := w.conv.Receive(ctx, in, w.policy()); !errors.Is(err, conversations.ErrStaffNotAuthenticated) || res.Notified != 0 {
		t.Errorf("Receive() = %+v, %v; want a silent refusal", res, err)
	}
}

func TestOptOutConfirmationIsSentOnce(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.campaign(t, w.teacher)
	p := w.policy()
	p.DefaultNotify, p.DefaultRouting = "none", "app_only"
	p.OptOutConfirmation = "Nie dostaniesz już SMS-ów ze szkoły."
	stop := conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: "Stop"}
	for i, want := range []int{1, 0} {
		res, err := w.conv.Receive(ctx, stop, p)
		if err != nil || res.Notified != want {
			t.Fatalf("STOP #%d: %+v, %v; want %d confirmations", i+1, res, err, want)
		}
	}
	// The outbox holds campaigns and replies back from now on, but not this SMS.
	jobs, err := outbox.NewPGStore(w.pool).Claim(ctx, providers.ChannelSMS, 10, time.Minute, "w")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("Claim() = %+v, %v; want the confirmation", jobs, err)
	}
	if j := jobs[0]; j.To != w.parent.Phone || j.From != twoWay || j.Body != p.OptOutConfirmation {
		t.Errorf("confirmation = %+v", j)
	}
}

func TestReplyOverTheSMSPartLimitIsRefused(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	in := conversations.ReplyInput{ConversationID: stored.Plan.Recipients[0].ConversationID, AuthorID: w.teacher,
		Body: strings.Repeat("a", 400), Defaults: w.policy().Defaults}
	in.Defaults.SMSMaxParts = 2 // the body takes 3
	in.Channels = []providers.Channel{providers.ChannelEmail, providers.ChannelSMS}
	if _, _, err := w.conv.Reply(ctx, in); !errors.Is(err, conversations.ErrTooLong) {
		t.Errorf("both channels: err = %v, want ErrTooLong", err)
	}
	in.Channels = []providers.Channel{providers.ChannelEmail}
	if _, _, err := w.conv.Reply(ctx, in); err != nil {
		t.Errorf("e-mail only: %v, want no limit", err)
	}
	in.Channels, in.Defaults.SMSMaxParts = []providers.Channel{providers.ChannelSMS}, 3
	if _, _, err := w.conv.Reply(ctx, in); err != nil {
		t.Errorf("within the limit: %v", err)
	}
}

func TestMarkUnread(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	conv := stored.Plan.Recipients[0].ConversationID
	if ok, err := w.conv.MarkUnread(ctx, w.teacher, conv); err != nil || ok {
		t.Errorf("before any answer: %v, %v; want nothing to mark", ok, err)
	}
	if _, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: w.parent.Phone, To: twoWay, Body: "Będę"}, w.policy()); err != nil {
		t.Fatal(err)
	}
	if err := w.conv.MarkRead(ctx, w.teacher, conv); err != nil {
		t.Fatal(err)
	}
	unread := func(user string) bool {
		t.Helper()
		s, err := w.conv.Summary(ctx, conv, user)
		if err != nil {
			t.Fatal(err)
		}
		return s.Unread
	}
	if err := w.conv.MarkRead(ctx, w.admin, conv); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.conv.MarkUnread(ctx, w.teacher, conv); err != nil || !ok {
		t.Fatalf("MarkUnread() = %v, %v", ok, err)
	}
	if !unread(w.teacher) || unread(w.admin) {
		t.Errorf("unread for the teacher = %v, for the admin = %v; want only the teacher's", unread(w.teacher), unread(w.admin))
	}
	if n, _ := w.conv.UnreadCount(ctx, w.teacher, false); n != 1 {
		t.Errorf("unread count = %d, want 1", n)
	}
}

func TestRefusedStaffReplyProcessedAgain(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	in := w.staffMail(t, stored.Plan.Recipients[0].ConversationID, "Dziękuję")
	in.EventID = w.event(t, "inbound_email")
	exec := func(sql string) {
		t.Helper()
		if _, err := w.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE recipients SET sms_opted_out_at = now(), email_opted_out_at = now()`)
	for i, want := range []int{1, 0} {
		if res, err := w.conv.Receive(ctx, in, w.policy()); !errors.Is(err, conversations.ErrOptedOut) || res.Notified != want {
			t.Fatalf("round %d: %+v, %v; want %d notices", i+1, res, err, want)
		}
	}
	// The reason is gone and an administrator reprocesses the event: it goes out.
	exec(`UPDATE recipients SET sms_opted_out_at = NULL, email_opted_out_at = NULL`)
	res, err := w.conv.Receive(ctx, in, w.policy())
	if err != nil || !res.StaffReply || res.Duplicate {
		t.Fatalf("after the fix: %+v, %v; want the reply passed on", res, err)
	}
	if res, err := w.conv.Receive(ctx, in, w.policy()); err != nil || !res.Duplicate {
		t.Errorf("once more: %+v, %v; want a duplicate", res, err)
	}
}

// A simulated answer must come back to the conversation it was made for, also
// when the school has no 2WAY number and SMS go out under a sender name.
func TestSimulationAddressesSMS(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	conv := stored.Plan.Recipients[0].ConversationID
	for _, tc := range []struct{ sentFrom, defaultFrom, wantTo string }{
		{twoWay, "SZKOLA", twoWay},
		{"SZKOLA", "SZKOLA", ""},
		{"SZKOLA", twoWay, ""},
	} {
		if _, err := w.pool.Exec(ctx, `UPDATE deliveries SET from_address = $1 WHERE channel = 'sms'`, tc.sentFrom); err != nil {
			t.Fatal(err)
		}
		from, to, err := w.conv.SimulationAddresses(ctx, conv, providers.ChannelSMS, conversations.SendDefaults{SMSFrom: tc.defaultFrom})
		if err != nil || from != w.parent.Phone || to != tc.wantTo {
			t.Errorf("%+v: from %q to %q, %v", tc, from, to, err)
			continue
		}
		res, err := w.conv.Receive(ctx, conversations.Inbound{Channel: providers.ChannelSMS, From: from, To: to, Body: "Będę"}, w.policy())
		if err != nil || res.ConversationID != conv {
			t.Errorf("%+v: answer went to %q, %v; want %q", tc, res.ConversationID, err, conv)
		}
	}
}

// The e-mail and the SMS carry the reply byte for byte, spaces around included.
func TestReplyBodyIsNotReformatted(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	conv := stored.Plan.Recipients[0].ConversationID
	const body = "  Dziękuję.\n\nDo zobaczenia \n"
	in := conversations.ReplyInput{
		ConversationID: conv, AuthorID: w.teacher, Body: body, Defaults: w.policy().Defaults,
		Channels: []providers.Channel{providers.ChannelEmail, providers.ChannelSMS},
	}
	msg, _, err := w.conv.Reply(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := w.pool.QueryRow(ctx, `SELECT body FROM messages WHERE id = $1`, msg.ID).Scan(&got); err != nil || got != body {
		t.Errorf("stored body = %q, %v; want %q", got, err, body)
	}
	in.Body = " \n "
	if _, _, err := w.conv.Reply(ctx, in); !errors.Is(err, conversations.ErrEmptyBody) {
		t.Errorf("blank reply: %v, want ErrEmptyBody", err)
	}
}

// Repeating a reply by another channel must not pretend it went that way.
func TestReplyKeyCoversTheChannel(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	b := w.campaign(t, w.teacher)
	stored, _ := w.camp.Batch(ctx, b.ID)
	in := conversations.ReplyInput{
		ConversationID: stored.Plan.Recipients[0].ConversationID, AuthorID: w.teacher, Body: "Dobrze.",
		IdempotencyKey: "00000000-0000-4000-8000-0000000000aa", Defaults: w.policy().Defaults,
		Channels: []providers.Channel{providers.ChannelSMS},
	}
	first, _, err := w.conv.Reply(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		channels []providers.Channel
		wantErr  error
	}{
		{"same channel", []providers.Channel{providers.ChannelSMS}, nil},
		{"any channel", nil, nil},
		{"another channel", []providers.Channel{providers.ChannelEmail}, conversations.ErrIdempotencyConflict},
		{"one more channel", []providers.Channel{providers.ChannelEmail, providers.ChannelSMS}, conversations.ErrIdempotencyConflict},
	} {
		in.Channels = tc.channels
		msg, replayed, err := w.conv.Reply(ctx, in)
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.wantErr)
		}
		if tc.wantErr == nil && (!replayed || msg.ID != first.ID) {
			t.Errorf("%s: replayed = %v, message %q; want %q again", tc.name, replayed, msg.ID, first.ID)
		}
	}
}

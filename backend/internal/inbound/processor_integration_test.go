//go:build integration

package inbound_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/campaigns"
	"github.com/Marc3usz/DoYouSend/backend/internal/conversations"
	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/inbound"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
	"github.com/Marc3usz/DoYouSend/backend/internal/recipients"
)

const (
	twoWay       = "+48500100199"
	replyDomain  = "odp.szkola.example.test"
	signatureKey = "test-signature-key"
	smsToken     = "sms-inbound-token"
	emailToken   = "email-inbound-token"
)

type env struct {
	pool      *pgxpool.Pool
	store     *inbound.PGStore
	proc      *inbound.Processor
	server    *httptest.Server
	conv      string
	teacher   string
	parent    recipients.Recipient
	sent      int
	spamLimit float64
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.New(t)
	e := &env{pool: pool, store: inbound.NewPGStore(pool)}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, full_name, role, password_hash)
		VALUES ('nauczyciel@szkola.example.test', 'Anna Testowa', 'sender', 'x') RETURNING id::text`).Scan(&e.teacher); err != nil {
		t.Fatal(err)
	}
	e.parent = recipients.Recipient{FirstName: "Jan", LastName: "Kowalski", Type: recipients.TypeParent,
		Email: "rodzic1@example.test", Phone: "+48500100101"}
	if err := pool.QueryRow(ctx, `INSERT INTO recipients (first_name, last_name, email, phone, type)
		VALUES ($1, $2, $3, $4, 'parent') RETURNING id::text`, e.parent.FirstName, e.parent.LastName,
		e.parent.Email, e.parent.Phone).Scan(&e.parent.ID); err != nil {
		t.Fatal(err)
	}
	plan := campaigns.NewPlan("Zebranie", "Zebranie w piątek.", []groups.Resolved{{Recipient: e.parent}})
	plan.From = providers.Address{Email: "sekretariat@szkola.example.test", Name: "Szkoła"}
	b, err := campaigns.NewPGStore(pool).CreateBatch(ctx, campaigns.Batch{
		Subject: "Zebranie", Body: "Zebranie w piątek.", CreatedBy: e.teacher, SenderKind: "shared",
		Channels: []providers.Channel{providers.ChannelEmail, providers.ChannelSMS},
		Policy: campaigns.ReplyPolicy{AllowReplies: true, Routing: campaigns.RouteAppOnly, Notify: campaigns.NotifyNone,
			ReplyDomain: replyDomain, SMSFrom: twoWay, SMSTwoWay: true, EmailProvider: "sendgrid", SMSProvider: "smsplanet"},
		Plan: plan,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pretend the outbox sent everything; the SMS got the gateway's ID.
	if _, err := pool.Exec(ctx, `UPDATE deliveries SET status = 'sent', sent_at = clock_timestamp(),
		provider_message_id = CASE channel WHEN 'sms' THEN 'planet-1' ELSE 'sg-1' END WHERE status = 'queued'`); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT c.id::text FROM conversations c JOIN messages m ON m.conversation_id = c.id
		WHERE m.campaign_id = $1 LIMIT 1`, b.ID).Scan(&e.conv); err != nil {
		t.Fatal(err)
	}

	policy := conversations.ReceivePolicy{
		ReplyWindowDays: 30, SMSReplyWindowDays: 14, SMSAmbiguous: "last_sender",
		OptOutKeywords: []string{"STOP", "NIE"}, DefaultRouting: "app_only", DefaultNotify: "none",
		AppURL: "https://szkola.example.test",
		Defaults: conversations.SendDefaults{
			EmailFrom:   providers.Address{Email: "no-reply@szkola.example.test", Name: "DoYouSend"},
			ReplyDomain: replyDomain, SMSFrom: twoWay, EmailProvider: "sendgrid", SMSProvider: "smsplanet",
		},
	}
	e.proc = inbound.NewProcessor(e.store, outbox.NewPGStore(pool), conversations.NewPGStore(pool),
		func() inbound.Config { return inbound.Config{Receive: policy, SpamThreshold: e.spamLimit} },
		func() { e.sent++ }, nil)

	intake := inbound.NewIntake(e.store, inbound.Secrets{
		SMSPlanetSignatureKey: func() string { return signatureKey },
		SMSPlanetInboundToken: func() string { return smsToken },
		SendGridEventsKey:     func() string { return "" }, // off: 404
		SendGridInboundToken:  func() string { return emailToken },
	}, func() {}, nil)
	mux := http.NewServeMux()
	intake.Register(mux)
	e.server = httptest.NewServer(mux)
	t.Cleanup(e.server.Close)
	return e
}

func (e *env) post(t *testing.T, path, ctype string, body []byte, hdr map[string]string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, e.server.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", ctype)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

func (e *env) drain(t *testing.T) {
	t.Helper()
	if _, err := e.proc.Once(context.Background()); err != nil {
		t.Fatalf("Once: %v", err)
	}
}

func (e *env) state(t *testing.T, kind string) (state, lastErr string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT state, coalesce(last_error, '') FROM provider_events
		WHERE kind = $1 ORDER BY id DESC LIMIT 1`, kind).Scan(&state, &lastErr); err != nil {
		t.Fatal(err)
	}
	return state, lastErr
}

func TestDeliveryReportMovesTheSMS(t *testing.T) {
	e := setup(t)
	body := []byte(`{"notification":{"messageId":"planet-1","from":"+48500100199","to":"500100101","delivered":"true","parts":"1","deliveryDate":"2026-12-18 10:00:00"}}`)

	if got := e.post(t, "/providers/sms/smsplanet/status", "application/json", body,
		map[string]string{smsplanet.SignatureHeader: "bad"}); got != http.StatusUnauthorized {
		t.Fatalf("bad signature: status %d, want 401", got)
	}
	for range 2 { // a provider repeats; stored once
		if got := e.post(t, "/providers/sms/smsplanet/status", "application/json", body,
			map[string]string{smsplanet.SignatureHeader: smsplanet.Sign(body, signatureKey)}); got != http.StatusOK {
			t.Fatalf("status %d, want 200", got)
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM provider_events`).Scan(&n)
	if n != 1 {
		t.Fatalf("stored %d events, want 1", n)
	}
	e.drain(t)
	if s, _ := e.state(t, inbound.KindStatus); s != "done" {
		t.Fatalf("event state %q, want done", s)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM deliveries WHERE channel = 'sms'`).Scan(&status)
	if status != "delivered" {
		t.Fatalf("sms status %q, want delivered", status)
	}
	if got := e.post(t, "/providers/email/sendgrid/events", "application/json", []byte(`[]`), nil); got != http.StatusNotFound {
		t.Fatalf("disabled endpoint: status %d, want 404", got)
	}
}

func TestEarlyReportIsRetriedThenDead(t *testing.T) {
	e := setup(t)
	e.proc.MaxAttempts = 2
	body := []byte(`{"notification":{"messageId":"planet-unknown","to":"500100101","delivered":"false","deliveryError":"3"}}`)
	e.post(t, "/providers/sms/smsplanet/status", "application/json", body,
		map[string]string{smsplanet.SignatureHeader: smsplanet.Sign(body, signatureKey)})
	e.drain(t)
	if s, why := e.state(t, inbound.KindStatus); s != "retry" || why != "no matching delivery yet" {
		t.Fatalf("after 1st attempt: %q %q", s, why)
	}
	ctx := context.Background()
	_, _ = e.pool.Exec(ctx, `UPDATE provider_events SET next_attempt_at = now()`)
	e.drain(t)
	if s, _ := e.state(t, inbound.KindStatus); s != "dead" {
		t.Fatalf("after 2nd attempt: %q, want dead", s)
	}
	var id int64
	_ = e.pool.QueryRow(ctx, `SELECT id FROM provider_events`).Scan(&id)
	if err := e.store.Reprocess(ctx, id); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.state(t, inbound.KindStatus); s != "pending" {
		t.Fatalf("after reprocess: %q, want pending", s)
	}
}

func TestSMSAnswerLandsInTheThread(t *testing.T) {
	e := setup(t)
	form := url.Values{"from": {"48500100101"}, "to": {"48500100199"}, "text": {"Będę na zebraniu."}}
	if got := e.post(t, "/providers/sms/smsplanet/inbound/wrong", "application/x-www-form-urlencoded",
		[]byte(form.Encode()), nil); got != http.StatusNotFound {
		t.Fatalf("wrong token: status %d, want 404", got)
	}
	if got := e.post(t, "/providers/sms/smsplanet/inbound/"+smsToken, "application/x-www-form-urlencoded",
		[]byte(form.Encode()), nil); got != http.StatusOK {
		t.Fatalf("status %d, want 200", got)
	}
	// The gateway repeats the forward at once: stored once.
	if got := e.post(t, "/providers/sms/smsplanet/inbound/"+smsToken, "application/x-www-form-urlencoded",
		[]byte(form.Encode()), nil); got != http.StatusOK {
		t.Fatalf("repeat: status %d, want 200", got)
	}
	e.drain(t)
	if s, why := e.state(t, inbound.KindInboundSMS); s != "done" {
		t.Fatalf("event %q (%s), want done", s, why)
	}
	var events int
	var payloadGone bool
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*), bool_and(payload IS NULL) FROM provider_events
		WHERE kind = 'inbound_sms'`).Scan(&events, &payloadGone); err != nil {
		t.Fatal(err)
	}
	if events != 1 || !payloadGone {
		t.Errorf("events = %d, payload cleared = %v; want 1 and true", events, payloadGone)
	}
	var body, conv string
	if err := e.pool.QueryRow(context.Background(), `SELECT body, conversation_id::text FROM messages
		WHERE direction = 'in'`).Scan(&body, &conv); err != nil {
		t.Fatal(err)
	}
	if body != "Będę na zebraniu." || conv != e.conv {
		t.Fatalf("message %q in %s, want the answer in %s", body, conv, e.conv)
	}

	// A GET forward with no recognisable fields is kept, dead, for the admin.
	res, err := http.Get(e.server.URL + "/providers/sms/smsplanet/inbound/" + smsToken + "?foo=bar")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	e.drain(t)
	if s, why := e.state(t, inbound.KindInboundSMS); s != "dead" || !strings.Contains(why, "not understood") {
		t.Fatalf("unparseable forward: %q %q, want dead", s, why)
	}
}

func sendgridForm(t *testing.T, raw, spam string) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("email", raw)
	_ = w.WriteField("SPF", "pass")
	_ = w.WriteField("dkim", "{@example.test : pass}")
	_ = w.WriteField("spam_score", spam)
	_ = w.WriteField("envelope", `{"to":["r+x@`+replyDomain+`"],"from":"rodzic1@example.test"}`)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func TestEmailAnswerByTokenSpamAndAutoReply(t *testing.T) {
	e := setup(t)
	e.spamLimit = 5
	var tok string
	if err := e.pool.QueryRow(context.Background(), `SELECT token FROM reply_tokens WHERE conversation_id = $1`, e.conv).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	mail := func(id, extra, text string) string {
		return "From: Jan Kowalski <rodzic1@example.test>\r\nTo: r+" + tok + "@" + replyDomain + "\r\n" +
			"Subject: Re: Zebranie\r\nMessage-ID: <" + id + "@example.test>\r\n" + extra +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" + text + "\r\n"
	}

	ctype, body := sendgridForm(t, mail("a1", "", "Dziękuję, będę.\r\n\r\n> Zebranie w piątek."), "0.1")
	for range 2 { // same Message-ID: stored once
		if got := e.post(t, "/providers/email/sendgrid/inbound/"+emailToken, ctype, body, nil); got != http.StatusOK {
			t.Fatalf("status %d, want 200", got)
		}
	}
	ctype, spam := sendgridForm(t, mail("a2", "", "Kup teraz"), "9.5")
	e.post(t, "/providers/email/sendgrid/inbound/"+emailToken, ctype, spam, nil)
	ctype, auto := sendgridForm(t, mail("a3", "Auto-Submitted: auto-replied\r\n", "Jestem na urlopie."), "0")
	e.post(t, "/providers/email/sendgrid/inbound/"+emailToken, ctype, auto, nil)
	e.drain(t)

	rows, err := e.pool.Query(context.Background(), `SELECT state, coalesce(result_ref, '') FROM provider_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s, ref string
		_ = rows.Scan(&s, &ref)
		if i := strings.Index(ref, ":"); i > 0 && strings.HasPrefix(ref, "message") {
			ref = "message"
		}
		got = append(got, s+"/"+ref)
	}
	want := []string{"done/message", "done/ignored: spam score 9.5", "done/ignored: automatic reply"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
	var stripped string
	if err := e.pool.QueryRow(context.Background(), `SELECT body_stripped FROM messages WHERE direction = 'in'`).Scan(&stripped); err != nil {
		t.Fatal(err)
	}
	if stripped != "Dziękuję, będę." {
		t.Fatalf("stripped body %q", stripped)
	}
}

// A simulated answer is refused once DRY_RUN is off (here: the policy's
// defaults are not dry-run), e.g. when an old one is reprocessed.
func TestSimulatedAnswerOutsideDryRunIsDead(t *testing.T) {
	e := setup(t)
	env := []byte(`{"method":"POST","query":"","body":"` + base64.StdEncoding.EncodeToString([]byte("from=48500100101&text=Tak")) + `"}`)
	if _, _, err := e.store.Insert(context.Background(), inbound.ProviderSimulator, inbound.KindInboundSMS, "sim:1", "", env); err != nil {
		t.Fatal(err)
	}
	e.drain(t)
	if s, why := e.state(t, inbound.KindInboundSMS); s != "dead" || !strings.Contains(why, "outside DRY_RUN") {
		t.Fatalf("simulated event %q (%s), want dead outside DRY_RUN", s, why)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE direction = 'in'`).Scan(&n)
	if n != 0 {
		t.Errorf("answers stored = %d, want none", n)
	}
}

// A teacher sends the copy back without a word of their own: the recipient must
// not get the quoted copy with its internal link.
func TestStaffReplyThatIsAllQuoteIsNotPassedOn(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var tok string
	if err := e.pool.QueryRow(ctx, `SELECT token FROM reply_tokens WHERE conversation_id = $1`, e.conv).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("email", "From: Anna <nauczyciel@szkola.example.test>\r\nTo: r+"+tok+"@"+replyDomain+"\r\nSubject: Re: kopia\r\n"+
		"Message-ID: <q1@szkola.example.test>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
		"> Jan Kowalski odpowiada (SMS):\r\n> Dziękuję\r\n> https://szkola.example.test/skrzynka/1\r\n")
	_ = w.WriteField("dkim", "{@szkola.example.test : pass}")
	_ = w.Close()
	if got := e.post(t, "/providers/email/sendgrid/inbound/"+emailToken, w.FormDataContentType(), buf.Bytes(), nil); got != http.StatusOK {
		t.Fatalf("status %d", got)
	}
	e.drain(t)
	if state, reason := e.state(t, inbound.KindInboundEmail); state != "dead" || !strings.Contains(reason, "empty") {
		t.Errorf("event = %s %q, want dead because of an empty reply", state, reason)
	}
	var replies, notices int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind = 'reply'), count(*) FILTER (WHERE kind = 'notice') FROM messages`).Scan(&replies, &notices); err != nil {
		t.Fatal(err)
	}
	if replies != 0 || notices != 1 || e.sent != 1 {
		t.Errorf("replies = %d, notices = %d, outbox woken %d times; want 0, 1, 1", replies, notices, e.sent)
	}
}

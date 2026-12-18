//go:build integration

package campaigns_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/campaigns"
	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/recipients"
)

// fakeEmail records e-mails; fail decides per address whether a send fails.
type fakeEmail struct {
	mu   sync.Mutex
	sent []providers.Message
	fail func(to string) error
}

func (f *fakeEmail) Send(_ context.Context, m providers.Message) (providers.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		if err := f.fail(m.To); err != nil {
			return providers.Result{}, err
		}
	}
	f.sent = append(f.sent, m)
	return providers.Result{ProviderMessageID: fmt.Sprintf("em-%d", len(f.sent))}, nil
}
func (f *fakeEmail) Channel() providers.Channel { return providers.ChannelEmail }
func (f *fakeEmail) Name() string               { return "testmail" }

// scriptedSMS fails batches according to fail; it hands out one ID per batch.
type scriptedSMS struct {
	mu      sync.Mutex
	batches []providers.SMSBatch
	fail    func(b providers.SMSBatch) error
}

func (s *scriptedSMS) SendSMS(_ context.Context, b providers.SMSBatch) (providers.SMSResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		if err := s.fail(b); err != nil {
			return providers.SMSResult{}, err
		}
	}
	s.batches = append(s.batches, b)
	return providers.SMSResult{ProviderMessageID: fmt.Sprintf("sms-%d", len(s.batches)), Parts: 1}, nil
}
func (s *scriptedSMS) MaxBatch() int { return 100 }
func (s *scriptedSMS) Name() string  { return "testsms" }

type senders struct {
	email providers.EmailSender
	sms   providers.SMSSender
}

func (s senders) Email() providers.EmailSender { return s.email }
func (s senders) SMS() providers.SMSSender     { return s.sms }

type fixture struct {
	pool   *pgxpool.Pool
	store  *campaigns.PGStore
	queue  *outbox.PGStore
	author string
	people []recipients.Recipient
}

func newFixture(t *testing.T, n int) fixture {
	t.Helper()
	pool := dbtest.New(t)
	ctx := context.Background()
	var author string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, full_name, role, password_hash)
		VALUES ('nauczyciel@example.test', 'Anna Testowa', 'sender', 'x') RETURNING id::text`).Scan(&author); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var people []recipients.Recipient
	for i := 0; i < n; i++ {
		r := recipients.Recipient{
			FirstName: "Jan", LastName: fmt.Sprintf("Kowalski%d", i), Type: recipients.TypeParent,
			Email: fmt.Sprintf("rodzic%d@example.test", i), Phone: fmt.Sprintf("+485001001%02d", i),
		}
		if err := pool.QueryRow(ctx, `INSERT INTO recipients (first_name, last_name, email, phone, type)
			VALUES ($1, $2, $3, $4, 'parent') RETURNING id::text`, r.FirstName, r.LastName, r.Email, r.Phone).Scan(&r.ID); err != nil {
			t.Fatalf("insert recipient: %v", err)
		}
		people = append(people, r)
	}
	return fixture{pool: pool, store: campaigns.NewPGStore(pool), queue: outbox.NewPGStore(pool), author: author, people: people}
}

func (f fixture) create(t *testing.T, channels []providers.Channel, policy campaigns.ReplyPolicy) campaigns.Batch {
	t.Helper()
	list := make([]groups.Resolved, len(f.people))
	for i, p := range f.people {
		list[i] = groups.Resolved{Recipient: p}
	}
	plan := campaigns.NewPlan("Zebranie", "Dzień dobry {imie}, zebranie w piątek.", list, channels...)
	plan.From = providers.Address{Email: "sekretariat@szkola.example.test", Name: "Szkoła"}
	if policy.Routing == "" {
		policy.Routing, policy.Notify = campaigns.RouteAppAndMailbox, campaigns.NotifyNone
	}
	policy.EmailProvider, policy.SMSProvider = "testmail", "testsms"
	if policy.SMSFrom == "" {
		policy.SMSFrom = "+48500100199"
	}
	b, err := f.store.CreateBatch(context.Background(), campaigns.Batch{
		Subject: "Zebranie", Body: "Dzień dobry {imie}, zebranie w piątek.", CreatedBy: f.author,
		Status: campaigns.BatchRunning, Channels: channels, SenderKind: "shared", Policy: policy, Plan: plan,
	})
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	return b
}

func drain(t *testing.T, w *outbox.Worker) {
	t.Helper()
	for _, ch := range []providers.Channel{providers.ChannelEmail, providers.ChannelSMS} {
		for i := 0; i < 20; i++ {
			n, err := w.Once(context.Background(), ch)
			if err != nil {
				t.Fatalf("Once(%s) error = %v", ch, err)
			}
			if n == 0 {
				break
			}
		}
	}
}

func TestCampaignSendsThroughOutbox(t *testing.T) {
	f := newFixture(t, 3)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelEmail, providers.ChannelSMS},
		campaigns.ReplyPolicy{AllowReplies: true, ReplyDomain: "odp.szkola.example.test"})
	if b.Status != campaigns.BatchRunning {
		t.Fatalf("status after create = %s, want running", b.Status)
	}
	stored, err := f.store.Batch(ctx, b.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if len(stored.Plan.Recipients) != 3 || stored.Plan.Recipients[0].ConversationID == "" {
		t.Fatalf("stored recipients = %+v", stored.Plan.Recipients)
	}

	mail, text := &fakeEmail{}, &scriptedSMS{}
	w := outbox.New(f.queue, senders{mail, text}, outbox.Config{}, nil)
	drain(t, w)

	if len(mail.sent) != 3 {
		t.Fatalf("e-mails sent = %d, want 3", len(mail.sent))
	}
	m := mail.sent[0]
	if m.MessageID == "" || m.ReplyTo.Email == "" || m.ReplyTo.Email[:2] != "r+" {
		t.Errorf("e-mail threading = MessageID %q ReplyTo %q, want our Message-ID and a token Reply-To", m.MessageID, m.ReplyTo.Email)
	}
	if m.From.Email != "sekretariat@szkola.example.test" {
		t.Errorf("From = %q", m.From.Email)
	}
	// Same body and sender for everyone: one SMS request for three numbers.
	if len(text.batches) != 1 || len(text.batches[0].To) != 3 {
		t.Fatalf("sms batches = %+v, want one request with 3 numbers", text.batches)
	}
	if text.batches[0].Body != m.Body {
		t.Errorf("sms body %q != e-mail body %q (rule 4)", text.batches[0].Body, m.Body)
	}

	got, _ := f.store.Batch(ctx, b.ID)
	if got.Status != campaigns.BatchDone || got.FinishedAt.IsZero() {
		t.Errorf("after sending status = %s finished %v, want done", got.Status, got.FinishedAt)
	}

	// A delivery report for one SMS: matched by (message id, number).
	matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{
		Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "sms-1",
		To: f.people[1].Phone, Status: providers.StatusFailed, ErrorCode: "smsplanet_dlr_9", Detail: "delivery failed",
	})
	if err != nil || !matched {
		t.Fatalf("ApplyStatus() = %v, %v; want matched", matched, err)
	}
	// The same report again is matched and changes nothing.
	if matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{
		Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "sms-1",
		To: f.people[1].Phone, Status: providers.StatusFailed,
	}); err != nil || !matched {
		t.Fatalf("repeated ApplyStatus() = %v, %v", matched, err)
	}
	// A report for an ID we do not know yet is unmatched (the processor retries it).
	if matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{
		Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "sms-999", To: f.people[0].Phone,
		Status: providers.StatusDelivered,
	}); err != nil || matched {
		t.Fatalf("ApplyStatus(unknown id) = %v, %v; want unmatched", matched, err)
	}
	got, _ = f.store.Batch(ctx, b.ID)
	if got.Status != campaigns.BatchDoneWithErrors {
		t.Errorf("status after failed report = %s, want done_with_errors", got.Status)
	}
	if r, u := got.Plan.RetryCounts(); r != 1 || u != 0 {
		t.Errorf("RetryCounts() = %d, %d; want 1, 0", r, u)
	}

	// Retry sends only the failed SMS again.
	if _, err := f.store.RequeueFailed(ctx, b.ID, false); err != nil {
		t.Fatalf("RequeueFailed() error = %v", err)
	}
	drain(t, w)
	if len(text.batches) != 2 || len(text.batches[1].To) != 1 || text.batches[1].To[0] != f.people[1].Phone {
		t.Errorf("retry batches = %+v, want only the failed number", text.batches)
	}
	if len(mail.sent) != 3 {
		t.Errorf("retry sent %d e-mails, want none again", len(mail.sent)-3)
	}
	got, _ = f.store.Batch(ctx, b.ID)
	if got.Status != campaigns.BatchDone || got.RetryCount != 1 {
		t.Errorf("after retry status = %s retries = %d", got.Status, got.RetryCount)
	}
	if _, err := f.store.RequeueFailed(ctx, b.ID, false); !errors.Is(err, campaigns.ErrNoFailedDeliveries) {
		t.Errorf("second RequeueFailed() error = %v, want ErrNoFailedDeliveries", err)
	}
}

func TestPermanentBatchFailureSplitsIntoSingleSends(t *testing.T) {
	f := newFixture(t, 3)
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	bad := f.people[2].Phone
	text := &scriptedSMS{fail: func(b providers.SMSBatch) error {
		for _, to := range b.To {
			if to == bad {
				return providers.Classified(providers.ClassPermanent, "smsplanet_no_recipients", errors.New("106"))
			}
		}
		return nil
	}}
	w := outbox.New(f.queue, senders{&fakeEmail{}, text}, outbox.Config{}, nil)
	drain(t, w)
	if len(text.batches) != 2 {
		t.Fatalf("successful sends = %d, want the two good numbers on their own", len(text.batches))
	}
	var failed int
	if err := f.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM deliveries WHERE status = 'failed' AND to_address = $1`, bad).Scan(&failed); err != nil || failed != 1 {
		t.Errorf("failed deliveries for the bad number = %d, %v; want 1", failed, err)
	}
}

func TestConcurrentWorkersSendEachDeliveryOnce(t *testing.T) {
	f := newFixture(t, 12)
	f.create(t, []providers.Channel{providers.ChannelEmail}, campaigns.ReplyPolicy{})
	mail := &fakeEmail{}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := outbox.New(f.queue, senders{mail, &scriptedSMS{}}, outbox.Config{EmailClaim: 2}, nil)
			for {
				n, err := w.Once(context.Background(), providers.ChannelEmail)
				if err != nil {
					t.Errorf("Once() error = %v", err)
					return
				}
				if n == 0 {
					return
				}
			}
		}()
	}
	wg.Wait()
	seen := map[string]int{}
	for _, m := range mail.sent {
		seen[m.DeliveryID]++
	}
	if len(mail.sent) != 12 || len(seen) != 12 {
		t.Errorf("sent %d e-mails to %d deliveries, want 12 each once", len(mail.sent), len(seen))
	}
}

func TestConfigErrorPausesChannel(t *testing.T) {
	f := newFixture(t, 2)
	ctx := context.Background()
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	text := &scriptedSMS{fail: func(providers.SMSBatch) error {
		return providers.Classified(providers.ClassConfig, "smsplanet_funds", errors.New("109"))
	}}
	w := outbox.New(f.queue, senders{&fakeEmail{}, text}, outbox.Config{BaseBackoff: time.Millisecond}, nil)
	drain(t, w)
	pauses, err := f.queue.Pauses(ctx)
	if err != nil || len(pauses) != 1 || pauses[0].ReasonCode != "smsplanet_funds" {
		t.Fatalf("Pauses() = %+v, %v; want sms paused for funds", pauses, err)
	}
	var queued int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE status = 'queued'`).Scan(&queued)
	if queued != 2 {
		t.Errorf("queued after config error = %d, want both waiting", queued)
	}
	time.Sleep(5 * time.Millisecond)
	if n, _ := w.Once(ctx, providers.ChannelSMS); n != 0 {
		t.Errorf("paused channel claimed %d jobs", n)
	}
	text.fail = nil
	if ok, err := f.queue.Resume(ctx, providers.ChannelSMS); !ok || err != nil {
		t.Fatalf("Resume() = %v, %v", ok, err)
	}
	drain(t, w)
	if len(text.batches) != 1 || len(text.batches[0].To) != 2 {
		t.Errorf("after resume batches = %+v", text.batches)
	}
}

func TestExpiredLeaseBecomesUnknownAndLateReportResolvesIt(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelEmail}, campaigns.ReplyPolicy{})
	jobs, err := f.queue.Claim(ctx, providers.ChannelEmail, 10, time.Millisecond, "crashed")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("Claim() = %d jobs, %v", len(jobs), err)
	}
	time.Sleep(10 * time.Millisecond)
	if n, err := f.queue.ExpireLeases(ctx); err != nil || n != 1 {
		t.Fatalf("ExpireLeases() = %d, %v; want 1", n, err)
	}
	got, _ := f.store.Batch(ctx, b.ID)
	d := got.Plan.Recipients[0].Deliveries[0]
	if d.Status != campaigns.StatusUnknown || got.Status != campaigns.BatchDoneWithErrors {
		t.Fatalf("after lease expiry delivery %s campaign %s", d.Status, got.Status)
	}
	if r, u := got.Plan.RetryCounts(); r != 0 || u != 1 {
		t.Errorf("RetryCounts() = %d, %d; want 0, 1", r, u)
	}
	// SendGrid echoes our delivery ID: a late "delivered" settles the doubt.
	if matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{
		Provider: "testmail", Channel: providers.ChannelEmail, DeliveryID: jobs[0].DeliveryID, Status: providers.StatusDelivered,
	}); err != nil || !matched {
		t.Fatalf("ApplyStatus() = %v, %v", matched, err)
	}
	got, _ = f.store.Batch(ctx, b.ID)
	if got.Status != campaigns.BatchDone {
		t.Errorf("after late report campaign = %s, want done", got.Status)
	}
}

func TestIdempotencyKeyIsUniquePerAuthor(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	key := "6f1c2d3e-4b5a-4c6d-8e7f-001122334455"
	list := []groups.Resolved{{Recipient: f.people[0]}}
	mk := func() campaigns.Batch {
		return campaigns.Batch{Subject: "S", Body: "B", CreatedBy: f.author, IdempotencyKey: key, SenderKind: "shared",
			Channels: []providers.Channel{providers.ChannelSMS},
			Policy:   campaigns.ReplyPolicy{Routing: campaigns.RouteAppOnly, Notify: campaigns.NotifyNone, SMSFrom: "SZKOLA"},
			Plan:     campaigns.NewPlan("S", "B", list, providers.ChannelSMS)}
	}
	if _, err := f.store.CreateBatch(ctx, mk()); err != nil {
		t.Fatalf("first CreateBatch() error = %v", err)
	}
	if _, err := f.store.CreateBatch(ctx, mk()); !errors.Is(err, campaigns.ErrDuplicateKey) {
		t.Fatalf("second CreateBatch() error = %v, want ErrDuplicateKey", err)
	}
	if b, err := f.store.BatchByKey(ctx, f.author, key); err != nil || len(b.Plan.Recipients) != 1 {
		t.Errorf("BatchByKey() = %+v, %v", b, err)
	}
	// A second campaign to the same person continues the same conversation.
	second := mk()
	second.IdempotencyKey = ""
	b2, err := f.store.CreateBatch(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := f.store.BatchByKey(ctx, f.author, key)
	b2, _ = f.store.Batch(ctx, b2.ID)
	if b1.Plan.Recipients[0].ConversationID != b2.Plan.Recipients[0].ConversationID {
		t.Errorf("conversations %s and %s, want the same open one", b1.Plan.Recipients[0].ConversationID, b2.Plan.Recipients[0].ConversationID)
	}
	if b2.Policy.SMSTwoWay {
		t.Error("alphanumeric sender read back as two-way")
	}
}

// The e-mail and the SMS worker finish one campaign's deliveries at the same
// time. The second must see what the first committed, or the campaign stays
// running for good (found in a smoke run). Deterministic: the first finish is
// held open while the second starts.
func TestParallelChannelFinishesCompleteTheCampaign(t *testing.T) {
	f := newFixture(t, 2)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelEmail, providers.ChannelSMS}, campaigns.ReplyPolicy{})
	mails, err := f.queue.Claim(ctx, providers.ChannelEmail, 10, time.Minute, "w1")
	if err != nil || len(mails) != 2 {
		t.Fatalf("Claim(email) = %d, %v", len(mails), err)
	}
	texts, err := f.queue.Claim(ctx, providers.ChannelSMS, 10, time.Minute, "w2")
	if err != nil || len(texts) != 2 {
		t.Fatalf("Claim(sms) = %d, %v", len(texts), err)
	}

	// Worker 1 records its e-mails and refreshes the campaign, not committed yet.
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET status = 'sent', sent_at = now(), locked_until = NULL, locked_by = NULL WHERE channel = 'email'`); err != nil {
		t.Fatal(err)
	}
	if err := outbox.RefreshCampaigns(ctx, tx, []string{b.ID}); err != nil {
		t.Fatal(err)
	}

	// Worker 2 finishes the SMS meanwhile.
	done := make(chan error, 1)
	go func() {
		out := make([]outbox.Outcome, len(texts))
		for i, j := range texts {
			out[i] = outbox.Outcome{DeliveryID: j.DeliveryID, CampaignID: j.CampaignID, Provider: "testsms",
				Status: providers.StatusSent, ProviderMessageID: "sms-1", Parts: 1}
		}
		done <- f.queue.Finish(ctx, providers.ChannelSMS, out)
	}()
	time.Sleep(200 * time.Millisecond) // let worker 2 reach the campaign
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Finish(sms) error = %v", err)
	}
	got, err := f.store.Batch(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaigns.BatchDone || got.FinishedAt.IsZero() {
		t.Errorf("campaign = %s (finished %v), want done", got.Status, got.FinishedAt)
	}
}

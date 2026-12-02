//go:build integration

package delivery

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

const (
	pgBoth  = "00000000-0000-4000-8000-000000000001"
	pgEmail = "00000000-0000-4000-8000-000000000002"
	pgSMS   = "00000000-0000-4000-8000-000000000003"
	pgNone  = "00000000-0000-4000-8000-000000000004"
)

// newPGStore returns a PGStore over a migrated schema holding the sender and the
// fictional recipients the test plans use.
func newPGStore(t *testing.T) (*PGStore, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.New(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, full_name, role, password_hash)
		VALUES ($1, 'nadawca@example.test', 'Nadawca Testowy', 'sender', 'x')`, userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	// Names as in testPlan: the store reads them from recipients.
	names := []string{"Anna", "Jan", "", "Ewa"}
	for i, id := range []string{pgBoth, pgEmail, pgSMS, pgNone} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO recipients (id, first_name, last_name, phone, type)
			VALUES ($1, $2, 'Testowy', $3, 'parent')`, id, names[i], "+4850010010"+string(rune('1'+i))); err != nil {
			t.Fatalf("insert recipient %s: %v", id, err)
		}
	}
	return NewPGStore(pool), pool
}

func testPlan() Plan {
	p := NewPlan("Zebranie", "Czesc {{imie}}", []groups.Resolved{
		resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
		resolved(pgEmail, "Jan", "jan@example.test", ""),
		resolved(pgSMS, "", "", "+48500100103"), // no first name: deliveries fail at planning
		resolved(pgNone, "Ewa", "", ""),
	})
	p.From = providers.Address{Email: "dyrektor@example.test", Name: "Dyrektor Szkoły"}
	p.ReplyTo = providers.Address{Email: "sekretariat@example.test"}
	return p
}

func testBatch() Batch {
	plan := testPlan()
	parts := plan.smsParts()
	return Batch{
		Subject:       "Zebranie",
		Body:          "Czesc {{imie}}",
		CreatedBy:     userID,
		CreatedByName: "Nadawca Testowy",
		Groups:        []GroupRef{{ID: groupID, Name: "Rodzice uczniów klasy 3A"}},
		RecipientIDs:  []string{pgEmail},
		Status:        BatchRunning,
		Channels:      []providers.Channel{providers.ChannelEmail, providers.ChannelSMS},
		SMSParts:      parts,
		CostMilli:     int64(parts) * 65, // 0.065 zł a part: needs the third decimal
		Plan:          plan,
	}
}

// outcome returns plan with every pending delivery set to status.
func outcome(plan Plan, status Status) Plan {
	out := plan.clone()
	for i, r := range out.Recipients {
		for j, d := range r.Deliveries {
			if d.Status == StatusPending {
				d.Status, d.Attempts, d.ProviderMessageID = status, 1, "msg-"+r.RecipientID+"-"+string(d.Channel)
				out.Recipients[i].Deliveries[j] = d
			}
		}
	}
	return out
}

func TestPGStoreCreateAndReadBatch(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	want := testBatch()

	created, err := store.CreateBatch(ctx, want)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	if !groups.IsValidID(created.ID) || created.CreatedAt.IsZero() {
		t.Fatalf("CreateBatch() = ID %q, CreatedAt %v; want both set", created.ID, created.CreatedAt)
	}

	got, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	want.ID, want.CreatedAt, want.Counts = created.ID, got.CreatedAt, want.Plan.Counts()
	if !reflect.DeepEqual(created.Counts, want.Counts) || created.CreatedByName != want.CreatedByName {
		t.Errorf("CreateBatch() counts %+v, sender %q", created.Counts, created.CreatedByName)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Batch() =\n%+v\nwant\n%+v", got, want)
	}
	if !got.Plan.Recipients[3].Unreachable || got.Plan.Recipients[2].Body != "" {
		t.Errorf("unreachable / unrendered recipients not kept: %+v", got.Plan.Recipients)
	}
}

func TestPGStoreBatchWithoutGroupsOrHandPicked(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	b := testBatch()
	b.Groups, b.RecipientIDs = nil, nil

	created, err := store.CreateBatch(ctx, b)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	got, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if len(got.Groups) != 0 || len(got.RecipientIDs) != 0 {
		t.Errorf("Batch() groups %v, recipient IDs %v; want none", got.Groups, got.RecipientIDs)
	}
}

func TestPGStoreBatchWithExcludedRecipients(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	b := testBatch()
	b.ExcludedRecipientIDs = []string{pgSMS}

	created, err := store.CreateBatch(ctx, b)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	got, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if !reflect.DeepEqual(got.ExcludedRecipientIDs, []string{pgSMS}) {
		t.Errorf("Batch() excluded recipient IDs %v; want [%s]", got.ExcludedRecipientIDs, pgSMS)
	}
}

func TestPGStoreCreateBatchIsAtomic(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()
	b := testBatch()
	b.Plan.Recipients[1].RecipientID = "00000000-0000-4000-8000-0000000000ff" // no such recipient

	if _, err := store.CreateBatch(ctx, b); err == nil {
		t.Fatal("CreateBatch() error = nil; want the foreign key violation")
	}
	var batches int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM message_batches`).Scan(&batches); err != nil || batches != 0 {
		t.Errorf("message_batches rows = %d, %v; want 0 after a failed create", batches, err)
	}
}

func TestPGStoreSaveOutcome(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	created, err := store.CreateBatch(ctx, testBatch())
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}

	sent := outcome(created.Plan, StatusSent)
	if err := store.SaveOutcome(ctx, created.ID, sent); err != nil {
		t.Fatalf("SaveOutcome() error = %v", err)
	}
	got, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if !reflect.DeepEqual(got.Plan, sent) {
		t.Errorf("plan after save =\n%+v\nwant\n%+v", got.Plan, sent)
	}
	// One recipient was unreachable and one could not be rendered.
	if got.Status != BatchDoneWithErrors || got.FinishedAt.IsZero() {
		t.Errorf("batch = %s finished %v; want done_with_errors with FinishedAt", got.Status, got.FinishedAt)
	}

	// A repeated save keeps the moment the batch first finished.
	if err := store.SaveOutcome(ctx, created.ID, sent); err != nil {
		t.Fatalf("second SaveOutcome() error = %v", err)
	}
	again, _ := store.Batch(ctx, created.ID)
	if !again.FinishedAt.Equal(got.FinishedAt) {
		t.Errorf("FinishedAt moved from %v to %v", got.FinishedAt, again.FinishedAt)
	}
}

func TestPGStoreSaveOutcomeStaysRunning(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	created, err := store.CreateBatch(ctx, testBatch())
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	// Interrupted mid-call: the outcome is unknown until a delivery report comes.
	if err := store.SaveOutcome(ctx, created.ID, outcome(created.Plan, StatusSending)); err != nil {
		t.Fatalf("SaveOutcome() error = %v", err)
	}
	got, _ := store.Batch(ctx, created.ID)
	if got.Status != BatchRunning || !got.FinishedAt.IsZero() {
		t.Errorf("batch = %s finished %v; want running, not finished", got.Status, got.FinishedAt)
	}
}

func TestPGStoreSaveOutcomeKeepsNewerReport(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()
	created, err := store.CreateBatch(ctx, testBatch())
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	// A delivery report lands before the dispatcher's outcome is saved.
	if _, err := pool.Exec(ctx, `
		UPDATE deliveries d SET status = 'delivered', provider_message_id = 'dlr-1'
		FROM batch_recipients br
		WHERE d.batch_recipient_id = br.id AND br.recipient_id = $1 AND d.channel = 'sms'`, pgBoth); err != nil {
		t.Fatalf("simulate report: %v", err)
	}

	if err := store.SaveOutcome(ctx, created.ID, outcome(created.Plan, StatusSent)); err != nil {
		t.Fatalf("SaveOutcome() error = %v", err)
	}
	got, _ := store.Batch(ctx, created.ID)
	for _, d := range got.Plan.Recipients[0].Deliveries {
		switch d.Channel {
		case providers.ChannelSMS:
			if d.Status != StatusDelivered || d.ProviderMessageID != "dlr-1" {
				t.Errorf("sms = %s %q; want the delivered report kept", d.Status, d.ProviderMessageID)
			}
		case providers.ChannelEmail:
			if d.Status != StatusSent {
				t.Errorf("email = %s; want sent", d.Status)
			}
		}
	}
}

func TestPGStoreUnknownBatch(t *testing.T) {
	store, _ := newPGStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, id := range []string{"00000000-0000-4000-8000-0000000000ee", "not-a-uuid"} {
		if _, err := store.Batch(ctx, id); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("Batch(%q) error = %v; want ErrBatchNotFound", id, err)
		}
		if err := store.SaveOutcome(ctx, id, Plan{}); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("SaveOutcome(%q) error = %v; want ErrBatchNotFound", id, err)
		}
		if err := store.SaveDelivery(ctx, id, pgBoth, Delivery{Channel: providers.ChannelSMS, Status: StatusSent}); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("SaveDelivery(%q, validRec) error = %v; want ErrBatchNotFound", id, err)
		}
		if err := store.SaveDelivery(ctx, id, "not-a-uuid", Delivery{Channel: providers.ChannelSMS, Status: StatusSent}); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("SaveDelivery(%q, invalidRec) error = %v; want ErrBatchNotFound", id, err)
		}
	}
}

func TestPGStoreWithService(t *testing.T) {
	store, _ := newPGStore(t)
	sms := &scriptedSender{channel: providers.ChannelSMS}
	res := groups.Resolution{Recipients: []groups.Resolved{
		resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
		resolved(pgSMS, "Ola", "", "+48500100103"),
	}}
	svc := newTestService(t, res, store, sms)

	sent, err := svc.Send(context.Background(), validDraft())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	got, err := store.Batch(context.Background(), sent.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if got.Status != BatchDone || len(got.Groups) != 2 || got.CostMilli != int64(got.SMSParts)*65 {
		t.Errorf("stored batch = %s, groups %v, cost %d for %d parts", got.Status, got.Groups, got.CostMilli, got.SMSParts)
	}
}

func TestPGStoreInterruptedDispatchLeavesProgress(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()

	// Batch with two recipients: pgSMS and pgEmail
	res := groups.Resolution{Recipients: []groups.Resolved{
		resolved(pgSMS, "Ola", "", "+48500100103"),
		resolved(pgEmail, "Jan", "jan@example.test", ""),
	}}
	plan := NewPlan("Zebranie", "Czesc {{imie}}", res.Recipients)
	created, err := store.CreateBatch(ctx, Batch{
		Subject:   "Zebranie",
		Body:      "Czesc {{imie}}",
		CreatedBy: userID,
		Status:    BatchRunning,
		Plan:      plan,
		CostMilli: 65,
	})
	if err != nil {
		t.Fatalf("CreateBatch error = %v", err)
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	sms := &scriptedSender{
		channel: providers.ChannelSMS,
		onSend: func() {
			// Interrupt dispatch right after first message is dispatched
			cancel()
		},
	}
	email := &scriptedSender{channel: providers.ChannelEmail}
	d, _ := newTestDispatcher(t, DefaultRetryPolicy(), sms, email)

	obs := ObserverFunc(func(obsCtx context.Context, recipientID string, del Delivery) error {
		return store.SaveDelivery(context.WithoutCancel(obsCtx), created.ID, recipientID, del)
	})

	_, _ = d.DispatchWithObserver(cancelCtx, created.Plan, obs)

	// Check DB: first delivery must be sent with provider_message_id, second must remain pending with NULL
	var smsStatus string
	var smsMsgID *string
	err = pool.QueryRow(ctx, `
		SELECT d.status, d.provider_message_id
		FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'sms'`,
		created.ID, pgSMS).Scan(&smsStatus, &smsMsgID)
	if err != nil {
		t.Fatalf("query sms delivery: %v", err)
	}
	if smsStatus != "sent" || smsMsgID == nil || *smsMsgID == "" {
		t.Errorf("first delivery status = %q, msgID = %v; want 'sent' with provider_message_id", smsStatus, smsMsgID)
	}

	var emailStatus string
	var emailMsgID *string
	err = pool.QueryRow(ctx, `
		SELECT d.status, d.provider_message_id
		FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'email'`,
		created.ID, pgEmail).Scan(&emailStatus, &emailMsgID)
	if err != nil {
		t.Fatalf("query email delivery: %v", err)
	}
	if emailStatus != "pending" || emailMsgID != nil {
		t.Errorf("second delivery status = %q, msgID = %v; want 'pending' with nil provider_message_id", emailStatus, emailMsgID)
	}
}

func TestPGStore_DLRDuringDispatchEndsDelivered(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()

	res := groups.Resolution{Recipients: []groups.Resolved{
		resolved(pgSMS, "Ola", "", "+48500100103"),
	}}
	plan := NewPlan("Zebranie", "Czesc {{imie}}", res.Recipients)
	created, err := store.CreateBatch(ctx, Batch{
		Subject:   "Zebranie",
		Body:      "Czesc {{imie}}",
		CreatedBy: userID,
		Status:    BatchRunning,
		Plan:      plan,
		CostMilli: 65,
	})
	if err != nil {
		t.Fatalf("CreateBatch error = %v", err)
	}

	consumer := providers.NewPGDeliveryReportConsumer(pool, nil)
	expectedMsgID := "sms-" + pgSMS

	sms := &scriptedSender{
		channel: providers.ChannelSMS,
		onSend: func() {
			// Simulate DLR callback arriving in the middle of provider call / dispatch
			report := providers.DeliveryReport{
				ProviderMessageID: expectedMsgID,
				Channel:           providers.ChannelSMS,
				Status:            providers.StatusDelivered,
			}
			if err := consumer.ConsumeDeliveryReports(ctx, []providers.DeliveryReport{report}); err != nil {
				t.Fatalf("ConsumeDeliveryReports during dispatch failed: %v", err)
			}
		},
	}
	d, _ := newTestDispatcher(t, DefaultRetryPolicy(), sms)

	obs := ObserverFunc(func(obsCtx context.Context, recipientID string, del Delivery) error {
		return store.SaveDelivery(obsCtx, created.ID, recipientID, del)
	})

	dispatched, err := d.DispatchWithObserver(ctx, created.Plan, obs)
	if err != nil {
		t.Fatalf("DispatchWithObserver error = %v", err)
	}
	if err := store.SaveOutcome(ctx, created.ID, dispatched); err != nil {
		t.Fatalf("SaveOutcome error = %v", err)
	}

	// Verify in DB that the delivery ended as 'delivered'
	var finalStatus string
	err = pool.QueryRow(ctx, `
		SELECT d.status
		FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'sms'`,
		created.ID, pgSMS).Scan(&finalStatus)
	if err != nil {
		t.Fatalf("query delivery status: %v", err)
	}
	if finalStatus != "delivered" {
		t.Errorf("delivery finalStatus = %q, want 'delivered'", finalStatus)
	}
}

func TestPGStore_SaveDelivery_StaleStatusPreservedAndFailed(t *testing.T) {
	store, pool := newPGStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res := groups.Resolution{Recipients: []groups.Resolved{
		resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
		resolved(pgSMS, "Ola", "", "+48500100103"),
	}}
	plan := NewPlan("Subject", "Body", res.Recipients)
	created, err := store.CreateBatch(ctx, Batch{
		CreatedBy: userID,
		Status:    BatchRunning,
		Plan:      plan,
		CostMilli: 65,
	})
	if err != nil {
		t.Fatalf("CreateBatch error = %v", err)
	}

	// Save 'sent'
	err = store.SaveDelivery(ctx, created.ID, pgBoth, Delivery{
		Channel:           providers.ChannelSMS,
		Status:            StatusSent,
		ProviderMessageID: "sms-stale-test",
		Attempts:          1,
	})
	if err != nil {
		t.Fatalf("SaveDelivery sent error = %v", err)
	}

	// Save 'delivered'
	err = store.SaveDelivery(ctx, created.ID, pgBoth, Delivery{
		Channel:           providers.ChannelSMS,
		Status:            StatusDelivered,
		ProviderMessageID: "sms-stale-test",
		Attempts:          1,
	})
	if err != nil {
		t.Fatalf("SaveDelivery delivered error = %v", err)
	}

	// Stale 'sending' should not regress 'delivered'
	err = store.SaveDelivery(ctx, created.ID, pgBoth, Delivery{
		Channel:           providers.ChannelSMS,
		Status:            StatusSending,
		ProviderMessageID: "sms-stale-test",
		Attempts:          1,
	})
	if err != nil {
		t.Fatalf("SaveDelivery stale error = %v", err)
	}

	var status string
	err = pool.QueryRow(ctx, `
		SELECT d.status FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'sms'`,
		created.ID, pgBoth).Scan(&status)
	if err != nil {
		t.Fatalf("query delivery status: %v", err)
	}
	if status != "delivered" {
		t.Errorf("status = %q, want delivered", status)
	}

	// Save 'failed' on second recipient
	errMsg := "gateway reject"
	err = store.SaveDelivery(ctx, created.ID, pgSMS, Delivery{
		Channel:           providers.ChannelSMS,
		Status:            StatusFailed,
		ProviderMessageID: "sms-failed-test",
		Attempts:          1,
		Error:             errMsg,
	})
	if err != nil {
		t.Fatalf("SaveDelivery failed error = %v", err)
	}

	var failStatus, failErr string
	err = pool.QueryRow(ctx, `
		SELECT d.status, coalesce(d.error, '') FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'sms'`,
		created.ID, pgSMS).Scan(&failStatus, &failErr)
	if err != nil {
		t.Fatalf("query fail status: %v", err)
	}
	if failStatus != "failed" || failErr != errMsg {
		t.Errorf("failStatus = %q, failErr = %q; want failed, %q", failStatus, failErr, errMsg)
	}
}

func TestPGStore_SaveDelivery_ConcurrentReportRace(t *testing.T) {
	store, pool := newPGStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	consumer := providers.NewPGDeliveryReportConsumer(pool, nil)
	res := groups.Resolution{Recipients: []groups.Resolved{
		resolved(pgSMS, "Ola", "", "+48500100103"),
	}}
	plan := NewPlan("Subject", "Body", res.Recipients)
	created, err := store.CreateBatch(ctx, Batch{
		CreatedBy: userID,
		Status:    BatchRunning,
		Plan:      plan,
		CostMilli: 65,
	})
	if err != nil {
		t.Fatalf("CreateBatch error = %v", err)
	}

	const raceMsgID = "race-msg-id-12345"
	var wg sync.WaitGroup
	wg.Add(2)
	var errSave, errConsumer error

	go func() {
		defer wg.Done()
		errSave = store.SaveDelivery(ctx, created.ID, pgSMS, Delivery{
			Channel:           providers.ChannelSMS,
			Status:            StatusSent,
			ProviderMessageID: raceMsgID,
			Attempts:          1,
		})
	}()

	go func() {
		defer wg.Done()
		errConsumer = consumer.ConsumeDeliveryReports(ctx, []providers.DeliveryReport{
			{
				Channel:           providers.ChannelSMS,
				ProviderMessageID: raceMsgID,
				Status:            providers.StatusDelivered,
			},
		})
	}()

	wg.Wait()
	if errSave != nil {
		t.Fatalf("concurrent SaveDelivery error = %v", errSave)
	}
	if errConsumer != nil {
		t.Fatalf("concurrent ConsumeDeliveryReports error = %v", errConsumer)
	}

	var status string
	err = pool.QueryRow(ctx, `
		SELECT d.status FROM deliveries d
		JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND br.recipient_id = $2 AND d.channel = 'sms'`,
		created.ID, pgSMS).Scan(&status)
	if err != nil {
		t.Fatalf("query delivery status: %v", err)
	}
	if status != "delivered" {
		t.Errorf("delivery status after race = %q, want delivered", status)
	}

	var unmatchedCount int
	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM unmatched_delivery_reports WHERE provider_message_id = $1`,
		raceMsgID).Scan(&unmatchedCount)
	if err != nil {
		t.Fatalf("query unmatched count: %v", err)
	}
	if unmatchedCount != 0 {
		t.Errorf("unmatchedCount = %d, want 0", unmatchedCount)
	}
}

func TestPGStoreIdempotencyKey(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()
	const key = "00000000-0000-4000-8000-00000000c0de"
	b := testBatch()
	b.IdempotencyKey, b.RequestHash = key, "hash-1"

	created, err := store.CreateBatch(ctx, b)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	if _, err := store.CreateBatch(ctx, b); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("second CreateBatch() error = %v; want ErrDuplicateKey", err)
	}
	got, err := store.BatchByKey(ctx, userID, key)
	if err != nil || got.ID != created.ID || got.RequestHash != "hash-1" || got.IdempotencyKey != key {
		t.Errorf("BatchByKey() = %s %q %q, %v; want %s with its hash", got.ID, got.RequestHash, got.IdempotencyKey, err, created.ID)
	}
	for _, tt := range []struct{ user, key string }{
		{userID, "00000000-0000-4000-8000-00000000beef"},
		{"00000000-0000-4000-8000-0000000000ab", key}, // keys are per sender
		{userID, "not-a-uuid"},
	} {
		if _, err := store.BatchByKey(ctx, tt.user, tt.key); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("BatchByKey(%s, %s) error = %v; want ErrBatchNotFound", tt.user, tt.key, err)
		}
	}
}

func TestPGStoreListBatches(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()
	const other = "00000000-0000-4000-8000-0000000000ab"
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, full_name, role, password_hash)
		VALUES ($1, 'admin@example.test', 'Admin Testowy', 'admin', 'x')`, other); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var ids []string
	for i, by := range []string{userID, other, userID} {
		b := testBatch()
		b.CreatedBy, b.Subject = by, "Wsad "+string(rune('A'+i))
		created, err := store.CreateBatch(ctx, b)
		if err != nil {
			t.Fatalf("CreateBatch() error = %v", err)
		}
		ids = append(ids, created.ID)
	}
	if err := store.SaveOutcome(ctx, ids[0], outcome(testPlan(), StatusSent)); err != nil {
		t.Fatalf("SaveOutcome() error = %v", err)
	}

	all, total, err := store.ListBatches(ctx, BatchFilter{Limit: 10})
	if err != nil || total != 3 || len(all) != 3 {
		t.Fatalf("ListBatches(all) = %d items, total %d, %v; want 3", len(all), total, err)
	}
	if all[0].ID != ids[2] || all[2].ID != ids[0] {
		t.Errorf("order = %s, %s, %s; want newest first", all[0].ID, all[1].ID, all[2].ID)
	}
	first := all[2]
	if first.Counts != (Counts{Recipients: 4, Partial: 2, Failed: 2}) || first.CreatedByName != "Nadawca Testowy" ||
		first.Status != BatchDoneWithErrors || first.FinishedAt.IsZero() || len(first.Groups) != 1 || first.CostMilli != 65 {
		t.Errorf("summary = %+v", first)
	}
	if len(first.Plan.Recipients) != 0 {
		t.Error("ListBatches() loaded the plan")
	}

	mine, total, _ := store.ListBatches(ctx, BatchFilter{CreatedBy: userID, Limit: 1, Offset: 1})
	if total != 2 || len(mine) != 1 || mine[0].ID != ids[0] {
		t.Errorf("ListBatches(mine, page 2) = %v, total %d; want %s of 2", mine, total, ids[0])
	}
	running, total, _ := store.ListBatches(ctx, BatchFilter{Status: BatchRunning, Limit: 10})
	if total != 2 || len(running) != 2 {
		t.Errorf("ListBatches(running) total %d; want 2", total)
	}
}

func TestPGStoreResetFailedDeliveries(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()

	plan := NewPlan("Zebranie", "Czesc {{imie}}", []groups.Resolved{
		resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
		resolved(pgEmail, "Jan", "jan@example.test", ""),
	})
	parts := plan.smsParts()
	b := Batch{
		Subject:      "Zebranie",
		Body:         "Czesc {{imie}}",
		CreatedBy:    userID,
		Groups:       []GroupRef{{ID: groupID, Name: "Rodzice uczniów klasy 3A"}},
		RecipientIDs: []string{pgEmail},
		Status:       BatchRunning,
		SMSParts:     parts,
		CostMilli:    int64(parts) * 65,
		Plan:         plan,
	}

	created, err := store.CreateBatch(ctx, b)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}

	// While batch is running, ResetFailedDeliveries returns ErrBatchRunning.
	if _, err := store.ResetFailedDeliveries(ctx, created.ID, false); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("ResetFailedDeliveries() on running batch = %v; want ErrBatchRunning", err)
	}

	// Save outcome where:
	// - pgBoth SMS fails with transient error (MUST be retried)
	// - pgBoth Email fails with unclassified error (MUST NOT be retried)
	// - pgEmail Email succeeds
	failedPlan := created.Plan.clone()
	for i, r := range failedPlan.Recipients {
		for j, d := range r.Deliveries {
			if r.RecipientID == pgBoth && d.Channel == providers.ChannelSMS {
				d.Status = StatusFailed
				d.Error = "transient: gateway timeout"
				d.Attempts = 3
			} else if r.RecipientID == pgBoth && d.Channel == providers.ChannelEmail {
				d.Status = StatusFailed
				d.Error = "unclassified provider error"
				d.Attempts = 1
			} else {
				d.Status = StatusSent
				d.ProviderMessageID = "msg-" + r.RecipientID + "-" + string(d.Channel)
				d.Attempts = 1
			}
			failedPlan.Recipients[i].Deliveries[j] = d
		}
	}
	if err := store.SaveOutcome(ctx, created.ID, failedPlan); err != nil {
		t.Fatalf("SaveOutcome() error = %v", err)
	}

	batchAfterFail, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if batchAfterFail.Status != BatchDoneWithErrors {
		t.Fatalf("batch status = %s; want %s", batchAfterFail.Status, BatchDoneWithErrors)
	}

	// Reset failed deliveries: only the transient failure should be reset to pending.
	resetBatch, err := store.ResetFailedDeliveries(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("ResetFailedDeliveries() error = %v", err)
	}
	if resetBatch.Status != BatchRunning {
		t.Errorf("reset batch status = %s; want %s", resetBatch.Status, BatchRunning)
	}

	for _, r := range resetBatch.Plan.Recipients {
		for _, d := range r.Deliveries {
			if r.RecipientID == pgBoth && d.Channel == providers.ChannelSMS {
				// Transient error back to pending; the last error and the attempts
				// stay for the history until the delivery succeeds.
				if d.Status != StatusPending || d.Error != "transient: gateway timeout" || d.Attempts != 3 {
					t.Errorf("SMS delivery = %s, error %q, attempts %d; want pending keeping its error and 3 attempts", d.Status, d.Error, d.Attempts)
				}
			} else if r.RecipientID == pgBoth && d.Channel == providers.ChannelEmail {
				// Unclassified error must remain failed
				if d.Status != StatusFailed || d.Error != "unclassified provider error" {
					t.Errorf("Email delivery = %s, error %q; want failed with unclassified error", d.Status, d.Error)
				}
			} else {
				if d.Status != StatusSent {
					t.Errorf("channel %s delivery = %s; want sent (unchanged)", d.Channel, d.Status)
				}
			}
		}
	}

	// Calling again while running returns ErrBatchRunning.
	if _, err := store.ResetFailedDeliveries(ctx, created.ID, false); !errors.Is(err, ErrBatchRunning) {
		t.Errorf("second ResetFailedDeliveries() error = %v; want ErrBatchRunning", err)
	}

	// Save successful outcome for the retried delivery.
	retriedPlan := resetBatch.Plan.clone()
	for i, r := range retriedPlan.Recipients {
		for j, d := range r.Deliveries {
			if d.Status == StatusPending {
				d.Status = StatusSent
				d.ProviderMessageID = "msg-" + r.RecipientID + "-sms-retried"
				d.Attempts = 1
				retriedPlan.Recipients[i].Deliveries[j] = d
			}
		}
	}
	if err := store.SaveOutcome(ctx, created.ID, retriedPlan); err != nil {
		t.Fatalf("SaveOutcome() retried error = %v", err)
	}

	finalBatch, err := store.Batch(ctx, created.ID)
	if err != nil {
		t.Fatalf("final Batch() error = %v", err)
	}
	// Finished with errors because unclassified email delivery is still failed
	if finalBatch.Status != BatchDoneWithErrors {
		t.Errorf("final batch status = %s; want %s", finalBatch.Status, BatchDoneWithErrors)
	}

	if finalBatch.RetryCount != 1 || finalBatch.LastRetryAt.IsZero() {
		t.Errorf("RetryCount = %d, LastRetryAt = %v; want 1 and set", finalBatch.RetryCount, finalBatch.LastRetryAt)
	}

	// When no retryable failed deliveries exist (only unclassified remains), ResetFailedDeliveries returns ErrNoFailedDeliveries.
	if _, err := store.ResetFailedDeliveries(ctx, created.ID, false); !errors.Is(err, ErrNoFailedDeliveries) {
		t.Errorf("ResetFailedDeliveries() when no retryable deliveries exist error = %v; want ErrNoFailedDeliveries", err)
	}

	// With includeUncertain the unclassified one is sent again, to the recipient's
	// current address.
	if _, err := pool.Exec(ctx, `UPDATE recipients SET email = 'anna.nowa@example.test' WHERE id = $1`, pgBoth); err != nil {
		t.Fatal(err)
	}
	uncertain, err := store.ResetFailedDeliveries(ctx, created.ID, true)
	if err != nil {
		t.Fatalf("ResetFailedDeliveries(includeUncertain) error = %v", err)
	}
	for _, r := range uncertain.Plan.Recipients {
		for _, d := range r.Deliveries {
			if r.RecipientID == pgBoth && d.Channel == providers.ChannelEmail &&
				(d.Status != StatusPending || d.To != "anna.nowa@example.test") {
				t.Errorf("uncertain e-mail delivery = %s to %q; want pending to the corrected address", d.Status, d.To)
			}
		}
	}
	if uncertain.RetryCount != 2 {
		t.Errorf("RetryCount = %d, want 2", uncertain.RetryCount)
	}

	// Unknown or invalid batch ID returns ErrBatchNotFound.
	for _, id := range []string{"00000000-0000-4000-8000-0000000000ee", "not-a-uuid"} {
		if _, err := store.ResetFailedDeliveries(ctx, id, false); !errors.Is(err, ErrBatchNotFound) {
			t.Errorf("ResetFailedDeliveries(%q) error = %v; want ErrBatchNotFound", id, err)
		}
	}
}

// TestPGStoreDispatchLock: only one process may resume abandoned batches; a
// second API on the same database must not take over the first one's work.
func TestPGStoreDispatchLock(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()

	release, ok, err := store.AcquireDispatchLock(ctx)
	if err != nil || !ok {
		t.Fatalf("first AcquireDispatchLock() = %v, %v; want ok", ok, err)
	}
	_, ok2, err := store.AcquireDispatchLock(ctx)
	if err != nil || ok2 {
		t.Fatalf("second AcquireDispatchLock() while held = %v, %v; want not ok", ok2, err)
	}
	release()
	release3, ok3, err := store.AcquireDispatchLock(ctx)
	if err != nil || !ok3 {
		t.Fatalf("AcquireDispatchLock() after release = %v, %v; want ok", ok3, err)
	}
	release3()
}

// TestPGStoreResetRefreshesBothChannels: a person whose e-mail and SMS both
// failed gets both corrected contacts, the old message IDs are dropped (a late
// report must not hit the new try) and billed SMS parts are kept for the costs.
func TestPGStoreResetRefreshesBothChannels(t *testing.T) {
	store, pool := newPGStore(t)
	ctx := context.Background()

	plan := NewPlan("Zebranie", "Czesc {{imie}}", []groups.Resolved{
		resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
	})
	b, err := store.CreateBatch(ctx, Batch{
		Subject: "Zebranie", Body: "Czesc {{imie}}", CreatedBy: userID, Status: BatchRunning,
		SMSParts: plan.smsParts(), Plan: plan,
	})
	if err != nil {
		t.Fatal(err)
	}
	failedPlan := plan.clone()
	for j := range failedPlan.Recipients[0].Deliveries {
		d := &failedPlan.Recipients[0].Deliveries[j]
		d.Status, d.Attempts, d.Error = StatusFailed, 1, "permanent: invalid recipient"
		d.ProviderMessageID = "op-" + string(d.Channel)
	}
	if err := store.SaveOutcome(ctx, b.ID, failedPlan); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE recipients SET email = 'anna.nowa@example.test', phone = '+48500100199' WHERE id = $1`, pgBoth); err != nil {
		t.Fatal(err)
	}

	reset, err := store.ResetFailedDeliveries(ctx, b.ID, false)
	if err != nil {
		t.Fatalf("ResetFailedDeliveries() error = %v", err)
	}
	for _, d := range reset.Plan.Recipients[0].Deliveries {
		want := map[providers.Channel]string{providers.ChannelEmail: "anna.nowa@example.test", providers.ChannelSMS: "+48500100199"}[d.Channel]
		if d.Status != StatusPending || d.To != want || d.ProviderMessageID != "" {
			t.Errorf("%s delivery = %s to %q, message ID %q; want pending to %q without the old ID", d.Channel, d.Status, d.To, d.ProviderMessageID, want)
		}
	}
	var billed int
	if err := pool.QueryRow(ctx, `
		SELECT d.billed_parts_before_retry FROM deliveries d JOIN batch_recipients br ON br.id = d.batch_recipient_id
		WHERE br.batch_id = $1 AND d.channel = 'sms'`, b.ID).Scan(&billed); err != nil {
		t.Fatal(err)
	}
	if want := plan.Recipients[0].Deliveries[1].Parts; billed != want {
		t.Errorf("billed_parts_before_retry = %d, want %d", billed, want)
	}
}

// A batch sent by contact preference keeps that mode in the details and in the list.
func TestPGStoreRespectPreferences(t *testing.T) {
	store, _ := newPGStore(t)
	ctx := context.Background()

	plain, err := store.CreateBatch(ctx, testBatch())
	if err != nil {
		t.Fatalf("CreateBatch(plain) error = %v", err)
	}
	b := testBatch()
	b.RespectPreferences = true
	byPref, err := store.CreateBatch(ctx, b)
	if err != nil {
		t.Fatalf("CreateBatch(respect) error = %v", err)
	}

	for id, want := range map[string]bool{plain.ID: false, byPref.ID: true} {
		got, err := store.Batch(ctx, id)
		if err != nil || got.RespectPreferences != want {
			t.Errorf("Batch(%s).RespectPreferences = %v, %v; want %v", id, got.RespectPreferences, err, want)
		}
	}
	list, _, err := store.ListBatches(ctx, BatchFilter{Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("ListBatches() = %d items, %v", len(list), err)
	}
	for _, s := range list {
		if s.RespectPreferences != (s.ID == byPref.ID) {
			t.Errorf("ListBatches() %s RespectPreferences = %v", s.ID, s.RespectPreferences)
		}
	}
}

// Failures a retry cannot fix stay failed in both stores: the SQL in
// PGStore.ResetFailedDeliveries reads the same rule as RetryClassOf.
func TestResetSkipsFailuresARetryCannotFix(t *testing.T) {
	pg, _ := newPGStore(t)
	stores := map[string]Store{"pg": pg, "mem": NewMemStore()}
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b := testBatch()
			b.Plan = NewPlan("Zebranie", "Czesc {{imie}}", []groups.Resolved{
				resolved(pgBoth, "Anna", "anna@example.test", "+48500100101"),
			})
			created, err := store.CreateBatch(ctx, b)
			if err != nil {
				t.Fatalf("CreateBatch() error = %v", err)
			}
			failed := created.Plan.clone()
			for j, d := range failed.Recipients[0].Deliveries {
				d.Status = StatusFailed
				if d.Channel == providers.ChannelSMS {
					d.Error = reasonTooLong + ": 7 parts, at most 6 allowed"
				} else {
					d.Error = reasonRender + ": missing first name"
				}
				failed.Recipients[0].Deliveries[j] = d
			}
			if err := store.SaveOutcome(ctx, created.ID, failed); err != nil {
				t.Fatalf("SaveOutcome() error = %v", err)
			}
			for _, uncertain := range []bool{false, true} {
				if _, err := store.ResetFailedDeliveries(ctx, created.ID, uncertain); !errors.Is(err, ErrNoFailedDeliveries) {
					t.Errorf("ResetFailedDeliveries(uncertain=%v) error = %v, want ErrNoFailedDeliveries", uncertain, err)
				}
			}
		})
	}
}

//go:build integration

package sms

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
)

func setupUsageFixtures(t *testing.T, pool *pgxpool.Pool) (string, string) {
	t.Helper()
	ctx := context.Background()

	// Insert test user
	_, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, full_name, role, password_hash)
		VALUES ('11111111-1111-1111-1111-111111111111', 'sender@example.test', 'Test Sender', 'sender', 'hash')
	`)
	if err != nil {
		t.Fatalf("insert user fixture: %v", err)
	}

	// Insert test recipients
	_, err = pool.Exec(ctx, `
		INSERT INTO recipients (id, first_name, last_name, email, phone, type)
		VALUES 
			('22222222-2222-2222-2222-222222222221', 'Jan', 'Kowalski', 'jan@example.test', '+48500100101', 'parent'),
			('22222222-2222-2222-2222-222222222222', 'Anna', 'Nowak', 'anna@example.test', '+48500100102', 'parent'),
			('22222222-2222-2222-2222-222222222223', 'Piotr', 'Wisniewski', 'piotr@example.test', '+48500100103', 'student'),
			('22222222-2222-2222-2222-222222222224', 'Ewa', 'Dabrowska', 'ewa@example.test', '+48500100104', 'student')
	`)
	if err != nil {
		t.Fatalf("insert recipient fixtures: %v", err)
	}

	batch1ID := "33333333-3333-3333-3333-333333333331"
	batch2ID := "33333333-3333-3333-3333-333333333332"

	// Two campaigns of the same author.
	_, err = pool.Exec(ctx, `
		INSERT INTO campaigns (id, subject, body, channels, status, created_by, sender_kind, reply_routing, notify_on_reply, created_at, finished_at)
		VALUES
			($1, 'Subject 1', 'body1', '{email,sms}', 'done', '11111111-1111-1111-1111-111111111111', 'shared', 'app_only', 'none', '2026-10-01 10:00:00+00', '2026-10-01 10:05:00+00'),
			($2, 'Subject 2', 'body2', '{email,sms}', 'done', '11111111-1111-1111-1111-111111111111', 'shared', 'app_only', 'none', '2026-10-05 12:00:00+00', '2026-10-05 12:01:00+00')
	`, batch1ID, batch2ID)
	if err != nil {
		t.Fatalf("insert campaign fixtures: %v", err)
	}

	// One conversation per recipient; each campaign adds a message to it.
	_, err = pool.Exec(ctx, `
		INSERT INTO conversations (id, recipient_id, owner_user_id, origin_campaign_id)
		SELECT ('66666666-6666-6666-6666-66666666666' || right(r.id::text, 1))::uuid, r.id,
		       '11111111-1111-1111-1111-111111111111', $1
		FROM recipients r
	`, batch1ID)
	if err != nil {
		t.Fatalf("insert conversation fixtures: %v", err)
	}
	br1 := "44444444-4444-4444-4444-444444444441"
	br2 := "44444444-4444-4444-4444-444444444442"
	br3 := "44444444-4444-4444-4444-444444444443"
	br4 := "44444444-4444-4444-4444-444444444444"
	br5 := "44444444-4444-4444-4444-444444444445"
	br6 := "44444444-4444-4444-4444-444444444446"

	_, err = pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, direction, kind, campaign_id, body)
		VALUES
			($1, '66666666-6666-6666-6666-666666666661', 'out', 'campaign', $7, 'body1'),
			($2, '66666666-6666-6666-6666-666666666662', 'out', 'campaign', $7, 'body1'),
			($3, '66666666-6666-6666-6666-666666666663', 'out', 'campaign', $7, 'body1'),
			($4, '66666666-6666-6666-6666-666666666664', 'out', 'campaign', $7, 'body1'),
			($5, '66666666-6666-6666-6666-666666666661', 'out', 'campaign', $8, 'body2'),
			($6, '66666666-6666-6666-6666-666666666662', 'out', 'campaign', $8, 'body2')
	`, br1, br2, br3, br4, br5, br6, batch1ID, batch2ID)
	if err != nil {
		t.Fatalf("insert message fixtures: %v", err)
	}

	// One delivery per message and channel.
	_, err = pool.Exec(ctx, `
		INSERT INTO deliveries (id, message_id, channel, status, parts, provider_message_id, provider, to_address, from_address)
		VALUES 
			('55555555-5555-5555-5555-555555555551', $1, 'sms', 'delivered', 2, 'sms-1', 'fake', '+48500100101', 'SZKOLA'),
			('55555555-5555-5555-5555-555555555552', $2, 'sms', 'sent', 3, 'sms-2', 'fake', '+48500100101', 'SZKOLA'),
			('55555555-5555-5555-5555-555555555553', $3, 'sms', 'failed', 1, 'sms-3', 'fake', '+48500100101', 'SZKOLA'),
			('55555555-5555-5555-5555-555555555554', $4, 'sms', 'queued', 1, 'sms-4', 'fake', '+48500100101', 'SZKOLA'),
			('55555555-5555-5555-5555-555555555555', $4, 'email', 'delivered', 1, 'email-5', 'mailpit', 'jan@example.test', 'no-reply@example.test'),
			('55555555-5555-5555-5555-555555555556', $5, 'sms', 'delivered', 2, 'sms-6', 'fake', '+48500100101', 'SZKOLA'),
			('55555555-5555-5555-5555-555555555557', $6, 'sms', 'failed', 1, NULL, 'fake', '+48500100101', 'SZKOLA')
	`, br1, br2, br3, br4, br5, br6)
	if err != nil {
		t.Fatalf("insert deliveries fixtures: %v", err)
	}

	return batch1ID, batch2ID
}

// TestPGUsageStore_CostsUseBatchPriceAndSkipSimulated: each part costs what its
// batch recorded, and simulated sends (DRY_RUN, fake, SMSAPI test mode) are
// counted apart and never billed.
func TestPGUsageStore_CostsUseBatchPriceAndSkipSimulated(t *testing.T) {
	pool := dbtest.New(t)
	batch1ID, batch2ID := setupUsageFixtures(t, pool)
	ctx := context.Background()

	// Batch 1 was priced at 0.08 zł per part (7 parts), batch 2 at 0.10 zł (3 parts).
	if _, err := pool.Exec(ctx, `
		UPDATE campaigns SET sms_part_count = 7, estimated_cost = 0.56 WHERE id = $1;
	`, batch1ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE campaigns SET sms_part_count = 3, estimated_cost = 0.30 WHERE id = $1`, batch2ID); err != nil {
		t.Fatal(err)
	}
	// The "sent" 3-part SMS of batch 1 was only simulated.
	if _, err := pool.Exec(ctx, `UPDATE deliveries SET simulated = true WHERE provider_message_id = 'sms-2'`); err != nil {
		t.Fatal(err)
	}
	// The delivered 2-part SMS of batch 2 was retried once after a billed failure.
	if _, err := pool.Exec(ctx, `UPDATE deliveries SET billed_parts_before_retry = 2 WHERE provider_message_id = 'sms-6'`); err != nil {
		t.Fatal(err)
	}

	counts, err := NewPGUsageStore(pool).GetUsage(ctx, UsageFilter{})
	if err != nil {
		t.Fatalf("GetUsage: %v", err)
	}
	if !counts.CostsKnown {
		t.Fatal("CostsKnown = false, want the store to price parts")
	}
	if counts.SimulatedMessages != 1 || counts.SimulatedParts != 3 {
		t.Errorf("Simulated = (%d, %d), want (1, 3)", counts.SimulatedMessages, counts.SimulatedParts)
	}
	// Billed: batch 1 delivered 2 + failed-with-id 1 = 3 parts at 80; batch 2 delivered 2 parts
	// plus 2 parts of the try before its retry, at 100.
	if want := int64(3*80 + 4*100); counts.BilledParts != 7 || counts.BilledCostMilli != want {
		t.Errorf("Billed = (%d parts, %d), want (7, %d)", counts.BilledParts, counts.BilledCostMilli, want)
	}
	// Planned: 7 parts at 80 + 3 parts at 100.
	if counts.PlannedCostMilli != 7*80+3*100 {
		t.Errorf("PlannedCostMilli = %d, want %d", counts.PlannedCostMilli, 7*80+3*100)
	}
	if counts.DeliveredCostMilli != 2*80+2*100 {
		t.Errorf("DeliveredCostMilli = %d, want %d", counts.DeliveredCostMilli, 2*80+2*100)
	}
	// A later price change does not rewrite the past.
	stats := CalculateUsageStats(counts, 500)
	if stats.BilledCostMilli != counts.BilledCostMilli {
		t.Errorf("stats.BilledCostMilli = %d, want the recorded %d", stats.BilledCostMilli, counts.BilledCostMilli)
	}
}

func TestPGUsageStore_Aggregation(t *testing.T) {
	pool := dbtest.New(t)
	batch1ID, _ := setupUsageFixtures(t, pool)

	store := NewPGUsageStore(pool)
	ctx := context.Background()

	// 1. All batches aggregate
	counts, err := store.GetUsage(ctx, UsageFilter{})
	if err != nil {
		t.Fatalf("GetUsage(all): %v", err)
	}

	// 6 SMS messages total (email is ignored)
	if counts.TotalMessages != 6 {
		t.Errorf("TotalMessages = %d, want 6", counts.TotalMessages)
	}
	// Parts: 2 (delivered) + 3 (sent) + 1 (failed with provider id) + 1 (pending) + 2 (delivered) + 1 (failed w/o provider id) = 10
	if counts.TotalParts != 10 {
		t.Errorf("TotalParts = %d, want 10", counts.TotalParts)
	}
	// BilledParts: 2 (delivered) + 3 (sent) + 1 (failed with provider_message_id) + 2 (delivered) = 8
	// (pending and failed without provider_message_id are excluded)
	if counts.BilledParts != 8 {
		t.Errorf("BilledParts = %d, want 8", counts.BilledParts)
	}
	if counts.DeliveredMessages != 2 {
		t.Errorf("DeliveredMessages = %d, want 2", counts.DeliveredMessages)
	}
	if counts.DeliveredParts != 4 {
		t.Errorf("DeliveredParts = %d, want 4", counts.DeliveredParts)
	}
	if counts.SentMessages != 1 || counts.SentParts != 3 {
		t.Errorf("Sent = (%d, %d), want (1, 3)", counts.SentMessages, counts.SentParts)
	}
	if counts.FailedMessages != 2 || counts.FailedParts != 2 {
		t.Errorf("Failed = (%d, %d), want (2, 2)", counts.FailedMessages, counts.FailedParts)
	}
	if counts.InFlightMessages != 1 || counts.InFlightParts != 1 {
		t.Errorf("InFlight = (%d, %d), want (1, 1)", counts.InFlightMessages, counts.InFlightParts)
	}

	// 2. Filter by Batch 1 only
	batchCounts, err := store.GetUsage(ctx, UsageFilter{BatchID: &batch1ID})
	if err != nil {
		t.Fatalf("GetUsage(batch1): %v", err)
	}
	if batchCounts.TotalMessages != 4 {
		t.Errorf("batch1 TotalMessages = %d, want 4", batchCounts.TotalMessages)
	}
	if batchCounts.TotalParts != 7 {
		t.Errorf("batch1 TotalParts = %d, want 7", batchCounts.TotalParts)
	}
	if batchCounts.BilledParts != 6 { // 2 delivered + 3 sent + 1 failed with provider_message_id
		t.Errorf("batch1 BilledParts = %d, want 6", batchCounts.BilledParts)
	}
	if batchCounts.DeliveredMessages != 1 || batchCounts.DeliveredParts != 2 {
		t.Errorf("batch1 Delivered = (%d, %d), want (1, 2)", batchCounts.DeliveredMessages, batchCounts.DeliveredParts)
	}

	// 3. Filter by date range (batch1 was created on 2026-10-01, batch2 on 2026-10-05)
	from := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	rangeCounts, err := store.GetUsage(ctx, UsageFilter{From: &from, To: &to, ToExclusive: true})
	if err != nil {
		t.Fatalf("GetUsage(range): %v", err)
	}
	// Only batch2 falls in this range: 1 delivered (2 parts), 1 failed w/o provider id (1 part) -> 2 messages, 3 parts, 2 billed parts
	if rangeCounts.TotalMessages != 2 || rangeCounts.TotalParts != 3 {
		t.Errorf("range counts = %+v, want 2 messages and 3 parts", rangeCounts)
	}
	if rangeCounts.BilledParts != 2 {
		t.Errorf("range BilledParts = %d, want 2", rangeCounts.BilledParts)
	}

	// 4. Filter by future date range
	future := time.Now().Add(24 * time.Hour)
	futureCounts, err := store.GetUsage(ctx, UsageFilter{From: &future})
	if err != nil {
		t.Fatalf("GetUsage(future): %v", err)
	}
	if futureCounts.TotalMessages != 0 || futureCounts.TotalParts != 0 {
		t.Errorf("future counts = %+v, want 0", futureCounts)
	}
}

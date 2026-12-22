//go:build integration

package retention_test

import (
	"context"
	"testing"

	"github.com/Marc3usz/DoYouSend/backend/internal/platform/database/dbtest"
	"github.com/Marc3usz/DoYouSend/backend/internal/retention"
)

func TestClearOldContents(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, email, full_name, role, password_hash)
		VALUES ('00000000-0000-4000-8000-000000000001', 'nauczyciel@example.test', 'Anna Testowa', 'sender', 'x')`)
	exec(`INSERT INTO conversations (id, unknown_address) VALUES ('00000000-0000-4000-8000-0000000000c1', '+48500100101')`)
	exec(`INSERT INTO campaigns (id, subject, body, channels, created_by, sender_kind, reply_routing, notify_on_reply)
		VALUES ('00000000-0000-4000-8000-0000000000a1', 'Zebranie', 'Treść', '{sms}', '00000000-0000-4000-8000-000000000001', 'shared', 'app_only', 'none')`)
	const cols = `INSERT INTO messages (conversation_id, direction, kind, campaign_id, subject, body, body_stripped, attachments, stored_at) VALUES
		('00000000-0000-4000-8000-0000000000c1', `
	exec(cols + `'in', 'inbound', NULL, 'stara', 'stara', 'stara', '[{"name":"zwolnienie.pdf"}]', now() - interval '40 days')`)
	exec(cols + `'out', 'reply', NULL, 'stara', 'stara odpowiedź', NULL, NULL, now() - interval '40 days')`)
	exec(cols + `'in', 'inbound', NULL, 'nowa', 'nowa', 'nowa', NULL, now() - interval '20 days')`)
	// The sender's clock is a year behind; the answer came today.
	exec(`INSERT INTO messages (conversation_id, direction, kind, body, created_at) VALUES
		('00000000-0000-4000-8000-0000000000c1', 'in', 'inbound', 'zły zegar', now() - interval '1 year')`)
	exec(cols + `'out', 'campaign', '00000000-0000-4000-8000-0000000000a1', 'kampania', 'kampania', NULL, NULL, now() - interval '40 days')`)
	exec(cols + `'out', 'reply', NULL, 'czeka', 'czeka', NULL, NULL, now() - interval '40 days')`)
	exec(`INSERT INTO deliveries (message_id, channel, provider, to_address, from_address)
		SELECT id, 'sms', 'fake', '+48500100101', '+48500100199' FROM messages WHERE body = 'czeka'`)
	exec(`INSERT INTO provider_events (provider, kind, dedup_key, payload, payload_size, state, received_at) VALUES
		('smsplanet', 'inbound_sms', 'old-dead', 'x', 1, 'dead', now() - interval '40 days'),
		('smsplanet', 'inbound_sms', 'new-dead', 'x', 1, 'dead', now() - interval '2 days'),
		('smsplanet', 'inbound_sms', 'old-retry', 'x', 1, 'retry', now() - interval '40 days')`)

	job := func(days int) {
		t.Helper()
		if err := retention.NewJob(retention.NewPGStore(pool), func() int { return days }, nil).Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, days := range []int{0, 3} {
		job(days)
		if n := count(`SELECT count(*) FROM messages WHERE redacted_at IS NOT NULL`); n != 0 {
			t.Fatalf("%d days: %d messages cleared, want none", days, n)
		}
	}
	job(30)
	if n := count(`SELECT count(*) FROM messages WHERE redacted_at IS NOT NULL AND body IS NULL AND body_stripped IS NULL
		AND subject IS NULL AND attachments IS NULL`); n != 2 {
		t.Errorf("%d messages cleared, want the old answer and the old reply", n)
	}
	if n := count(`SELECT count(*) FROM messages WHERE body IN ('nowa', 'kampania', 'czeka', 'zły zegar') AND redacted_at IS NULL`); n != 4 {
		t.Errorf("%d messages kept, want the two recent ones, the campaign and the one still queued", n)
	}
	if n := count(`SELECT count(*) FROM provider_events WHERE payload IS NULL`); n != 1 {
		t.Errorf("%d event payloads cleared, want only the old dead one", n)
	}
}

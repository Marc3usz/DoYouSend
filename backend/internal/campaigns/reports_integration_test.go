//go:build integration

package campaigns_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/campaigns"
	"github.com/Marc3usz/DoYouSend/backend/internal/outbox"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms"
)

// askedGateway answers questions about missing reports.
type askedGateway struct {
	asked  [][]string
	answer func(ids []string) ([]providers.SMSReport, error)
}

func (g *askedGateway) Name() string { return "testsms" }
func (g *askedGateway) SMSReports(_ context.Context, ids []string) ([]providers.SMSReport, error) {
	g.asked = append(g.asked, ids)
	return g.answer(ids)
}

func (f fixture) reconciler(g *askedGateway) *outbox.Reconciler {
	return outbox.NewReconciler(f.queue, func() providers.SMSReporter { return g }, outbox.ReconcileConfig{}, nil)
}

// smsRow puts the only SMS of a one-person campaign in a given state.
func (f fixture) smsRow(t *testing.T, set string, args ...any) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), `UPDATE deliveries SET `+set+` WHERE channel = 'sms' RETURNING id::text`, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f fixture) statusOf(t *testing.T, id string) (status, code, providerID string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), `SELECT status::text, coalesce(error_code, ''), coalesce(provider_message_id, '')
		FROM deliveries WHERE id = $1`, id).Scan(&status, &code, &providerID); err != nil {
		t.Fatal(err)
	}
	return status, code, providerID
}

func TestReconcileSettlesMissingReports(t *testing.T) {
	f := newFixture(t, 4)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET status = 'sent', provider_message_id = 'm1', sent_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	g := &askedGateway{answer: func([]string) ([]providers.SMSReport, error) {
		return []providers.SMSReport{
			{ProviderMessageID: "m1", To: f.people[0].Phone, Status: providers.StatusDelivered, At: time.Now()},
			{ProviderMessageID: "m1", To: f.people[1].Phone, Status: providers.StatusFailed, ErrorCode: "smsplanet_dlr_9", Detail: "delivery failed"},
			{ProviderMessageID: "m1", To: f.people[2].Phone}, // not known yet
			// people[3] is missing: the gateway skipped the number.
		}, nil
	}}
	if n, err := f.reconciler(g).Once(ctx); err != nil || n != 3 {
		t.Fatalf("Once() = %d, %v; want 3 settled", n, err)
	}
	if len(g.asked) != 1 || len(g.asked[0]) != 1 {
		t.Errorf("asked %v, want one question about one message", g.asked)
	}
	want := []string{"delivered:", "failed:smsplanet_dlr_9", "sent:", "failed:testsms_skipped"}
	for i, p := range f.people {
		var got string
		if err := f.pool.QueryRow(ctx, `SELECT status::text || ':' || coalesce(error_code, '') FROM deliveries WHERE to_address = $1`, p.Phone).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want[i] {
			t.Errorf("recipient %d = %s, want %s", i, got, want[i])
		}
	}
	if stored, _ := f.store.Batch(ctx, b.ID); stored.Status != campaigns.BatchDoneWithErrors {
		t.Errorf("campaign = %s, want done_with_errors", stored.Status)
	}
}

func TestReconcileAsksOnlyAboutOverdueRealSMS(t *testing.T) {
	tests := map[string]string{
		"just sent":        `status = 'sent', provider_message_id = 'm', sent_at = now()`,
		"too old":          `status = 'sent', provider_message_id = 'm', sent_at = now() - interval '10 days'`,
		"simulated":        `status = 'sent', provider_message_id = 'm', sent_at = now() - interval '1 hour', simulated = true`,
		"delivered":        `status = 'delivered', provider_message_id = 'm', sent_at = now() - interval '1 hour'`,
		"another provider": `status = 'sent', provider_message_id = 'm', sent_at = now() - interval '1 hour', provider = 'other'`,
	}
	for name, set := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 1)
			f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
			f.smsRow(t, set)
			g := &askedGateway{answer: func([]string) ([]providers.SMSReport, error) { return nil, nil }}
			if _, err := f.reconciler(g).Once(context.Background()); err != nil || len(g.asked) != 0 {
				t.Errorf("asked %v, err %v; want no question", g.asked, err)
			}
		})
	}
}

func TestReconcileNarrowsDownAnAmbiguousAnswer(t *testing.T) {
	f := newFixture(t, 4)
	ctx := context.Background()
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	for i, p := range f.people {
		if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET status = 'sent', provider_message_id = $2,
			sent_at = now() - interval '1 hour' + make_interval(secs => $3) WHERE to_address = $1`, p.Phone, fmt.Sprintf("m%d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	// m0 spoils every answer it is part of.
	g := &askedGateway{answer: func(ids []string) ([]providers.SMSReport, error) {
		var out []providers.SMSReport
		for _, id := range ids {
			if id == "m0" {
				return nil, fmt.Errorf("answer: %w", providers.ErrAmbiguousReports)
			}
			var i int
			_, _ = fmt.Sscanf(id, "m%d", &i)
			out = append(out, providers.SMSReport{ProviderMessageID: id, To: f.people[i].Phone, Status: providers.StatusDelivered})
		}
		return out, nil
	}}
	r := f.reconciler(g)
	settled := 0
	for range 8 {
		n, _ := r.Once(ctx)
		settled += n
	}
	if settled != 3 {
		t.Errorf("settled %d of the 3 good messages; questions: %v", settled, g.asked)
	}
}

func TestReportWithUnknownIDFindsItsSMS(t *testing.T) {
	sent := time.Now().Add(-time.Minute)
	report := func(f fixture) providers.StatusEvent {
		return providers.StatusEvent{Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "1234",
			To: f.people[0].Phone, From: "+48500100199", SentAt: sent, Status: providers.StatusDelivered, At: time.Now()}
	}
	tests := []struct {
		name, set string
		change    func(*providers.StatusEvent)
		want      string
	}{
		{"buffered", `status = 'sent', provider_message_id = 'B-5-9', sent_at = now() - interval '80 seconds'`, nil, "delivered"},
		{"answer lost", `status = 'unknown', updated_at = now() - interval '30 seconds'`, nil, "delivered"},
		{"has its own ID", `status = 'sent', provider_message_id = '999', sent_at = now() - interval '80 seconds'`, nil, "sent"},
		{"sent long before", `status = 'sent', provider_message_id = 'B-5-9', sent_at = now() - interval '3 hours'`, nil, "sent"},
		{"another sender", `status = 'sent', provider_message_id = 'B-5-9', sent_at = now() - interval '80 seconds'`,
			func(ev *providers.StatusEvent) { ev.From = "SZKOLA" }, "sent"},
		{"no send time", `status = 'sent', provider_message_id = 'B-5-9', sent_at = now() - interval '80 seconds'`,
			func(ev *providers.StatusEvent) { ev.SentAt = time.Time{} }, "sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, 1)
			f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
			id := f.smsRow(t, tt.set)
			ev := report(f)
			if tt.change != nil {
				tt.change(&ev)
			}
			matched, err := f.queue.ApplyStatus(context.Background(), ev)
			if err != nil {
				t.Fatal(err)
			}
			status, _, pid := f.statusOf(t, id)
			if status != tt.want || matched != (tt.want == "delivered") {
				t.Errorf("status = %s, matched = %v; want %s", status, matched, tt.want)
			}
			if matched && pid != "1234" {
				t.Errorf("provider ID = %q, want the final one", pid)
			}
		})
	}
}

func TestReportWithUnknownIDWaitsForSendInProgressAndForTwoCandidates(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	first := f.smsRow(t, `status = 'sent', provider_message_id = 'B-5-1', sent_at = now()`)
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	ev := providers.StatusEvent{Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "77",
		To: f.people[0].Phone, SentAt: time.Now(), Status: providers.StatusDelivered}
	for _, set := range []string{
		`status = 'sending', locked_until = now() + interval '1 minute'`,
		`status = 'sent', locked_until = NULL, provider_message_id = 'B-5-2', sent_at = now()`,
	} {
		if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET `+set+` WHERE channel = 'sms' AND id <> $1`, first); err != nil {
			t.Fatal(err)
		}
		if matched, err := f.queue.ApplyStatus(ctx, ev); err != nil || matched {
			t.Errorf("%s: matched = %v, %v; want the report to wait", set, matched, err)
		}
	}
}

func TestLateReportAboutEarlierSendIsIgnored(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelEmail}, campaigns.ReplyPolicy{})
	mail := &fakeEmail{}
	w := outbox.New(f.queue, senders{email: mail}, outbox.Config{}, nil)
	drain(t, w)
	first := mail.sent[0]
	bounce := providers.StatusEvent{Provider: "testmail", Channel: providers.ChannelEmail, DeliveryID: first.DeliveryID,
		SendSeq: first.SendSeq, Status: providers.StatusFailed, ErrorCode: "sendgrid_bounce", Detail: "bounced"}
	if ok, err := f.queue.ApplyStatus(ctx, bounce); err != nil || !ok {
		t.Fatalf("first bounce: %v, %v", ok, err)
	}
	if _, err := f.store.RequeueFailed(ctx, b.ID, false); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if len(mail.sent) != 2 || mail.sent[1].SendSeq <= first.SendSeq {
		t.Fatalf("sends = %+v, want a second one with a higher number", mail.sent)
	}
	// SendGrid repeats the first bounce: matched (nothing to retry), not applied.
	if ok, err := f.queue.ApplyStatus(ctx, bounce); err != nil || !ok {
		t.Fatalf("late bounce: %v, %v", ok, err)
	}
	if status, _, _ := f.statusOf(t, first.DeliveryID); status != "sent" {
		t.Errorf("status = %s, want sent", status)
	}
	bounce.SendSeq = mail.sent[1].SendSeq
	if _, err := f.queue.ApplyStatus(ctx, bounce); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := f.statusOf(t, first.DeliveryID); status != "failed" {
		t.Errorf("status after its own bounce = %s, want failed", status)
	}
}

// planetAnswering is the real SMSPlanet adapter in front of a canned getMessageInfo answer.
func planetAnswering(t *testing.T, message string) *sms.Planet {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"result": "OK", "message": message})
	}))
	t.Cleanup(srv.Close)
	p, err := sms.NewPlanet(sms.PlanetConfig{BaseURL: srv.URL, Token: "t"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func infoTable(number, delivered string) string {
	return `"Numer telefonu";"Dostarczono";"Data dostarczenia";"Powód odrzucenia";"Pobrano opłatę"` + "\n" +
		`"` + strings.TrimPrefix(number, "+48") + `";"` + delivered + `";"18-12-2026 10:00:05";"9";"TAK"`
}

func TestReconcileDoesNotDependOnTheOrderOfTheAnswer(t *testing.T) {
	f := newFixture(t, 2)
	ctx := context.Background()
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	for i, p := range f.people {
		if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET provider = 'smsplanet', status = 'sent', provider_message_id = $2,
			sent_at = now() - interval '1 hour' + make_interval(secs => $3) WHERE to_address = $1`, p.Phone, fmt.Sprintf("m%d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	// Asked about m0 and m1, the gateway answers about m1 first.
	gw := planetAnswering(t, infoTable(f.people[1].Phone, "NIE")+"\n\n"+infoTable(f.people[0].Phone, "TAK"))
	if n, err := outbox.NewReconciler(f.queue, func() providers.SMSReporter { return gw }, outbox.ReconcileConfig{}, nil).Once(ctx); err != nil || n != 2 {
		t.Fatalf("Once() = %d, %v", n, err)
	}
	for i, want := range []string{"delivered:", "failed:smsplanet_dlr_9"} {
		var got string
		_ = f.pool.QueryRow(ctx, `SELECT status::text || ':' || coalesce(error_code, '') FROM deliveries WHERE to_address = $1`, f.people[i].Phone).Scan(&got)
		if got != want {
			t.Errorf("recipient %d = %s, want %s", i, got, want)
		}
	}
}

func TestReconcileNeverAsksAboutOneNumberTwiceAtOnce(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	for range 2 {
		f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	}
	if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET status = 'sent', provider_message_id = 'm-' || id, sent_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	g := &askedGateway{answer: func([]string) ([]providers.SMSReport, error) {
		return []providers.SMSReport{{To: f.people[0].Phone, Status: providers.StatusDelivered}}, nil
	}}
	r := f.reconciler(g)
	for i := range 2 {
		if n, err := r.Once(ctx); err != nil || n != 1 || len(g.asked[i]) != 1 {
			t.Fatalf("question %d: settled %d, %v, asked %v; want one message at a time", i, n, err, g.asked)
		}
	}
}

func TestReconcileMovesOnFromAnUnreadableAnswer(t *testing.T) {
	f := newFixture(t, 1)
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	id := f.smsRow(t, `provider = 'smsplanet', status = 'sent', provider_message_id = '77', sent_at = now() - interval '1 hour'`)
	gw := planetAnswering(t, "Brak danych")
	if _, err := outbox.NewReconciler(f.queue, func() providers.SMSReporter { return gw }, outbox.ReconcileConfig{}, nil).Once(context.Background()); err == nil {
		t.Error("Once() = nil error, want the unreadable answer reported")
	}
	var checked bool
	if err := f.pool.QueryRow(context.Background(), `SELECT report_checked_at IS NOT NULL FROM deliveries WHERE id = $1`, id).Scan(&checked); err != nil || !checked {
		t.Errorf("checked = %v, %v; the message must let the others have their turn", checked, err)
	}
}

func TestSettledBufferedSMSStillCountsAsACandidate(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	first := f.smsRow(t, `status = 'delivered', provider_message_id = 'B-5-1', sent_at = now() - interval '20 minutes'`)
	f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	if _, err := f.pool.Exec(ctx, `UPDATE deliveries SET status = 'sent', provider_message_id = 'B-5-2', sent_at = now() - interval '19 minutes' WHERE id <> $1`, first); err != nil {
		t.Fatal(err)
	}
	matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "501",
		To: f.people[0].Phone, SentAt: time.Now().Add(-20 * time.Minute), Status: providers.StatusFailed})
	if err != nil || matched {
		t.Errorf("matched = %v, %v; the report may be about either SMS", matched, err)
	}
}

func TestReportAboutTheFirstSendDoesNotTouchARetriedSMS(t *testing.T) {
	f := newFixture(t, 1)
	ctx := context.Background()
	b := f.create(t, []providers.Channel{providers.ChannelSMS}, campaigns.ReplyPolicy{})
	gw := &scriptedSMS{}
	w := outbox.New(f.queue, senders{sms: gw}, outbox.Config{}, nil)
	drain(t, w)
	id := f.smsRow(t, `status = 'failed', error_class = 'permanent', error_code = 'x', sent_at = now() - interval '5 minutes'`)
	if _, err := f.pool.Exec(ctx, `UPDATE campaigns SET status = 'done_with_errors'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RequeueFailed(ctx, b.ID, false); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	f.smsRow(t, `provider_message_id = 'B-5-7'`)
	var fresh bool
	if err := f.pool.QueryRow(ctx, `SELECT sent_at > now() - interval '1 minute' FROM deliveries WHERE id = $1`, id).Scan(&fresh); err != nil || !fresh {
		t.Errorf("send time after a retry is still the first one (%v)", err)
	}
	matched, err := f.queue.ApplyStatus(ctx, providers.StatusEvent{Provider: "testsms", Channel: providers.ChannelSMS, ProviderMessageID: "sms-1",
		To: f.people[0].Phone, SentAt: time.Now().Add(-5 * time.Minute), Status: providers.StatusFailed})
	if status, _, pid := f.statusOf(t, id); err != nil || matched || status != "sent" || pid != "B-5-7" {
		t.Errorf("matched = %v, %v, row = %s %s; want the retried SMS untouched", matched, err, status, pid)
	}
}

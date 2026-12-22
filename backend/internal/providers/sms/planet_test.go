package sms_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet/mock"
)

func TestPlanetSMSReports(t *testing.T) {
	gw := mock.New(mock.Config{Token: "t", TwoWayNumbers: []string{"+48500100199"}, Balance: 100})
	defer gw.Close()
	srv := httptest.NewServer(gw)
	defer srv.Close()
	p, err := sms.NewPlanet(sms.PlanetConfig{BaseURL: srv.URL, Token: "t"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// ...190 is not delivered, ...191 gets no notification, ...194 is buffered.
	want := map[string]providers.DeliveryStatus{
		"+48500100190": providers.StatusFailed, "+48500100191": providers.StatusDelivered, "+48500100194": providers.StatusDelivered,
	}
	var ids []string
	byID := map[string]string{}
	for to := range want {
		res, err := p.SendSMS(ctx, providers.SMSBatch{From: "+48500100199", Body: "Zebranie", To: []string{to}})
		if err != nil {
			t.Fatal(err)
		}
		ids, byID[res.ProviderMessageID] = append(ids, res.ProviderMessageID), to
	}
	got, err := p.SMSReports(ctx, ids)
	if err != nil || len(got) != len(want) {
		t.Fatalf("SMSReports() = %+v, %v", got, err)
	}
	for _, r := range got {
		if byID[r.ProviderMessageID] != r.To || r.Status != want[r.To] {
			t.Errorf("report %+v, want status %s", r, want[r.To])
		}
		if r.Status == providers.StatusFailed && r.ErrorCode == "" {
			t.Errorf("failed report without a code: %+v", r)
		}
	}
	// The gateway allows one question every 3 minutes; the client keeps to it.
	_, err = p.SMSReports(ctx, ids)
	if f := providers.Classify(err); f.Class != providers.ClassTransient || f.RetryAfter <= 0 {
		t.Errorf("second question = %+v (%v), want transient with a delay", f, err)
	}
	if errors.Is(err, providers.ErrAmbiguousReports) {
		t.Error("asking too soon is not an ambiguous answer")
	}
}

func TestPlanetStatusCarriesSenderAndSendTime(t *testing.T) {
	n, err := smsplanet.ParseNotification([]byte(`{"notification":{"sentDate":"18-12-2026 10:00:00","messageId":"7","from":"48500100199",
		"delivered":"true","to":"500100101","deliveryDate":"18-12-2026 10:00:05"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if ev := sms.PlanetStatus(n); ev.From != "+48500100199" || ev.SentAt.IsZero() {
		t.Errorf("event = %+v, want the 2WAY number in E.164 and the send time", ev)
	}
	n.From = "SZKOLA"
	if ev := sms.PlanetStatus(n); ev.From != "SZKOLA" {
		t.Errorf("sender name = %q, want it unchanged", ev.From)
	}
}

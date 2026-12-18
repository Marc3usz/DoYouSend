package smsplanet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The test vector published in the API documentation (API -> Webhooki).
const (
	docKey       = "3e13a3d9d531cdb791b96b01b733f27c"
	docBody      = `{"notification":{"deliveryError":"","sentDate":"24-05-2024 11:45:24","parts":"1","messageId":"1234567","from":"AUTO HANDEL","delivered":"true","to":"600700800","deliveryDate":"24-05-2024 11:45:30"}}`
	docSignature = "Upe2XxZCyeQyqADt0RuQ4l8RtWgjaSlKzyB7ogGjs4g="
)

func TestSignatureMatchesDocumentation(t *testing.T) {
	if got := Sign([]byte(docBody), docKey); got != docSignature {
		t.Fatalf("Sign = %s, want %s", got, docSignature)
	}
	tests := []struct {
		name   string
		body   string
		header string
		key    string
		want   bool
	}{
		{"valid", docBody, docSignature, docKey, true},
		{"valid with spaces around header", docBody, " " + docSignature + " ", docKey, true},
		{"one byte changed", docBody[:len(docBody)-2] + "1\"}}", docSignature, docKey, false},
		{"re-encoded with whitespace", `{"notification": ` + docBody[16:], docSignature, docKey, false},
		{"wrong key", docBody, docSignature, "other", false},
		{"empty key", docBody, docSignature, "", false},
		{"empty header", docBody, "", docKey, false},
		{"not base64", docBody, "%%%", docKey, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VerifySignature([]byte(tt.body), tt.header, tt.key); got != tt.want {
				t.Errorf("VerifySignature = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseNotification(t *testing.T) {
	warsaw := Warsaw()
	tests := []struct {
		name    string
		body    string
		want    Notification
		wantErr bool
	}{
		{
			name: "documented example",
			body: strings.Replace(docBody, `"to":"600700800"`, `"to":"500100102"`, 1),
			want: Notification{MessageID: "1234567", From: "AUTO HANDEL", To: "+48500100102", Delivered: true, Parts: 1,
				SentAt:      time.Date(2024, 5, 24, 11, 45, 24, 0, warsaw),
				DeliveredAt: time.Date(2024, 5, 24, 11, 45, 30, 0, warsaw)},
		},
		{
			name: "documented example with trailing comma",
			body: `{"notification":{"messageId":"1234567","from":"AUTO HANDEL","delivered":"true","to":"500100102","deliveryDate":"24-05-2024 11:45:30",}}`,
			want: Notification{MessageID: "1234567", From: "AUTO HANDEL", To: "+48500100102", Delivered: true,
				DeliveredAt: time.Date(2024, 5, 24, 11, 45, 30, 0, warsaw)},
		},
		{
			name: "not delivered, native types",
			body: `{"notification":{"messageId":99,"to":"+48500100101","delivered":false,"deliveryError":9,"parts":2}}`,
			want: Notification{MessageID: "99", To: "+48500100101", ErrorCode: 9, Parts: 2},
		},
		{"comma inside a string survives", `{"notification":{"messageId":"1","to":"500100101","from":"A,}"}}`,
			Notification{MessageID: "1", To: "+48500100101", From: "A,}"}, false},
		{"missing to", `{"notification":{"messageId":"1"}}`, Notification{}, true},
		{"missing messageId", `{"notification":{"to":"500100102"}}`, Notification{}, true},
		{"not json", `delivered`, Notification{}, true},
		{"no envelope", `{"messageId":"1","to":"500100102"}`, Notification{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseNotification([]byte(tt.body))
			if tt.wantErr {
				if !errors.Is(err, ErrMalformedNotification) {
					t.Fatalf("err = %v, want ErrMalformedNotification", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.MessageID != tt.want.MessageID || got.To != tt.want.To || got.From != tt.want.From ||
				got.Delivered != tt.want.Delivered || got.Parts != tt.want.Parts || got.ErrorCode != tt.want.ErrorCode ||
				!got.SentAt.Equal(tt.want.SentAt) || !got.DeliveredAt.Equal(tt.want.DeliveredAt) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestNormalizeMSISDN(t *testing.T) {
	for in, want := range map[string]string{
		"500100102":       "+48500100102",
		"48500100102":     "+48500100102",
		"+48500100102":    "+48500100102",
		"+48 500-100-102": "+48500100102",
		"0048500100102":   "+48500100102",
		"+4915112345678":  "+4915112345678",
		"":                "",
		"AUTO HANDEL":     "AUTOHANDEL",
	} {
		if got := NormalizeMSISDN(in); got != want {
			t.Errorf("NormalizeMSISDN(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NationalNumber("+48500100102"); got != "500100102" {
		t.Errorf("NationalNumber = %q", got)
	}
	if got := NationalNumber("+4915112345678"); got != "4915112345678" {
		t.Errorf("NationalNumber foreign = %q", got)
	}
}

func TestWebhookManagement(t *testing.T) {
	var calls []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Form.Get("type")+" "+r.Form.Get("url"))
		switch r.URL.Path {
		case "/webhooks/list":
			_, _ = io.WriteString(w, `{"webhooks":[{"type":"MESSAGE_NOTIFICATION_WEBHOOK","url":"https://szkola.example/providers/sms/smsplanet/status"}]}`)
		default:
			_, _ = io.WriteString(w, `{"result":"OK"}`)
		}
	})
	ctx := context.Background()
	hooks, err := c.Webhooks(ctx)
	if err != nil || len(hooks) != 1 || hooks[0].Type != WebhookStatus {
		t.Fatalf("Webhooks = %v, %v", hooks, err)
	}
	if err := c.CreateStatusWebhook(ctx, "https://szkola.example/providers/sms/smsplanet/status"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateStatusWebhook(ctx, "http://insecure.example/hook"); ClassOf(err) != ClassPermanent {
		t.Errorf("http webhook URL accepted: %v", err)
	}
	if err := c.RemoveStatusWebhook(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /webhooks/list  ",
		"POST /webhooks/create MESSAGE_NOTIFICATION_WEBHOOK https://szkola.example/providers/sms/smsplanet/status",
		"POST /webhooks/remove MESSAGE_NOTIFICATION_WEBHOOK ",
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %q", calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("call %d = %q, want %q", i, calls[i], want[i])
		}
	}
}

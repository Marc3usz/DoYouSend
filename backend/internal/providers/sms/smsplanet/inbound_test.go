package smsplanet

import (
	"errors"
	"net/url"
	"testing"
	"time"
)

func TestParseInbound(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		query       url.Values
		want        InboundSMS
		wantErr     bool
	}{
		{
			name:        "form (mock format)",
			contentType: "application/x-www-form-urlencoded",
			body:        url.Values{"from": {"500100101"}, "to": {"48500100199"}, "text": {"  Będę na zebraniu. "}, "date": {"09-12-2026 18:30:00"}}.Encode(),
			want: InboundSMS{From: numA, To: twoW, Text: "Będę na zebraniu.",
				ReceivedAt: time.Date(2026, 12, 9, 18, 30, 0, 0, Warsaw())},
		},
		{
			name:        "json with other names",
			contentType: "application/json; charset=utf-8",
			body:        `{"sender":"+48500100101","recipient":"+48500100199","msg":"OK","messageId":12}`,
			want:        InboundSMS{ProviderID: "12", From: numA, To: twoW, Text: "OK"},
		},
		{
			name: "json wrapped in message",
			body: `{"message":{"msisdn":"48500100101","content":"STOP"}}`,
			want: InboundSMS{From: numA, Text: "STOP"},
		},
		{
			name:  "GET query",
			query: url.Values{"phone": {"500100101"}, "message": {"Tak"}, "receivedDate": {"2026-12-09T18:30:00+01:00"}},
			want:  InboundSMS{From: numA, Text: "Tak", ReceivedAt: time.Date(2026, 12, 9, 18, 30, 0, 0, Warsaw())},
		},
		{"no sender", "application/x-www-form-urlencoded", "text=hej", nil, InboundSMS{}, true},
		{"no text", "application/x-www-form-urlencoded", "from=500100101&text=%20", nil, InboundSMS{}, true},
		{"broken json", "application/json", `{"from":`, nil, InboundSMS{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseInbound(tt.contentType, []byte(tt.body), tt.query)
			if tt.wantErr {
				if !errors.Is(err, ErrMalformedInbound) {
					t.Fatalf("err = %v, want ErrMalformedInbound", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.From != tt.want.From || got.To != tt.want.To || got.Text != tt.want.Text ||
				got.ProviderID != tt.want.ProviderID || !got.ReceivedAt.Equal(tt.want.ReceivedAt) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestInboundDedupKey(t *testing.T) {
	a := InboundSMS{From: numA, To: twoW, Text: "Tak"}
	b := a
	if a.DedupKey() != b.DedupKey() {
		t.Error("same message, different keys")
	}
	b.Text = "Nie"
	if a.DedupKey() == b.DedupKey() {
		t.Error("different text, same key")
	}
	if got := (InboundSMS{ProviderID: "9"}).DedupKey(); got != "id:9" {
		t.Errorf("provider id key = %q", got)
	}
}

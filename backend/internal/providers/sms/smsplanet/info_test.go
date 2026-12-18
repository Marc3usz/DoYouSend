package smsplanet

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// infoSection builds one message section the way the documentation describes:
// 7 header lines, the CSV header row, then one row per number.
func infoSection(rows ...string) string {
	header := []string{
		"Nadawca;+48500100199", "Nazwa;", "Treść;Zebranie", "Data;24-05-2024 11:45:24",
		"Wysłane;2", "Dostarczone;1", "Zwroty;0",
		`"Numer telefonu";"Dostarczono";"Data dostarczenia";"Powód odrzucenia";"Pobrano opłatę"`,
	}
	return strings.Join(append(header, rows...), "\n")
}

func infoReply(t *testing.T, message string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"result": "OK", "message": message})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMessageInfo(t *testing.T) {
	one := infoSection(
		`"48500100101";"TAK";"24-05-2024 11:45:30";"";"TAK"`,
		`"48500100102";"NIE";"";"9";"NIE"`,
	)
	two := infoSection(`"500100103";"TAK";"24-05-2024 11:46:00";"";"TAK"`)

	t.Run("single id", func(t *testing.T) {
		var ids []string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			ids = r.PostForm["messageId"]
			_, _ = io.WriteString(w, infoReply(t, one))
		})
		got, err := c.MessageInfo(context.Background(), []MessageID{"77"})
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 || ids[0] != "77" {
			t.Errorf("ids sent = %v", ids)
		}
		if len(got) != 2 {
			t.Fatalf("rows = %+v", got)
		}
		if got[0].To != numA || !got[0].Delivered || !got[0].Charged || got[0].MessageID != "77" ||
			!got[0].DeliveredAt.Equal(time.Date(2024, 5, 24, 11, 45, 30, 0, Warsaw())) {
			t.Errorf("row 0 = %+v", got[0])
		}
		if got[1].To != numB || got[1].Delivered || got[1].Reason != "9" {
			t.Errorf("row 1 = %+v", got[1])
		}
	})

	t.Run("several ids, sections in order", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, infoReply(t, one+"\n\n"+two))
		})
		got, err := c.MessageInfo(context.Background(), []MessageID{"77", "B-5-78"})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got[2].MessageID != "B-5-78" || got[2].To != "+48500100103" {
			t.Errorf("rows = %+v", got)
		}
	})

	t.Run("section count mismatch is ambiguous", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, infoReply(t, one))
		})
		_, err := c.MessageInfo(context.Background(), []MessageID{"77", "78"})
		var e *Error
		if !errors.As(err, &e) || e.Reason != ReasonAmbiguousInfo {
			t.Errorf("err = %v, want ambiguous", err)
		}
	})

	t.Run("no table", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, infoReply(t, "coś innego"))
		})
		if _, err := c.MessageInfo(context.Background(), []MessageID{"77"}); err == nil {
			t.Error("garbage accepted")
		}
	})
}

func TestMessageInfoThrottle(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{"result":"OK","message":""}`)
	})
	c.infoGap = InfoMinInterval
	c.now = func() time.Time { return now }

	ctx := context.Background()
	if _, err := c.MessageInfo(ctx, []MessageID{"1"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	_, err := c.MessageInfo(ctx, []MessageID{"1"})
	var e *Error
	if !errors.As(err, &e) || e.Reason != ReasonInfoTooSoon || e.RetryAfter != 2*time.Minute {
		t.Fatalf("second call err = %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := c.MessageInfo(ctx, []MessageID{"1"}); err != nil {
		t.Fatalf("third call: %v", err)
	}
	if calls != 2 {
		t.Errorf("gateway calls = %d, want 2", calls)
	}
}

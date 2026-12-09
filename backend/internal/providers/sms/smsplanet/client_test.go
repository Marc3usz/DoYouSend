package smsplanet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fictional numbers only (+48 500 100 1NN)
const (
	numA = "+48500100101"
	numB = "+48500100102"
	twoW = "+48500100199"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client(), InfoMinInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewValidatesConfig(t *testing.T) {
	if _, err := New(Config{Token: ""}); err == nil {
		t.Error("empty token accepted")
	}
	if _, err := New(Config{BaseURL: "ftp://x", Token: "t"}); err == nil {
		t.Error("ftp base URL accepted")
	}
	c, err := New(Config{Token: "t"})
	if err != nil || c.baseURL != DefaultBaseURL {
		t.Errorf("default base URL = %q, %v", c.baseURL, err)
	}
}

func TestSendForm(t *testing.T) {
	var got url.Values
	var auth, ctype string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sms" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		auth, ctype = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		got, _ = url.ParseQuery(string(body))
		_, _ = io.WriteString(w, `{"messageId":"191919"}`)
	})
	text := "Zażółć gęślą jaźń — zebranie o 17:00"
	id, err := c.Send(context.Background(), SendRequest{From: twoW, Text: text, To: []string{numA, numB}, Test: true})
	if err != nil {
		t.Fatal(err)
	}
	if id != "191919" {
		t.Errorf("id = %q", id)
	}
	if auth != "Bearer test-token" {
		t.Errorf("Authorization = %q", auth)
	}
	if !strings.HasPrefix(ctype, "application/x-www-form-urlencoded") {
		t.Errorf("Content-Type = %q", ctype)
	}
	if got.Get("msg") != text {
		t.Errorf("msg changed: %q", got.Get("msg"))
	}
	if to := got["to"]; len(to) != 2 || to[0] != numA || to[1] != numB {
		t.Errorf("to = %v", to)
	}
	if got.Get("from") != twoW || got.Get("test") != "1" {
		t.Errorf("from/test = %q/%q", got.Get("from"), got.Get("test"))
	}
	// Rule 4: SMS and e-mail bodies are byte-identical, so Polish letters must
	// never be transliterated by the gateway.
	allowed := map[string]bool{"from": true, "msg": true, "to": true, "test": true, "transactional": true, "name": true}
	for k := range got {
		if !allowed[k] {
			t.Errorf("unexpected form field %q", k)
		}
	}
	if _, ok := got["clear_polish"]; ok {
		t.Error("clear_polish must never be sent")
	}
}

func TestSendReplies(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantID    MessageID
		wantClass Class
		reason    string
		code      int
	}{
		{"string id", 200, `{"messageId":"191919"}`, "191919", 0, "", 0},
		{"numeric id", 200, `{"messageId":191919}`, "191919", 0, "", 0},
		{"buffered id", 200, `{"messageId":"B-5-123456789"}`, "B-5-123456789", 0, "", 0},
		{"invalid token", 200, `{"errorMsg":"Niepoprawny klucz","errorCode":101}`, "", ClassConfig, ReasonCredentials, 101},
		{"token expired, string code", 200, `{"errorMsg":"x","errorCode":"203"}`, "", ClassConfig, ReasonCredentials, 203},
		{"bad sender", 200, `{"errorMsg":"x","errorCode":103}`, "", ClassConfig, ReasonSender, 103},
		{"too long", 200, `{"errorMsg":"x","errorCode":104}`, "", ClassPermanent, ReasonTooLong, 104},
		{"limit", 200, `{"errorMsg":"x","errorCode":105}`, "", ClassConfig, ReasonLimit, 105},
		{"all blacklisted", 200, `{"errorMsg":"x","errorCode":106}`, "", ClassPermanent, ReasonNoRecipients, 106},
		{"no funds", 200, `{"errorMsg":"x","errorCode":109}`, "", ClassConfig, ReasonFunds, 109},
		{"ip", 200, `{"errorMsg":"x","errorCode":110}`, "", ClassConfig, ReasonIP, 110},
		{"parse error", 200, `{"errorMsg":"x","errorCode":100}`, "", ClassPermanent, ReasonBadRequest, 100},
		{"unknown code", 200, `{"errorMsg":"x","errorCode":777}`, "", ClassPermanent, ReasonBadRequest, 777},
		{"api error with 400", 400, `{"errorMsg":"x","errorCode":106}`, "", ClassPermanent, ReasonNoRecipients, 106},
		{"rate limited", 429, ``, "", ClassTransient, ReasonRateLimit, 0},
		{"proxy down", 502, `<html>`, "", ClassTransient, ReasonUnavailable, 0},
		{"server error may have sent", 500, ``, "", ClassUnknown, ReasonUnavailable, 0},
		{"unauthorized", 401, ``, "", ClassConfig, ReasonCredentials, 0},
		{"2xx without id", 200, `{}`, "", ClassUnknown, ReasonBadResponse, 0},
		{"2xx not json", 200, `OK`, "", ClassUnknown, ReasonBadResponse, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			id, err := c.Send(context.Background(), SendRequest{From: twoW, Text: "x", To: []string{numA}})
			if tt.wantClass == 0 {
				if err != nil || id != tt.wantID {
					t.Fatalf("Send = %q, %v; want %q", id, err, tt.wantID)
				}
				return
			}
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want *Error", err)
			}
			if e.Class != tt.wantClass || e.Reason != tt.reason || e.Code != tt.code {
				t.Errorf("got class %v reason %q code %d; want %v %q %d", e.Class, e.Reason, e.Code, tt.wantClass, tt.reason, tt.code)
			}
			if tt.reason == ReasonRateLimit && e.RetryAfter != time.Minute {
				t.Errorf("RetryAfter = %v", e.RetryAfter)
			}
		})
	}
}

func TestErrorTextHasNoGatewayMessage(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"errorMsg":"numer 500100101 zablokowany","errorCode":106}`)
	})
	_, err := c.Send(context.Background(), SendRequest{From: twoW, Text: "x", To: []string{numA}})
	if err == nil || strings.Contains(err.Error(), "500100101") {
		t.Errorf("error text leaks the gateway message: %v", err)
	}
}

func TestSendTransportFailures(t *testing.T) {
	t.Run("dial failure is transient", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		base := srv.URL
		srv.Close() // nothing listens any more
		c, _ := New(Config{BaseURL: base, Token: "t", HTTPClient: &http.Client{Timeout: 2 * time.Second}})
		_, err := c.Send(context.Background(), SendRequest{From: twoW, Text: "x", To: []string{numA}})
		if ClassOf(err) != ClassTransient {
			t.Errorf("class = %v (%v), want transient", ClassOf(err), err)
		}
	})
	t.Run("timeout after connecting is unknown", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
		t.Cleanup(func() { close(release); srv.Close() })
		c, _ := New(Config{BaseURL: srv.URL, Token: "t", HTTPClient: &http.Client{Timeout: 200 * time.Millisecond}})
		_, err := c.Send(context.Background(), SendRequest{From: twoW, Text: "x", To: []string{numA}})
		if ClassOf(err) != ClassUnknown {
			t.Errorf("class = %v (%v), want unknown", ClassOf(err), err)
		}
	})
	t.Run("management call timeout is transient", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
		t.Cleanup(func() { close(release); srv.Close() })
		c, _ := New(Config{BaseURL: srv.URL, Token: "t", HTTPClient: &http.Client{Timeout: 200 * time.Millisecond}})
		_, err := c.Balance(context.Background())
		if ClassOf(err) != ClassTransient {
			t.Errorf("class = %v (%v), want transient", ClassOf(err), err)
		}
	})
}

func TestSendValidation(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("request sent") })
	for name, r := range map[string]SendRequest{
		"no from":       {Text: "x", To: []string{numA}},
		"no text":       {From: twoW, To: []string{numA}},
		"no recipients": {From: twoW, Text: "x"},
		"too many":      {From: twoW, Text: "x", To: make([]string, MaxRecipientsPerRequest+1)},
	} {
		if _, err := c.Send(context.Background(), r); ClassOf(err) != ClassPermanent {
			t.Errorf("%s: class = %v", name, ClassOf(err))
		}
	}
}

func TestCancel(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path != "/cancelMessage" || r.PostForm.Get("messageId") != "42" {
			t.Errorf("request %s %v", r.URL.Path, r.PostForm)
		}
		_, _ = io.WriteString(w, `{"result":"OK"}`)
	})
	if err := c.Cancel(context.Background(), "42"); err != nil {
		t.Fatal(err)
	}
	if err := c.Cancel(context.Background(), "B-5-1"); ClassOf(err) != ClassPermanent {
		t.Errorf("buffered cancel: %v", err)
	}
}

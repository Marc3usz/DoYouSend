package mock

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
)

// Fictional numbers only (+48 500 100 1NN); the last digits pick a scenario.
const (
	twoWay      = "+48500100199"
	okA         = "+48500100101"
	okB         = "+48500100102"
	undelivered = "+48500100190"
	noReport    = "+48500100191"
	failsAll    = "+48500100192"
	hangs       = "+48500100193"
	buffered    = "+48500100194"
	sigKey      = "test-signature-key"
)

// receiver collects what the mock posts to the webhook and inbound URLs.
type receiver struct {
	mu      sync.Mutex
	reports []smsplanet.Notification
	badSig  int
	inbound []smsplanet.InboundSMS
	got     chan struct{}
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	defer func() { rc.mu.Unlock(); rc.got <- struct{}{} }()
	switch r.URL.Path {
	case "/status":
		if !smsplanet.VerifySignature(body, r.Header.Get(smsplanet.SignatureHeader), sigKey) {
			rc.badSig++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n, err := smsplanet.ParseNotification(body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rc.reports = append(rc.reports, n)
	case "/inbound":
		m, err := smsplanet.ParseInbound(r.Header.Get("Content-Type"), body, r.URL.Query())
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rc.inbound = append(rc.inbound, m)
	}
}

func (rc *receiver) wait(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-rc.got:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out after %d of %d callbacks", i, n)
		}
	}
}

type harness struct {
	mock   *Server
	client *smsplanet.Client
	recv   *receiver
}

func setup(t *testing.T, mutate func(*Config)) harness {
	t.Helper()
	recv := &receiver{got: make(chan struct{}, 100)}
	target := httptest.NewServer(recv)
	t.Cleanup(target.Close)

	cfg := Config{
		Token: "mock-token", SignatureKey: sigKey, TwoWayNumbers: []string{twoWay}, SenderNames: []string{"SZKOLA"},
		Balance: 100, InboundURL: target.URL + "/inbound", HangFor: 2 * time.Second,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	m := New(cfg)
	m.SetWebhook(target.URL + "/status")
	srv := httptest.NewServer(m)
	t.Cleanup(func() { srv.Close(); m.Close() })

	c, err := smsplanet.New(smsplanet.Config{BaseURL: srv.URL, Token: "mock-token", InfoMinInterval: -1,
		HTTPClient: &http.Client{Timeout: 500 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	return harness{mock: m, client: c, recv: recv}
}

func TestSendAndReports(t *testing.T) {
	h := setup(t, nil)
	ctx := context.Background()
	id, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "Zebranie o 17:00 w sali 12.", To: []string{okA, "500100102", undelivered, okA, "12345", noReport}})
	if err != nil {
		t.Fatal(err)
	}
	h.recv.wait(t, 3) // okA, okB, undelivered; noReport sends nothing

	msgs := h.mock.Messages()
	if len(msgs) != 1 || len(msgs[0].Recipients) != 4 || msgs[0].Skipped != 2 {
		t.Fatalf("messages = %+v", msgs)
	}
	h.recv.mu.Lock()
	defer h.recv.mu.Unlock()
	if h.recv.badSig != 0 {
		t.Errorf("%d notifications failed signature checks", h.recv.badSig)
	}
	byTo := map[string]smsplanet.Notification{}
	for _, n := range h.recv.reports {
		if n.MessageID != id {
			t.Errorf("notification id %s, want %s", n.MessageID, id)
		}
		byTo[n.To] = n
	}
	if n := byTo[okA]; !n.Delivered || n.Parts != 1 || n.DeliveredAt.IsZero() {
		t.Errorf("okA = %+v", n)
	}
	if n := byTo[okB]; !n.Delivered {
		t.Errorf("okB = %+v", n)
	}
	if n := byTo[undelivered]; n.Delivered || n.ErrorCode != 9 {
		t.Errorf("undelivered = %+v", n)
	}
	if _, ok := byTo[noReport]; ok {
		t.Error("no_report scenario sent a notification")
	}
}

func TestMessageInfoSeesMissingReport(t *testing.T) {
	h := setup(t, nil)
	ctx := context.Background()
	id, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{noReport, undelivered}})
	if err != nil {
		t.Fatal(err)
	}
	h.recv.wait(t, 1)
	rows, err := h.client.MessageInfo(ctx, []smsplanet.MessageID{id})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]smsplanet.RecipientStatus{}
	for _, r := range rows {
		got[r.To] = r
	}
	if !got[noReport].Delivered || got[undelivered].Delivered || got[undelivered].Reason != "9" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestScenarios(t *testing.T) {
	ctx := context.Background()

	t.Run("one number fails the whole request", func(t *testing.T) {
		h := setup(t, nil)
		_, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{okA, failsAll}})
		var e *smsplanet.Error
		if !errors.As(err, &e) || e.Code != 106 || e.Class != smsplanet.ClassPermanent {
			t.Errorf("err = %v", err)
		}
		if len(h.mock.Messages()) != 0 {
			t.Error("failed request was stored")
		}
	})

	t.Run("hang leaves the outcome unknown but the message goes out", func(t *testing.T) {
		h := setup(t, func(c *Config) { c.HangFor = 800 * time.Millisecond })
		_, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{hangs}})
		if smsplanet.ClassOf(err) != smsplanet.ClassUnknown {
			t.Fatalf("class = %v (%v), want unknown", smsplanet.ClassOf(err), err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for len(h.mock.Messages()) == 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if len(h.mock.Messages()) != 1 {
			t.Error("hung request was not accepted afterwards")
		}
	})

	t.Run("buffered id, notification with final id", func(t *testing.T) {
		h := setup(t, nil)
		id, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{buffered}})
		if err != nil || !id.IsBuffered() {
			t.Fatalf("id = %q, %v", id, err)
		}
		h.recv.wait(t, 1)
		h.recv.mu.Lock()
		got := h.recv.reports[0].MessageID
		h.recv.mu.Unlock()
		if got.IsBuffered() || "B-5-"+string(got) != string(id) {
			t.Errorf("notification id %q for buffered %q", got, id)
		}
		if rows, err := h.client.MessageInfo(ctx, []smsplanet.MessageID{id}); err != nil || len(rows) != 1 {
			t.Errorf("info by buffered id = %+v, %v", rows, err)
		}
	})

	t.Run("forced failure", func(t *testing.T) {
		h := setup(t, nil)
		h.mock.mu.Lock()
		h.mock.failCode = 109
		h.mock.mu.Unlock()
		_, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{okA}})
		var e *smsplanet.Error
		if !errors.As(err, &e) || e.Reason != smsplanet.ReasonFunds || e.Class != smsplanet.ClassConfig {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("unknown sender", func(t *testing.T) {
		h := setup(t, nil)
		_, err := h.client.Send(ctx, smsplanet.SendRequest{From: "INNA", Text: "x", To: []string{okA}})
		if e := new(smsplanet.Error); !errors.As(err, &e) || e.Reason != smsplanet.ReasonSender {
			t.Errorf("sender err = %v", err)
		}
	})

	t.Run("test mode sends no report and costs nothing", func(t *testing.T) {
		h := setup(t, nil)
		if _, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{okA}, Test: true}); err != nil {
			t.Fatal(err)
		}
		if b, _ := h.client.Balance(ctx); b != 100 {
			t.Errorf("balance = %v", b)
		}
		time.Sleep(100 * time.Millisecond)
		h.recv.mu.Lock()
		n := len(h.recv.reports)
		h.recv.mu.Unlock()
		if n != 0 {
			t.Errorf("%d reports in test mode", n)
		}
	})

	t.Run("blacklisted numbers are skipped", func(t *testing.T) {
		h := setup(t, nil)
		if err := h.client.BlacklistAdd(ctx, okA); err != nil {
			t.Fatal(err)
		}
		_, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "x", To: []string{okA}})
		if e := new(smsplanet.Error); !errors.As(err, &e) || e.Code != 106 {
			t.Errorf("err = %v", err)
		}
	})
}

func TestWrongToken(t *testing.T) {
	m := New(Config{Token: "right"})
	srv := httptest.NewServer(m)
	t.Cleanup(func() { srv.Close(); m.Close() })
	c, _ := smsplanet.New(smsplanet.Config{BaseURL: srv.URL, Token: "wrong"})
	_, err := c.Balance(context.Background())
	var e *smsplanet.Error
	if !errors.As(err, &e) || e.Reason != smsplanet.ReasonCredentials || e.Class != smsplanet.ClassConfig {
		t.Errorf("err = %v", err)
	}
}

func TestAccountAndWebhooks(t *testing.T) {
	h := setup(t, nil)
	ctx := context.Background()
	if _, err := h.client.Send(ctx, smsplanet.SendRequest{From: twoWay, Text: "Zażółć", To: []string{okA, okB}}); err != nil {
		t.Fatal(err)
	}
	if b, err := h.client.Balance(ctx); err != nil || b != 98 {
		t.Errorf("balance = %v, %v", b, err)
	}
	if nums, err := h.client.SenderFields(ctx, smsplanet.Product2WAY); err != nil || len(nums) != 1 || nums[0] != "48500100199" {
		t.Errorf("2WAY numbers = %v, %v", nums, err)
	}
	if n, err := h.client.PartsCount(ctx, "Zażółć gęślą jaźń"); err != nil || n != 1 {
		t.Errorf("parts = %d, %v", n, err)
	}
	if err := h.client.CreateStatusWebhook(ctx, "https://szkola.example/hook"); err == nil {
		t.Error("second webhook of the same type accepted")
	}
	if err := h.client.RemoveStatusWebhook(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.client.CreateStatusWebhook(ctx, "https://szkola.example/hook"); err != nil {
		t.Fatal(err)
	}
	hooks, err := h.client.Webhooks(ctx)
	if err != nil || len(hooks) != 1 || hooks[0].URL != "https://szkola.example/hook" {
		t.Errorf("webhooks = %v, %v", hooks, err)
	}
}

func TestReplyForwarding(t *testing.T) {
	h := setup(t, nil)
	srv := httptest.NewServer(h.mock)
	t.Cleanup(srv.Close)

	resp, err := http.PostForm(srv.URL+"/mock/inbound", url.Values{"from": {okA}, "text": {"Dziękuję, będę. STOP?"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	h.recv.wait(t, 1)
	h.recv.mu.Lock()
	defer h.recv.mu.Unlock()
	if len(h.recv.inbound) != 1 {
		t.Fatalf("inbound = %+v", h.recv.inbound)
	}
	got := h.recv.inbound[0]
	if got.From != okA || got.To != twoWay || got.Text != "Dziękuję, będę. STOP?" || got.ReceivedAt.IsZero() {
		t.Errorf("forwarded = %+v", got)
	}
}

func TestIndexPage(t *testing.T) {
	h := setup(t, nil)
	if _, err := h.client.Send(context.Background(), smsplanet.SendRequest{From: twoWay, Text: "<b>x</b>", To: []string{okA}, Test: true}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.mock.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Atrapa SMSPlanet") || strings.Contains(body, "<b>x</b>") {
		t.Errorf("index status %d, escaped=%v", rec.Code, !strings.Contains(body, "<b>x</b>"))
	}
}

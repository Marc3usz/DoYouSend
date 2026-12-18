// Package mock is a local stand-in for the SMSPlanet API: the SMS counterpart of
// Mailpit. It implements the endpoints the smsplanet client uses, keeps every
// "sent" SMS in memory for inspection, sends signed delivery notifications to
// the registered webhook and forwards simulated replies to the inbound URL.
// Nothing ever leaves the machine.
//
// Scenarios are chosen by the last three digits of a recipient number (use the
// fictional +48 500 100 1NN pool):
//
//	...190  not delivered (deliveryError 9)
//	...191  no delivery notification at all (reconcile has to find it)
//	...192  the whole request fails with errorCode 106 (tests per-recipient fallback)
//	...193  the request hangs for Config.HangFor (client timeout -> unknown outcome)
//	...194  the request is buffered: messageId "B-5-<n>"; the notification
//	        carries the final numeric ID, the worst case the docs leave open
//
// POST /mock/fail?code=109 makes every send fail with that errorCode (0 clears).
// The inbound format the mock sends is an assumption; see smsplanet.ParseInbound.
package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
)

// Config configures the mock.
type Config struct {
	// Token is the only accepted API token.
	Token string
	// SignatureKey signs delivery notifications (header Signature).
	SignatureKey string
	// TwoWayNumbers are the 2WAY numbers (E.164) usable as "from".
	TwoWayNumbers []string
	// SenderNames are approved alphanumeric senders ("TEST" is always allowed).
	SenderNames []string
	// Balance is the starting PrePaid balance in points (one point per part).
	Balance float64
	// DLRDelay is how long after a send the notification goes out.
	DLRDelay time.Duration
	// InboundURL receives simulated replies (the panel's "przekierowanie na URL").
	InboundURL string
	// HangFor is how long a ...193 request hangs.
	HangFor time.Duration
	// InfoMinInterval throttles getMessageInfo like the gateway (0 = no throttle).
	InfoMinInterval time.Duration
	HTTPClient      *http.Client
	Now             func() time.Time
	Logger          *slog.Logger
}

// Recipient is one recipient of a sent request.
type Recipient struct {
	To        string    `json:"to"` // E.164
	Scenario  string    `json:"scenario"`
	Delivered bool      `json:"delivered"`
	ErrorCode int       `json:"errorCode,omitempty"`
	ReportAt  time.Time `json:"reportAt"`
	Reported  bool      `json:"reported"`
}

// Message is one accepted send request.
type Message struct {
	ID         string      `json:"messageId"`
	FinalID    string      `json:"finalId"` // differs from ID only for buffered requests
	From       string      `json:"from"`
	Text       string      `json:"text"`
	Parts      int         `json:"parts"`
	Test       bool        `json:"test"`
	Recipients []Recipient `json:"recipients"`
	Skipped    int         `json:"skipped"` // invalid, duplicate or blacklisted numbers
	CreatedAt  time.Time   `json:"createdAt"`
}

// Server is the mock. Create it with New and Close it to stop pending notifications.
type Server struct {
	cfg Config
	log *slog.Logger
	mux *http.ServeMux

	mu        sync.Mutex
	nextID    int
	messages  []*Message
	webhook   string
	blacklist map[string]bool
	failCode  int
	balance   float64
	lastInfo  time.Time
	timers    []*time.Timer
	closed    bool
	wg        sync.WaitGroup
}

// New returns a mock with its routes registered.
func New(cfg Config) *Server {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.HangFor == 0 {
		cfg.HangFor = 35 * time.Second
	}
	s := &Server{cfg: cfg, log: cfg.Logger, mux: http.NewServeMux(), blacklist: map[string]bool{}, nextID: 1000, balance: cfg.Balance}

	api := func(h http.HandlerFunc) http.HandlerFunc { return s.authorized(h) }
	s.mux.HandleFunc("/sms", api(s.handleSend))
	s.mux.HandleFunc("GET /sms/parts-count", api(s.handlePartsCount))
	s.mux.HandleFunc("POST /getMessageInfo", api(s.handleInfo))
	s.mux.HandleFunc("POST /getBalance", api(s.handleBalance))
	s.mux.HandleFunc("POST /getSenderFields", api(s.handleSenderFields))
	s.mux.HandleFunc("POST /cancelMessage", api(s.ok))
	s.mux.HandleFunc("POST /blacklist/add", api(s.handleBlacklist(true)))
	s.mux.HandleFunc("POST /blacklist/remove", api(s.handleBlacklist(false)))
	s.mux.HandleFunc("POST /webhooks/create", api(s.handleWebhookCreate))
	s.mux.HandleFunc("POST /webhooks/remove", api(s.handleWebhookRemove))
	s.mux.HandleFunc("GET /webhooks/list", api(s.handleWebhookList))

	s.mux.HandleFunc("GET /mock/messages", s.handleMessages)
	s.mux.HandleFunc("POST /mock/inbound", s.handleInbound)
	s.mux.HandleFunc("POST /mock/fail", s.handleFail)
	s.mux.HandleFunc("POST /mock/reset", s.handleReset)
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Close cancels pending notifications and waits for those in flight.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	for _, t := range s.timers {
		if t.Stop() {
			s.wg.Done()
		}
	}
	s.timers = nil
	s.mu.Unlock()
	s.wg.Wait()
}

// Messages returns a copy of what was sent, oldest first.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Message, len(s.messages))
	for i, m := range s.messages {
		out[i] = *m
		out[i].Recipients = append([]Recipient(nil), m.Recipients...)
	}
	return out
}

// ---------------------------------------------------------------- API

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// apiError replies like the gateway: HTTP 200 with errorMsg and errorCode.
func apiError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, map[string]any{"errorMsg": msg, "errorCode": code})
}

func (s *Server) ok(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"result": "OK"})
}

func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			apiError(w, 101, "Niepoprawny klucz - sprawdź swój klucz API.")
			return
		}
		if s.cfg.Token == "" || strings.TrimPrefix(auth, "Bearer ") != s.cfg.Token {
			apiError(w, 201, "Niepoprawny token API.")
			return
		}
		next(w, r)
	}
}

func (s *Server) allowedSender(from string) bool {
	if from == "TEST" {
		return true
	}
	for _, n := range s.cfg.SenderNames {
		if n == from {
			return true
		}
	}
	norm := smsplanet.NormalizeMSISDN(from)
	for _, n := range s.cfg.TwoWayNumbers {
		if smsplanet.NormalizeMSISDN(n) == norm {
			return true
		}
	}
	return false
}

func validNumber(e164 string) bool {
	if !strings.HasPrefix(e164, "+") || len(e164) < 9 || len(e164) > 16 {
		return false
	}
	if strings.HasPrefix(e164, "+48") && len(e164) != 12 {
		return false
	}
	_, err := strconv.ParseUint(e164[1:], 10, 64)
	return err == nil
}

func scenario(e164 string) string {
	switch {
	case strings.HasSuffix(e164, "190"):
		return "undelivered"
	case strings.HasSuffix(e164, "191"):
		return "no_report"
	case strings.HasSuffix(e164, "192"):
		return "request_fails"
	case strings.HasSuffix(e164, "193"):
		return "hang"
	case strings.HasSuffix(e164, "194"):
		return "buffered"
	}
	return "delivered"
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		apiError(w, 100, "Błąd parsowania danych.")
		return
	}
	from, text, test := r.Form.Get("from"), r.Form.Get("msg"), r.Form.Get("test") == "1"
	if from == "" || text == "" {
		apiError(w, 100, "Błąd parsowania danych.")
		return
	}
	if !s.allowedSender(from) {
		apiError(w, 103, "Niepoprawne pole nadawcy.")
		return
	}
	if len(r.Form["to"]) > smsplanet.MaxRecipientsPerRequest {
		apiError(w, 111, "Limit odbiorców to 10 000.")
		return
	}
	parts := messaging.MeasureSMS(text).Parts
	if parts > smsplanet.MaxParts {
		apiError(w, 104, "Wiadomość jest za długa.")
		return
	}

	s.mu.Lock()
	failCode := s.failCode
	s.mu.Unlock()
	if failCode != 0 {
		apiError(w, failCode, "Błąd wymuszony w atrapie (POST /mock/fail).")
		return
	}

	// The gateway silently skips invalid numbers and duplicates.
	seen := map[string]bool{}
	var accepted []string
	skipped := 0
	hang, buffered := false, false
	for _, raw := range r.Form["to"] {
		n := smsplanet.NormalizeMSISDN(raw)
		if !validNumber(n) || seen[n] {
			skipped++
			continue
		}
		seen[n] = true
		switch scenario(n) {
		case "request_fails":
			apiError(w, 106, "Lista odbiorców jest pusta lub wszyscy są na czarnej liście.")
			return
		case "hang":
			hang = true
		case "buffered":
			buffered = true
		}
		s.mu.Lock()
		blocked := s.blacklist[n]
		s.mu.Unlock()
		if blocked {
			skipped++
			continue
		}
		accepted = append(accepted, n)
	}
	if len(accepted) == 0 {
		apiError(w, 106, "Lista odbiorców jest pusta lub wszyscy są na czarnej liście.")
		return
	}
	if hang {
		select {
		case <-time.After(s.cfg.HangFor):
		case <-r.Context().Done():
		}
		// The request is "accepted" anyway: the client cannot know it was.
	}

	now := s.cfg.Now()
	s.mu.Lock()
	s.nextID++
	final := strconv.Itoa(s.nextID)
	m := &Message{ID: final, FinalID: final, From: from, Text: text, Parts: parts, Test: test, Skipped: skipped, CreatedAt: now}
	if buffered {
		m.ID = "B-5-" + final
	}
	for _, n := range accepted {
		rc := Recipient{To: n, Scenario: scenario(n), Delivered: true, ReportAt: now.Add(s.cfg.DLRDelay)}
		if rc.Scenario == "undelivered" {
			rc.Delivered, rc.ErrorCode = false, 9
		}
		m.Recipients = append(m.Recipients, rc)
	}
	if !test {
		s.balance -= float64(parts * len(accepted))
	}
	s.messages = append(s.messages, m)
	if !test {
		for i := range m.Recipients {
			if m.Recipients[i].Scenario != "no_report" {
				s.scheduleReport(m, i)
			}
		}
	}
	s.mu.Unlock()

	s.log.Info("smsplanet mock: accepted", "message_id", m.ID, "recipients", len(accepted), "skipped", skipped, "parts", parts, "test", test)
	writeJSON(w, map[string]string{"messageId": m.ID})
}

// scheduleReport queues the notification for recipient i. Caller holds s.mu.
func (s *Server) scheduleReport(m *Message, i int) {
	if s.closed {
		return
	}
	s.wg.Add(1)
	t := time.AfterFunc(s.cfg.DLRDelay, func() {
		defer s.wg.Done()
		s.sendReport(m, i)
	})
	s.timers = append(s.timers, t)
}

// notification mirrors the documented payload, field order included, every value a string.
type notification struct {
	DeliveryError string `json:"deliveryError"`
	SentDate      string `json:"sentDate"`
	Parts         string `json:"parts"`
	MessageID     string `json:"messageId"`
	From          string `json:"from"`
	Delivered     string `json:"delivered"`
	To            string `json:"to"`
	DeliveryDate  string `json:"deliveryDate"`
}

const dateLayout = "02-01-2006 15:04:05"

func (s *Server) sendReport(m *Message, i int) {
	s.mu.Lock()
	target := s.webhook
	rc := m.Recipients[i]
	s.mu.Unlock()
	if target == "" {
		return
	}
	loc := smsplanet.Warsaw()
	n := notification{
		SentDate:  m.CreatedAt.In(loc).Format(dateLayout),
		Parts:     strconv.Itoa(m.Parts),
		MessageID: m.FinalID,
		From:      m.From,
		Delivered: strconv.FormatBool(rc.Delivered),
		To:        smsplanet.NationalNumber(rc.To),
	}
	if rc.Delivered {
		n.DeliveryDate = s.cfg.Now().In(loc).Format(dateLayout)
	} else {
		n.DeliveryError = strconv.Itoa(rc.ErrorCode)
	}
	body, err := json.Marshal(map[string]notification{"notification": n})
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(smsplanet.SignatureHeader, smsplanet.Sign(body, s.cfg.SignatureKey))
	resp, err := s.cfg.HTTPClient.Do(req)
	status := 0
	if err == nil {
		status = resp.StatusCode
		_ = resp.Body.Close()
	}
	s.mu.Lock()
	m.Recipients[i].Reported = err == nil && status == http.StatusOK
	s.mu.Unlock()
	s.log.Info("smsplanet mock: notification", "message_id", m.FinalID, "status", status, "error", err != nil)
}

func (s *Server) handlePartsCount(w http.ResponseWriter, r *http.Request) {
	_, _ = fmt.Fprint(w, messaging.MeasureSMS(r.URL.Query().Get("content")).Parts)
}

func (s *Server) handleBalance(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	b := s.balance
	s.mu.Unlock()
	writeJSON(w, map[string]float64{"balance": b})
}

func (s *Server) handleSenderFields(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	var list []string
	switch r.PostForm.Get("product") {
	case "2WAY":
		for _, n := range s.cfg.TwoWayNumbers {
			list = append(list, strings.TrimPrefix(smsplanet.NormalizeMSISDN(n), "+"))
		}
	case "MMS":
	default:
		list = append([]string{"TEST"}, s.cfg.SenderNames...)
	}
	writeJSON(w, map[string]string{"senderFields": strings.Join(list, ",")})
}

func (s *Server) handleBlacklist(add bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		n := smsplanet.NormalizeMSISDN(r.PostForm.Get("msisdn"))
		if n == "" {
			apiError(w, 100, "Brak numeru.")
			return
		}
		s.mu.Lock()
		if add {
			s.blacklist[n] = true
		} else {
			delete(s.blacklist, n)
		}
		s.mu.Unlock()
		s.ok(w, r)
	}
}

func (s *Server) handleWebhookCreate(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.PostForm.Get("type") != smsplanet.WebhookStatus || r.PostForm.Get("url") == "" {
		apiError(w, 100, "Błąd parsowania danych.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.webhook != "" {
		apiError(w, 100, "Możliwe jest dodanie tylko jednego webhooka danego typu.")
		return
	}
	s.webhook = r.PostForm.Get("url")
	s.ok(w, r)
}

func (s *Server) handleWebhookRemove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.webhook = ""
	s.mu.Unlock()
	s.ok(w, r)
}

func (s *Server) handleWebhookList(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hooks := []smsplanet.Webhook{}
	if s.webhook != "" {
		hooks = append(hooks, smsplanet.Webhook{Type: smsplanet.WebhookStatus, URL: s.webhook})
	}
	writeJSON(w, map[string]any{"webhooks": hooks})
}

// SetWebhook registers the notification URL directly (startup flag, tests).
func (s *Server) SetWebhook(target string) {
	s.mu.Lock()
	s.webhook = target
	s.mu.Unlock()
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	now := s.cfg.Now()
	s.mu.Lock()
	if s.cfg.InfoMinInterval > 0 && !s.lastInfo.IsZero() && now.Sub(s.lastInfo) < s.cfg.InfoMinInterval {
		s.mu.Unlock()
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	s.lastInfo = now
	byID := map[string]*Message{}
	for _, m := range s.messages {
		byID[m.ID], byID[m.FinalID] = m, m
	}
	var sections []string
	for _, id := range r.PostForm["messageId"] {
		m, ok := byID[id]
		if !ok {
			continue
		}
		sections = append(sections, infoSection(m, now))
	}
	s.mu.Unlock()
	writeJSON(w, map[string]string{"result": "OK", "message": strings.Join(sections, "\n\n")})
}

// infoSection renders one message like the documented CSV. Caller holds s.mu.
func infoSection(m *Message, now time.Time) string {
	loc := smsplanet.Warsaw()
	delivered := 0
	var rows []string
	for _, rc := range m.Recipients {
		state, date, reason, charged := "NIE", "", "", "TAK"
		// "no_report" only loses the webhook: the gateway still knows the outcome.
		if !m.Test && !now.Before(rc.ReportAt) {
			if rc.Delivered {
				state, date = "TAK", rc.ReportAt.In(loc).Format(dateLayout)
				delivered++
			} else {
				reason = strconv.Itoa(rc.ErrorCode)
			}
		}
		rows = append(rows, fmt.Sprintf(`"%s";"%s";"%s";"%s";"%s"`, smsplanet.NationalNumber(rc.To), state, date, reason, charged))
	}
	header := []string{
		"Nadawca;" + m.From,
		"Nazwa;",
		"Treść;" + strings.ReplaceAll(m.Text, "\n", " "),
		"Data;" + m.CreatedAt.In(loc).Format(dateLayout),
		"Wysłane;" + strconv.Itoa(len(m.Recipients)),
		"Dostarczone;" + strconv.Itoa(delivered),
		"Zwroty;0",
		`"Numer telefonu";"Dostarczono";"Data dostarczenia";"Powód odrzucenia";"Pobrano opłatę"`,
	}
	return strings.Join(append(header, rows...), "\n")
}

// ---------------------------------------------------------------- mock controls

func (s *Server) handleMessages(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.Messages())
}

func (s *Server) handleFail(w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(r.URL.Query().Get("code"))
	if err != nil {
		http.Error(w, "code=<errorCode> (0 clears)", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.failCode = code
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReset(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.messages, s.failCode, s.balance, s.blacklist = nil, 0, s.cfg.Balance, map[string]bool{}
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// InboundForm is what the mock sends to the inbound URL (an assumed format).
func InboundForm(from, to, text string, at time.Time) url.Values {
	return url.Values{
		"from": {smsplanet.NationalNumber(smsplanet.NormalizeMSISDN(from))},
		"to":   {smsplanet.NationalNumber(smsplanet.NormalizeMSISDN(to))},
		"text": {text},
		"date": {at.In(smsplanet.Warsaw()).Format(dateLayout)},
	}
}

// Reply forwards a simulated reply to the inbound URL and returns the HTTP status.
func (s *Server) Reply(ctx context.Context, from, to, text string) (int, error) {
	if s.cfg.InboundURL == "" {
		return 0, fmt.Errorf("no inbound URL configured")
	}
	if to == "" && len(s.cfg.TwoWayNumbers) > 0 {
		to = s.cfg.TwoWayNumbers[0]
	}
	form := InboundForm(from, to, text, s.cfg.Now())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.InboundURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	s.log.Info("smsplanet mock: reply forwarded", "status", resp.StatusCode)
	return resp.StatusCode, nil
}

func (s *Server) handleInbound(w http.ResponseWriter, r *http.Request) {
	var in struct{ From, To, Text string }
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
	} else {
		_ = r.ParseForm()
		in.From, in.To, in.Text = r.PostForm.Get("from"), r.PostForm.Get("to"), r.PostForm.Get("text")
	}
	if in.From == "" || in.Text == "" {
		http.Error(w, "from and text are required", http.StatusBadRequest)
		return
	}
	status, err := s.Reply(r.Context(), in.From, in.To, in.Text)
	if err != nil {
		http.Error(w, "forward failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	if r.Header.Get("Accept") == "application/json" || strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, map[string]int{"forwardStatus": status})
		return
	}
	http.Redirect(w, r, "/?forward="+strconv.Itoa(status), http.StatusSeeOther)
}

var indexTmpl = template.Must(template.New("index").Funcs(template.FuncMap{
	"fmt": func(t time.Time) string { return t.In(smsplanet.Warsaw()).Format("02.01 15:04:05") },
}).Parse(`<!doctype html><html lang="pl"><head><meta charset="utf-8"><title>Atrapa SMSPlanet</title>
<style>body{font:14px system-ui,sans-serif;margin:2rem;max-width:70rem}table{border-collapse:collapse;width:100%}
td,th{border-bottom:1px solid #ddd;padding:.4rem;text-align:left;vertical-align:top}pre{white-space:pre-wrap;margin:0}
form{margin:1rem 0;padding:1rem;background:#f5f5f5}input,textarea{font:inherit}.m{color:#666}</style></head><body>
<h1>Atrapa SMSPlanet</h1>
<p class="m">Nic nie wychodzi na zewnątrz. Webhook statusów: {{if .Webhook}}{{.Webhook}}{{else}}<b>niezarejestrowany</b>{{end}}.
Saldo: {{.Balance}} pkt.{{if .Forward}} Ostatnie przekazanie odpowiedzi: HTTP {{.Forward}}.{{end}}</p>
<form method="post" action="/mock/inbound"><b>Odpowiedź rodzica</b><br>
Od <input name="from" value="+48500100101" size="14"> na <input name="to" value="{{.TwoWay}}" size="14"><br>
<textarea name="text" rows="2" cols="60">Dziękuję, będę.</textarea><br><button>Wyślij do aplikacji</button></form>
<table><tr><th>Czas</th><th>ID</th><th>Od</th><th>Do</th><th>Treść</th><th>Części</th></tr>
{{range .Messages}}<tr><td>{{fmt .CreatedAt}}</td><td>{{.ID}}{{if .Test}} (test){{end}}</td><td>{{.From}}</td>
<td>{{range .Recipients}}{{.To}} <span class="m">{{.Scenario}}{{if .Reported}} ✓{{end}}</span><br>{{end}}{{if .Skipped}}<span class="m">pominięte: {{.Skipped}}</span>{{end}}</td>
<td><pre>{{.Text}}</pre></td><td>{{.Parts}}</td></tr>{{else}}<tr><td colspan="6" class="m">Jeszcze nic nie wysłano.</td></tr>{{end}}
</table></body></html>`))

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	msgs := s.Messages()
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].CreatedAt.After(msgs[j].CreatedAt) })
	s.mu.Lock()
	data := map[string]any{"Messages": msgs, "Webhook": s.webhook, "Balance": s.balance, "Forward": r.URL.Query().Get("forward"), "TwoWay": ""}
	s.mu.Unlock()
	if len(s.cfg.TwoWayNumbers) > 0 {
		data["TwoWay"] = s.cfg.TwoWayNumbers[0]
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = indexTmpl.Execute(w, data)
}

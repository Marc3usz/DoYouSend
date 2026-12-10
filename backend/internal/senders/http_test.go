package senders

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// rejectingAPI is a DomainAPI whose operator refuses every new domain.
type rejectingAPI struct{ fakeAPI }

func (rejectingAPI) CreateDomain(context.Context, string) (ProviderDomain, error) {
	return ProviderDomain{}, &RejectedError{Message: "domain not allowed on this plan"}
}

// httpEnv is a Handler over an in-memory service; signedIn false makes the
// user lookup fail like a request without a session.
type httpEnv struct {
	t        *testing.T
	mux      *http.ServeMux
	svc      *Service
	store    *memStore
	logs     *strings.Builder
	signedIn bool
}

func newHTTPEnv(t *testing.T, cfg *Config) *httpEnv {
	t.Helper()
	svc, store, _, _ := newService(cfg)
	return buildHTTPEnv(t, svc, store)
}

func buildHTTPEnv(t *testing.T, svc *Service, store *memStore) *httpEnv {
	t.Helper()
	env := &httpEnv{t: t, svc: svc, store: store, logs: &strings.Builder{}, signedIn: true, mux: http.NewServeMux()}
	user := func(context.Context) (User, bool) { return anna, env.signedIn }
	NewHandler(svc, user, slog.New(slog.NewTextHandler(env.logs, nil))).Register(env.mux)
	return env
}

func (e *httpEnv) do(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a JSON object: %v: %s", err, rec.Body)
	}
	return out
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	body := jsonBody(t, rec)
	if rec.Code != status || body["code"] != code {
		t.Fatalf("= %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	return body
}

func TestNewHandlerDefaultsTheLogger(t *testing.T) {
	svc, _, _, _ := newService(liveConfig())

	if h := NewHandler(svc, func(context.Context) (User, bool) { return User{}, false }, nil); h.logger == nil {
		t.Error("logger is nil, want slog.Default()")
	}
}

func TestMyOptions(t *testing.T) {
	t.Run("lists the options of the signed-in user", func(t *testing.T) {
		cfg := liveConfig()
		cfg.Live, cfg.Provider = false, "fake"
		env := newHTTPEnv(t, cfg)

		rec := env.do(http.MethodGet, "/api/me/senders", "")

		body := jsonBody(t, rec)
		items, _ := body["items"].([]any)
		if rec.Code != http.StatusOK || len(items) != 2 || body["defaultId"] != IDOwn {
			t.Fatalf("= %d %s, want 200 with shared and own, default own", rec.Code, rec.Body)
		}
		own := items[1].(map[string]any)
		if own["id"] != IDOwn || own["email"] != "anna.nowak@szkola.example.test" || own["usable"] != true || own["reason"] != nil {
			t.Errorf("own = %v, want usable with no reason", own)
		}
	})

	t.Run("explains why an own address is unusable", func(t *testing.T) {
		env := newHTTPEnv(t, liveConfig())

		rec := env.do(http.MethodGet, "/api/me/senders", "")

		items, _ := jsonBody(t, rec)["items"].([]any)
		if len(items) != 2 {
			t.Fatalf("items = %v, want shared and own", items)
		}
		own := items[1].(map[string]any)
		if own["usable"] != false || own["reason"] != string(ReasonDomainNotAuthenticated) {
			t.Errorf("own = %v, want unusable with domain_not_authenticated", own)
		}
	})

	t.Run("without a session", func(t *testing.T) {
		env := newHTTPEnv(t, liveConfig())
		env.signedIn = false

		wantError(t, env.do(http.MethodGet, "/api/me/senders", ""), http.StatusUnauthorized, "unauthenticated")
	})
}

func TestSenderDomainEndpoints(t *testing.T) {
	env := newHTTPEnv(t, liveConfig())

	t.Run("the list starts empty", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/api/admin/sender-domains", "")

		body := jsonBody(t, rec)
		items, ok := body["items"].([]any)
		if rec.Code != http.StatusOK || !ok || len(items) != 0 || body["live"] != true {
			t.Errorf("= %d %s, want 200, live and \"items\":[]", rec.Code, rec.Body)
		}
	})

	var domainID string
	t.Run("adding a domain normalizes it and returns the DNS records", func(t *testing.T) {
		rec := env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":" Szkola.Example.Test. "}`)

		body := jsonBody(t, rec)
		records, _ := body["dnsRecords"].([]any)
		if rec.Code != http.StatusCreated || body["domain"] != "szkola.example.test" || body["status"] != string(DomainPending) || len(records) != 1 {
			t.Fatalf("= %d %s, want 201, normalized, pending, one record", rec.Code, rec.Body)
		}
		if body["validatedAt"] != nil || body["checkedAt"] == nil {
			t.Errorf("checkedAt = %v, validatedAt = %v; want checked but not yet validated", body["checkedAt"], body["validatedAt"])
		}
		domainID, _ = body["id"].(string)
	})

	t.Run("the same domain twice is a conflict", func(t *testing.T) {
		wantError(t, env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":"szkola.example.test"}`), http.StatusConflict, "domain_exists")
	})

	t.Run("an invalid domain names the field", func(t *testing.T) {
		body := wantError(t, env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":"not a domain"}`), http.StatusBadRequest, "invalid_input")
		fields, _ := body["fields"].([]any)
		if len(fields) != 1 || fields[0].(map[string]any)["field"] != "domain" {
			t.Errorf("fields = %v, want one error on domain", fields)
		}
	})

	t.Run("a malformed body is a bad request", func(t *testing.T) {
		wantError(t, env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":`), http.StatusBadRequest, "invalid_request")
	})

	t.Run("validating marks it valid and stamps validatedAt", func(t *testing.T) {
		rec := env.do(http.MethodPost, "/api/admin/sender-domains/"+domainID+"/validate", "")

		body := jsonBody(t, rec)
		if rec.Code != http.StatusOK || body["status"] != string(DomainValid) || body["validatedAt"] == nil {
			t.Errorf("= %d %s, want 200, valid with validatedAt", rec.Code, rec.Body)
		}
	})

	t.Run("the list shows the domain", func(t *testing.T) {
		items, _ := jsonBody(t, env.do(http.MethodGet, "/api/admin/sender-domains", ""))["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["id"] != domainID {
			t.Errorf("items = %v, want the added domain", items)
		}
	})

	t.Run("unknown IDs are not found", func(t *testing.T) {
		unknown := "00000000-0000-4000-8000-00000000dead"
		wantError(t, env.do(http.MethodPost, "/api/admin/sender-domains/"+unknown+"/validate", ""), http.StatusNotFound, "not_found")
		wantError(t, env.do(http.MethodDelete, "/api/admin/sender-domains/"+unknown, ""), http.StatusNotFound, "not_found")
	})

	t.Run("deleting removes it", func(t *testing.T) {
		rec := env.do(http.MethodDelete, "/api/admin/sender-domains/"+domainID, "")

		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("= %d %q, want 204 with no body", rec.Code, rec.Body)
		}
		wantError(t, env.do(http.MethodDelete, "/api/admin/sender-domains/"+domainID, ""), http.StatusNotFound, "not_found")
	})
}

func TestSenderDomainOperatorRejection(t *testing.T) {
	cfg := liveConfig()
	store := newMemStore()
	svc := NewService(store, Options{
		API:    func() DomainAPI { return &rejectingAPI{} },
		Config: func() Config { return *cfg },
		Now:    func() time.Time { return time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC) },
	})
	env := buildHTTPEnv(t, svc, store)

	rec := env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":"szkola.example.test"}`)

	body := wantError(t, rec, http.StatusBadGateway, "provider_rejected")
	if body["message"] != "domain not allowed on this plan" {
		t.Errorf("message = %v, want the operator's text for the administrator", body["message"])
	}
	if len(store.domains) != 0 {
		t.Error("a refused domain was stored")
	}
}

func TestInternalErrorsAreLoggedNotLeaked(t *testing.T) {
	env := newHTTPEnv(t, liveConfig())
	env.store.failNext = errors.New("connection to db.internal.example.test refused")

	rec := env.do(http.MethodPost, "/api/admin/sender-domains", `{"domain":"szkola.example.test"}`)

	body := wantError(t, rec, http.StatusInternalServerError, "internal")
	if body["message"] != "internal error" || strings.Contains(rec.Body.String(), "db.internal") {
		t.Errorf("body = %s, want a generic message with no cause", rec.Body)
	}
	if !strings.Contains(env.logs.String(), "db.internal.example.test") {
		t.Errorf("log = %q, want the cause recorded for operators", env.logs)
	}
}

func TestSenderAddressEndpoints(t *testing.T) {
	env := newHTTPEnv(t, liveConfig())
	const address = "sekretariat@szkola.example.test"

	t.Run("the list starts empty", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/api/admin/sender-addresses", "")

		items, ok := jsonBody(t, rec)["items"].([]any)
		if rec.Code != http.StatusOK || !ok || len(items) != 0 {
			t.Errorf("= %d %s, want 200 and \"items\":[]", rec.Code, rec.Body)
		}
	})

	var addressID string
	t.Run("creating delegates the mailbox and reports it unusable until the domain is authenticated", func(t *testing.T) {
		rec := env.do(http.MethodPost, "/api/admin/sender-addresses",
			`{"email":" Sekretariat@Szkola.Example.Test ","name":"Sekretariat","userIds":["`+userA+`"]}`)

		body := jsonBody(t, rec)
		users, _ := body["users"].([]any)
		if rec.Code != http.StatusCreated || body["email"] != address || len(users) != 1 {
			t.Fatalf("= %d %s, want 201, lower-cased, one user", rec.Code, rec.Body)
		}
		if ref := users[0].(map[string]any); ref["id"] != userA || ref["fullName"] != "Anna Nowak" {
			t.Errorf("user = %v", ref)
		}
		if body["usable"] != false || body["reason"] != string(ReasonDomainNotAuthenticated) {
			t.Errorf("usable = %v, reason = %v; want unusable until the domain is authenticated", body["usable"], body["reason"])
		}
		addressID, _ = body["id"].(string)
	})

	t.Run("a validated domain makes it usable", func(t *testing.T) {
		d, err := env.svc.AddDomain(context.Background(), admin, "szkola.example.test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.svc.CheckDomain(context.Background(), d.ID); err != nil {
			t.Fatal(err)
		}

		items, _ := jsonBody(t, env.do(http.MethodGet, "/api/admin/sender-addresses", ""))["items"].([]any)

		if len(items) != 1 || items[0].(map[string]any)["usable"] != true || items[0].(map[string]any)["reason"] != nil {
			t.Errorf("items = %v, want the address usable with no reason", items)
		}
	})

	t.Run("creation errors", func(t *testing.T) {
		tests := []struct {
			name     string
			body     string
			status   int
			wantCode string
		}{
			{"duplicate address", `{"email":"` + address + `","name":"Inny","userIds":[]}`, http.StatusConflict, "address_exists"},
			{"invalid e-mail", `{"email":"nope","name":"X","userIds":[]}`, http.StatusBadRequest, "invalid_input"},
			{"missing name", `{"email":"inny@szkola.example.test","name":"","userIds":[]}`, http.StatusBadRequest, "invalid_input"},
			{"malformed user ID", `{"email":"inny@szkola.example.test","name":"X","userIds":["abc"]}`, http.StatusBadRequest, "invalid_input"},
			{"unknown user", `{"email":"inny@szkola.example.test","name":"X","userIds":["00000000-0000-4000-8000-00000000dead"]}`, http.StatusBadRequest, "invalid_input"},
			{"malformed body", `[`, http.StatusBadRequest, "invalid_request"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				wantError(t, env.do(http.MethodPost, "/api/admin/sender-addresses", tt.body), tt.status, tt.wantCode)
			})
		}
	})

	t.Run("renaming keeps the delegated users", func(t *testing.T) {
		rec := env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"name":"Sekretariat szkoły"}`)

		body := jsonBody(t, rec)
		if users, _ := body["users"].([]any); rec.Code != http.StatusOK || body["name"] != "Sekretariat szkoły" || len(users) != 1 {
			t.Errorf("= %d %s, want 200, renamed, user kept", rec.Code, rec.Body)
		}
	})

	t.Run("a null user list leaves the users unchanged", func(t *testing.T) {
		body := jsonBody(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"userIds":null}`))

		if users, _ := body["users"].([]any); len(users) != 1 {
			t.Errorf("users = %v, want the one delegated user kept", body["users"])
		}
	})

	t.Run("an empty user list removes every user", func(t *testing.T) {
		body := jsonBody(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"userIds":[]}`))

		if users, _ := body["users"].([]any); len(users) != 0 {
			t.Errorf("users = %v, want none", body["users"])
		}
	})

	t.Run("a user list replaces the users", func(t *testing.T) {
		body := jsonBody(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"userIds":["`+userB+`"]}`))

		users, _ := body["users"].([]any)
		if len(users) != 1 || users[0].(map[string]any)["id"] != userB {
			t.Errorf("users = %v, want only the second user", body["users"])
		}
	})

	t.Run("update errors", func(t *testing.T) {
		wantError(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"userIds":"not-a-list"}`), http.StatusBadRequest, "invalid_input")
		wantError(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"name":`), http.StatusBadRequest, "invalid_request")
		wantError(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/"+addressID, `{"name":"  "}`), http.StatusBadRequest, "invalid_input")
		wantError(t, env.do(http.MethodPatch, "/api/admin/sender-addresses/00000000-0000-4000-8000-00000000dead", `{"name":"X"}`), http.StatusNotFound, "not_found")
	})

	t.Run("deleting removes it", func(t *testing.T) {
		rec := env.do(http.MethodDelete, "/api/admin/sender-addresses/"+addressID, "")

		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("= %d %q, want 204 with no body", rec.Code, rec.Body)
		}
		wantError(t, env.do(http.MethodDelete, "/api/admin/sender-addresses/"+addressID, ""), http.StatusNotFound, "not_found")
	})
}

func TestJSONHelpers(t *testing.T) {
	t.Run("a zero time becomes null", func(t *testing.T) {
		got := toDomainJSON(Domain{ID: "d", Domain: "a.example.test", Status: DomainPending})

		if got.CheckedAt != nil || got.ValidatedAt != nil {
			t.Errorf("checkedAt = %v, validatedAt = %v; want both null", got.CheckedAt, got.ValidatedAt)
		}
		if got.DNSRecords == nil {
			t.Error("dnsRecords is nil, want [] in the JSON")
		}
	})

	t.Run("reasonPtr hides the empty reason", func(t *testing.T) {
		if reasonPtr(ReasonNone) != nil {
			t.Error("reasonPtr(ReasonNone) is not nil")
		}
		if got := reasonPtr(ReasonNotVerified); got == nil || *got != ReasonNotVerified {
			t.Errorf("reasonPtr(ReasonNotVerified) = %v", got)
		}
	})
}

package iam

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func sessionCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			return c
		}
	}
	t.Fatal("response set no session cookie")
	return nil
}

func TestChangeOwnPasswordOverHTTP(t *testing.T) {
	const newPassword = "nowe-haslo-dyrektora"

	t.Run("requires a session", func(t *testing.T) {
		h, _, _, _ := testServer(t)

		rec := request(t, h, http.MethodPut, "/api/auth/password", `{"currentPassword":"x","newPassword":"y"}`, nil)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("errors", func(t *testing.T) {
		h, _, _, _ := testServer(t)
		cookie := login(t, h, "dyrektor@example.test", senderPassword)
		tests := []struct {
			name     string
			body     string
			want     int
			wantCode string
		}{
			{"malformed body", `{"currentPassword":`, http.StatusBadRequest, "invalid_request"},
			{"wrong current password", `{"currentPassword":"zle-haslo-calkiem","newPassword":"` + newPassword + `"}`, http.StatusForbidden, "wrong_password"},
			{"weak new password", `{"currentPassword":"` + senderPassword + `","newPassword":"krotkie"}`, http.StatusBadRequest, "invalid_input"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				rec := request(t, h, http.MethodPut, "/api/auth/password", tt.body, cookie)

				if rec.Code != tt.want || decode(t, rec)["code"] != tt.wantCode {
					t.Errorf("= %d %s, want %d %s", rec.Code, rec.Body, tt.want, tt.wantCode)
				}
			})
		}
	})

	t.Run("weak password names the field", func(t *testing.T) {
		h, _, _, _ := testServer(t)
		cookie := login(t, h, "dyrektor@example.test", senderPassword)

		rec := request(t, h, http.MethodPut, "/api/auth/password", `{"currentPassword":"`+senderPassword+`","newPassword":"krotkie"}`, cookie)

		fields, _ := decode(t, rec)["fields"].([]any)
		if len(fields) != 1 || fields[0].(map[string]any)["field"] != "newPassword" {
			t.Errorf("fields = %v, want one error on newPassword", fields)
		}
	})

	t.Run("success rotates the session", func(t *testing.T) {
		h, _, _, _ := testServer(t)
		oldCookie := login(t, h, "dyrektor@example.test", senderPassword)

		rec := request(t, h, http.MethodPut, "/api/auth/password", `{"currentPassword":"`+senderPassword+`","newPassword":"`+newPassword+`"}`, oldCookie)

		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("= %d %q, want 204 with no body", rec.Code, rec.Body)
		}
		fresh := sessionCookieOf(t, rec)
		if fresh.Value == "" || fresh.Value == oldCookie.Value || !fresh.HttpOnly || !fresh.Secure {
			t.Errorf("new cookie = %+v, want a different, non-empty, hardened token", fresh)
		}
		if got := request(t, h, http.MethodGet, "/api/auth/me", "", oldCookie); got.Code != http.StatusUnauthorized {
			t.Errorf("old session after the change = %d, want 401", got.Code)
		}
		if got := request(t, h, http.MethodGet, "/api/auth/me", "", fresh); got.Code != http.StatusOK {
			t.Errorf("new session = %d, want 200", got.Code)
		}
		old := request(t, h, http.MethodPost, "/api/auth/login", `{"email":"dyrektor@example.test","password":"`+senderPassword+`"}`, nil)
		if old.Code != http.StatusUnauthorized {
			t.Errorf("login with the old password = %d, want 401", old.Code)
		}
		login(t, h, "dyrektor@example.test", newPassword)
	})
}

func TestSendingConfigEndpoint(t *testing.T) {
	fixed := SendingConfig{DryRun: true, EmailProvider: "fake", SMSProvider: "fake", SMSPricePerPartMilli: 80}

	t.Run("reports the fixed config", func(t *testing.T) {
		h, _, _, _ := testServer(t)
		cookie := login(t, h, "admin@example.test", adminPassword)

		rec := request(t, h, http.MethodGet, "/api/admin/config", "", cookie)

		got := decode(t, rec)
		sms, _ := got["sms"].(map[string]any)
		if rec.Code != http.StatusOK || got["dryRun"] != true || sms["provider"] != "fake" || sms["pricePerPartMilli"] != float64(80) {
			t.Errorf("= %d %v", rec.Code, got)
		}
	})

	t.Run("is admin only", func(t *testing.T) {
		h, _, _, _ := testServer(t)
		cookie := login(t, h, "dyrektor@example.test", senderPassword)

		if rec := request(t, h, http.MethodGet, "/api/admin/config", "", cookie); rec.Code != http.StatusForbidden {
			t.Errorf("status for a sender = %d, want 403", rec.Code)
		}
	})

	t.Run("a config source is read on every request", func(t *testing.T) {
		svc, _, _, _, _ := testService(t)
		current := fixed
		mux := http.NewServeMux()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		NewHandler(svc, CookieOptions{}, fixed, logger).WithConfigSource(func() SendingConfig { return current }).Register(mux)
		h := Middleware(svc, logger, mux)
		cookie := login(t, h, "admin@example.test", adminPassword)

		first := decode(t, request(t, h, http.MethodGet, "/api/admin/config", "", cookie))
		current.DryRun, current.SMSProvider = false, "smsapi"
		second := decode(t, request(t, h, http.MethodGet, "/api/admin/config", "", cookie))

		if first["dryRun"] != true || second["dryRun"] != false {
			t.Errorf("dryRun = %v then %v, want the source's change to show up", first["dryRun"], second["dryRun"])
		}
		if sms, _ := second["sms"].(map[string]any); sms["provider"] != "smsapi" {
			t.Errorf("sms = %v, want the provider from the source", second["sms"])
		}
	})
}

func TestAccessString(t *testing.T) {
	tests := []struct {
		access Access
		want   string
	}{
		{AccessUser, "user"},
		{AccessPublic, "public"},
		{AccessAdmin, "admin"},
		{Access(99), "user"},
	}
	for _, tt := range tests {
		if got := tt.access.String(); got != tt.want {
			t.Errorf("Access(%d).String() = %q, want %q", tt.access, got, tt.want)
		}
	}
}

func TestValidationErrorMessageAndMatching(t *testing.T) {
	err := &ValidationError{Fields: []FieldError{
		{Field: "email", Message: "required"},
		{Field: "role", Message: "unknown"},
	}}

	if got, want := err.Error(), "invalid input: email: required; role: unknown"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(err, ErrInvalidInput) {
		t.Error("a ValidationError does not match ErrInvalidInput")
	}
	if errors.Is(err, ErrNotFound) {
		t.Error("a ValidationError matches an unrelated sentinel")
	}
}

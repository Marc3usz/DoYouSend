package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONWritesStatusHeaderAndBody(t *testing.T) {
	rec := httptest.NewRecorder()

	JSON(rec, http.StatusCreated, map[string]string{"id": "abc"})

	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d, want 201", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["id"] != "abc" {
		t.Errorf("body = %q (%v), want {\"id\":\"abc\"}", rec.Body, err)
	}
}

func TestJSONNilWritesNoBody(t *testing.T) {
	rec := httptest.NewRecorder()

	JSON(rec, http.StatusOK, nil)

	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("= %d %q, want 200 with an empty body", rec.Code, rec.Body)
	}
}

func TestErrorWritesTheErrorBodySchema(t *testing.T) {
	tests := []struct {
		name string
		body ErrorBody
		want string
	}{
		{
			"code and message only omit the optional lists",
			ErrorBody{Code: "not_found", Message: "not found"},
			`{"code":"not_found","message":"not found"}`,
		},
		{
			"fields and ids are included when set",
			ErrorBody{
				Code: "invalid_input", Message: "invalid input",
				Fields: []FieldError{{Field: "email", Message: "required"}},
				IDs:    []string{"id-1"},
			},
			`{"code":"invalid_input","message":"invalid input","fields":[{"field":"email","message":"required"}],"ids":["id-1"]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			Error(rec, http.StatusBadRequest, tt.body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Errorf("body = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{"valid object", `{"name":"Anna"}`, "Anna", false},
		{"unknown fields are ignored", `{"name":"Anna","extra":1}`, "Anna", false},
		{"trailing whitespace is fine", "{\"name\":\"Anna\"}\n  ", "Anna", false},
		{"empty body", ``, "", true},
		{"malformed JSON", `{"name":`, "", true},
		{"wrong type", `{"name":5}`, "", true},
		{"second value after the first", `{"name":"Anna"}{"name":"Jan"}`, "", true},
		{"garbage after the value", `{"name":"Anna"} x`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			var got payload

			err := DecodeJSON(rec, req, &got)

			if tt.wantErr {
				if !errors.Is(err, ErrInvalidJSON) {
					t.Fatalf("err = %v, want ErrInvalidJSON", err)
				}
				return
			}
			if err != nil || got.Name != tt.want {
				t.Errorf("= %+v, %v; want name %q and no error", got, err, tt.want)
			}
		})
	}
}

func TestDecodeJSONRejectsBodiesOverTheLimit(t *testing.T) {
	big := `{"name":"` + strings.Repeat("x", MaxJSONBody) + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big))
	var got struct{ Name string }

	err := DecodeJSON(rec, req, &got)

	var tooLarge *http.MaxBytesError
	if !errors.Is(err, ErrInvalidJSON) || !errors.As(err, &tooLarge) {
		t.Errorf("err = %v, want ErrInvalidJSON wrapping *http.MaxBytesError", err)
	}
}

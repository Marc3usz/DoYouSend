package recipients

import (
	"encoding/json"
	"testing"
)

func TestOptionalStringTellsOmittedFromNullFromValue(t *testing.T) {
	type body struct {
		Pref optionalString `json:"contactPreference"`
	}
	tests := []struct {
		name      string
		json      string
		wantSet   bool
		wantValue string
	}{
		{"omitted field stays unset", `{}`, false, ""},
		{"null is set and empty", `{"contactPreference":null}`, true, ""},
		{"empty string is set and empty", `{"contactPreference":""}`, true, ""},
		{"a value is set", `{"contactPreference":"sms"}`, true, "sms"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got body

			if err := json.Unmarshal([]byte(tt.json), &got); err != nil {
				t.Fatalf("Unmarshal() error = %v", err)
			}

			if got.Pref.Set != tt.wantSet || got.Pref.Value != tt.wantValue {
				t.Errorf("= %+v, want Set=%v Value=%q", got.Pref, tt.wantSet, tt.wantValue)
			}
		})
	}
}

func TestOptionalStringRejectsNonStrings(t *testing.T) {
	var got struct {
		Pref optionalString `json:"contactPreference"`
	}

	if err := json.Unmarshal([]byte(`{"contactPreference":5}`), &got); err == nil {
		t.Error("Unmarshal() accepted a number, want an error")
	}
}

func TestNewRecipientJSON(t *testing.T) {
	rec := Recipient{
		ID: "r-1", FirstName: "Anna", LastName: "Testowa", Email: "anna@example.test",
		Type: TypeParent, ContactPreference: ChannelSMS,
	}

	got := NewRecipientJSON(rec)

	if got.ID != "r-1" || got.FirstName != "Anna" || got.Type != TypeParent {
		t.Errorf("identity fields = %+v", got)
	}
	if got.Email == nil || *got.Email != "anna@example.test" {
		t.Errorf("Email = %v, want the address", got.Email)
	}
	if got.Phone != nil {
		t.Errorf("Phone = %q, want null for a missing phone", *got.Phone)
	}
	if got.ContactPreference == nil || *got.ContactPreference != "sms" {
		t.Errorf("ContactPreference = %v, want sms", got.ContactPreference)
	}
	if got.GroupIDs != nil {
		t.Error("GroupIDs set, want it omitted")
	}
	if got.Classes == nil || got.Issues == nil {
		t.Errorf("Classes = %v, Issues = %v; want non-nil so JSON renders [] not null", got.Classes, got.Issues)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if _, present := out["groupIds"]; present {
		t.Error("groupIds is present in the JSON, want it omitted")
	}
}

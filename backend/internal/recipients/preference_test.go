package recipients

import (
	"slices"
	"testing"
)

func TestTargetChannels(t *testing.T) {
	both := []Channel{ChannelEmail, ChannelSMS}
	email := []Channel{ChannelEmail}
	sms := []Channel{ChannelSMS}
	tests := []struct {
		name             string
		pref             ContactPreference
		canEmail, canSMS bool
		fallback         []Channel
		respect          bool
		want             []Channel
	}{
		{"fixed mode ignores the preference", ChannelSMS, true, true, email, false, email},
		{"fixed mode with no fallback means both", ChannelSMS, true, true, nil, false, both},
		{"preference kept", ChannelEmail, true, true, both, true, email},
		{"sms preference kept", ChannelSMS, true, true, email, true, sms},
		{"preferred channel missing, other works", ChannelEmail, false, true, both, true, sms},
		{"preferred sms missing, e-mail works", ChannelSMS, true, false, sms, true, email},
		{"nothing works stays on the preference", ChannelSMS, false, false, both, true, sms},
		{"no preference takes the fallback", NoPreference, true, true, sms, true, sms},
		{"no preference, empty fallback means both", NoPreference, true, false, nil, true, both},
		{"fallback is put in order", NoPreference, true, true, []Channel{ChannelSMS, ChannelEmail}, true, both},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TargetChannels(tt.pref, tt.canEmail, tt.canSMS, tt.fallback, tt.respect)
			if !slices.Equal(got, tt.want) {
				t.Errorf("TargetChannels() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidPreference(t *testing.T) {
	for _, p := range []ContactPreference{NoPreference, ChannelEmail, ChannelSMS} {
		if !ValidPreference(p) {
			t.Errorf("ValidPreference(%q) = false", p)
		}
	}
	if ValidPreference("fax") {
		t.Error(`ValidPreference("fax") = true`)
	}
}

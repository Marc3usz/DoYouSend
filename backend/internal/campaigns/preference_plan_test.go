package campaigns

import (
	"errors"
	"slices"
	"testing"

	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/recipients"
)

func withPreference(r groups.Resolved, p recipients.ContactPreference) groups.Resolved {
	r.Recipient.ContactPreference = p
	return r
}

func TestNewPreferencePlan(t *testing.T) {
	const (
		idEmailPref = "00000000-0000-4000-8000-000000000011"
		idSMSPref   = "00000000-0000-4000-8000-000000000012"
		idNoPref    = "00000000-0000-4000-8000-000000000013"
		idPrefGone  = "00000000-0000-4000-8000-000000000014"
		idNoPhone   = "00000000-0000-4000-8000-000000000015"
	)
	list := []groups.Resolved{
		withPreference(resolved(idEmailPref, "Anna", "anna@example.test", "+48500100101"), recipients.ChannelEmail),
		withPreference(resolved(idSMSPref, "Jan", "jan@example.test", "+48500100102"), recipients.ChannelSMS),
		resolved(idNoPref, "Ola", "ola@example.test", "+48500100103"),
		// Prefers SMS but has no phone: the e-mail still reaches them.
		withPreference(resolved(idPrefGone, "Ewa", "ewa@example.test", ""), recipients.ChannelSMS),
		// No preference, backup route is both channels, no phone: partial as before.
		resolved(idNoPhone, "Piotr", "piotr@example.test", ""),
	}
	email, sms := providers.ChannelEmail, providers.ChannelSMS
	both := []providers.Channel{email, sms}

	tests := []struct {
		name     string
		fallback []providers.Channel
		want     map[string][]providers.Channel
		partial  map[string]bool
	}{
		{
			name:     "backup route both channels",
			fallback: both,
			want: map[string][]providers.Channel{
				idEmailPref: {email}, idSMSPref: {sms}, idNoPref: both, idPrefGone: {email}, idNoPhone: {email},
			},
			partial: map[string]bool{idNoPhone: true},
		},
		{
			name:     "backup route e-mail only",
			fallback: []providers.Channel{email},
			want: map[string][]providers.Channel{
				idEmailPref: {email}, idSMSPref: {sms}, idNoPref: {email}, idPrefGone: {email}, idNoPhone: {email},
			},
			partial: map[string]bool{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := NewPreferencePlan("Temat", "Dzien dobry {{imie}}.", list, true, tt.fallback...)
			for _, r := range plan.Recipients {
				var got []providers.Channel
				for _, d := range r.Deliveries {
					got = append(got, d.Channel)
				}
				if !slices.Equal(got, tt.want[r.RecipientID]) {
					t.Errorf("%s channels = %v, want %v", r.RecipientID, got, tt.want[r.RecipientID])
				}
				if r.Partial != tt.partial[r.RecipientID] {
					t.Errorf("%s partial = %v, want %v", r.RecipientID, r.Partial, tt.partial[r.RecipientID])
				}
				if r.Unreachable {
					t.Errorf("%s unreachable", r.RecipientID)
				}
			}
		})
	}
}

func TestNewPreferencePlanOffIgnoresPreferences(t *testing.T) {
	r := withPreference(resolved("00000000-0000-4000-8000-000000000021", "Anna", "anna@example.test", "+48500100101"), recipients.ChannelSMS)
	plan := NewPreferencePlan("Temat", "Tresc", []groups.Resolved{r}, false)
	if got := len(plan.Recipients[0].Deliveries); got != 2 {
		t.Errorf("deliveries = %d, want 2 (both channels without preferences)", got)
	}
}

func TestCheckDraftPreferencesNeedSubject(t *testing.T) {
	d := Draft{
		Body:               "Tresc",
		Channels:           []providers.Channel{providers.ChannelSMS},
		RespectPreferences: true,
		CreatedBy:          "00000000-0000-4000-8000-000000000031",
	}
	if err := checkDraft(d); !errors.Is(err, ErrEmptySubject) {
		t.Errorf("checkDraft() = %v, want ErrEmptySubject: someone may prefer e-mail", err)
	}
	d.RespectPreferences = false
	if err := checkDraft(d); err != nil {
		t.Errorf("SMS-only draft: checkDraft() = %v, want nil", err)
	}
}

func TestRequestHashTellsPreferenceModeApart(t *testing.T) {
	d := Draft{Subject: "S", Body: "B", Channels: []providers.Channel{providers.ChannelEmail}}
	plain, err := requestHash(d)
	if err != nil {
		t.Fatal(err)
	}
	d.RespectPreferences = true
	pref, err := requestHash(d)
	if err != nil {
		t.Fatal(err)
	}
	if plain == pref {
		t.Error("the same hash for a batch with and without preferences")
	}
}

func TestPlanHasChannel(t *testing.T) {
	smsOnly := withPreference(resolved("00000000-0000-4000-8000-000000000041", "Ola", "ola@example.test", "+48500100141"), recipients.ChannelSMS)
	plan := NewPreferencePlan("", "Tresc", []groups.Resolved{smsOnly}, true, providers.ChannelSMS)
	if plan.hasChannel(providers.ChannelEmail) {
		t.Error("hasChannel(email) = true; everyone gets SMS, no sender is needed")
	}
	if !plan.hasChannel(providers.ChannelSMS) {
		t.Error("hasChannel(sms) = false")
	}
}

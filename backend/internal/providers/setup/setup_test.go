package setup

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/email"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms"
)

func TestConfigFromEnvDefaults(t *testing.T) {
	for _, k := range []string{"EMAIL_PROVIDER", "SMS_PROVIDER", "DRY_RUN", "SMSPLANET_API_TOKEN", "SMS_SENDER_NAME", "SENDGRID_REGION"} {
		t.Setenv(k, "")
	}
	cfg := ConfigFromEnv()
	if cfg.EmailProvider != "mailpit" || cfg.SMSProvider != "fake" || !cfg.DryRun ||
		cfg.SMSPlanetToken != "" || cfg.SMSSenderName != "SZKOLA-TEST" || cfg.SendGridRegion != "global" {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestConfigFromEnvOverrides(t *testing.T) {
	t.Setenv("EMAIL_PROVIDER", "sendgrid")
	t.Setenv("SMS_PROVIDER", "smsplanet")
	t.Setenv("SMSPLANET_API_TOKEN", "token-placeholder")
	t.Setenv("SMSPLANET_BASE_URL", "http://localhost:8026")
	t.Setenv("SMS_TEST_MODE", "true")
	t.Setenv("DRY_RUN", "false")
	cfg := ConfigFromEnv()
	if cfg.EmailProvider != "sendgrid" || cfg.SMSProvider != "smsplanet" || cfg.SMSPlanetToken != "token-placeholder" ||
		cfg.SMSPlanetBaseURL != "http://localhost:8026" || !cfg.SMSTestMode || cfg.DryRun {
		t.Errorf("overrides = %+v", cfg)
	}
}

func TestNew(t *testing.T) {
	tests := []struct {
		name               string
		cfg                Config
		wantEmail, wantSMS string
		wantErr            error
		errContains        string
	}{
		{name: "defaults", cfg: Config{EmailProvider: "mailpit", SMSProvider: "fake", EmailFrom: "a@example.test"},
			wantEmail: "mailpit", wantSMS: "fake"},
		{name: "sendgrid and smsplanet", cfg: Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", EmailFrom: "a@example.test",
			SMSProvider: "smsplanet", SMSPlanetToken: "t", SMSPlanetBaseURL: "http://localhost:8026"},
			wantEmail: "sendgrid", wantSMS: "smsplanet"},
		{name: "sendgrid without key", cfg: Config{EmailProvider: "sendgrid", SMSProvider: "fake"}, errContains: "SENDGRID_API_KEY"},
		{name: "smsplanet without token", cfg: Config{EmailProvider: "mailpit", SMSProvider: "smsplanet"}, errContains: "SMSPLANET_API_TOKEN"},
		{name: "unknown e-mail", cfg: Config{EmailProvider: "pigeon", SMSProvider: "fake"}, wantErr: ErrUnsupportedProvider},
		{name: "smsapi is gone", cfg: Config{EmailProvider: "mailpit", SMSProvider: "smsapi"}, wantErr: ErrUnsupportedProvider},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := New(tt.cfg, nil)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			case tt.errContains != "":
				if err == nil || !strings.Contains(err.Error(), tt.errContains) {
					t.Fatalf("err = %v, want it to mention %s", err, tt.errContains)
				}
				return
			case err != nil:
				t.Fatal(err)
			}
			if p.Email.Name() != tt.wantEmail || p.SMS.Name() != tt.wantSMS {
				t.Errorf("names = %s/%s, want %s/%s", p.Email.Name(), p.SMS.Name(), tt.wantEmail, tt.wantSMS)
			}
		})
	}
}

func TestDryRunNeverCallsTheAdapters(t *testing.T) {
	p, err := New(Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", EmailFrom: "a@example.test",
		SMSProvider: "smsplanet", SMSPlanetToken: "t", SMSPlanetBaseURL: "http://127.0.0.1:1", DryRun: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.SMS.SendSMS(context.Background(), providers.SMSBatch{From: "+48500100199", Body: "Zebranie w piątek.", To: []string{"+48500100101"}})
	if err != nil || !res.Simulated || res.Parts != 1 || !strings.HasPrefix(res.ProviderMessageID, providers.DryRunIDPrefix) {
		t.Errorf("dry-run SMS = %+v, %v", res, err)
	}
	er, err := p.Email.Send(context.Background(), providers.Message{RecipientID: "r1", To: "rodzic1@example.test", Body: "x"})
	if err != nil || !er.Simulated {
		t.Errorf("dry-run e-mail = %+v, %v", er, err)
	}
	if p.Email.Name() != "sendgrid" || p.SMS.Name() != "smsplanet" {
		t.Error("the dry-run wrappers must keep the provider names")
	}
	if p.SMSProfiler() != nil || p.EmailProfiler() != nil {
		t.Error("under DRY_RUN no real account API may be reachable")
	}
}

func TestProfilers(t *testing.T) {
	p, _ := New(Config{EmailProvider: "mailpit", SMSProvider: "fake", EmailFrom: "a@example.test", DryRun: true}, nil)
	if _, ok := p.SMSProfiler().(*sms.Fake); !ok {
		t.Error("dry run with the fake gateway: the fake answers the profile")
	}
	if _, ok := p.EmailProfiler().(*email.Mailpit); !ok {
		t.Error("dry run with Mailpit: Mailpit answers the profile")
	}
	live, _ := New(Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", EmailFrom: "a@example.test",
		SMSProvider: "smsplanet", SMSPlanetToken: "t", SMSPlanetBaseURL: "http://localhost:8026"}, nil)
	if _, ok := live.SMSProfiler().(*sms.Planet); !ok {
		t.Errorf("live SMSPlanet profiler = %T", live.SMSProfiler())
	}
	if _, ok := live.EmailProfiler().(*email.SendGrid); !ok {
		t.Errorf("live SendGrid profiler = %T", live.EmailProfiler())
	}
	var nilP *Providers
	if nilP.SMSProfiler() != nil || nilP.EmailProfiler() != nil {
		t.Error("nil Providers must give nil profilers")
	}
}

func TestNewSenderVerifierHonoursDryRun(t *testing.T) {
	tests := []struct {
		name     string
		cfg      Config
		wantReal bool
		wantErr  bool
	}{
		{"dry run with sendgrid stays fake", Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", DryRun: true}, false, false},
		{"mailpit is fake", Config{EmailProvider: "mailpit"}, false, false},
		{"sendgrid live", Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", SendGridRegion: "eu"}, true, false},
		{"sendgrid live without key", Config{EmailProvider: "sendgrid"}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, isReal, err := NewSenderVerifier(tt.cfg, nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if isReal != tt.wantReal {
				t.Errorf("real = %v, want %v", isReal, tt.wantReal)
			}
			if _, isFake := v.(*email.FakeSenders); isFake == tt.wantReal {
				t.Errorf("verifier type %T, wantReal %v", v, tt.wantReal)
			}
		})
	}
}

func TestLiveSwapsProviders(t *testing.T) {
	live, err := NewLive(Config{EmailProvider: "mailpit", SMSProvider: "fake", DryRun: true, EmailFrom: "a@example.test"}, nil)
	if err != nil {
		t.Fatalf("NewLive: %v", err)
	}
	if _, isReal := live.SenderVerifier(); isReal {
		t.Error("dry run must use the fake sender verifier")
	}
	fakeBefore, _ := live.SenderVerifier()
	sms1 := live.SMS()

	if _, err := live.Prepare(Config{EmailProvider: "sendgrid", SMSProvider: "fake"}); err == nil {
		t.Error("Prepare accepted sendgrid without an API key")
	}
	p, err := live.Prepare(Config{EmailProvider: "sendgrid", SendGridAPIKey: "k", EmailFrom: "a@example.test", SMSProvider: "fake"})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if live.Config().EmailProvider != "mailpit" || live.SMS() != sms1 {
		t.Error("Prepare alone changed the live configuration")
	}
	live.Activate(p)
	if live.Config().EmailProvider != "sendgrid" || live.Email().Name() != "sendgrid" || live.SMS() == sms1 {
		t.Errorf("after Activate config = %+v", live.Config())
	}
	if v, isReal := live.SenderVerifier(); !isReal || v == fakeBefore {
		t.Error("live sendgrid must use the real sender verifier")
	}
	p, _ = live.Prepare(Config{EmailProvider: "mailpit", SMSProvider: "fake", DryRun: true, EmailFrom: "a@example.test"})
	live.Activate(p)
	if v, _ := live.SenderVerifier(); v != fakeBefore {
		t.Error("the fake sender verifier was replaced")
	}
}

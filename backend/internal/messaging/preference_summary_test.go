package messaging

import "testing"

func TestSummarizePerRecipientTargets(t *testing.T) {
	msgs := []RenderedMessage{
		{Body: "Tresc", HasEmail: true, HasPhone: true, Targets: []string{"email"}},
		{Body: "Tresc", HasEmail: true, HasPhone: true, Targets: []string{"sms"}},
		// No own targets: the batch channels (both) apply.
		{Body: "Tresc", HasEmail: true, HasPhone: true},
	}
	s, err := Summarize(msgs, 80, "email", "sms")
	if err != nil {
		t.Fatal(err)
	}
	if s.EmailCount != 2 || s.SMSCount != 2 {
		t.Errorf("e-mails %d, SMS %d; want 2 and 2", s.EmailCount, s.SMSCount)
	}
	if s.PartialCount != 0 {
		t.Errorf("PartialCount = %d, want 0: one chosen channel is not partial", s.PartialCount)
	}
	if s.CostMilli != 160 {
		t.Errorf("CostMilli = %d, want 160", s.CostMilli)
	}
}

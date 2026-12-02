package iam

import "testing"

func TestSenderStatusFromCheck(t *testing.T) {
	tests := []struct {
		verified, gone bool
		want           SenderStatus
	}{
		{false, false, SenderPending},
		{true, false, SenderVerified},
		{false, true, SenderMissing},
		{true, true, SenderMissing}, // gone wins: a stale "verified" must not stay
	}
	for _, tt := range tests {
		if got := senderStatusFromCheck(tt.verified, tt.gone); got != tt.want {
			t.Errorf("senderStatusFromCheck(verified=%v, gone=%v) = %s, want %s", tt.verified, tt.gone, got, tt.want)
		}
	}
}

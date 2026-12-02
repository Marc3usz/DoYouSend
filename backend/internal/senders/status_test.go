package senders

import "testing"

func TestDomainStatusFromCheck(t *testing.T) {
	tests := []struct {
		valid, gone bool
		want        DomainStatus
	}{
		{false, false, DomainPending},
		{true, false, DomainValid},
		{false, true, DomainMissing},
		{true, true, DomainMissing},
	}
	for _, tt := range tests {
		if got := domainStatusFromCheck(tt.valid, tt.gone); got != tt.want {
			t.Errorf("domainStatusFromCheck(valid=%v, gone=%v) = %s, want %s", tt.valid, tt.gone, got, tt.want)
		}
	}
}

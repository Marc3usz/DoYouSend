package delivery

import "testing"

func TestIsFinal(t *testing.T) {
	tests := []struct {
		status Status
		want   bool
	}{
		{StatusPending, false},
		{StatusSending, false},
		{StatusSent, false}, // a delivery report can still move it to delivered or failed
		{StatusDelivered, true},
		{StatusFailed, true},
		{Status("bogus"), false},
		{Status(""), false},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if got := IsFinal(tt.status); got != tt.want {
				t.Errorf("IsFinal(%q) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

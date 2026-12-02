package providers

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestDeliveryLifecycleFollowsEnumOrder(t *testing.T) {
	// The rule the SQL used before ForwardOnlySQL: a status that is not final may
	// move to any status later in the channel_status enum.
	for i, from := range deliveryOrder {
		for j, to := range deliveryOrder {
			want := !from.Final() && j > i
			if got := from.CanMoveTo(to); got != want {
				t.Errorf("%s.CanMoveTo(%s) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestDeliveryStatusPredicates(t *testing.T) {
	tests := []struct {
		status       DeliveryStatus
		known, final bool
	}{
		{StatusPending, true, false},
		{StatusSending, true, false},
		{StatusSent, true, false},
		{StatusDelivered, true, true},
		{StatusFailed, true, true},
		{"deferred", false, false},
		{"", false, false},
	}
	for _, tt := range tests {
		if got := tt.status.Known(); got != tt.known {
			t.Errorf("%q.Known() = %v, want %v", tt.status, got, tt.known)
		}
		if got := tt.status.Final(); got != tt.final {
			t.Errorf("%q.Final() = %v, want %v", tt.status, got, tt.final)
		}
	}
	if StatusPending.CanMoveTo("deferred") || DeliveryStatus("deferred").CanMoveTo(StatusSent) {
		t.Error("an unknown status moved or was moved to")
	}
	if len(deliveryOrder) != len(deliveryTransitions) {
		t.Errorf("deliveryOrder has %d statuses, deliveryTransitions %d", len(deliveryOrder), len(deliveryTransitions))
	}
}

func TestForwardOnlySQL(t *testing.T) {
	// Byte for byte the condition the queries carried by hand before.
	want := "((d.status = 'pending' AND m.status IN ('sending', 'sent', 'delivered', 'failed'))" +
		" OR (d.status = 'sending' AND m.status IN ('sent', 'delivered', 'failed'))" +
		" OR (d.status = 'sent' AND m.status IN ('delivered', 'failed')))"
	if got := ForwardOnlySQL("d.status", "m.status"); got != want {
		t.Errorf("ForwardOnlySQL() =\n%s\nwant\n%s", got, want)
	}
	same := SameOrForwardSQL("d.status", "$4::channel_status")
	if !strings.HasPrefix(same, "(d.status = $4::channel_status OR ((d.status = 'pending'") {
		t.Errorf("SameOrForwardSQL() = %s", same)
	}
}

// Migration 0007 carries its own copy of the rule in a trigger, and applied
// migrations are never edited. This test keeps the two from drifting apart:
// a change to deliveryTransitions needs a new migration replacing the trigger.
func TestMigrationTriggerMatchesLifecycle(t *testing.T) {
	sql, err := os.ReadFile("../../migrations/0007_unmatched_delivery_reports.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	re := regexp.MustCompile(`NEW\.status = '(\w+)'\s+AND unmatched\.status IN \(([^)]*)\)`)
	matches := re.FindAllStringSubmatch(string(sql), -1)
	if len(matches) == 0 {
		t.Fatal("no transition conditions found in the trigger")
	}
	got := map[DeliveryStatus][]DeliveryStatus{}
	for _, m := range matches {
		for _, to := range strings.Split(m[2], ",") {
			got[DeliveryStatus(m[1])] = append(got[DeliveryStatus(m[1])], DeliveryStatus(strings.Trim(strings.TrimSpace(to), "'")))
		}
	}
	for _, from := range deliveryOrder {
		if !slices.Equal(got[from], deliveryTransitions[from]) {
			t.Errorf("trigger moves %s to %v, lifecycle to %v", from, got[from], deliveryTransitions[from])
		}
	}
}

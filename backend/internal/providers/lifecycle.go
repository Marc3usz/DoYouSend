package providers

import (
	"slices"
	"strings"
)

// The life of one delivery (one recipient on one channel):
//
//	pending ──> sending ──> sent ──> delivered
//	   │           │          │
//	   └───────────┴──────────┴────> failed
//
// A status only ever moves forward, and it may skip steps: a provider may
// report "delivered" for a message the worker still records as "sending", and
// a delivery that cannot be rendered fails straight from "pending". Delivered
// and failed are final. Reports arrive late, twice or out of order (webhooks
// are retried), so every writer — the worker, the report consumer and the
// database trigger in migration 0007 — applies an update only when this table
// allows it; anything else is a stale report and is dropped.
var deliveryTransitions = map[DeliveryStatus][]DeliveryStatus{
	StatusPending:   {StatusSending, StatusSent, StatusDelivered, StatusFailed},
	StatusSending:   {StatusSent, StatusDelivered, StatusFailed},
	StatusSent:      {StatusDelivered, StatusFailed},
	StatusDelivered: nil,
	StatusFailed:    nil,
}

// deliveryOrder lists the statuses in the order of the channel_status enum,
// which is also the order of the lifecycle.
var deliveryOrder = []DeliveryStatus{StatusPending, StatusSending, StatusSent, StatusDelivered, StatusFailed}

// Known reports whether s is one of the delivery statuses.
func (s DeliveryStatus) Known() bool {
	_, ok := deliveryTransitions[s]
	return ok
}

// Final reports whether a delivery in s can no longer change through sending
// or reports.
func (s DeliveryStatus) Final() bool {
	next, ok := deliveryTransitions[s]
	return ok && len(next) == 0
}

// CanMoveTo reports whether a delivery in s may take the status next. Unknown
// statuses never move and are never moved to.
func (s DeliveryStatus) CanMoveTo(next DeliveryStatus) bool {
	return slices.Contains(deliveryTransitions[s], next)
}

// ForwardOnlySQL is the SQL condition that holds when a delivery whose status
// is the expression current may move to the status expression next, per
// deliveryTransitions. Both expressions must be of type channel_status (or
// text the comparison casts). Queries that update deliveries put it in their
// WHERE clause, so a stale report changes no row:
//
//	UPDATE deliveries SET status = $1 ... WHERE ... AND <ForwardOnlySQL("status", "$1::channel_status")>
func ForwardOnlySQL(current, next string) string {
	var b strings.Builder
	b.WriteString("(")
	first := true
	for _, from := range deliveryOrder {
		targets := deliveryTransitions[from]
		if len(targets) == 0 {
			continue
		}
		if !first {
			b.WriteString(" OR ")
		}
		first = false
		b.WriteString("(")
		b.WriteString(current)
		b.WriteString(" = '")
		b.WriteString(string(from))
		b.WriteString("' AND ")
		b.WriteString(next)
		b.WriteString(" IN (")
		for i, to := range targets {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("'")
			b.WriteString(string(to))
			b.WriteString("'")
		}
		b.WriteString("))")
	}
	b.WriteString(")")
	return b.String()
}

// SameOrForwardSQL is ForwardOnlySQL that also holds when the status stays the
// same. The worker uses it: saving a delivery again with its current status
// still updates attempts, the provider message ID and the error.
func SameOrForwardSQL(current, next string) string {
	return "(" + current + " = " + next + " OR " + ForwardOnlySQL(current, next) + ")"
}

package providers

import "context"

// SMSBatch is one request to an SMS gateway: the same text to one or more
// numbers. The outbox groups deliveries with the same sender and byte-identical
// body (CLAUDE.md rule 4), so a school-wide send takes a few requests instead
// of hundreds and stays under the gateway's per-minute limits.
type SMSBatch struct {
	// From is the 2WAY number replies come back to, or an approved
	// alphanumeric sender name (no replies possible).
	From string
	// Body is sent byte for byte to every number.
	Body string
	// To holds E.164 numbers, without repeats.
	To []string
	// DeliveryIDs are the outbox rows behind To, in the same order; for logs.
	DeliveryIDs []string
}

// SMSResult is a gateway's answer to one SMSBatch.
type SMSResult struct {
	// ProviderMessageID identifies the whole request. Status reports carry it
	// together with the number, so a delivery matches by (ID, number).
	ProviderMessageID string
	// Parts is how many parts one SMS of the batch takes, 0 when unknown.
	Parts int
	// Simulated is true when nothing reached a phone (DRY_RUN, fake gateway,
	// test mode).
	Simulated bool
}

// SMSSender sends SMS batches. Implementations live in providers/sms.
type SMSSender interface {
	// SendSMS submits one batch. On error the whole batch failed the same way;
	// the outbox splits a permanently failed batch into single sends, so one
	// bad number never blocks the others (CLAUDE.md rule 5).
	SendSMS(ctx context.Context, b SMSBatch) (SMSResult, error)
	// MaxBatch is the most numbers one request may carry (at least 1).
	MaxBatch() int
	// Name identifies the gateway in deliveries.provider, e.g. "smsplanet".
	Name() string
}

// EmailSender is an e-mail Provider with a name for deliveries.provider.
type EmailSender interface {
	Provider
	Name() string
}

// named gives a Provider a name.
type named struct {
	Provider
	name string
}

func (n named) Name() string { return n.name }

// Named returns p as an EmailSender called name.
func Named(p Provider, name string) EmailSender { return named{Provider: p, name: name} }

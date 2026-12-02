package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
)

// DryRunIDPrefix starts the message ID of every message DRY_RUN held back.
const DryRunIDPrefix = "dryrun-"

// FakeSMSIDPrefix starts the IDs of the fake SMS gateway (sms.Fake), which
// records messages without sending them.
const FakeSMSIDPrefix = "fake-sms-"

// SMSAPITestIDPrefix starts the IDs SMSAPI's test mode returns: the gateway
// checks the message and bills nothing, and nobody gets a text.
const SMSAPITestIDPrefix = "smsapi-test-"

// simulatedIDPrefixes start the message ID of every message that never left
// for a real person. Go (Simulated) and SQL (SimulatedSQL) read this one list.
var simulatedIDPrefixes = []string{DryRunIDPrefix, FakeSMSIDPrefix, SMSAPITestIDPrefix}

// Simulated reports whether a provider message ID belongs to a message that
// never left the server: held back by DRY_RUN, taken by the fake SMS gateway
// or by SMSAPI's test mode. The history marks such messages, so "sent" is not
// mistaken for a message that reached someone, and the SMS cost statistics do
// not bill them.
func Simulated(providerMessageID string) bool {
	for _, p := range simulatedIDPrefixes {
		if strings.HasPrefix(providerMessageID, p) {
			return true
		}
	}
	return false
}

// SimulatedSQL is Simulated as an SQL condition on the text expression
// column; NULL (no message ID yet) counts as not simulated.
func SimulatedSQL(column string) string {
	parts := make([]string, len(simulatedIDPrefixes))
	for i, p := range simulatedIDPrefixes {
		parts[i] = column + " LIKE " + LikePrefixSQL(p)
	}
	return "coalesce(" + strings.Join(parts, " OR ") + ", false)"
}

// LikePrefixSQL is the SQL string literal of a LIKE pattern matching every
// text that starts with prefix: the LIKE wildcards and the escape character
// in prefix match only themselves, and a quote cannot end the literal.
// Postgres escapes LIKE patterns with a backslash by default.
func LikePrefixSQL(prefix string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `'`, `''`).Replace(prefix)
	return "'" + escaped + "%'"
}

// dryRunProvider wraps an existing Provider and intercepts Send calls,
// preventing outbound network transmissions while returning a simulated success.
type dryRunProvider struct {
	inner  Provider
	logger *slog.Logger
}

// WrapDryRun returns a Provider that suppresses external delivery.
// When Send is called, it validates basic recipient constraints, logs the suppression,
// and returns a simulated ProviderMessageID without calling the underlying provider.
func WrapDryRun(inner Provider, logger *slog.Logger) Provider {
	if logger == nil {
		logger = slog.Default()
	}
	return &dryRunProvider{
		inner:  inner,
		logger: logger,
	}
}

func (d *dryRunProvider) Send(ctx context.Context, msg Message) (Result, error) {
	if ctx.Err() != nil {
		return Result{}, TransientError(
			fmt.Errorf("send %s to recipient %s: %w", d.inner.Channel(), msg.RecipientID, ctx.Err()),
		)
	}

	if msg.To == "" || strings.ContainsAny(msg.To, "\r\n") {
		return Result{}, PermanentError(
			fmt.Errorf("send %s to recipient %s: %w", d.inner.Channel(), msg.RecipientID, ErrInvalidRecipient),
		)
	}

	// The random suffix keeps IDs unique across batches: delivery reports and
	// retries match a delivery by its provider message ID alone.
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return Result{}, TransientError(fmt.Errorf("send %s to recipient %s: message id: %w", d.inner.Channel(), msg.RecipientID, err))
	}
	id := fmt.Sprintf("%s%s-%s-%s", DryRunIDPrefix, d.inner.Channel(), msg.RecipientID, hex.EncodeToString(suffix[:]))

	d.logger.Info("dry run: message suppressed",
		"channel", d.inner.Channel(),
		"recipient_id", msg.RecipientID,
		"provider_message_id", id,
	)

	return Result{ProviderMessageID: id}, nil
}

func (d *dryRunProvider) Channel() Channel {
	return d.inner.Channel()
}

// Unwrap returns the underlying Provider wrapped by dryRunProvider.
func (d *dryRunProvider) Unwrap() Provider {
	return d.inner
}

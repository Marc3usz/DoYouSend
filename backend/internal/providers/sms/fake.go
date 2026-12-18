// Package sms implements the SMS channel: the SMSPlanet adapter (smsplanet/ holds
// the client) and a "fake" gateway that only records messages, the default.
// SMS part counting belongs to package messaging (messaging.MeasureSMS).
package sms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// DefaultMaxMessages bounds how many batches Fake keeps in memory.
const DefaultMaxMessages = 1000

// FakeMaxBatch is how many numbers Fake accepts per batch.
const FakeMaxBatch = 100

// Profile is the gateway account shown in the admin panel.
type Profile struct {
	Points   float64 `json:"points"`
	Name     string  `json:"name"`
	UserType string  `json:"user_type"`
}

// Profiler reads the gateway account.
type Profiler interface {
	GetProfile(ctx context.Context) (Profile, error)
}

// Fake records SMS batches in memory instead of sending them. Safe for
// concurrent use.
type Fake struct {
	mu          sync.Mutex
	batches     []providers.SMSBatch
	maxMessages int
	counter     uint64
	run         string // random per process: IDs stay unique across restarts
	failNext    error
	logger      *slog.Logger
}

// NewFake returns a Fake gateway.
func NewFake(logger *slog.Logger) *Fake {
	if logger == nil {
		logger = slog.Default()
	}
	var run [4]byte
	_, _ = rand.Read(run[:])
	return &Fake{maxMessages: DefaultMaxMessages, logger: logger, run: hex.EncodeToString(run[:])}
}

// Name implements providers.SMSSender.
func (f *Fake) Name() string { return "fake" }

// MaxBatch implements providers.SMSSender.
func (f *Fake) MaxBatch() int { return FakeMaxBatch }

// SendSMS records b. It fails only on a cancelled context, an empty batch or a
// number with a line break, as a real gateway would.
func (f *Fake) SendSMS(ctx context.Context, b providers.SMSBatch) (providers.SMSResult, error) {
	if ctx.Err() != nil {
		return providers.SMSResult{}, providers.TransientError(fmt.Errorf("send sms: %w", ctx.Err()))
	}
	if len(b.To) == 0 {
		return providers.SMSResult{}, providers.PermanentError(fmt.Errorf("send sms: %w", providers.ErrInvalidRecipient))
	}
	for _, to := range b.To {
		if strings.TrimSpace(to) == "" || strings.ContainsAny(to, "\r\n") {
			return providers.SMSResult{}, providers.PermanentError(fmt.Errorf("send sms: %w", providers.ErrInvalidRecipient))
		}
	}
	f.mu.Lock()
	if err := f.failNext; err != nil {
		f.failNext = nil
		f.mu.Unlock()
		return providers.SMSResult{}, err
	}
	f.counter++
	id := fmt.Sprintf("fake-sms-%s-%d", f.run, f.counter)
	if len(f.batches) >= f.maxMessages {
		f.batches = f.batches[1:]
	}
	f.batches = append(f.batches, b)
	f.mu.Unlock()

	f.logger.Info("fake sms recorded", "provider_message_id", id, "numbers", len(b.To))
	return providers.SMSResult{
		ProviderMessageID: id,
		Parts:             messaging.MeasureSMS(b.Body).Parts,
		Simulated:         true,
	}, nil
}

// FailNext makes the next SendSMS return err (tests).
func (f *Fake) FailNext(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext = err
}

// Sent returns a copy of the recorded batches.
func (f *Fake) Sent() []providers.SMSBatch {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providers.SMSBatch(nil), f.batches...)
}

// GetProfile returns a sandbox account.
func (f *Fake) GetProfile(ctx context.Context) (Profile, error) {
	if ctx.Err() != nil {
		return Profile{}, ctx.Err()
	}
	return Profile{Points: 500.0, Name: "Fake SMS Sandbox", UserType: "developer"}, nil
}

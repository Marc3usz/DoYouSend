// Package retention clears the text of old answers and replies (description.md:
// contents are removed after the retention period set in the panel).
//
// What goes: the text, subject and attachment names of answers, 1:1 replies and
// the copies and notices sent to staff, and raw provider events that were never
// processed. What stays: the message itself (who, when, which channel, how the
// delivery went) and the content of campaigns, which the communication history
// must keep.
package retention

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MinDays is the shortest period accepted. Clearing cannot be undone, so a
// mistyped "3" must not empty every thread.
const MinDays = 30

// batchSize bounds how many rows one statement locks.
const batchSize = 1000

// PGStore clears old contents in Postgres.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Clear removes contents stored longer than age ago (by our clock, not by the date
// the sender's mail program wrote) and returns how many messages and
// events it cleared. A message still waiting to be sent is left for later.
func (s *PGStore) Clear(ctx context.Context, age time.Duration) (messages, events int64, err error) {
	messages, err = s.batches(ctx, `
		UPDATE messages SET body = NULL, body_stripped = NULL, subject = NULL, attachments = NULL, redacted_at = now()
		WHERE id IN (
			SELECT m.id FROM messages m
			WHERE m.redacted_at IS NULL AND m.kind <> 'campaign' AND m.stored_at < now() - $1::interval
			  AND NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id = m.id AND d.status IN ('queued', 'sending'))
			ORDER BY m.stored_at LIMIT $2 FOR UPDATE SKIP LOCKED)`, age)
	if err != nil {
		return messages, 0, fmt.Errorf("clear old messages: %w", err)
	}
	events, err = s.batches(ctx, `
		UPDATE provider_events SET payload = NULL
		WHERE id IN (
			SELECT id FROM provider_events
			WHERE payload IS NOT NULL AND state IN ('done', 'dead') AND received_at < now() - $1::interval
			ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)`, age)
	if err != nil {
		return messages, events, fmt.Errorf("clear old events: %w", err)
	}
	return messages, events, nil
}

func (s *PGStore) batches(ctx context.Context, sql string, age time.Duration) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, sql, age.String(), batchSize)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < batchSize {
			return total, nil
		}
	}
}

// Store clears contents older than age.
type Store interface {
	Clear(ctx context.Context, age time.Duration) (messages, events int64, err error)
}

// Job clears old contents every hour.
type Job struct {
	store  Store
	days   func() int
	every  time.Duration
	logger *slog.Logger
}

// NewJob returns a job; Run starts it. days is read before every round; 0 keeps
// everything.
func NewJob(store Store, days func() int, logger *slog.Logger) *Job {
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{store: store, days: days, every: time.Hour, logger: logger}
}

// Run clears at every interval until ctx is cancelled. The first round waits for
// one interval too, so a period saved by mistake can still be corrected.
func (j *Job) Run(ctx context.Context) {
	t := time.NewTicker(j.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := j.Once(ctx); err != nil && ctx.Err() == nil {
				j.logger.Error("retention: clear old contents", "err", err)
			}
		}
	}
}

// Once clears what is due now.
func (j *Job) Once(ctx context.Context) error {
	days := j.days()
	if days <= 0 {
		return nil
	}
	if days < MinDays {
		// The panel refuses this; .env is not checked.
		j.logger.Error("retention: period too short, nothing cleared", "days", days, "min", MinDays)
		return nil
	}
	m, e, err := j.store.Clear(ctx, time.Duration(days)*24*time.Hour)
	if m > 0 || e > 0 {
		j.logger.Info("retention: old contents cleared", "messages", m, "events", e, "days", days)
	}
	return err
}

// Package inbound takes in everything providers send us (delivery reports,
// SMS and e-mail answers). Webhook handlers only verify the request and store
// it raw in provider_events, answering 200 at once; the Processor parses the
// stored events later and hands them to the outbox (statuses) or to
// conversations (answers). Nothing is lost when a parser is wrong or an event
// arrives before the delivery it reports on: the event is retried, then
// marked dead, and an administrator can process it again.
package inbound

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Event kinds (provider_events.kind).
const (
	KindStatus       = "status"
	KindInboundSMS   = "inbound_sms"
	KindInboundEmail = "inbound_email"
)

// Event is one stored webhook request.
type Event struct {
	ID          int64      `json:"id"`
	Provider    string     `json:"provider"`
	Kind        string     `json:"kind"`
	ReceivedAt  time.Time  `json:"receivedAt"`
	ContentType string     `json:"-"`
	Payload     []byte     `json:"-"`
	PayloadSize int        `json:"payloadSize"`
	State       string     `json:"state"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"lastError,omitempty"`
	ResultRef   string     `json:"resultRef,omitempty"`
	ProcessedAt *time.Time `json:"processedAt"`
}

// ErrNotFound means no event has the ID.
var ErrNotFound = errors.New("event not found")

// PGStore keeps provider_events.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Insert stores an event once: a provider repeating a webhook (they deliver at
// least once) hits the dedup key and inserted is false.
func (s *PGStore) Insert(ctx context.Context, provider, kind, dedupKey, contentType string, payload []byte) (int64, bool, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO provider_events (provider, kind, dedup_key, content_type, payload, payload_size)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (provider, kind, dedup_key) DO NOTHING
		RETURNING id`, provider, kind, dedupKey, contentType, payload, len(payload)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("store %s %s event: %w", provider, kind, err)
	}
	return id, true, nil
}

// Claim takes up to n due events under a lease.
func (s *PGStore) Claim(ctx context.Context, n int, lease time.Duration) ([]Event, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE provider_events e SET locked_until = now() + $2::interval, attempts = e.attempts + 1
		WHERE e.id IN (
			SELECT id FROM provider_events
			WHERE state IN ('pending', 'retry') AND next_attempt_at <= now()
			  AND (locked_until IS NULL OR locked_until < now())
			ORDER BY next_attempt_at, id
			FOR UPDATE SKIP LOCKED LIMIT $1)
		RETURNING e.id, e.provider, e.kind, e.received_at, e.content_type, coalesce(e.payload, ''::bytea),
		          e.payload_size, e.state, e.attempts`, n, lease.String())
	if err != nil {
		return nil, fmt.Errorf("claim events: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		err := r.Scan(&e.ID, &e.Provider, &e.Kind, &e.ReceivedAt, &e.ContentType, &e.Payload, &e.PayloadSize, &e.State, &e.Attempts)
		return e, err
	})
}

// Done marks an event processed.
//
// The raw payload goes: what was needed is stored (the answer in its thread,
// the status on its delivery), while the raw request may hold attachments and
// numbers nobody needs any more. The dedup key stays, so a repeat is still
// recognised.
func (s *PGStore) Done(ctx context.Context, id int64, ref string) error {
	return s.finish(ctx, `UPDATE provider_events SET state = 'done', result_ref = $2, last_error = NULL,
		payload = NULL, locked_until = NULL, processed_at = now() WHERE id = $1`, id, nullable(ref))
}

// Retry schedules an event again; reason must hold no personal data.
func (s *PGStore) Retry(ctx context.Context, id int64, reason string, next time.Time) error {
	return s.finish(ctx, `UPDATE provider_events SET state = 'retry', last_error = $2, next_attempt_at = $3,
		locked_until = NULL WHERE id = $1`, id, reason, next)
}

// Dead gives up on an event until an administrator reprocesses it.
func (s *PGStore) Dead(ctx context.Context, id int64, reason string) error {
	return s.finish(ctx, `UPDATE provider_events SET state = 'dead', last_error = $2, locked_until = NULL,
		processed_at = now() WHERE id = $1`, id, reason)
}

func (s *PGStore) finish(ctx context.Context, sql string, args ...any) error {
	if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("record event outcome: %w", err)
	}
	return nil
}

// List returns events without their payload, newest first.
func (s *PGStore) List(ctx context.Context, state string, limit, offset int) ([]Event, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM provider_events WHERE $1 = '' OR state = $1`, state).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count events: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, provider, kind, received_at, payload_size, state, attempts, coalesce(last_error, ''),
		       coalesce(result_ref, ''), processed_at
		FROM provider_events WHERE $1 = '' OR state = $1
		ORDER BY received_at DESC, id DESC LIMIT $2 OFFSET $3`, state, limit, max(offset, 0))
	if err != nil {
		return nil, 0, fmt.Errorf("list events: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		err := r.Scan(&e.ID, &e.Provider, &e.Kind, &e.ReceivedAt, &e.PayloadSize, &e.State, &e.Attempts,
			&e.LastError, &e.ResultRef, &e.ProcessedAt)
		return e, err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list events: %w", err)
	}
	return out, total, nil
}

// Reprocess puts a dead or retrying event back in the queue with fresh attempts.
func (s *PGStore) Reprocess(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE provider_events SET state = 'pending', attempts = 0, next_attempt_at = now(),
		locked_until = NULL WHERE id = $1 AND state IN ('dead', 'retry') AND payload IS NOT NULL`, id)
	if err != nil {
		return fmt.Errorf("reprocess event: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Counts returns how many events wait in each problem state, for the admin panel.
func (s *PGStore) Counts(ctx context.Context) (retry, dead int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'retry'), count(*) FILTER (WHERE state = 'dead')
		FROM provider_events`).Scan(&retry, &dead)
	return retry, dead, err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

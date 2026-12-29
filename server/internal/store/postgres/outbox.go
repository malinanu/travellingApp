package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/spotto/server/internal/domain"
)

const (
	// DefaultOutboxMaxAttempts bounds retries before an event is marked failed.
	DefaultOutboxMaxAttempts = 10
	// outboxClaimLease prevents two relay workers from claiming the same row
	// concurrently after FOR UPDATE SKIP LOCKED's transaction commits.
	outboxClaimLease = 30 * time.Second
)

type outboxExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// OutboxBackoff returns the exponential retry delay for a failed publish
// attempt (1-indexed: attempt 1 -> 5s, 2 -> 10s, ..., capped at 15m).
func OutboxBackoff(attempts int) time.Duration {
	if attempts <= 0 {
		return 5 * time.Second
	}
	if attempts > 10 {
		attempts = 10
	}
	d := time.Duration(5*math.Pow(2, float64(attempts-1))) * time.Second
	if d > 15*time.Minute {
		return 15 * time.Minute
	}
	return d
}

// BuildEventPayload marshals a canonical EventEnvelope into JSON bytes.
func BuildEventPayload(id, eventType string, data any) ([]byte, error) {
	env := domain.EventEnvelope{
		ID:         id,
		Type:       eventType,
		Source:     "spotto-api",
		OccurredAt: time.Now().UTC(),
		Data:       data,
	}
	return json.Marshal(env)
}

func insertOutboxEvent(ctx context.Context, db outboxExecer, topic, eventKey, eventType string, data any) (string, error) {
	if topic == "" {
		return "", errors.New("outbox: topic is required")
	}
	id := newStoreID("evt")
	payload, err := BuildEventPayload(id, eventType, data)
	if err != nil {
		return "", err
	}
	if eventKey == "" {
		eventKey = id
	}
	_, err = db.Exec(ctx, `
		INSERT INTO outbox_events (id, topic, event_key, payload, status)
		VALUES ($1, $2, $3, $4, 'pending')`,
		id, topic, eventKey, payload)
	if err != nil {
		return "", wrapErr("insertOutboxEvent: insert into outbox_events", err)
	}
	return id, nil
}

// EnqueueOutboxEvent inserts a pending event outside an existing transaction.
func (s *Store) EnqueueOutboxEvent(ctx context.Context, topic, eventKey, eventType string, data any) (string, error) {
	return insertOutboxEvent(ctx, s.Pool, topic, eventKey, eventType, data)
}

// ClaimPendingOutboxEvents atomically claims up to limit pending events whose
// next_attempt_at <= now() using FOR UPDATE SKIP LOCKED, extending their lease
// by outboxClaimLease so concurrent workers do not double-publish them.
func (s *Store) ClaimPendingOutboxEvents(ctx context.Context, limit int) ([]domain.OutboxEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("ClaimPendingOutboxEvents: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		WITH claimed AS (
			SELECT id
			FROM outbox_events
			WHERE status = 'pending' AND next_attempt_at <= now()
			ORDER BY next_attempt_at ASC, created_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE outbox_events o
		SET next_attempt_at = now() + make_interval(secs => $2)
		FROM claimed
		WHERE o.id = claimed.id
		RETURNING o.id, o.topic, o.event_key, o.payload, o.status, o.attempts,
		          o.next_attempt_at, o.created_at, o.published_at, o.last_error`,
		limit, outboxClaimLease.Seconds())
	if err != nil {
		return nil, wrapErr("ClaimPendingOutboxEvents: update outbox_events", err)
	}
	defer rows.Close()

	var events []domain.OutboxEvent
	for rows.Next() {
		var ev domain.OutboxEvent
		if err := rows.Scan(
			&ev.ID, &ev.Topic, &ev.EventKey, &ev.Payload, &ev.Status,
			&ev.Attempts, &ev.NextAttemptAt, &ev.CreatedAt, &ev.PublishedAt, &ev.LastError,
		); err != nil {
			return nil, wrapErr("ClaimPendingOutboxEvents: read row", err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("ClaimPendingOutboxEvents: read rows", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, wrapErr("ClaimPendingOutboxEvents: commit", err)
	}
	return events, nil
}

// MarkOutboxPublished marks an outbox event as published.
func (s *Store) MarkOutboxPublished(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE outbox_events
		SET status = 'published', published_at = now(), last_error = ''
		WHERE id = $1`, id)
	if err != nil {
		return wrapErr("MarkOutboxPublished: update outbox_events", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkOutboxFailed records a publish failure atomically, scheduling exponential
// backoff until maxAttempts is reached, at which point status becomes 'failed'.
func (s *Store) MarkOutboxFailed(ctx context.Context, id, errMsg string, maxAttempts int) error {
	if maxAttempts <= 0 {
		maxAttempts = DefaultOutboxMaxAttempts
	}
	if len(errMsg) > 1024 {
		errMsg = errMsg[:1024]
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE outbox_events
		SET attempts = attempts + 1,
		    status = CASE WHEN attempts + 1 >= $2 THEN 'failed' ELSE 'pending' END,
		    next_attempt_at = now() + make_interval(secs => LEAST(900, 5 * power(2, LEAST(attempts, 10)))),
		    last_error = $3
		WHERE id = $1`,
		id, maxAttempts, errMsg)
	if err != nil {
		return wrapErr("MarkOutboxFailed: update outbox_events", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

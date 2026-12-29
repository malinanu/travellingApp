package postgres

import (
	"context"
	"time"

	"github.com/spotto/server/internal/domain"
)

// OutboxPruneResult counts the rows one retention pass removed.
type OutboxPruneResult struct {
	Published int64
	Failed    int64
	Unrelayed int64
}

// PruneOutbox applies the outbox retention rules:
//   - published rows go once published before publishedCutoff;
//   - failed rows go once created before failedCutoff;
//   - pending rows created before unrelayedCutoff go too, but only when the
//     caller passes a non-zero cutoff, which it does when no relay runs and
//     nothing will ever publish them.
func (s *Store) PruneOutbox(ctx context.Context, publishedCutoff, failedCutoff, unrelayedCutoff time.Time) (OutboxPruneResult, error) {
	var res OutboxPruneResult
	tag, err := s.Pool.Exec(ctx,
		`DELETE FROM outbox_events WHERE status = 'published' AND published_at < $1`, publishedCutoff)
	if err != nil {
		return res, wrapErr("PruneOutbox: delete from outbox_events", err)
	}
	res.Published = tag.RowsAffected()

	tag, err = s.Pool.Exec(ctx,
		`DELETE FROM outbox_events WHERE status = 'failed' AND created_at < $1`, failedCutoff)
	if err != nil {
		return res, wrapErr("PruneOutbox: delete from outbox_events", err)
	}
	res.Failed = tag.RowsAffected()

	if !unrelayedCutoff.IsZero() {
		tag, err = s.Pool.Exec(ctx,
			`DELETE FROM outbox_events WHERE status = 'pending' AND created_at < $1`, unrelayedCutoff)
		if err != nil {
			return res, wrapErr("PruneOutbox: delete from outbox_events", err)
		}
		res.Unrelayed = tag.RowsAffected()
	}
	return res, nil
}

// OutboxStatusCount is how many outbox rows sit in one status.
type OutboxStatusCount struct {
	Status string     `json:"status"`
	Count  int64      `json:"count"`
	Oldest *time.Time `json:"oldest,omitempty"`
}

// OutboxStats returns the row count and oldest created_at per status.
func (s *Store) OutboxStats(ctx context.Context) ([]OutboxStatusCount, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT status, count(*), min(created_at)
		FROM outbox_events
		GROUP BY status
		ORDER BY status`)
	if err != nil {
		return nil, wrapErr("OutboxStats: select from outbox_events", err)
	}
	defer rows.Close()
	out := []OutboxStatusCount{}
	for rows.Next() {
		var c OutboxStatusCount
		if err := rows.Scan(&c.Status, &c.Count, &c.Oldest); err != nil {
			return nil, wrapErr("OutboxStats: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FailedOutboxEvents lists the newest failed events, without payloads.
func (s *Store) FailedOutboxEvents(ctx context.Context, limit int) ([]domain.OutboxEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, topic, event_key, status, attempts, next_attempt_at, created_at, last_error
		FROM outbox_events
		WHERE status = 'failed'
		ORDER BY created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("FailedOutboxEvents: select from outbox_events", err)
	}
	defer rows.Close()
	out := []domain.OutboxEvent{}
	for rows.Next() {
		var ev domain.OutboxEvent
		if err := rows.Scan(&ev.ID, &ev.Topic, &ev.EventKey, &ev.Status, &ev.Attempts,
			&ev.NextAttemptAt, &ev.CreatedAt, &ev.LastError); err != nil {
			return nil, wrapErr("FailedOutboxEvents: read row", err)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// RequeueFailedOutbox moves failed events back to pending with a fresh
// retry budget. With no ids it requeues every failed event.
func (s *Store) RequeueFailedOutbox(ctx context.Context, ids []string) (int64, error) {
	const q = `
		UPDATE outbox_events
		SET status = 'pending', attempts = 0, next_attempt_at = now()
		WHERE status = 'failed'`
	var err error
	var n int64
	if len(ids) == 0 {
		tag, e := s.Pool.Exec(ctx, q)
		n, err = tag.RowsAffected(), e
	} else {
		tag, e := s.Pool.Exec(ctx, q+` AND id = ANY($1)`, ids)
		n, err = tag.RowsAffected(), e
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

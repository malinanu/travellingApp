package postgres

import (
	"context"
	"time"
)

// PruneOutboxPublished deletes outbox events published before cutoff.
// Published rows are only an audit trail once Kafka has them; without
// pruning the table grows by one row per domain event forever.
func (s *Store) PruneOutboxPublished(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx,
		`DELETE FROM outbox_events WHERE status = 'published' AND published_at < $1`, cutoff)
	if err != nil {
		return 0, wrapErr("PruneOutboxPublished: delete from outbox_events", err)
	}
	return tag.RowsAffected(), nil
}

// PruneExpiredPendingUploads deletes presigned uploads that expired before
// cutoff. Each presign already clears the caller's own expired rows; this
// catches users who never upload again.
func (s *Store) PruneExpiredPendingUploads(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM pending_uploads WHERE expires_at < $1`, cutoff)
	if err != nil {
		return 0, wrapErr("PruneExpiredPendingUploads: delete from pending_uploads", err)
	}
	return tag.RowsAffected(), nil
}

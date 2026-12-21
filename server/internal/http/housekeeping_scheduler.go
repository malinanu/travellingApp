package httpapi

import (
	"context"
	"log"
	"time"
)

const (
	housekeepingInterval = time.Hour
	// outboxRetention keeps published outbox events this long for debugging.
	outboxRetention = 7 * 24 * time.Hour
)

// StartHousekeepingScheduler prunes rows that only grow: published outbox
// events and expired pending uploads. Blocks until ctx is cancelled; call
// with `go`.
func (s *Server) StartHousekeepingScheduler(ctx context.Context) {
	s.RunHousekeeping(ctx, time.Now())
	ticker := time.NewTicker(housekeepingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RunHousekeeping(ctx, time.Now())
		}
	}
}

// RunHousekeeping runs one pruning pass at now. Exported for tests.
func (s *Server) RunHousekeeping(ctx context.Context, now time.Time) {
	if n, err := s.Store.PruneOutboxPublished(ctx, now.Add(-outboxRetention)); err != nil {
		log.Printf("housekeeping: prune outbox: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d published outbox events", n)
	}
	if n, err := s.Store.PruneWebhookRejections(ctx, now.Add(-webhookRejectionRetention)); err != nil {
		log.Printf("housekeeping: prune webhook rejections: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d webhook rejections", n)
	}
	if n, err := s.Store.PruneExpiredPendingUploads(ctx, now); err != nil {
		log.Printf("housekeeping: prune pending uploads: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d expired pending uploads", n)
	}
}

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
	if n, err := s.Store.PruneStalePushTokens(ctx, now.Add(-pushTokenStaleAfter)); err != nil {
		log.Printf("housekeeping: prune stale push tokens: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d stale push tokens", n)
	}
}

// pushTokenStaleAfter matches FCM's own expiry of tokens from devices that
// haven't connected for 270 days. The app re-registers on every launch.
const pushTokenStaleAfter = 270 * 24 * time.Hour

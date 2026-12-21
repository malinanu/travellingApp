package httpapi

import (
	"context"
	"log"
	"time"
)

const housekeepingInterval = time.Hour

// RunHousekeeping runs one pruning pass at now. Exported for tests.
func (s *Server) RunHousekeeping(ctx context.Context, now time.Time) {
	if n, err := s.Store.PruneExpiredPendingUploads(ctx, now); err != nil {
		log.Printf("housekeeping: prune pending uploads: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d expired pending uploads", n)
	}
}

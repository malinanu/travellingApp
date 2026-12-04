package httpapi

import (
	"context"
	"log"
	"time"
)

const offerSchedulerInterval = time.Minute

// StartOfferScheduler periodically activates scheduled offers whose starts_at
// has arrived and expires live/ending offers whose ends_at has passed, then
// resyncs each affected vendor's traveller-facing Place deal. Blocks until ctx
// is cancelled; call with `go`.
func (s *Server) StartOfferScheduler(ctx context.Context) {
	ticker := time.NewTicker(offerSchedulerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			res, err := s.Store.ReconcileOfferSchedules(ctx, time.Now())
			if err != nil {
				log.Printf("offer scheduler: %v", err)
				continue
			}
			if res.Activated > 0 || res.Expired > 0 {
				log.Printf("offer scheduler: activated=%d expired=%d", res.Activated, res.Expired)
			}
			for _, vid := range res.VendorIDs {
				v, err := s.Store.VendorByID(ctx, vid)
				if err != nil {
					log.Printf("offer scheduler: vendor=%s: %v", vid, err)
					continue
				}
				s.syncVendorPlaceBestEffort(ctx, v)
			}
		}
	}
}

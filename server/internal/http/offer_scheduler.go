package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/spotto/server/internal/store/postgres"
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
			if _, err := s.RunOfferSchedules(ctx, time.Now()); err != nil {
				log.Printf("offer scheduler: %v", err)
			}
			if _, err := s.RunAdSchedules(ctx, time.Now()); err != nil {
				log.Printf("ad scheduler: %v", err)
			}
		}
	}
}

// RunOfferSchedules runs one scheduler pass at now: expire overdue offers,
// activate due scheduled offers within each vendor's plan limit, then resync
// the affected vendors' Place deals. Exported for tests.
func (s *Server) RunOfferSchedules(ctx context.Context, now time.Time) (postgres.OfferScheduleCounts, error) {
	res, err := s.Store.ReconcileOfferSchedules(ctx, now, s.vendorOfferLimit)
	if err != nil {
		return res, err
	}
	if res.Activated > 0 || res.Expired > 0 || res.Skipped > 0 {
		log.Printf("offer scheduler: activated=%d expired=%d skipped_over_limit=%d", res.Activated, res.Expired, res.Skipped)
	}
	for _, vid := range res.VendorIDs {
		s.resyncVendorPlaceByID(ctx, vid)
	}
	return res, nil
}

// vendorOfferLimit is the scheduler's view of a vendor's active-offer limit.
func (s *Server) vendorOfferLimit(ctx context.Context, vendorID string) (int, error) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		return 0, err
	}
	return s.resolveVendorEntitlements(ctx, v).ActiveOffersLimit, nil
}

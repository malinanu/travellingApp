package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

const offerSchedulerInterval = time.Minute

// RunOfferSchedules runs one scheduler pass at now: expire overdue offers,
// activate due scheduled offers within each vendor's plan limit, expire
// unused coupons whose window ended, then resync the affected vendors'
// Place deals. Exported for tests.
func (s *Server) RunOfferSchedules(ctx context.Context, now time.Time) (postgres.OfferScheduleCounts, error) {
	res, err := s.Store.ReconcileOfferSchedules(ctx, now, s.vendorOfferLimit)
	if err != nil {
		return res, err
	}
	// Unused coupons stop at the end of the window they were claimed in
	// (and when their deal ends), after the pass above ended overdue deals.
	coupons, err := s.Store.ExpireCoupons(ctx, now)
	if err != nil {
		return res, err
	}
	if res.Activated > 0 || res.Expired > 0 || res.Skipped > 0 || coupons > 0 {
		log.Printf("offer scheduler: activated=%d expired=%d skipped_over_limit=%d coupons_expired=%d", res.Activated, res.Expired, res.Skipped, coupons)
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

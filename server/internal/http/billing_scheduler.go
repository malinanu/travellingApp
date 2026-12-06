package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

const billingSchedulerInterval = time.Hour

// StartBillingScheduler moves vendors back to the free package once a
// cancelled or comped plan has run out, or a failed renewal has gone unpaid
// past the grace period. Blocks until ctx is cancelled; call with `go`.
func (s *Server) StartBillingScheduler(ctx context.Context) {
	s.RunBillingExpiry(ctx, time.Now())
	ticker := time.NewTicker(billingSchedulerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RunBillingExpiry(ctx, time.Now())
		}
	}
}

// RunBillingExpiry applies expiries due at `now`. Exported for tests.
func (s *Server) RunBillingExpiry(ctx context.Context, now time.Time) []string {
	ids, err := s.Store.ExpireLapsedSubscriptions(ctx, now, domain.BillingGracePeriod)
	if err != nil {
		log.Printf("billing scheduler: %v", err)
		return nil
	}
	for _, id := range ids {
		s.resyncVendorPlaceByID(ctx, id)
		s.emailVendorOwner(id, "Your "+brand.Name+" plan has ended", renderEmail(mailEmail(
			"Your plan has ended",
			"Your paid "+brand.Name+" plan has ended, so your business is now on the Free plan. Your listing stays live; paid features like extra offers and flash sales are paused.",
			"Choose a plan again any time: "+s.VendorAppURL+"/subscription",
		)))
	}
	return ids
}

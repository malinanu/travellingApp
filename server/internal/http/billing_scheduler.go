package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

const billingSchedulerInterval = time.Hour

// RunBillingExpiry applies expiries due at `now`. Exported for tests.
func (s *Server) RunBillingExpiry(ctx context.Context, now time.Time) []string {
	ids, err := s.Store.ExpireLapsedSubscriptions(ctx, now, domain.BillingGracePeriod)
	if err != nil {
		log.Printf("billing scheduler: expire lapsed subscriptions: %v", err)
		return nil
	}
	for _, id := range ids {
		s.resyncVendorPlaceByID(ctx, id)
		s.emailVendorOwner(ctx, id, outEmail{Key: emailBillingPlanEnded, Subject: "Your " + brand.Name + " plan has ended",
			HTML:           billingPlanEndedEmail(s.VendorAppURL + "/subscription"),
			IdempotencyKey: emailBillingPlanEnded + ":" + id + ":" + now.UTC().Format("2006-01-02")})
	}
	return ids
}

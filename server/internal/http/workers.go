package httpapi

import (
	"context"
	"sync"
)

// StartWorkers launches all background schedulers and async workers, returning
// once ctx is cancelled and every worker has exited.
func (s *Server) StartWorkers(ctx context.Context) {
	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}

	start(s.StartHolidayScheduler)
	start(s.StartWeatherScheduler)
	start(s.StartBRCertScheduler)
	start(s.StartBookingReminderScheduler)
	start(s.StartBookingHoldScheduler)
	start(s.StartOfferScheduler)
	start(s.StartPlaceHoursScheduler)
	start(s.StartPayoutScheduler)
	start(s.StartVendorReportScheduler)
	start(s.StartBillingScheduler)
	start(s.StartHousekeepingScheduler)
	start(s.StartPresencePruner)
	start(s.StartThumbnailWorker)
	start(s.StartEmbeddingWorker)
	start(s.StartInspirationWorker)
	start(s.StartAnalyticsMVRefresher)
	start(s.StartPushCampaignScheduler)

	wg.Wait()
}

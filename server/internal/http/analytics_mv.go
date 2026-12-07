package httpapi

import (
	"context"
	"log"
	"time"
)

// StartAnalyticsMVRefresher refreshes mv_vendor_daily_stats every 5 minutes.
func (s *Server) StartAnalyticsMVRefresher(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Store.RefreshVendorDailyStatsMV(ctx); err != nil && ctx.Err() == nil {
				log.Printf("analytics mv refresh: %v", err)
			}
		}
	}
}

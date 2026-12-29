package postgres

import "context"

// RefreshVendorDailyStatsMV refreshes mv_vendor_daily_stats concurrently so
// vendor analytics reads never block on the refresh.
func (s *Store) RefreshVendorDailyStatsMV(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `REFRESH MATERIALIZED VIEW CONCURRENTLY mv_vendor_daily_stats`)
	return wrapErr("RefreshVendorDailyStatsMV: refresh", err)
}

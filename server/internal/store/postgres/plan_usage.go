package postgres

import (
	"context"
	"time"
)

// UpcomingPublishedEventCount counts a vendor's published events that still
// count toward the plan's event allowance: recurring ones, and one-offs
// whose end (or start, when there's no end) is at or after now. excludeID
// is the event being edited, so it doesn't count against itself.
func (s *Store) UpcomingPublishedEventCount(ctx context.Context, vendorID, excludeID string, now time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM events
		WHERE vendor_id = $1 AND status = 'published' AND id <> $2
		  AND (recurrence_rule <> '' OR COALESCE(ends_at, starts_at) >= $3)`,
		vendorID, excludeID, now).Scan(&n)
	return n, wrapErr("UpcomingPublishedEventCount: select from events", err)
}

// VendorMediaCount counts a vendor's confirmed media in one role (e.g.
// "gallery").
func (s *Store) VendorMediaCount(ctx context.Context, vendorID, role string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM media
		WHERE owner_type = 'vendor' AND owner_id = $1 AND role = $2 AND status = 'ready'`,
		vendorID, role).Scan(&n)
	return n, wrapErr("VendorMediaCount: select from media", err)
}

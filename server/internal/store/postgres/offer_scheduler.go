package postgres

import (
	"context"
	"time"
)

// OfferScheduleCounts reports how many offers transitioned in one scheduler
// sweep, along with the distinct vendor IDs whose headline Place deal may need
// resyncing.
type OfferScheduleCounts struct {
	Activated int
	Expired   int
	VendorIDs []string
}

// ReconcileOfferSchedules activates scheduled/draft offers whose starts_at has
// arrived (and whose ends_at, if set, has not already passed) and marks
// live/ending offers whose ends_at has passed as ended.
func (s *Store) ReconcileOfferSchedules(ctx context.Context, now time.Time) (OfferScheduleCounts, error) {
	var out OfferScheduleCounts
	seenVendors := map[string]struct{}{}

	actRows, err := s.Pool.Query(ctx, `
		UPDATE offers
		SET status = 'live', updated_at = now()
		WHERE status IN ('draft', 'scheduled')
		  AND starts_at IS NOT NULL
		  AND starts_at <= $1
		  AND (ends_at IS NULL OR ends_at > $1)
		RETURNING vendor_id`, now)
	if err != nil {
		return out, err
	}
	for actRows.Next() {
		var vid string
		if err := actRows.Scan(&vid); err != nil {
			actRows.Close()
			return out, err
		}
		out.Activated++
		seenVendors[vid] = struct{}{}
	}
	actRows.Close()
	if err := actRows.Err(); err != nil {
		return out, err
	}

	expRows, err := s.Pool.Query(ctx, `
		UPDATE offers
		SET status = 'ended', updated_at = now()
		WHERE status IN ('live', 'ending')
		  AND ends_at IS NOT NULL
		  AND ends_at <= $1
		RETURNING vendor_id`, now)
	if err != nil {
		return out, err
	}
	for expRows.Next() {
		var vid string
		if err := expRows.Scan(&vid); err != nil {
			expRows.Close()
			return out, err
		}
		out.Expired++
		seenVendors[vid] = struct{}{}
	}
	expRows.Close()
	if err := expRows.Err(); err != nil {
		return out, err
	}

	for vid := range seenVendors {
		out.VendorIDs = append(out.VendorIDs, vid)
	}
	return out, nil
}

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
	// Skipped counts due offers left scheduled because the vendor is at
	// their plan's limit.
	Skipped int
	VendorIDs []string
}

// OfferLimitFunc returns a vendor's active-offer limit (-1 = unlimited).
type OfferLimitFunc func(ctx context.Context, vendorID string) (int, error)

// ReconcileOfferSchedules first marks live/ending offers whose ends_at has
// passed as ended, then activates scheduled offers whose starts_at has
// arrived (and whose ends_at, if set, has not already passed).
//
// Only status 'scheduled' is ever activated: a draft with a start date stays a
// draft until the vendor publishes it. Before activating, the vendor's live
// count is checked against limitFor, so a vendor who downgraded after queueing
// offers can't go over their new plan; over-limit offers stay scheduled and
// are counted in Skipped. A nil limitFor means no limit.
func (s *Store) ReconcileOfferSchedules(ctx context.Context, now time.Time, limitFor OfferLimitFunc) (OfferScheduleCounts, error) {
	var out OfferScheduleCounts
	seenVendors := map[string]struct{}{}

	expRows, err := s.Pool.Query(ctx, `
		UPDATE offers
		SET status = 'ended', updated_at = now()
		WHERE status IN ('live', 'ending')
		  AND ends_at IS NOT NULL
		  AND ends_at <= $1
		RETURNING vendor_id`, now)
	if err != nil {
		return out, wrapErr("ReconcileOfferSchedules: update offers", err)
	}
	for expRows.Next() {
		var vid string
		if err := expRows.Scan(&vid); err != nil {
			expRows.Close()
			return out, wrapErr("ReconcileOfferSchedules: read row", err)
		}
		out.Expired++
		seenVendors[vid] = struct{}{}
	}
	expRows.Close()
	if err := expRows.Err(); err != nil {
		return out, wrapErr("ReconcileOfferSchedules: read rows", err)
	}

	dueRows, err := s.Pool.Query(ctx, `
		SELECT id, vendor_id FROM offers
		WHERE status = 'scheduled'
		  AND taken_down_at IS NULL
		  AND starts_at IS NOT NULL
		  AND starts_at <= $1
		  AND (ends_at IS NULL OR ends_at > $1)
		ORDER BY starts_at, id`, now)
	if err != nil {
		return out, wrapErr("ReconcileOfferSchedules: select from offers", err)
	}
	type due struct{ id, vendorID string }
	var dues []due
	for dueRows.Next() {
		var d due
		if err := dueRows.Scan(&d.id, &d.vendorID); err != nil {
			dueRows.Close()
			return out, wrapErr("ReconcileOfferSchedules: read row", err)
		}
		dues = append(dues, d)
	}
	dueRows.Close()
	if err := dueRows.Err(); err != nil {
		return out, wrapErr("ReconcileOfferSchedules: read rows", err)
	}

	limits := map[string]int{}
	for _, d := range dues {
		if limitFor != nil {
			limit, ok := limits[d.vendorID]
			if !ok {
				if limit, err = limitFor(ctx, d.vendorID); err != nil {
					return out, err
				}
				limits[d.vendorID] = limit
			}
			if limit >= 0 {
				var live int
				if err := s.Pool.QueryRow(ctx, `
					SELECT count(*) FROM offers
					WHERE vendor_id = $1 AND status IN ('live', 'ending') AND taken_down_at IS NULL`,
					d.vendorID).Scan(&live); err != nil {
					return out, wrapErr("ReconcileOfferSchedules: select from offers", err)
				}
				if live >= limit {
					out.Skipped++
					continue
				}
			}
		}
		tag, err := s.Pool.Exec(ctx, `
			UPDATE offers SET status = 'live', updated_at = now()
			WHERE id = $1 AND status = 'scheduled'`, d.id)
		if err != nil {
			return out, wrapErr("ReconcileOfferSchedules: update offers", err)
		}
		if tag.RowsAffected() == 1 {
			out.Activated++
			seenVendors[d.vendorID] = struct{}{}
		}
	}

	for vid := range seenVendors {
		out.VendorIDs = append(out.VendorIDs, vid)
	}
	return out, nil
}

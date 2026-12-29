package postgres

// Deals 6/8: the free period for deals (domain/deals_free_period.go).

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// DealsSettings returns the deals settings an admin saved (platform_settings
// "deals_settings"), or the defaults. Keys an older saved value lacks keep
// their defaults.
func (s *Store) DealsSettings(ctx context.Context) (domain.DealsSettings, error) {
	if s == nil || s.Pool == nil {
		return domain.DealsSettingsDefaults(), nil
	}
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, domain.DealsSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DealsSettingsDefaults(), nil
	}
	if err != nil {
		return domain.DealsSettingsDefaults(), wrapErr("DealsSettings: select from platform_settings", err)
	}
	cfg := domain.DealsSettingsDefaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return domain.DealsSettingsDefaults(), wrapErr("DealsSettings: decode json", err)
	}
	if err := cfg.Validate(); err != nil {
		return domain.DealsSettingsDefaults(), err
	}
	return cfg, nil
}

// SetDealsSettings saves the deals settings. The caller validates them.
func (s *Store) SetDealsSettings(ctx context.Context, cfg domain.DealsSettings) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, domain.DealsSettingsKey, jsonb(cfg))
	return wrapErr("SetDealsSettings: insert into platform_settings", err)
}

// FreePeriodState returns a vendor's stored free period (empty when it has
// never had a deal).
func (s *Store) FreePeriodState(ctx context.Context, vendorID string) (domain.FreePeriodState, error) {
	var st domain.FreePeriodState
	err := s.Pool.QueryRow(ctx, `SELECT first_deal_at, ended_at, end_reason FROM vendor_free_periods WHERE vendor_id = $1`,
		vendorID).Scan(&st.FirstDealAt, &st.EndedAt, &st.EndReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FreePeriodState{}, nil
	}
	return st, wrapErr("FreePeriodState: select from vendor_free_periods", err)
}

// MarkFirstDeal records that the vendor's first deal went out at `at`,
// unless one already did. It starts the free period's months.
func (s *Store) MarkFirstDeal(ctx context.Context, vendorID string, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_free_periods (vendor_id, first_deal_at) VALUES ($1, $2)
		ON CONFLICT (vendor_id) DO UPDATE SET first_deal_at = $2, updated_at = now()
		WHERE vendor_free_periods.first_deal_at IS NULL`, vendorID, at)
	return wrapErr("MarkFirstDeal: insert into vendor_free_periods", err)
}

// EndFreePeriod stores that the vendor's free period ended at `at` for
// reason. It reports false when it had already ended (the earlier end
// stands).
func (s *Store) EndFreePeriod(ctx context.Context, vendorID string, at time.Time, reason string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_free_periods (vendor_id, first_deal_at, ended_at, end_reason) VALUES ($1, $2, $2, $3)
		ON CONFLICT (vendor_id) DO UPDATE SET ended_at = $2, end_reason = $3, updated_at = now()
		WHERE vendor_free_periods.ended_at IS NULL`, vendorID, at, reason)
	if err != nil {
		return false, wrapErr("EndFreePeriod: insert into vendor_free_periods", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MarkFreePeriodEndNotified records that the vendor and admins were told
// the free period ended; false means it was already recorded.
func (s *Store) MarkFreePeriodEndNotified(ctx context.Context, vendorID string, at time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE vendor_free_periods SET ended_notified_at = $2, updated_at = now()
		WHERE vendor_id = $1 AND ended_at IS NOT NULL AND ended_notified_at IS NULL`, vendorID, at)
	if err != nil {
		return false, wrapErr("MarkFreePeriodEndNotified: update vendor_free_periods", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MarkFreePeriodWarned records a heads-up: kind "visits" once per month
// (month as "2006-01"), "days" once. False means it was already sent.
func (s *Store) MarkFreePeriodWarned(ctx context.Context, vendorID, kind, month string, at time.Time) (bool, error) {
	var q string
	switch kind {
	case "visits":
		q = `UPDATE vendor_free_periods SET warned_month = $2, updated_at = now()
			WHERE vendor_id = $1 AND ended_at IS NULL AND warned_month <> $2`
		tag, err := s.Pool.Exec(ctx, q, vendorID, month)
		return err == nil && tag.RowsAffected() == 1, wrapErr("MarkFreePeriodWarned: exec", err)
	default:
		q = `UPDATE vendor_free_periods SET warned_days_at = $2, updated_at = now()
			WHERE vendor_id = $1 AND ended_at IS NULL AND warned_days_at IS NULL`
		tag, err := s.Pool.Exec(ctx, q, vendorID, at)
		return err == nil && tag.RowsAffected() == 1, wrapErr("MarkFreePeriodWarned: exec", err)
	}
}

// StaffScannedVisits counts the vendor's staff-confirmed visits (coupon
// scans accepted at the counter) from `from` up to `to`. Claims, typed
// self-reports and refused scans don't count.
func (s *Store) StaffScannedVisits(ctx context.Context, vendorID string, from, to time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM deal_scans
		WHERE vendor_id = $1 AND result = 'valid' AND created_at >= $2 AND created_at < $3`, vendorID, from, to).Scan(&n)
	return n, wrapErr("StaffScannedVisits: select from deal_scans", err)
}

// liveSubscriptionSQL is true for a paid plan that is still running at $1
// (its period not over, or a failed renewal still inside its grace of $2
// seconds): the same rules ExpireLapsedSubscriptions ends plans by, so a
// plan counts until the sweep would expire it.
const liveSubscriptionSQL = `(vs.status IN ('active', 'past_due', 'cancelled') AND NOT (
	COALESCE((vs.status = 'cancelled' OR (vs.status = 'active' AND vs.cancel_at_period_end)) AND vs.current_period_end <= $1, false)
	OR COALESCE(vs.status = 'active' AND NOT vs.cancel_at_period_end AND vs.current_period_end <= $1 - make_interval(secs => $2), false)
	OR COALESCE(vs.status = 'past_due' AND COALESCE(vs.current_period_end, vs.last_payment_failed_at) <= $1 - make_interval(secs => $2), false)))`

// HasLiveSubscription reports whether the vendor's paid plan (PayHere or
// complimentary) is running at now.
func (s *Store) HasLiveSubscription(ctx context.Context, vendorID string, now time.Time) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vendor_subscriptions vs
		WHERE vs.vendor_id = $3 AND `+liveSubscriptionSQL+`)`, now, domain.BillingGracePeriod.Seconds(), vendorID).Scan(&ok)
	return ok, wrapErr("HasLiveSubscription: query row", err)
}

// DealsAccessRow is one vendor's inputs to domain.EvalDealsAccess.
type DealsAccessRow struct {
	VendorID         string
	State            domain.FreePeriodState
	ScannedThisMonth int
	Subscribed       bool
}

// DealsAccessRows loads the free period inputs of the given vendors (all
// vendors when ids is nil), with visits counted from monthStart.
func (s *Store) DealsAccessRows(ctx context.Context, ids []string, monthStart, now time.Time) (map[string]DealsAccessRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT v.id, fp.first_deal_at, fp.ended_at, COALESCE(fp.end_reason, ''),
			(SELECT count(*) FROM deal_scans ds WHERE ds.vendor_id = v.id AND ds.result = 'valid'
				AND ds.created_at >= $3 AND ds.created_at < $1),
			EXISTS (SELECT 1 FROM vendor_subscriptions vs WHERE vs.vendor_id = v.id AND `+liveSubscriptionSQL+`)
		FROM vendors v LEFT JOIN vendor_free_periods fp ON fp.vendor_id = v.id
		WHERE $4::text[] IS NULL OR v.id = ANY($4)`, now, domain.BillingGracePeriod.Seconds(), monthStart, ids)
	if err != nil {
		return nil, wrapErr("DealsAccessRows: query", err)
	}
	defer rows.Close()
	out := map[string]DealsAccessRow{}
	for rows.Next() {
		var r DealsAccessRow
		if err := rows.Scan(&r.VendorID, &r.State.FirstDealAt, &r.State.EndedAt, &r.State.EndReason,
			&r.ScannedThisMonth, &r.Subscribed); err != nil {
			return nil, wrapErr("DealsAccessRows: read row", err)
		}
		out[r.VendorID] = r
	}
	return out, rows.Err()
}

// FreePeriodSweepIDs lists the vendors the hourly sweep looks at: those
// whose free period is running, and those whose ended free period has not
// been announced yet or that may have open-ended deals to give an end date.
func (s *Store) FreePeriodSweepIDs(ctx context.Context) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT fp.vendor_id FROM vendor_free_periods fp
		WHERE (fp.first_deal_at IS NOT NULL AND fp.ended_at IS NULL)
		   OR (fp.ended_at IS NOT NULL AND fp.ended_notified_at IS NULL)
		   OR (fp.ended_at IS NOT NULL AND EXISTS (SELECT 1 FROM offers o WHERE o.vendor_id = fp.vendor_id
				AND o.status IN ('live', 'scheduled', 'ending') AND o.ends_at IS NULL))
		ORDER BY fp.vendor_id`)
	if err != nil {
		return nil, wrapErr("FreePeriodSweepIDs: select from vendor_free_periods", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("FreePeriodSweepIDs: read row", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// EndOpenEndedOffers gives the vendor's running deals that have no end
// date the end `until`, and returns how many it changed. Deals with an end
// date are left to run to it.
func (s *Store) EndOpenEndedOffers(ctx context.Context, vendorID string, until time.Time) (int, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE offers SET ends_at = $2, updated_at = now()
		WHERE vendor_id = $1 AND status IN ('live', 'scheduled', 'ending') AND ends_at IS NULL`, vendorID, until)
	if err != nil {
		return 0, wrapErr("EndOpenEndedOffers: update offers", err)
	}
	return int(tag.RowsAffected()), nil
}

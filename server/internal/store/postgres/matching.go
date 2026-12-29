package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
)

// MatchSettings returns the matching config staff saved (platform_settings
// key "matching"), or the spec's defaults until then. Keys an older saved
// config lacks keep their defaults.
func (s *Store) MatchSettings(ctx context.Context) (matching.Config, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, matching.SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return matching.Defaults(), nil
	}
	if err != nil {
		return matching.Defaults(), wrapErr("MatchSettings: select from platform_settings", err)
	}
	cfg := matching.Defaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return matching.Defaults(), wrapErr("MatchSettings: decode json", err)
	}
	return cfg.Normalize(), nil
}

// SetMatchSettings saves the matching config. The caller validates it.
func (s *Store) SetMatchSettings(ctx context.Context, cfg matching.Config) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, matching.SettingsKey, jsonb(cfg))
	return wrapErr("SetMatchSettings: insert into platform_settings", err)
}

// VendorsByIDs returns the vendors with these IDs, keyed by ID.
func (s *Store) VendorsByIDs(ctx context.Context, ids []string) (map[string]domain.Vendor, error) {
	out := map[string]domain.Vendor{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorCols+` FROM vendors WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, wrapErr("VendorsByIDs: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanVendor(rows)
		if err != nil {
			return nil, err
		}
		out[v.ID] = v
	}
	return out, rows.Err()
}

// RunningOffersByVendors returns the scheduled, live and ending offers of
// these vendors, keyed by vendor ID (claim counts not filled in).
func (s *Store) RunningOffersByVendors(ctx context.Context, vendorIDs []string) (map[string][]domain.Offer, error) {
	out := map[string][]domain.Offer{}
	if len(vendorIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+offerCols+` FROM offers
		WHERE vendor_id = ANY($1) AND status IN ('scheduled', 'live', 'ending') ORDER BY vendor_id, id`, vendorIDs)
	if err != nil {
		return nil, wrapErr("RunningOffersByVendors: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scanOffer(rows)
		if err != nil {
			return nil, err
		}
		out[o.VendorID] = append(out[o.VendorID], o)
	}
	return out, rows.Err()
}

// RatingStat is the number and sum of in-app ratings of one place.
type RatingStat struct {
	Count int
	Sum   float64
}

// PlaceRatingStats returns the in-app rating count and sum for each place
// that has ratings: reviews plus the star ratings from the post-visit card
// (spec section 10: "ratings from the card feed the quality score").
func (s *Store) PlaceRatingStats(ctx context.Context, placeIDs []string) (map[string]RatingStat, error) {
	out := map[string]RatingStat{}
	if len(placeIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT place_id, count(*), COALESCE(sum(rating), 0)::float8
		FROM (
			SELECT place_id, rating FROM reviews WHERE place_id = ANY($1)
			UNION ALL
			SELECT place_id, rating FROM post_visit_feedback WHERE place_id = ANY($1) AND rating IS NOT NULL
		) r
		GROUP BY place_id`, placeIDs)
	if err != nil {
		return nil, wrapErr("PlaceRatingStats: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var st RatingStat
		if err := rows.Scan(&id, &st.Count, &st.Sum); err != nil {
			return nil, wrapErr("PlaceRatingStats: read row", err)
		}
		out[id] = st
	}
	return out, rows.Err()
}

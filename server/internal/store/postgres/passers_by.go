package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/passersby"
)

// Vendor "People passing by" (migration 218; package passersby). Reads the
// 'pass' and 'dwell' events of travellers with "Learn my taste" on. Every
// function returns counts of different travellers, never who they are;
// the caller hides any count under the admin's minimum.

// PassersBySettings reads the admin's settings (the defaults when none are
// saved, or when the saved value is broken).
func (s *Store) PassersBySettings(ctx context.Context) (passersby.Config, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, passersby.SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return passersby.Defaults(), nil
	}
	if err != nil {
		return passersby.Defaults(), wrapErr("PassersBySettings: select from platform_settings", err)
	}
	cfg := passersby.Defaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return passersby.Defaults(), wrapErr("PassersBySettings: decode", err)
	}
	return cfg.Normalize(), nil
}

// SetPassersBySettings saves the settings. The caller validates them.
func (s *Store) SetPassersBySettings(ctx context.Context, cfg passersby.Config) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, passersby.SettingsKey, jsonb(cfg))
	return wrapErr("SetPassersBySettings: upsert platform_settings", err)
}

// passersByStays is every traveller's stays and passes at vendors in
// [from, to): one row per traveller and vendor, with whether they stayed
// visitMin minutes or more.
const passersByStays = `
	WITH stays AS (
		SELECT vendor_id, user_id,
		       bool_or(kind = 'dwell' AND COALESCE((data->>'minutes')::int, 0) >= $3) AS stopped
		FROM engine_events
		WHERE kind IN ('dwell', 'pass') AND vendor_id IS NOT NULL
		  AND created_at >= $1 AND created_at < $2 %s
		GROUP BY vendor_id, user_id
	)`

// PassersByCounts is one vendor's numbers for [from, to): different
// travellers who came near, who stopped in, and the traveller types they
// are in (most people first, at most 5).
func (s *Store) PassersByCounts(ctx context.Context, vendorID string, from, to time.Time, visitMin int) (passersby.Counts, error) {
	all, err := s.passersByCounts(ctx, vendorID, from, to, visitMin, 5)
	if err != nil {
		return passersby.Counts{}, err
	}
	return all[vendorID], nil
}

// PassersByAllVendors is every vendor's numbers for [from, to), each with
// its top traveller type only, for the admin page.
func (s *Store) PassersByAllVendors(ctx context.Context, from, to time.Time, visitMin int) (map[string]passersby.Counts, error) {
	return s.passersByCounts(ctx, "", from, to, visitMin, 1)
}

func (s *Store) passersByCounts(ctx context.Context, vendorID string, from, to time.Time, visitMin, maxTypes int) (map[string]passersby.Counts, error) {
	filter, args := "", []any{from, to, visitMin}
	if vendorID != "" {
		filter, args = "AND vendor_id = $4", append(args, vendorID)
	}
	with := fmt.Sprintf(passersByStays, filter)
	out := map[string]passersby.Counts{}
	rows, err := s.Pool.Query(ctx, with+`
		SELECT vendor_id, count(*), count(*) FILTER (WHERE stopped) FROM stays GROUP BY vendor_id`, args...)
	if err != nil {
		return nil, wrapErr("PassersByCounts: count stays", err)
	}
	for rows.Next() {
		var id string
		var c passersby.Counts
		if err := rows.Scan(&id, &c.PassedBy, &c.StoppedIn); err != nil {
			rows.Close()
			return nil, wrapErr("PassersByCounts: read count", err)
		}
		out[id] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("PassersByCounts: read counts", err)
	}
	if len(out) == 0 {
		return out, nil
	}
	rows, err = s.Pool.Query(ctx, with+`,
		typed AS (
			SELECT s.vendor_id, t.id, t.label, t.top_tags, count(*) AS people,
			       row_number() OVER (PARTITION BY s.vendor_id ORDER BY count(*) DESC, t.id) AS rank
			FROM stays s
			JOIN user_traveller_types ut ON ut.user_id = s.user_id
			JOIN traveller_types t ON t.id = ut.type_id
			GROUP BY s.vendor_id, t.id, t.label, t.top_tags
		)
		SELECT vendor_id, id, label, top_tags, people FROM typed
		WHERE rank <= `+itoa(maxTypes)+` ORDER BY vendor_id, rank`, args...)
	if err != nil {
		return nil, wrapErr("PassersByCounts: count traveller types", err)
	}
	defer rows.Close()
	for rows.Next() {
		var vid string
		var t passersby.TypeCount
		if err := rows.Scan(&vid, &t.ID, &t.Label, &t.TopTags, &t.People); err != nil {
			return nil, wrapErr("PassersByCounts: read traveller type", err)
		}
		c := out[vid]
		c.Types = append(c.Types, t)
		out[vid] = c
	}
	return out, wrapErr("PassersByCounts: read traveller types", rows.Err())
}

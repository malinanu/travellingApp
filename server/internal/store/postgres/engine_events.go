package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/vendormodes"
)

// Core engine event log (migration 196).

// InsertEngineEvents stores userID's events, filling each one's vendor
// from its place and its mode from the vendor mode that was on at the
// event's time. Nothing is stored (and 0 returned) when the user has
// "Usage analytics" off or doesn't exist. Events naming a place that
// doesn't exist are dropped.
func (s *Store) InsertEngineEvents(ctx context.Context, userID string, events []domain.EngineEvent) (int64, error) {
	if userID == "" || len(events) == 0 {
		return 0, nil
	}
	var on, taste bool
	err := s.Pool.QueryRow(ctx, `SELECT usage_analytics, taste_learning FROM users WHERE id = $1`, userID).Scan(&on, &taste)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !on) {
		return 0, nil
	}
	if err != nil {
		return 0, wrapErr("InsertEngineEvents: select from users", err)
	}
	// How long someone stayed at a place, and that they passed one, are
	// kept only with "Learn my taste" on as well (migrations 216, 218).
	if !taste {
		kept := events[:0:0]
		for _, e := range events {
			if e.Kind != domain.EngineDwell && e.Kind != domain.EnginePass {
				kept = append(kept, e)
			}
		}
		if events = kept; len(events) == 0 {
			return 0, nil
		}
	}

	// The vendor behind each place.
	placeVendor := map[string]string{}
	var lookup []string
	for _, e := range events {
		if e.PlaceID != "" && e.VendorID == "" {
			lookup = append(lookup, e.PlaceID)
		}
	}
	if len(lookup) > 0 {
		rows, err := s.Pool.Query(ctx, `SELECT id, COALESCE(vendor_id, '') FROM places WHERE id = ANY($1)`, lookup)
		if err != nil {
			return 0, wrapErr("InsertEngineEvents: select from places", err)
		}
		for rows.Next() {
			var id, vid string
			if err := rows.Scan(&id, &vid); err != nil {
				rows.Close()
				return 0, wrapErr("InsertEngineEvents: read row", err)
			}
			placeVendor[id] = vid
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, wrapErr("InsertEngineEvents: read rows", err)
		}
	}

	vendorOf := func(e domain.EngineEvent) string {
		if e.VendorID != "" {
			return e.VendorID
		}
		return placeVendor[e.PlaceID]
	}
	seen := map[string]bool{}
	var vendorIDs []string
	for _, e := range events {
		if v := vendorOf(e); v != "" && !seen[v] {
			seen[v] = true
			vendorIDs = append(vendorIDs, v)
		}
	}
	modes, err := s.VendorModesFor(ctx, vendorIDs)
	if err != nil {
		return 0, err
	}

	n := len(events)
	kinds, places, vendors, modeIDs, datas := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	percents := make([]*int32, n)
	ats := make([]time.Time, n)
	for i, e := range events {
		kinds[i], places[i], ats[i] = e.Kind, e.PlaceID, e.At
		if ats[i].IsZero() {
			ats[i] = time.Now()
		}
		vendors[i] = vendorOf(e)
		modeIDs[i] = e.ModeID
		if modeIDs[i] == "" && vendors[i] != "" {
			if m, ok := vendormodes.ActiveMode(modes[vendors[i]], ats[i]); ok {
				modeIDs[i] = m.ID
			}
		}
		if e.MatchPercent != nil {
			p := int32(*e.MatchPercent)
			percents[i] = &p
		}
		data := e.Data
		if data == nil {
			data = map[string]any{}
		}
		datas[i] = string(jsonb(data))
	}
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO engine_events (user_id, kind, place_id, vendor_id, mode_id, match_percent, data, created_at)
		SELECT $1, e.kind, e.place_id, v.id, NULLIF(e.mode_id, ''), e.pct, e.data::jsonb, e.at
		FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::int[], $7::text[], $8::timestamptz[])
		     WITH ORDINALITY AS e(kind, place_id, vendor_id, mode_id, pct, data, at, ord)
		LEFT JOIN vendors v ON v.id = NULLIF(e.vendor_id, '')
		WHERE e.place_id = '' OR EXISTS (SELECT 1 FROM places p WHERE p.id = e.place_id)
		ORDER BY e.ord`,
		userID, kinds, places, vendors, modeIDs, percents, datas, ats)
	if err != nil {
		return 0, wrapErr("InsertEngineEvents: insert into engine_events", err)
	}
	return tag.RowsAffected(), nil
}

// GuestVibeStat is the post-visit vibe answers for one vendor mode: how
// many, and their sum (quieter -1, as expected 0, livelier +1).
type GuestVibeStat struct {
	Answers int
	Sum     float64
}

// GuestVibeStats sums up the vibe answers for these vendors, by vendor and
// mode ID. Answers with no mode are under "".
func (s *Store) GuestVibeStats(ctx context.Context, vendorIDs []string) (map[string]map[string]GuestVibeStat, error) {
	out := map[string]map[string]GuestVibeStat{}
	if len(vendorIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT vendor_id, COALESCE(mode_id, ''), count(*)::int,
		       (count(*) FILTER (WHERE vibe_answer = 'livelier') - count(*) FILTER (WHERE vibe_answer = 'quieter'))::float8
		FROM post_visit_feedback
		WHERE vendor_id = ANY($1) AND NOT dismissed AND vibe_answer IS NOT NULL
		GROUP BY vendor_id, COALESCE(mode_id, '')`, vendorIDs)
	if err != nil {
		return nil, wrapErr("GuestVibeStats: select from post_visit_feedback", err)
	}
	defer rows.Close()
	for rows.Next() {
		var vid, mid string
		var st GuestVibeStat
		if err := rows.Scan(&vid, &mid, &st.Answers, &st.Sum); err != nil {
			return nil, wrapErr("GuestVibeStats: read row", err)
		}
		if out[vid] == nil {
			out[vid] = map[string]GuestVibeStat{}
		}
		out[vid][mid] = st
	}
	return out, rows.Err()
}

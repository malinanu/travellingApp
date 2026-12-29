package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Search log and the nightly insight rollups behind the vendor Reports
// page's "What people look for" section (migration 112).

// SearchLogEntry is one search as stored: no user, only the normalised
// text, the region it was made in and the hour.
type SearchLogEntry struct {
	Query    string
	RegionID string
	// PlaceIDs are the search's place results; the category most of the
	// vendor-linked ones share becomes the row's category hint.
	PlaceIDs []string
	At       time.Time
}

// LogSearch stores one search. The time is cut to the hour.
func (s *Store) LogSearch(ctx context.Context, e SearchLogEntry) error {
	if e.PlaceIDs == nil {
		e.PlaceIDs = []string{}
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO search_log (query_norm, region_id, category_hint, hour_bucket)
		SELECT $1, $2,
		       COALESCE((SELECT v.category
		                 FROM places p JOIN vendors v ON v.id = p.vendor_id
		                 WHERE p.id = ANY($3) AND v.category <> ''
		                 GROUP BY v.category
		                 ORDER BY count(*) DESC, v.category
		                 LIMIT 1), ''),
		       date_trunc('hour', $4::timestamptz)`,
		e.Query, e.RegionID, e.PlaceIDs, e.At)
	return wrapErr("LogSearch: insert into search_log", err)
}

// SearchCount is how often one normalised query was searched in a region
// with one category hint.
type SearchCount struct {
	RegionID string
	Category string
	Query    string
	N        int
}

// SearchCountsSince groups the search log since `since`.
func (s *Store) SearchCountsSince(ctx context.Context, since time.Time) ([]SearchCount, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT region_id, category_hint, query_norm, count(*)
		FROM search_log WHERE hour_bucket >= $1
		GROUP BY 1, 2, 3`, since)
	if err != nil {
		return nil, wrapErr("SearchCountsSince: select from search_log", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SearchCount, error) {
		var c SearchCount
		err := r.Scan(&c.RegionID, &c.Category, &c.Query, &c.N)
		return c, wrapErr("SearchCountsSince: read row", err)
	})
}

// PruneSearchLog deletes searches older than `before`.
func (s *Store) PruneSearchLog(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM search_log WHERE hour_bucket < $1`, before)
	return tag.RowsAffected(), wrapErr("PruneSearchLog: delete from search_log", err)
}

// Place event kinds the slot rollup counts.
const (
	SlotKindImpression  = "impression"
	SlotKindProfileView = "profile_view"
	SlotKindDirections  = "directions"
)

// VendorSlotCount is one vendor's events of one kind in one half hour of
// one weekday (Sri Lanka time). HalfHour is 0–47; Weekday 0 is Sunday.
type VendorSlotCount struct {
	VendorID string
	Weekday  int
	HalfHour int
	Kind     string
	N        int
}

// VendorSlotCountsSince groups map appearances, profile views and
// direction taps of approved vendors since `since` by weekday and half
// hour in Sri Lanka. Every time block starts on the hour or half hour, so
// half hours are enough to bucket them exactly.
func (s *Store) VendorSlotCountsSince(ctx context.Context, since time.Time) ([]VendorSlotCount, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT e.vendor_id,
		       extract(dow FROM e.created_at AT TIME ZONE 'Asia/Colombo')::int,
		       (extract(hour FROM e.created_at AT TIME ZONE 'Asia/Colombo')::int * 2
		        + (extract(minute FROM e.created_at AT TIME ZONE 'Asia/Colombo')::int >= 30)::int),
		       e.kind, count(*)
		FROM place_events e JOIN vendors v ON v.id = e.vendor_id
		WHERE e.vendor_id IS NOT NULL AND e.counted AND v.status = 'approved'
		  AND e.kind IN ('impression', 'profile_view', 'directions')
		  AND e.created_at >= $1
		GROUP BY 1, 2, 3, 4`, since)
	if err != nil {
		return nil, wrapErr("VendorSlotCountsSince: select from place_events", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VendorSlotCount, error) {
		var c VendorSlotCount
		err := r.Scan(&c.VendorID, &c.Weekday, &c.HalfHour, &c.Kind, &c.N)
		return c, wrapErr("VendorSlotCountsSince: read row", err)
	})
}

// InsightTerm is one row of insight_search_terms.
type InsightTerm struct {
	RegionID string `json:"-"`
	Category string `json:"-"`
	Term     string `json:"term"`
	Searches int    `json:"searches"`
	Rank     int    `json:"-"`
}

// Insight slot scopes.
const (
	InsightScopeVendor  = "vendor"
	InsightScopeArea    = "area"
	InsightScopeCountry = "country"
)

// Insight slot dimensions.
const (
	InsightDimBlock = "block"
	InsightDimDow   = "dow"
)

// InsightSlot is one row of insight_slot_rollup.
type InsightSlot struct {
	Scope        string
	ScopeID      string
	Category     string
	Dim          string
	Bucket       string
	Impressions  int
	ProfileViews int
	Directions   int
	Businesses   int
}

// ReplaceInsightRollups swaps both rollup tables for the new rows in one
// transaction, so the vendor page never sees half a rebuild.
func (s *Store) ReplaceInsightRollups(ctx context.Context, terms []InsightTerm, slots []InsightSlot, computedAt time.Time) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("ReplaceInsightRollups: begin transaction", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, `DELETE FROM insight_search_terms`); err != nil {
		return wrapErr("ReplaceInsightRollups: delete from insight_search_terms", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM insight_slot_rollup`); err != nil {
		return wrapErr("ReplaceInsightRollups: delete from insight_slot_rollup", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"insight_search_terms"},
		[]string{"region_id", "category", "term", "searches", "rank", "computed_at"},
		pgx.CopyFromSlice(len(terms), func(i int) ([]any, error) {
			t := terms[i]
			return []any{t.RegionID, t.Category, t.Term, t.Searches, t.Rank, computedAt}, nil
		})); err != nil {
		return wrapErr("ReplaceInsightRollups: copy rows", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"insight_slot_rollup"},
		[]string{"scope", "scope_id", "category", "dim", "bucket", "impressions", "profile_views", "directions", "businesses", "computed_at"},
		pgx.CopyFromSlice(len(slots), func(i int) ([]any, error) {
			r := slots[i]
			return []any{r.Scope, r.ScopeID, r.Category, r.Dim, r.Bucket, r.Impressions, r.ProfileViews, r.Directions, r.Businesses, computedAt}, nil
		})); err != nil {
		return wrapErr("ReplaceInsightRollups: copy rows", err)
	}
	return wrapErr("ReplaceInsightRollups: commit", tx.Commit(ctx))
}

// InsightTerms returns the stored top searches for a region and category,
// most searched first.
func (s *Store) InsightTerms(ctx context.Context, regionID, category string) ([]InsightTerm, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT region_id, category, term, searches, rank FROM insight_search_terms
		WHERE region_id = $1 AND category = $2 ORDER BY rank`, regionID, category)
	if err != nil {
		return nil, wrapErr("InsightTerms: select from insight_search_terms", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (InsightTerm, error) {
		var t InsightTerm
		err := r.Scan(&t.RegionID, &t.Category, &t.Term, &t.Searches, &t.Rank)
		return t, wrapErr("InsightTerms: read row", err)
	})
}

// InsightSlots returns the stored slot rows of one scope, and when they
// were computed (zero when there are none).
func (s *Store) InsightSlots(ctx context.Context, scope, scopeID, category string) ([]InsightSlot, time.Time, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT scope, scope_id, category, dim, bucket, impressions, profile_views, directions, businesses, computed_at
		FROM insight_slot_rollup WHERE scope = $1 AND scope_id = $2 AND category = $3`, scope, scopeID, category)
	if err != nil {
		return nil, time.Time{}, wrapErr("InsightSlots: select from insight_slot_rollup", err)
	}
	defer rows.Close()
	var out []InsightSlot
	var at time.Time
	for rows.Next() {
		var r InsightSlot
		if err := rows.Scan(&r.Scope, &r.ScopeID, &r.Category, &r.Dim, &r.Bucket,
			&r.Impressions, &r.ProfileViews, &r.Directions, &r.Businesses, &at); err != nil {
			return nil, time.Time{}, wrapErr("InsightSlots: read row", err)
		}
		out = append(out, r)
	}
	return out, at, rows.Err()
}

package postgres

// Data retention (BG13): batched deletes of rows past their keep period,
// daily rollups written just before raw rows go, a record of each pass,
// and the database side of the storage orphan report. The policies and
// their keep periods live in internal/http/data_retention.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// retentionSelect picks up to $2 rows of one table that are past cutoff
// $1, by ctid. Each is deleted in batches so a backlog never holds a long
// lock or a huge transaction. Only names in this map can be pruned.
var retentionSelect = map[string]string{
	// Sessions that ended (expired or signed out) before cutoff. A stolen
	// old refresh token for one of them simply stops being recognised.
	"user_sessions": `SELECT ctid FROM user_sessions
		WHERE expires_at < $1 OR revoked_at < $1 LIMIT $2`,
	"password_reset_tokens": `SELECT ctid FROM password_reset_tokens
		WHERE expires_at < $1 OR used_at < $1 LIMIT $2`,
	"email_verification_tokens": `SELECT ctid FROM email_verification_tokens
		WHERE expires_at < $1 LIMIT $2`,
	"phone_verifications": `SELECT ctid FROM phone_verifications
		WHERE expires_at < $1 LIMIT $2`,
	// Reads already ignore expired cache rows; these are dead weight.
	"weather_cache": `SELECT ctid FROM weather_cache
		WHERE expires_at < $1 LIMIT $2`,
	"place_details_cache": `SELECT ctid FROM place_details_cache
		WHERE expires_at < $1 LIMIT $2`,
	// A dropped lookup is resolved again (one geocode) the next time.
	"geo_place_queries": `SELECT ctid FROM geo_place_queries
		WHERE created_at < $1 LIMIT $2`,
	// Finished extractions nobody has saved any more. Saved ones stay
	// (inspiration_links points at them), and so does anything queued.
	"link_extractions": `SELECT ctid FROM link_extractions e
		WHERE e.status IN ('done', 'partial', 'failed') AND e.updated_at < $1
		  AND NOT EXISTS (SELECT 1 FROM inspiration_links l WHERE l.canonical_url = e.canonical_url)
		LIMIT $2`,
	// Rows from before created_at existed (082) have no date and stay.
	"vendor_notifications": `SELECT ctid FROM vendor_notifications
		WHERE created_at < $1 LIMIT $2`,
	"r2_orphan_reports": `SELECT ctid FROM r2_orphan_reports
		WHERE started_at < $1 LIMIT $2`,
	"engine_events": `SELECT ctid FROM engine_events
		WHERE created_at < $1 LIMIT $2`,
	// How long travellers stayed at, or that they passed, places
	// (migrations 216, 218): kept for less time than the rest of the
	// engine log. "table:rule" names a second rule on the same table.
	"engine_events:dwell": `SELECT ctid FROM engine_events
		WHERE kind IN ('dwell', 'pass') AND created_at < $1 LIMIT $2`,
}

// RetentionPrunable reports whether table has a prune rule.
func RetentionPrunable(table string) bool {
	_, ok := retentionSelect[table]
	return ok
}

// PruneBefore deletes table's rows that are past cutoff (see
// retentionSelect for what that means per table), batch rows at a time,
// until none are left or ctx ends. It returns how many it deleted.
func (s *Store) PruneBefore(ctx context.Context, table string, cutoff time.Time, batch int) (int64, error) {
	sel, ok := retentionSelect[table]
	if !ok {
		return 0, fmt.Errorf("no retention rule for %q", table)
	}
	if batch < 1 {
		batch = 1
	}
	name, _, _ := strings.Cut(table, ":")
	q := `DELETE FROM ` + name + ` WHERE ctid = ANY(ARRAY(` + sel + `))`
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		tag, err := s.Pool.Exec(ctx, q, cutoff, batch)
		if err != nil {
			return total, wrapErr("PruneBefore: exec", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(batch) {
			return total, nil
		}
	}
}

// RollupResult is what one rollup-and-prune pass did.
type RollupResult struct {
	Days    int   // whole days rolled up and deleted
	Deleted int64 // raw rows deleted
	More    bool  // older days are still left (the pass hit maxDays)
}

// RollupPlaceEvents moves every Sri Lanka day of place_events before
// cutoffDay into place_event_daily and deletes those raw rows, oldest day
// first and one day per transaction, at most maxDays days per call.
func (s *Store) RollupPlaceEvents(ctx context.Context, cutoffDay time.Time, maxDays int) (RollupResult, error) {
	return s.rollupDays(ctx, cutoffDay, maxDays, rollupSpec{
		table: "place_events", zone: "Asia/Colombo",
		rollup: `
			INSERT INTO place_event_daily (day, place_id, vendor_id, kind, source, events, counted, unique_actors)
			SELECT $1::date, place_id, COALESCE(vendor_id, ''), kind, source,
			       count(*), count(*) FILTER (WHERE counted),
			       count(DISTINCT actor_key) FILTER (WHERE counted)
			FROM place_events
			WHERE created_at >= $2 AND created_at < $3
			GROUP BY place_id, COALESCE(vendor_id, ''), kind, source
			ON CONFLICT (day, place_id, vendor_id, kind, source) DO UPDATE SET
			    events = place_event_daily.events + EXCLUDED.events,
			    counted = place_event_daily.counted + EXCLUDED.counted,
			    unique_actors = place_event_daily.unique_actors + EXCLUDED.unique_actors`,
	})
}

// RollupAIUsage moves every Pacific day of ai_usage_events before
// cutoffDay into ai_usage_daily and deletes those raw rows, like
// RollupPlaceEvents.
func (s *Store) RollupAIUsage(ctx context.Context, cutoffDay time.Time, maxDays int) (RollupResult, error) {
	return s.rollupDays(ctx, cutoffDay, maxDays, rollupSpec{
		table: "ai_usage_events", zone: "America/Los_Angeles",
		rollup: `
			INSERT INTO ai_usage_daily (day, feature, kind, model, status, requests, items, input_tokens, output_tokens)
			SELECT $1::date, feature, kind, model, status,
			       count(*), COALESCE(sum(items), 0), COALESCE(sum(input_tokens), 0), COALESCE(sum(output_tokens), 0)
			FROM ai_usage_events
			WHERE created_at >= $2 AND created_at < $3
			GROUP BY feature, kind, model, status
			ON CONFLICT (day, feature, kind, model, status) DO UPDATE SET
			    requests = ai_usage_daily.requests + EXCLUDED.requests,
			    items = ai_usage_daily.items + EXCLUDED.items,
			    input_tokens = ai_usage_daily.input_tokens + EXCLUDED.input_tokens,
			    output_tokens = ai_usage_daily.output_tokens + EXCLUDED.output_tokens`,
	})
}

type rollupSpec struct {
	table  string // raw table with a created_at column
	zone   string // time zone a day is counted in
	rollup string // $1 day, $2 day start, $3 day end
}

// rollupDays rolls up and deletes whole days (in spec.zone) older than
// cutoffDay, a calendar date (only its year, month and day are used).
func (s *Store) rollupDays(ctx context.Context, cutoffDay time.Time, maxDays int, spec rollupSpec) (RollupResult, error) {
	var res RollupResult
	cutoff := cutoffDay.Format("2006-01-02")
	for res.Days < maxDays {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		// The oldest day still in the raw table, if it's before cutoff.
		var day *time.Time
		err := s.Pool.QueryRow(ctx, `
			SELECT (min(created_at) AT TIME ZONE '`+spec.zone+`')::date
			FROM `+spec.table+`
			WHERE created_at < ($1::date)::timestamp AT TIME ZONE '`+spec.zone+`'`, cutoff).Scan(&day)
		if err != nil {
			return res, wrapErr("rollupDays: query row", err)
		}
		if day == nil {
			return res, nil
		}
		n, err := s.rollupOneDay(ctx, spec, *day)
		if err != nil {
			return res, fmt.Errorf("%s %s: %w", spec.table, day.Format("2006-01-02"), err)
		}
		res.Days++
		res.Deleted += n
	}
	// Stopped at maxDays: say whether anything older is still there.
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM `+spec.table+`
		WHERE created_at < ($1::date)::timestamp AT TIME ZONE '`+spec.zone+`')`, cutoff).Scan(&res.More)
	return res, wrapErr("rollupDays: query row", err)
}

func (s *Store) rollupOneDay(ctx context.Context, spec rollupSpec, day time.Time) (int64, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("rollupOneDay: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var start, end time.Time
	d := day.Format("2006-01-02")
	if err := tx.QueryRow(ctx, `
		SELECT ($1::date)::timestamp AT TIME ZONE '`+spec.zone+`',
		       ($1::date + 1)::timestamp AT TIME ZONE '`+spec.zone+`'`, d).Scan(&start, &end); err != nil {
		return 0, wrapErr("rollupOneDay: query row", err)
	}
	if _, err := tx.Exec(ctx, spec.rollup, d, start, end); err != nil {
		return 0, wrapErr("rollupOneDay: exec", err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM `+spec.table+` WHERE created_at >= $1 AND created_at < $2`, start, end)
	if err != nil {
		return 0, wrapErr("rollupOneDay: exec", err)
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

// RetentionRun is what the last pass of one policy did.
type RetentionRun struct {
	Policy       string
	LastRunAt    time.Time
	LastDeleted  int64
	TotalDeleted int64
	LastError    string
}

// RecordRetentionRun stores how one policy's pass went.
func (s *Store) RecordRetentionRun(ctx context.Context, policy string, at time.Time, deleted int64, runErr error) error {
	msg := ""
	if runErr != nil {
		msg = runErr.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO data_retention_runs (policy, last_run_at, last_deleted, total_deleted, last_error)
		VALUES ($1, $2, $3, $3, $4)
		ON CONFLICT (policy) DO UPDATE SET last_run_at = EXCLUDED.last_run_at,
		    last_deleted = EXCLUDED.last_deleted,
		    total_deleted = data_retention_runs.total_deleted + EXCLUDED.last_deleted,
		    last_error = EXCLUDED.last_error`, policy, at, deleted, msg)
	return wrapErr("RecordRetentionRun: insert into data_retention_runs", err)
}

// RetentionRuns returns the last pass of every policy, by policy.
func (s *Store) RetentionRuns(ctx context.Context) (map[string]RetentionRun, error) {
	rows, err := s.Pool.Query(ctx, `SELECT policy, last_run_at, last_deleted, total_deleted, last_error FROM data_retention_runs`)
	if err != nil {
		return nil, wrapErr("RetentionRuns: select from data_retention_runs", err)
	}
	defer rows.Close()
	out := map[string]RetentionRun{}
	for rows.Next() {
		var r RetentionRun
		if err := rows.Scan(&r.Policy, &r.LastRunAt, &r.LastDeleted, &r.TotalDeleted, &r.LastError); err != nil {
			return nil, wrapErr("RetentionRuns: read row", err)
		}
		out[r.Policy] = r
	}
	return out, rows.Err()
}

// TableRowEstimates returns Postgres's own row estimate per table (from
// the last ANALYZE or VACUUM), which costs nothing to read. A table not
// analysed yet is left out.
func (s *Store) TableRowEstimates(ctx context.Context, tables []string) (map[string]int64, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT c.relname, c.reltuples::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r' AND c.relname = ANY($1) AND c.reltuples >= 0`, tables)
	if err != nil {
		return nil, wrapErr("TableRowEstimates: select from pg_class", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			return nil, wrapErr("TableRowEstimates: read row", err)
		}
		out[name] = n
	}
	return out, rows.Err()
}

// ---- storage orphan report ----

// mediaRefPattern finds a storage key inside stored text: the app's own
// "/media/raw/<key>" path, or the old public bucket URL some early rows
// still hold. The key runs to the first character that can't be in one of
// our keys (quotes, whitespace, a query string, Markdown brackets).
const mediaRefPattern = `(?:/media/raw/|spotto-images\.threelogiq\.com/)([^"'\s?#()<>\[\]\\,|]+)`

var mediaRefRe = regexp.MustCompile(mediaRefPattern)

// MediaRefsIn returns every storage key mediaRefPattern finds in text.
func MediaRefsIn(text string) []string {
	var out []string
	for _, m := range mediaRefRe.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// mediaScanSkip are tables that hold no media paths, only high-volume
// logs, queues and caches; leaving them out keeps the weekly scan cheap.
// A table missing here is scanned, which can only make an object look
// referenced, never orphaned.
var mediaScanSkip = map[string]bool{
	"place_events": true, "place_event_daily": true, "ai_usage_events": true, "ai_usage_daily": true,
	"outbox_events": true, "auth_attempts": true, "auth_exchange_codes": true, "user_sessions": true,
	"search_log": true, "traveller_presence": true, "phone_code_sends": true, "message_sends": true,
	"ad_serves": true, "ad_daily": true, "override_events": true, "scheduled_task_runs": true,
	"weather_cache": true, "geo_place_queries": true, "password_reset_tokens": true,
	"email_verification_tokens": true, "phone_verifications": true, "user_push_tokens": true,
	"data_retention_runs": true, "r2_orphan_reports": true, "schema_migrations": true,
	"insight_search_terms": true, "insight_slot_rollup": true, "payment_webhook_rejections": true,
}

// isRawKeyColumn reports whether a column holds a bare storage key (no
// path prefix), like media.object_key or media.thumb_key.
func isRawKeyColumn(name string) bool {
	return name == "object_key" || strings.HasSuffix(name, "_object_key") || name == "thumb_key" || strings.HasSuffix(name, "_thumb_key")
}

// ReferencedMediaKeys returns every storage key the database points at:
// bare keys in key columns, plus every "/media/raw/<key>" (or old bucket
// URL) found in any text, JSON or text-array column of the other tables.
// It reads whole tables, so it belongs in a weekly job, not a request.
func (s *Store) ReferencedMediaKeys(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT c.table_name, c.column_name
		FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE'
		  AND c.table_name NOT LIKE 'river\_%'
		  AND (c.data_type IN ('text', 'character varying', 'json', 'jsonb')
		       OR (c.data_type = 'ARRAY' AND c.udt_name IN ('_text', '_varchar')))
		ORDER BY 1, 2`)
	if err != nil {
		return nil, wrapErr("ReferencedMediaKeys: select from information_schema.columns", err)
	}
	type col struct{ table, column string }
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.table, &c.column); err != nil {
			rows.Close()
			return nil, wrapErr("ReferencedMediaKeys: read row", err)
		}
		cols = append(cols, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("ReferencedMediaKeys: read rows", err)
	}

	keys := map[string]struct{}{}
	for _, c := range cols {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ident := pgx.Identifier{c.table}.Sanitize() + "." + pgx.Identifier{c.column}.Sanitize()
		var q string
		var args []any
		switch {
		case isRawKeyColumn(c.column):
			q = `SELECT DISTINCT ` + ident + `::text FROM ` + pgx.Identifier{c.table}.Sanitize() +
				` WHERE ` + ident + ` IS NOT NULL AND ` + ident + `::text <> ''`
		case mediaScanSkip[c.table]:
			continue
		default:
			q = `SELECT DISTINCT m[1] FROM ` + pgx.Identifier{c.table}.Sanitize() +
				`, LATERAL regexp_matches(` + ident + `::text, $1, 'g') AS m
				WHERE strpos(` + ident + `::text, '/media/raw/') > 0 OR strpos(` + ident + `::text, 'spotto-images.threelogiq.com/') > 0`
			args = []any{mediaRefPattern}
		}
		if err := s.collectKeys(ctx, q, args, keys); err != nil {
			return nil, fmt.Errorf("scan %s.%s: %w", c.table, c.column, err)
		}
	}
	return keys, nil
}

func (s *Store) collectKeys(ctx context.Context, q string, args []any, into map[string]struct{}) error {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return wrapErr("collectKeys: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return wrapErr("collectKeys: read row", err)
		}
		into[strings.TrimPrefix(k, "/")] = struct{}{}
	}
	return wrapErr("collectKeys: read rows", rows.Err())
}

// R2PrefixCount is one top-level folder's share of a report.
type R2PrefixCount struct {
	Prefix string `json:"prefix"`
	Count  int64  `json:"count"`
	Bytes  int64  `json:"bytes"`
}

// R2OrphanObject is one unreferenced object in a report's sample.
type R2OrphanObject struct {
	Key      string    `json:"key"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
}

// R2OrphanReport is one weekly storage orphan report.
type R2OrphanReport struct {
	ID          int64            `json:"id"`
	StartedAt   time.Time        `json:"startedAt"`
	FinishedAt  time.Time        `json:"finishedAt"`
	Status      string           `json:"status"` // ok | error | skipped
	Error       string           `json:"error,omitempty"`
	Objects     int64            `json:"objects"`
	Bytes       int64            `json:"bytes"`
	Referenced  int64            `json:"referenced"`
	TooNew      int64            `json:"tooNew"`
	Orphans     int64            `json:"orphans"`
	OrphanBytes int64            `json:"orphanBytes"`
	ByPrefix    []R2PrefixCount  `json:"byPrefix"`
	Sample      []R2OrphanObject `json:"sample"`
}

// SaveR2OrphanReport stores a finished report and returns its id.
func (s *Store) SaveR2OrphanReport(ctx context.Context, r R2OrphanReport) (int64, error) {
	if r.ByPrefix == nil {
		r.ByPrefix = []R2PrefixCount{}
	}
	if r.Sample == nil {
		r.Sample = []R2OrphanObject{}
	}
	byPrefix, err := json.Marshal(r.ByPrefix)
	if err != nil {
		return 0, wrapErr("SaveR2OrphanReport: encode json", err)
	}
	sample, err := json.Marshal(r.Sample)
	if err != nil {
		return 0, wrapErr("SaveR2OrphanReport: encode json", err)
	}
	var id int64
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO r2_orphan_reports (started_at, status, error, objects, bytes, referenced, too_new,
		                               orphans, orphan_bytes, by_prefix, sample)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		r.StartedAt, r.Status, r.Error, r.Objects, r.Bytes, r.Referenced, r.TooNew,
		r.Orphans, r.OrphanBytes, byPrefix, sample).Scan(&id)
	return id, wrapErr("SaveR2OrphanReport: insert into r2_orphan_reports", err)
}

// LatestR2OrphanReport returns the newest report, or nil when there's none.
func (s *Store) LatestR2OrphanReport(ctx context.Context) (*R2OrphanReport, error) {
	var r R2OrphanReport
	var byPrefix, sample []byte
	err := s.Pool.QueryRow(ctx, `
		SELECT id, started_at, finished_at, status, error, objects, bytes, referenced, too_new,
		       orphans, orphan_bytes, by_prefix, sample
		FROM r2_orphan_reports ORDER BY started_at DESC, id DESC LIMIT 1`).
		Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Error, &r.Objects, &r.Bytes, &r.Referenced,
			&r.TooNew, &r.Orphans, &r.OrphanBytes, &byPrefix, &sample)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapErr("LatestR2OrphanReport: select from r2_orphan_reports", err)
	}
	if err := json.Unmarshal(byPrefix, &r.ByPrefix); err != nil {
		return nil, wrapErr("LatestR2OrphanReport: decode json", err)
	}
	if err := json.Unmarshal(sample, &r.Sample); err != nil {
		return nil, wrapErr("LatestR2OrphanReport: decode json", err)
	}
	return &r, nil
}

package postgres

// Admin view of the reel extraction queue (link_extractions), the Instagram
// cookie check's last result and the daily link limit override. See
// internal/http/reel_queue.go and migrations/171_reel_queue_admin.sql.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spotto/server/internal/domain"
)

// maxErrorDetail caps the stored technical reason; yt-dlp's last line is
// short, but a Gemini error can carry a whole response.
const maxErrorDetail = 1000

func clipDetail(s string) string { return clipErr(s, maxErrorDetail) }

// ReelQueueItem is one saved link's extraction, as the admin queue shows it.
type ReelQueueItem struct {
	URL           string    `json:"url"`
	Platform      string    `json:"platform"`
	Status        string    `json:"status"`
	Attempts      int       `json:"attempts"`
	Error         string    `json:"error"`
	ErrorDetail   string    `json:"errorDetail"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	NextAttemptAt time.Time `json:"nextAttemptAt"`
	VideoBytes    int64     `json:"videoBytes"`
	VideoSecs     float64   `json:"videoSecs"`
	ProcessingMs  int       `json:"processingMs"`
	Places        int       `json:"places"`
	Savers        int64     `json:"savers"`
}

// ReelQueueStatusCount is how many links are in one status (whole table).
type ReelQueueStatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

// ReelQueueCounts counts links per status.
func (s *Store) ReelQueueCounts(ctx context.Context) ([]ReelQueueStatusCount, error) {
	rows, err := s.Pool.Query(ctx, `SELECT status, count(*) FROM link_extractions GROUP BY status ORDER BY status`)
	if err != nil {
		return nil, wrapErr("ReelQueueCounts: select from link_extractions", err)
	}
	defer rows.Close()
	out := []ReelQueueStatusCount{}
	for rows.Next() {
		var c ReelQueueStatusCount
		if err := rows.Scan(&c.Status, &c.Count); err != nil {
			return nil, wrapErr("ReelQueueCounts: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReelQueue lists links in one status: pending oldest due first (the order
// the worker takes them), the rest newest first.
func (s *Store) ReelQueue(ctx context.Context, status string, limit int) ([]ReelQueueItem, error) {
	order := "e.updated_at DESC"
	if status == domain.ExtractionPending {
		order = "e.next_attempt_at ASC"
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT e.canonical_url, e.platform, e.status, e.attempts, e.error, e.error_detail,
		       e.created_at, e.updated_at, e.next_attempt_at, e.video_bytes, e.video_secs, e.processing_ms,
		       COALESCE(jsonb_array_length(e.results), 0),
		       (SELECT count(*) FROM inspiration_links l WHERE l.canonical_url = e.canonical_url)
		FROM link_extractions e
		WHERE e.status = $1
		ORDER BY `+order+`
		LIMIT $2`, status, limit)
	if err != nil {
		return nil, wrapErr("ReelQueue: query", err)
	}
	defer rows.Close()
	out := []ReelQueueItem{}
	for rows.Next() {
		var it ReelQueueItem
		if err := rows.Scan(&it.URL, &it.Platform, &it.Status, &it.Attempts, &it.Error, &it.ErrorDetail,
			&it.CreatedAt, &it.UpdatedAt, &it.NextAttemptAt, &it.VideoBytes, &it.VideoSecs, &it.ProcessingMs,
			&it.Places, &it.Savers); err != nil {
			return nil, wrapErr("ReelQueue: read row", err)
		}
		it.Error = clipErr(it.Error, 500)
		out = append(out, it)
	}
	return out, rows.Err()
}

// ErrWrongState means the link exists but isn't in a status the change
// applies to.
var ErrWrongState = errors.New("link is in another status")

// AdminRetryExtraction starts a link over now: a failed or caption-only
// link, or a pending one waiting out its backoff. A link being worked on is
// left alone (ErrWrongState).
func (s *Store) AdminRetryExtraction(ctx context.Context, canonicalURL string) (from string, err error) {
	err = s.Pool.QueryRow(ctx, `
		WITH prev AS (SELECT status FROM link_extractions WHERE canonical_url = $1 FOR UPDATE)
		UPDATE link_extractions e SET status='pending', error='', error_detail='', attempts=0,
			next_attempt_at=now(), updated_at=now()
		FROM prev
		WHERE e.canonical_url = $1 AND prev.status IN ('failed','partial','pending')
		RETURNING prev.status`, canonicalURL).Scan(&from)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", s.extractionStateErr(ctx, canonicalURL)
	}
	return from, wrapErr("AdminRetryExtraction: update link_extractions", err)
}

// AdminFailExtraction gives up on a queued or running link: it is marked
// failed with msg (what travellers see) and detail (admin only). A worker
// still running it records its real outcome when it finishes.
func (s *Store) AdminFailExtraction(ctx context.Context, canonicalURL, msg, detail string) (domain.LinkExtraction, error) {
	e, err := scanLinkExtraction(s.Pool.QueryRow(ctx, `
		UPDATE link_extractions SET status='failed', error=$2, error_detail=$3, updated_at=now()
		WHERE canonical_url=$1 AND status IN ('pending','processing')
		RETURNING `+linkExtractionCols, canonicalURL, msg, clipDetail(detail)))
	if errors.Is(err, ErrNotFound) {
		return e, s.extractionStateErr(ctx, canonicalURL)
	}
	return e, err
}

// extractionStateErr tells "no such link" (ErrNotFound) from "wrong status".
func (s *Store) extractionStateErr(ctx context.Context, canonicalURL string) error {
	var one int
	err := s.Pool.QueryRow(ctx, `SELECT 1 FROM link_extractions WHERE canonical_url=$1`, canonicalURL).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return wrapErr("extractionStateErr: select from link_extractions", err)
	}
	return ErrWrongState
}

// ExtractionOutcome is one recent extraction attempt's result, for the
// cookie check to look for login refusals.
type ExtractionOutcome struct {
	Status      string
	ErrorDetail string
	UpdatedAt   time.Time
}

// RecentExtractionOutcomes lists a platform's links that changed since t,
// newest first (at most 500).
func (s *Store) RecentExtractionOutcomes(ctx context.Context, platform string, since time.Time) ([]ExtractionOutcome, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT status, error_detail, updated_at FROM link_extractions
		WHERE platform = $1 AND updated_at >= $2 AND status <> 'processing'
		ORDER BY updated_at DESC LIMIT 500`, platform, since)
	if err != nil {
		return nil, wrapErr("RecentExtractionOutcomes: select from link_extractions", err)
	}
	defer rows.Close()
	var out []ExtractionOutcome
	for rows.Next() {
		var o ExtractionOutcome
		if err := rows.Scan(&o.Status, &o.ErrorDetail, &o.UpdatedAt); err != nil {
			return nil, wrapErr("RecentExtractionOutcomes: read row", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ReelCookieHealth is the cookie check's last result for one platform.
type ReelCookieHealth struct {
	Platform         string     `json:"platform"`
	State            string     `json:"state"`
	Detail           string     `json:"detail"`
	SessionExpiresAt *time.Time `json:"sessionExpiresAt,omitempty"`
	FileModifiedAt   *time.Time `json:"fileModifiedAt,omitempty"`
	CheckedAt        time.Time  `json:"checkedAt"`
	StateSince       time.Time  `json:"stateSince"`
}

// SaveReelCookieHealth stores a check's result; StateSince moves only when
// the state changes.
func (s *Store) SaveReelCookieHealth(ctx context.Context, h ReelCookieHealth) (ReelCookieHealth, error) {
	var out ReelCookieHealth
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO reel_cookie_health (platform, state, detail, session_expires_at, file_modified_at, checked_at, state_since)
		VALUES ($1,$2,$3,$4,$5,now(),now())
		ON CONFLICT (platform) DO UPDATE SET
			state=EXCLUDED.state, detail=EXCLUDED.detail, session_expires_at=EXCLUDED.session_expires_at,
			file_modified_at=EXCLUDED.file_modified_at, checked_at=now(),
			state_since=CASE WHEN reel_cookie_health.state = EXCLUDED.state THEN reel_cookie_health.state_since ELSE now() END
		RETURNING platform, state, detail, session_expires_at, file_modified_at, checked_at, state_since`,
		h.Platform, h.State, clipErr(h.Detail, 500), h.SessionExpiresAt, h.FileModifiedAt).Scan(
		&out.Platform, &out.State, &out.Detail, &out.SessionExpiresAt, &out.FileModifiedAt, &out.CheckedAt, &out.StateSince)
	return out, wrapErr("SaveReelCookieHealth: insert into reel_cookie_health", err)
}

// ReelCookieHealth returns the last check's result; ErrNotFound before the
// first check.
func (s *Store) ReelCookieHealth(ctx context.Context, platform string) (ReelCookieHealth, error) {
	var h ReelCookieHealth
	err := s.Pool.QueryRow(ctx, `
		SELECT platform, state, detail, session_expires_at, file_modified_at, checked_at, state_since
		FROM reel_cookie_health WHERE platform = $1`, platform).Scan(
		&h.Platform, &h.State, &h.Detail, &h.SessionExpiresAt, &h.FileModifiedAt, &h.CheckedAt, &h.StateSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, wrapErr("ReelCookieHealth: select from reel_cookie_health", err)
}

// inspirationDailyLimitKey is the platform_settings key of the admin's
// override of INSPIRATION_DAILY_LIMIT.
const inspirationDailyLimitKey = "inspiration_daily_limit"

// InspirationDailyLimitOverride returns the admin's daily link limit; ok is
// false when none is set.
func (s *Store) InspirationDailyLimitOverride(ctx context.Context) (n int, ok bool, err error) {
	var raw []byte
	err = s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, inspirationDailyLimitKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, wrapErr("InspirationDailyLimitOverride: select from platform_settings", err)
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false, nil // unreadable: behave as unset
	}
	return n, true, nil
}

// SetInspirationDailyLimitOverride stores the admin's daily link limit;
// n <= 0 clears it (back to INSPIRATION_DAILY_LIMIT).
func (s *Store) SetInspirationDailyLimitOverride(ctx context.Context, n int) error {
	if n <= 0 {
		_, err := s.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = $1`, inspirationDailyLimitKey)
		return wrapErr("SetInspirationDailyLimitOverride: delete from platform_settings", err)
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, inspirationDailyLimitKey, strconv.Itoa(n))
	return wrapErr("SetInspirationDailyLimitOverride: insert into platform_settings", err)
}

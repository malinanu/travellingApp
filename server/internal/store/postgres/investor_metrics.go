package postgres

// Investor metrics: active users, retention cohorts, the activation funnel
// and marketplace totals for the admin Metrics page. The worker's
// investor_metrics task writes the rollups (RebuildInvestorMetrics); the
// API only reads them, except the marketplace totals, which are counted
// live from bookings, claims and refunds.
//
// Only real travellers count: role traveller, no demo privilege, and an
// e-mail / id not on the exclusion lists (MetricsConfig). Days are Sri
// Lanka days, weeks start on Monday.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// MetricsConfig says who is left out of the metrics and how much history
// the rollups keep.
type MetricsConfig struct {
	// ExcludeEmailLike are lower-case SQL LIKE patterns; a traveller whose
	// e-mail matches any of them is a test account.
	ExcludeEmailLike []string
	// ExcludeUserIDs are accounts to leave out by id.
	ExcludeUserIDs []string
	// HistoryDays is how far back a full rebuild goes.
	HistoryDays int
	// RecomputeDays is how many recent days an ordinary run rewrites.
	RecomputeDays int
	// CohortWeeks is the last week offset shown (week 0..CohortWeeks).
	CohortWeeks int
	// CohortHistoryWeeks is how many signup weeks the cohort table keeps.
	CohortHistoryWeeks int
}

// Hash identifies the exclusion lists; a change means every rollup row
// was counted with the old lists and has to be rebuilt.
func (c MetricsConfig) Hash() string {
	emails := append([]string(nil), c.ExcludeEmailLike...)
	ids := append([]string(nil), c.ExcludeUserIDs...)
	sort.Strings(emails)
	sort.Strings(ids)
	sum := sha256.Sum256([]byte("v1|" + strings.Join(emails, ",") + "|" + strings.Join(ids, ",")))
	return hex.EncodeToString(sum[:8])
}

// emailPatterns never returns nil: LIKE ANY over an empty array is false,
// which is what "no patterns" should mean, but pgx needs a typed value.
func (c MetricsConfig) emailPatterns() []string {
	if c.ExcludeEmailLike == nil {
		return []string{}
	}
	return c.ExcludeEmailLike
}

func (c MetricsConfig) userIDs() []string {
	if c.ExcludeUserIDs == nil {
		return []string{}
	}
	return c.ExcludeUserIDs
}

// metricsEligibleUser is the WHERE clause for a counted traveller, for a
// users row aliased u; $1 = e-mail patterns, $2 = excluded ids.
const metricsEligibleUser = `u.role = 'traveller' AND NOT COALESCE(u.demo_privilege, false)
	AND NOT (lower(u.email) LIKE ANY($1::text[])) AND NOT (u.id = ANY($2::text[]))`

// RecordUserActivity notes that a user used the app on day (a Sri Lanka
// date). The first platform recorded for the day stays.
func (s *Store) RecordUserActivity(ctx context.Context, userID string, day time.Time, platform string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO user_activity_days (user_id, day, platform) VALUES ($1, $2::date, $3)
		ON CONFLICT (user_id, day) DO UPDATE SET platform = EXCLUDED.platform
		WHERE user_activity_days.platform = 'unknown' AND EXCLUDED.platform <> 'unknown'`,
		userID, day.Format("2006-01-02"), platform)
	return wrapErr("RecordUserActivity: insert into user_activity_days", err)
}

// MetricsRollupRun reports what one RebuildInvestorMetrics did.
type MetricsRollupRun struct {
	Full     bool      `json:"full"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Users    int       `json:"users"`
	Duration string    `json:"duration"`
}

// MetricsRollupState is when the rollups were last written.
type MetricsRollupState struct {
	Ready       bool       `json:"ready"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	HistoryFrom *time.Time `json:"historyFrom,omitempty"`
	ConfigHash  string     `json:"-"`
}

// InvestorMetricsState reads the rollup bookkeeping row.
func (s *Store) InvestorMetricsState(ctx context.Context) (MetricsRollupState, error) {
	var st MetricsRollupState
	var updated, from time.Time
	err := s.Pool.QueryRow(ctx, `SELECT config_hash, history_from, updated_at FROM metrics_rollup_state WHERE id = 1`).
		Scan(&st.ConfigHash, &from, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, wrapErr("InvestorMetricsState: select from metrics_rollup_state", err)
	}
	st.Ready, st.UpdatedAt, st.HistoryFrom = true, &updated, &from
	return st, nil
}

func colomboDate(t time.Time) time.Time {
	c := t.In(domain.ColomboTZ)
	return time.Date(c.Year(), c.Month(), c.Day(), 0, 0, 0, 0, time.UTC)
}

// mondayOf is the Monday starting d's week (d a date at UTC midnight).
func mondayOf(d time.Time) time.Time {
	off := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -off)
}

// RebuildInvestorMetrics writes the rollups. An ordinary run rewrites the
// last RecomputeDays days, every cohort and every traveller's milestones;
// the first run, or one after the exclusion lists changed, rewrites the
// daily rows back to the earliest activity (at most HistoryDays).
func (s *Store) RebuildInvestorMetrics(ctx context.Context, cfg MetricsConfig, now time.Time) (MetricsRollupRun, error) {
	start := time.Now()
	today := colomboDate(now)
	st, err := s.InvestorMetricsState(ctx)
	if err != nil {
		return MetricsRollupRun{}, err
	}
	run := MetricsRollupRun{To: today}
	run.Full = !st.Ready || st.ConfigHash != cfg.Hash()
	if run.Full {
		var earliest *time.Time
		if err := s.Pool.QueryRow(ctx, `SELECT min(day) FROM user_activity_days`).Scan(&earliest); err != nil {
			return run, wrapErr("RebuildInvestorMetrics: select from user_activity_days", err)
		}
		run.From = today
		if earliest != nil && earliest.Before(today) {
			run.From = *earliest
		}
		if limit := today.AddDate(0, 0, -(cfg.HistoryDays - 1)); run.From.Before(limit) {
			run.From = limit
		}
	} else {
		run.From = today.AddDate(0, 0, -(cfg.RecomputeDays - 1))
	}
	historyFrom := run.From
	if !run.Full && st.HistoryFrom != nil && st.HistoryFrom.Before(historyFrom) {
		historyFrom = *st.HistoryFrom
	}
	n, err := s.RollupInvestorMetricsRange(ctx, cfg, run.From, run.To, today, run.Full)
	if err != nil {
		return run, err
	}
	run.Users = n
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO metrics_rollup_state (id, config_hash, history_from, updated_at) VALUES (1, $1, $2::date, now())
		ON CONFLICT (id) DO UPDATE SET config_hash = EXCLUDED.config_hash, history_from = EXCLUDED.history_from, updated_at = now()`,
		cfg.Hash(), historyFrom.Format("2006-01-02")); err != nil {
		return run, wrapErr("RebuildInvestorMetrics: insert into metrics_rollup_state", err)
	}
	run.Duration = time.Since(start).Round(time.Millisecond).String()
	return run, nil
}

// rollupChunkDays is how many days one daily-rollup pass writes.
const rollupChunkDays = 7

// RollupInvestorMetricsRange rewrites the daily rows for [from, to], the
// cohorts and the milestones, in one transaction, so a reader never sees a
// half-written rollup. today bounds the cohorts: only weeks that ended
// before today's week are written. wipeDaily drops every daily row first
// (a full rebuild). It returns how many travellers were counted.
func (s *Store) RollupInvestorMetricsRange(ctx context.Context, cfg MetricsConfig, from, to, today time.Time, wipeDaily bool) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE mx_users ON COMMIT DROP AS
		SELECT u.id AS user_id, u.created_at,
		       (u.created_at AT TIME ZONE 'Asia/Colombo')::date AS signup_day,
		       COALESCE(mp.user_kind, 'unknown') AS segment,
		       CASE WHEN mp.home_area IS NOT NULL AND NOT mp.home_area_defaulted AND mp.home_area <> ''
		            THEN mp.home_area ELSE 'unknown' END AS area,
		       COALESCE((SELECT a.platform FROM user_activity_days a
		                 WHERE a.user_id = u.id AND a.platform <> 'unknown'
		                 ORDER BY a.day LIMIT 1), 'unknown') AS platform
		FROM users u
		LEFT JOIN user_match_profiles mp ON mp.user_id = u.id
		WHERE `+metricsEligibleUser, cfg.emailPatterns(), cfg.userIDs()); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: exec", err)
	}
	if _, err := tx.Exec(ctx, `CREATE INDEX ON mx_users (user_id)`); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: create", err)
	}
	var users int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM mx_users`).Scan(&users); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: select from mx_users", err)
	}

	fromS, toS := from.Format("2006-01-02"), to.Format("2006-01-02")
	if wipeDaily {
		if _, err := tx.Exec(ctx, `DELETE FROM metrics_daily`); err != nil {
			return 0, wrapErr("RollupInvestorMetricsRange: delete from metrics_daily", err)
		}
	} else if _, err := tx.Exec(ctx, `DELETE FROM metrics_daily WHERE day BETWEEN $1::date AND $2::date`, fromS, toS); err != nil {
		return 0, err
	}
	// Each active day counts towards the 30 days that end on it or after
	// it: lag 0 is DAU, lag < 7 WAU, any lag MAU. Written a month at a
	// time so each pass sorts a bounded number of rows.
	for lo := from; !lo.After(to); lo = lo.AddDate(0, 0, rollupChunkDays) {
		hi := lo.AddDate(0, 0, rollupChunkDays-1)
		if hi.After(to) {
			hi = to
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO metrics_daily (day, platform, segment, area, dau, wau, mau)
			SELECT x.day, COALESCE(x.platform, 'all'), COALESCE(x.segment, 'all'), COALESCE(x.area, 'all'),
			       count(DISTINCT x.user_id) FILTER (WHERE x.lag = 0),
			       count(DISTINCT x.user_id) FILTER (WHERE x.lag < 7),
			       count(DISTINCT x.user_id)
			FROM (
				SELECT a.day + g.lag AS day, g.lag, a.user_id, a.platform, mu.segment, mu.area
				FROM user_activity_days a
				JOIN mx_users mu ON mu.user_id = a.user_id
				CROSS JOIN generate_series(0, 29) AS g(lag)
				WHERE a.day BETWEEN $1::date - 29 AND $2::date
				  AND a.day + g.lag BETWEEN $1::date AND $2::date
			) x
			GROUP BY x.day, CUBE (x.platform, x.segment, x.area)`, lo.Format("2006-01-02"), hi.Format("2006-01-02")); err != nil {
			return 0, wrapErr("RollupInvestorMetricsRange: insert into metrics_daily", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO metrics_daily (day, platform, segment, area, new_users)
		SELECT signup_day, COALESCE(platform, 'all'), COALESCE(segment, 'all'), COALESCE(area, 'all'), count(*)
		FROM mx_users
		WHERE signup_day BETWEEN $1::date AND $2::date
		GROUP BY signup_day, CUBE (platform, segment, area)
		ON CONFLICT (day, platform, segment, area) DO UPDATE SET new_users = EXCLUDED.new_users`, fromS, toS); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: insert into metrics_daily", err)
	}

	// Cohorts: every signup week in the window that has ended.
	thisWeek := mondayOf(today)
	cohortFrom := thisWeek.AddDate(0, 0, -7*cfg.CohortHistoryWeeks)
	if _, err := tx.Exec(ctx, `DELETE FROM metrics_cohorts`); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: delete from metrics_cohorts", err)
	}
	if _, err := tx.Exec(ctx, `
		WITH cu AS (
			SELECT user_id, date_trunc('week', signup_day)::date AS cohort_week, platform, segment, area
			FROM mx_users
			WHERE signup_day >= $1::date AND signup_day < $2::date
		), wk AS (
			SELECT DISTINCT cu.user_id, (date_trunc('week', a.day)::date - cu.cohort_week) / 7 AS week_offset
			FROM cu JOIN user_activity_days a ON a.user_id = cu.user_id
			WHERE a.day >= cu.cohort_week AND a.day < $2::date
		), sizes AS (
			SELECT cohort_week, COALESCE(platform, 'all') AS p, COALESCE(segment, 'all') AS s,
			       COALESCE(area, 'all') AS a, count(*)::int AS n
			FROM cu GROUP BY cohort_week, CUBE (platform, segment, area)
		), ret AS (
			SELECT cu.cohort_week, wk.week_offset, COALESCE(cu.platform, 'all') AS p,
			       COALESCE(cu.segment, 'all') AS s, COALESCE(cu.area, 'all') AS a, count(*)::int AS n
			FROM wk JOIN cu ON cu.user_id = wk.user_id
			WHERE wk.week_offset <= $3
			GROUP BY cu.cohort_week, wk.week_offset, CUBE (cu.platform, cu.segment, cu.area)
		)
		INSERT INTO metrics_cohorts (cohort_week, platform, segment, area, week_offset, cohort_size, retained)
		SELECT sizes.cohort_week, sizes.p, sizes.s, sizes.a, g.k, sizes.n, COALESCE(ret.n, 0)
		FROM sizes
		CROSS JOIN generate_series(0, $3::int) AS g(k)
		LEFT JOIN ret ON ret.cohort_week = sizes.cohort_week AND ret.week_offset = g.k
		             AND ret.p = sizes.p AND ret.s = sizes.s AND ret.a = sizes.a
		WHERE sizes.cohort_week + 7 * (g.k + 1) <= $2::date`,
		cohortFrom.Format("2006-01-02"), thisWeek.Format("2006-01-02"), cfg.CohortWeeks); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: insert into metrics_cohorts", err)
	}

	// Milestones: when each counted traveller first reached each step.
	if _, err := tx.Exec(ctx, `DELETE FROM metrics_user_milestones`); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: delete from metrics_user_milestones", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO metrics_user_milestones
			(user_id, signup_at, platform, segment, area, onboarded_at, first_save_at, first_rating_at, first_convert_at)
		SELECT mu.user_id, mu.created_at, mu.platform, mu.segment, mu.area,
		       COALESCE(mp.onboarding_completed_at,
		                CASE WHEN COALESCE(u.travel_style, 'null') NOT IN ('[]', 'null', '""')
		                       OR COALESCE(u.interests, 'null') NOT IN ('[]', 'null', '""') THEN u.created_at END),
		       sv.first_at,
		       LEAST(ck.first_at, vc.first_at),
		       LEAST(cl.first_at, bk.first_at)
		FROM mx_users mu
		JOIN users u ON u.id = mu.user_id
		LEFT JOIN user_match_profiles mp ON mp.user_id = mu.user_id
		LEFT JOIN (SELECT user_id, min(created_at) AS first_at FROM saved_places GROUP BY user_id) sv ON sv.user_id = mu.user_id
		LEFT JOIN (SELECT traveller_id, min(created_at) AS first_at FROM checkins GROUP BY traveller_id) ck ON ck.traveller_id = mu.user_id
		LEFT JOIN (SELECT traveller_id, min(created_at) AS first_at FROM vibe_checkins GROUP BY traveller_id) vc ON vc.traveller_id = mu.user_id
		LEFT JOIN (SELECT traveller_id, min(claimed_at) AS first_at FROM claims WHERE status <> 'void' GROUP BY traveller_id) cl ON cl.traveller_id = mu.user_id
		LEFT JOIN (SELECT traveller_id, min(created_at) AS first_at FROM bookings
		           WHERE status NOT IN ('awaiting_payment', 'expired') GROUP BY traveller_id) bk ON bk.traveller_id = mu.user_id`); err != nil {
		return 0, wrapErr("RollupInvestorMetricsRange: insert into metrics_user_milestones", err)
	}
	return users, tx.Commit(ctx)
}

// MetricsFilter narrows the user rollups. Empty or "all" means no filter.
type MetricsFilter struct {
	Platform string
	Segment  string
	Area     string
}

func orAll(v string) string {
	if v == "" {
		return "all"
	}
	return v
}

// MetricsDay is one day of active-user numbers.
type MetricsDay struct {
	Day      string `json:"day"` // YYYY-MM-DD
	DAU      int    `json:"dau"`
	WAU      int    `json:"wau"`
	MAU      int    `json:"mau"`
	NewUsers int    `json:"newUsers"`
}

// InvestorDailySeries returns one entry per day in [from, to] (dates),
// zero where the rollup has no row.
func (s *Store) InvestorDailySeries(ctx context.Context, from, to time.Time, f MetricsFilter) ([]MetricsDay, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT d::date, COALESCE(m.dau, 0), COALESCE(m.wau, 0), COALESCE(m.mau, 0), COALESCE(m.new_users, 0)
		FROM generate_series($1::date, $2::date, interval '1 day') AS d
		LEFT JOIN metrics_daily m ON m.day = d::date AND m.platform = $3 AND m.segment = $4 AND m.area = $5
		ORDER BY 1`,
		from.Format("2006-01-02"), to.Format("2006-01-02"), orAll(f.Platform), orAll(f.Segment), orAll(f.Area))
	if err != nil {
		return nil, wrapErr("InvestorDailySeries: select", err)
	}
	defer rows.Close()
	out := []MetricsDay{}
	for rows.Next() {
		var d time.Time
		var m MetricsDay
		if err := rows.Scan(&d, &m.DAU, &m.WAU, &m.MAU, &m.NewUsers); err != nil {
			return nil, wrapErr("InvestorDailySeries: read row", err)
		}
		m.Day = d.Format("2006-01-02")
		out = append(out, m)
	}
	return out, rows.Err()
}

// MetricsCohort is one signup week's retention, Retained[k] being the
// number active in week k (only weeks that have ended).
type MetricsCohort struct {
	Week     string `json:"week"` // Monday, YYYY-MM-DD
	Size     int    `json:"size"`
	Retained []int  `json:"retained"`
}

// InvestorCohorts returns the cohorts whose signup week starts in
// [from, to], oldest first.
func (s *Store) InvestorCohorts(ctx context.Context, from, to time.Time, f MetricsFilter) ([]MetricsCohort, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT cohort_week, cohort_size, week_offset, retained
		FROM metrics_cohorts
		WHERE cohort_week BETWEEN $1::date AND $2::date AND platform = $3 AND segment = $4 AND area = $5
		ORDER BY cohort_week, week_offset`,
		mondayOf(from).Format("2006-01-02"), to.Format("2006-01-02"), orAll(f.Platform), orAll(f.Segment), orAll(f.Area))
	if err != nil {
		return nil, wrapErr("InvestorCohorts: select from metrics_cohorts", err)
	}
	defer rows.Close()
	out := []MetricsCohort{}
	for rows.Next() {
		var wk time.Time
		var size, k, n int
		if err := rows.Scan(&wk, &size, &k, &n); err != nil {
			return nil, wrapErr("InvestorCohorts: read row", err)
		}
		label := wk.Format("2006-01-02")
		if len(out) == 0 || out[len(out)-1].Week != label {
			out = append(out, MetricsCohort{Week: label, Size: size, Retained: []int{}})
		}
		c := &out[len(out)-1]
		if k == len(c.Retained) {
			c.Retained = append(c.Retained, n)
		}
	}
	return out, rows.Err()
}

// MetricsFunnel counts, of the travellers who signed up in a period, how
// many have reached each activation step so far.
type MetricsFunnel struct {
	SignedUp  int `json:"signedUp"`
	Onboarded int `json:"onboarded"`
	SavedSpot int `json:"savedSpot"`
	Rated     int `json:"rated"`
	Converted int `json:"converted"`
}

// InvestorFunnel counts the funnel for signups in [from, to] (dates).
func (s *Store) InvestorFunnel(ctx context.Context, from, to time.Time, f MetricsFilter) (MetricsFunnel, error) {
	var out MetricsFunnel
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE onboarded_at IS NOT NULL),
		       count(*) FILTER (WHERE first_save_at IS NOT NULL),
		       count(*) FILTER (WHERE first_rating_at IS NOT NULL),
		       count(*) FILTER (WHERE first_convert_at IS NOT NULL)
		FROM metrics_user_milestones
		WHERE signup_at >= ($1::date)::timestamp AT TIME ZONE 'Asia/Colombo'
		  AND signup_at <  ($2::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo'
		  AND ($3 = 'all' OR platform = $3) AND ($4 = 'all' OR segment = $4) AND ($5 = 'all' OR area = $5)`,
		from.Format("2006-01-02"), to.Format("2006-01-02"), orAll(f.Platform), orAll(f.Segment), orAll(f.Area)).
		Scan(&out.SignedUp, &out.Onboarded, &out.SavedSpot, &out.Rated, &out.Converted)
	return out, wrapErr("InvestorFunnel: select from metrics_user_milestones", err)
}

// MetricsArea is a home area travellers picked, with how many did.
type MetricsArea struct {
	Area  string `json:"area"`
	Users int    `json:"users"`
}

// InvestorAreas lists the home areas in the milestones rollup, largest first.
func (s *Store) InvestorAreas(ctx context.Context) ([]MetricsArea, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT area, count(*)::int FROM metrics_user_milestones
		WHERE area <> 'unknown' GROUP BY area ORDER BY 2 DESC, 1 LIMIT 200`)
	if err != nil {
		return nil, wrapErr("InvestorAreas: select from metrics_user_milestones", err)
	}
	defer rows.Close()
	out := []MetricsArea{}
	for rows.Next() {
		var a MetricsArea
		if err := rows.Scan(&a.Area, &a.Users); err != nil {
			return nil, wrapErr("InvestorAreas: read row", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// MetricsMarketplace is the money and vendor side for one period. Money is
// in minor units of LKR (bookings in other currencies are left out).
type MetricsMarketplace struct {
	ApprovedVendors  int   `json:"approvedVendors"`
	ActiveVendors    int   `json:"activeVendors"`
	LiveOffers       int   `json:"liveOffers"`
	Claims           int   `json:"claims"`
	Redemptions      int   `json:"redemptions"`
	Bookings         int   `json:"bookings"`
	PaidBookings     int   `json:"paidBookings"`
	GMVMinor         int64 `json:"gmvMinor"`
	CommissionMinor  int64 `json:"commissionMinor"`
	RefundsMinor     int64 `json:"refundsMinor"`
	Refunds          int   `json:"refunds"`
	PerGuestFeeMinor int64 `json:"perGuestFeeMinor"`
}

// metricsCountedVendor leaves out vendors owned by a test or demo account;
// v is the vendors alias, $1/$2 the exclusion lists.
const metricsCountedVendor = `NOT EXISTS (
	SELECT 1 FROM users ou WHERE ou.vendor_id = v.id AND ou.vendor_role = 'owner'
	  AND (COALESCE(ou.demo_privilege, false) OR lower(ou.email) LIKE ANY($1::text[]) OR ou.id = ANY($2::text[])))`

// InvestorMarketplace counts the marketplace for [from, to] (dates), live.
// Claims and bookings count only when made by a counted traveller at a
// counted vendor. ApprovedVendors and LiveOffers are as of now.
func (s *Store) InvestorMarketplace(ctx context.Context, cfg MetricsConfig, from, to time.Time) (MetricsMarketplace, error) {
	var m MetricsMarketplace
	err := s.Pool.QueryRow(ctx, `
		WITH bounds AS (
			SELECT ($3::date)::timestamp AT TIME ZONE 'Asia/Colombo' AS lo,
			       ($4::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo' AS hi
		), cv AS (
			SELECT v.id FROM vendors v WHERE `+metricsCountedVendor+`
		), cl AS (
			SELECT c.vendor_id, c.claimed_at, c.redeemed_at FROM claims c
			JOIN users u ON u.id = c.traveller_id
			JOIN cv ON cv.id = c.vendor_id
			WHERE c.status <> 'void' AND `+metricsEligibleUser+`
		), bk AS (
			SELECT b.* FROM bookings b
			JOIN users u ON u.id = b.traveller_id
			JOIN cv ON cv.id = b.vendor_id, bounds
			WHERE b.status NOT IN ('awaiting_payment', 'expired') AND `+metricsEligibleUser+`
			  AND b.created_at >= bounds.lo AND b.created_at < bounds.hi
		)
		SELECT
			(SELECT count(*) FROM vendors v JOIN cv ON cv.id = v.id WHERE v.status = 'approved'),
			(SELECT count(DISTINCT x.vendor_id) FROM (
				SELECT cl.vendor_id FROM cl, bounds WHERE cl.claimed_at >= bounds.lo AND cl.claimed_at < bounds.hi
				UNION SELECT bk.vendor_id FROM bk) x),
			(SELECT count(*) FROM offers o JOIN vendors v ON v.id = o.vendor_id JOIN cv ON cv.id = v.id
			 WHERE o.status = 'live' AND o.taken_down_at IS NULL AND v.status = 'approved'),
			(SELECT count(*) FROM cl, bounds WHERE cl.claimed_at >= bounds.lo AND cl.claimed_at < bounds.hi),
			(SELECT count(*) FROM cl, bounds WHERE cl.redeemed_at >= bounds.lo AND cl.redeemed_at < bounds.hi),
			(SELECT count(*) FROM bk),
			(SELECT count(*) FROM bk WHERE payment_status IN ('paid', 'refunded', 'partially_refunded') AND currency = $5),
			(SELECT COALESCE(sum(amount_minor), 0) FROM bk WHERE payment_status IN ('paid', 'refunded', 'partially_refunded') AND currency = $5),
			(SELECT COALESCE(sum(commission_minor), 0) FROM bk WHERE payment_status IN ('paid', 'refunded', 'partially_refunded') AND currency = $5),
			(SELECT COALESCE(sum(r.amount_minor), 0) FROM refunds r JOIN bookings b ON b.id = r.booking_id
			   JOIN users u ON u.id = b.traveller_id JOIN cv ON cv.id = b.vendor_id, bounds
			 WHERE r.status IN ('succeeded', 'manual_done') AND r.currency = $5 AND `+metricsEligibleUser+`
			   AND r.created_at >= bounds.lo AND r.created_at < bounds.hi),
			(SELECT count(*) FROM refunds r JOIN bookings b ON b.id = r.booking_id
			   JOIN users u ON u.id = b.traveller_id JOIN cv ON cv.id = b.vendor_id, bounds
			 WHERE r.status IN ('succeeded', 'manual_done') AND r.currency = $5 AND `+metricsEligibleUser+`
			   AND r.created_at >= bounds.lo AND r.created_at < bounds.hi),
			(SELECT COALESCE(-sum(le.amount_minor), 0) FROM ledger_entries le JOIN bk ON bk.id = le.booking_id
			 WHERE le.kind = 'per_guest_fee' AND le.currency = $5)`,
		cfg.emailPatterns(), cfg.userIDs(), from.Format("2006-01-02"), to.Format("2006-01-02"), domain.PackageCurrency).
		Scan(&m.ApprovedVendors, &m.ActiveVendors, &m.LiveOffers, &m.Claims, &m.Redemptions, &m.Bookings,
			&m.PaidBookings, &m.GMVMinor, &m.CommissionMinor, &m.RefundsMinor, &m.Refunds, &m.PerGuestFeeMinor)
	return m, wrapErr("InvestorMarketplace: query row", err)
}

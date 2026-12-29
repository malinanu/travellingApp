package postgres

// Email health (email plan E15): sent, delivered, bounce and complaint
// rates from the email log, and the alerts the email_health task opens
// when a rate passes its limit.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Email health metrics.
const (
	EmailHealthBounce    = "bounce"
	EmailHealthComplaint = "complaint"
)

// EmailHealthStats counts one slice of the email log.
//
// Sent is what the provider accepted (sent_at is set). A spam complaint
// can only follow a delivery, so Delivered counts complained mail too.
// Rates are fractions of Sent (0 when nothing was sent), the way mailbox
// providers and Resend measure them.
type EmailHealthStats struct {
	Total         int     `json:"total"`
	Sent          int     `json:"sent"`
	Delivered     int     `json:"delivered"`
	Bounced       int     `json:"bounced"`
	Complained    int     `json:"complained"`
	Failed        int     `json:"failed"`
	Suppressed    int     `json:"suppressed"`
	DeliveryRate  float64 `json:"deliveryRate"`
	BounceRate    float64 `json:"bounceRate"`
	ComplaintRate float64 `json:"complaintRate"`
}

// Add sums o into st and works the rates out again.
func (st *EmailHealthStats) Add(o EmailHealthStats) {
	st.Total += o.Total
	st.Sent += o.Sent
	st.Delivered += o.Delivered
	st.Bounced += o.Bounced
	st.Complained += o.Complained
	st.Failed += o.Failed
	st.Suppressed += o.Suppressed
	st.fillRates()
}

func (st *EmailHealthStats) fillRates() {
	st.DeliveryRate, st.BounceRate, st.ComplaintRate = 0, 0, 0
	if st.Sent > 0 {
		n := float64(st.Sent)
		st.DeliveryRate = float64(st.Delivered) / n
		st.BounceRate = float64(st.Bounced) / n
		st.ComplaintRate = float64(st.Complained) / n
	}
}

// EmailHealthKeyStats is the stats for one email type.
type EmailHealthKeyStats struct {
	Key      string `json:"key"`
	Category string `json:"category"`
	EmailHealthStats
}

// EmailHealthPeriodStats is the stats for one day or week (Sri Lankan
// calendar), Start being its first day as "2006-01-02".
type EmailHealthPeriodStats struct {
	Start string `json:"start"`
	EmailHealthStats
}

const emailHealthAggCols = `count(*),
	count(*) FILTER (WHERE sent_at IS NOT NULL),
	count(*) FILTER (WHERE status IN ('delivered', 'complained')),
	count(*) FILTER (WHERE status = 'bounced'),
	count(*) FILTER (WHERE status = 'complained'),
	count(*) FILTER (WHERE status = 'failed'),
	count(*) FILTER (WHERE status = 'suppressed')`

func (st *EmailHealthStats) scanTargets() []any {
	return []any{&st.Total, &st.Sent, &st.Delivered, &st.Bounced, &st.Complained, &st.Failed, &st.Suppressed}
}

// EmailHealthTotals counts emails created in [since, until).
func (s *Store) EmailHealthTotals(ctx context.Context, since, until time.Time) (EmailHealthStats, error) {
	var st EmailHealthStats
	err := s.Pool.QueryRow(ctx, `SELECT `+emailHealthAggCols+`
		FROM email_messages WHERE created_at >= $1 AND created_at < $2`, since, until).Scan(st.scanTargets()...)
	st.fillRates()
	return st, err
}

// EmailHealthByKey counts emails created in [since, until) per email
// type, most sent first.
func (s *Store) EmailHealthByKey(ctx context.Context, since, until time.Time) ([]EmailHealthKeyStats, error) {
	rows, err := s.Pool.Query(ctx, `SELECT email_key, min(category), `+emailHealthAggCols+`
		FROM email_messages WHERE created_at >= $1 AND created_at < $2
		GROUP BY email_key
		ORDER BY count(*) FILTER (WHERE sent_at IS NOT NULL) DESC, count(*) DESC, email_key`, since, until)
	if err != nil {
		return nil, wrapErr("EmailHealthByKey: query", err)
	}
	defer rows.Close()
	out := []EmailHealthKeyStats{}
	for rows.Next() {
		var k EmailHealthKeyStats
		if err := rows.Scan(append([]any{&k.Key, &k.Category}, k.scanTargets()...)...); err != nil {
			return nil, wrapErr("EmailHealthByKey: read row", err)
		}
		k.fillRates()
		out = append(out, k)
	}
	return out, rows.Err()
}

// EmailHealthByPeriod counts emails created in [since, until) per Sri
// Lankan day or week (period "day" or "week"; weeks start on Monday),
// oldest first. Periods with no email are left out.
func (s *Store) EmailHealthByPeriod(ctx context.Context, since, until time.Time, period string) ([]EmailHealthPeriodStats, error) {
	if period != "day" && period != "week" {
		return nil, fmt.Errorf("store: email health period %q (want day or week)", period)
	}
	rows, err := s.Pool.Query(ctx, `SELECT to_char(date_trunc($3, created_at AT TIME ZONE 'Asia/Colombo'), 'YYYY-MM-DD') AS p, `+emailHealthAggCols+`
		FROM email_messages WHERE created_at >= $1 AND created_at < $2
		GROUP BY p ORDER BY p`, since, until, period)
	if err != nil {
		return nil, wrapErr("EmailHealthByPeriod: query", err)
	}
	defer rows.Close()
	out := []EmailHealthPeriodStats{}
	for rows.Next() {
		var p EmailHealthPeriodStats
		if err := rows.Scan(append([]any{&p.Start}, p.scanTargets()...)...); err != nil {
			return nil, wrapErr("EmailHealthByPeriod: read row", err)
		}
		p.fillRates()
		out = append(out, p)
	}
	return out, rows.Err()
}

// EmailHealthAlert is one alert: a rate that passed its limit, from when it
// was first seen until it fell back under.
type EmailHealthAlert struct {
	ID            string     `json:"id"`
	Metric        string     `json:"metric"`
	Threshold     float64    `json:"threshold"`
	Rate          float64    `json:"rate"`
	PeakRate      float64    `json:"peakRate"`
	Sent          int        `json:"sent"`
	Affected      int        `json:"affected"`
	WindowSecs    int        `json:"windowSecs"`
	OpenedAt      time.Time  `json:"openedAt"`
	LastCheckedAt time.Time  `json:"lastCheckedAt"`
	NotifiedAt    *time.Time `json:"notifiedAt,omitempty"`
	ResolvedAt    *time.Time `json:"resolvedAt,omitempty"`
}

const emailHealthAlertCols = `id, metric, threshold, rate, peak_rate, sent, affected, window_secs,
	opened_at, last_checked_at, notified_at, resolved_at`

func scanEmailHealthAlert(row pgx.Row) (EmailHealthAlert, error) {
	var a EmailHealthAlert
	err := row.Scan(&a.ID, &a.Metric, &a.Threshold, &a.Rate, &a.PeakRate, &a.Sent, &a.Affected, &a.WindowSecs,
		&a.OpenedAt, &a.LastCheckedAt, &a.NotifiedAt, &a.ResolvedAt)
	return a, wrapErr("scanEmailHealthAlert: read row", err)
}

func (s *Store) queryEmailHealthAlerts(ctx context.Context, q string, args ...any) ([]EmailHealthAlert, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("queryEmailHealthAlerts: query", err)
	}
	defer rows.Close()
	out := []EmailHealthAlert{}
	for rows.Next() {
		a, err := scanEmailHealthAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// OpenEmailHealthAlerts returns the alerts not yet resolved (at most one
// per metric).
func (s *Store) OpenEmailHealthAlerts(ctx context.Context) ([]EmailHealthAlert, error) {
	return s.queryEmailHealthAlerts(ctx, `SELECT `+emailHealthAlertCols+` FROM email_health_alerts
		WHERE resolved_at IS NULL ORDER BY metric`)
}

// RecentEmailHealthAlerts returns the newest alerts, open or resolved.
func (s *Store) RecentEmailHealthAlerts(ctx context.Context, limit int) ([]EmailHealthAlert, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.queryEmailHealthAlerts(ctx, `SELECT `+emailHealthAlertCols+` FROM email_health_alerts
		ORDER BY opened_at DESC, id DESC LIMIT $1`, limit)
}

// EmailHealthReading is one check's result for a metric that is over its
// limit.
type EmailHealthReading struct {
	Metric    string
	Threshold float64
	Rate      float64
	Sent      int
	Affected  int
	Window    time.Duration
	At        time.Time
}

func newEmailHealthAlertID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "eha_" + hex.EncodeToString(b)
}

// RecordEmailHealthBreach opens an alert for the reading's metric, or
// updates the one already open. opened reports a new alert.
func (s *Store) RecordEmailHealthBreach(ctx context.Context, r EmailHealthReading) (a EmailHealthAlert, opened bool, err error) {
	if r.Metric != EmailHealthBounce && r.Metric != EmailHealthComplaint {
		return a, false, fmt.Errorf("store: unknown email health metric %q", r.Metric)
	}
	if r.At.IsZero() {
		r.At = time.Now()
	}
	row := s.Pool.QueryRow(ctx, `
		INSERT INTO email_health_alerts (id, metric, threshold, rate, peak_rate, sent, affected, window_secs, opened_at, last_checked_at)
		VALUES ($1, $2, $3, $4, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (metric) WHERE resolved_at IS NULL DO UPDATE SET
			threshold = EXCLUDED.threshold,
			rate = EXCLUDED.rate,
			peak_rate = GREATEST(email_health_alerts.peak_rate, EXCLUDED.rate),
			sent = EXCLUDED.sent,
			affected = EXCLUDED.affected,
			window_secs = EXCLUDED.window_secs,
			last_checked_at = EXCLUDED.last_checked_at
		RETURNING `+emailHealthAlertCols+`, (xmax = 0)`,
		newEmailHealthAlertID(), r.Metric, r.Threshold, r.Rate, r.Sent, r.Affected, int(r.Window.Seconds()), r.At)
	err = row.Scan(&a.ID, &a.Metric, &a.Threshold, &a.Rate, &a.PeakRate, &a.Sent, &a.Affected, &a.WindowSecs,
		&a.OpenedAt, &a.LastCheckedAt, &a.NotifiedAt, &a.ResolvedAt, &opened)
	return a, opened, wrapErr("RecordEmailHealthBreach: read row", err)
}

// LastEmailHealthNotice is when ops was last emailed about metric, by any
// alert (zero when never), so a rate hovering around its limit doesn't
// send an email every time it crosses.
func (s *Store) LastEmailHealthNotice(ctx context.Context, metric string) (time.Time, error) {
	var at *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT max(notified_at) FROM email_health_alerts WHERE metric = $1`, metric).Scan(&at)
	if err != nil || at == nil {
		return time.Time{}, wrapErr("LastEmailHealthNotice: select from email_health_alerts", err)
	}
	return *at, nil
}

// MarkEmailHealthAlertNotified records that ops was emailed about the
// alert at at.
func (s *Store) MarkEmailHealthAlertNotified(ctx context.Context, id string, at time.Time) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE email_health_alerts SET notified_at = $2 WHERE id = $1`, id, at)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("MarkEmailHealthAlertNotified: update email_health_alerts", err)
}

// ResolveEmailHealthAlert closes the open alert for metric, if there is
// one, keeping the last reading on it.
func (s *Store) ResolveEmailHealthAlert(ctx context.Context, metric string, rate float64, sent, affected int, at time.Time) (bool, error) {
	if at.IsZero() {
		at = time.Now()
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE email_health_alerts
		SET resolved_at = $2, last_checked_at = $2, rate = $3, sent = $4, affected = $5
		WHERE metric = $1 AND resolved_at IS NULL`, metric, at, rate, sent, affected)
	if err != nil {
		return false, wrapErr("ResolveEmailHealthAlert: update email_health_alerts", err)
	}
	return tag.RowsAffected() > 0, nil
}

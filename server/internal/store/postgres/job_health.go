package postgres

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ---- scheduled task runs ----

// ScheduledTaskRun is the last run of one scheduled task.
type ScheduledTaskRun struct {
	Task           string     `json:"task"`
	LastStartedAt  time.Time  `json:"lastStartedAt"`
	LastOKAt       *time.Time `json:"lastOkAt,omitempty"`
	LastErrorAt    *time.Time `json:"lastErrorAt,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	LastDurationMS int        `json:"lastDurationMs"`
	FailuresInRow  int        `json:"failuresInRow"`
}

// clipErr keeps an error message short and valid for a TEXT column.
func clipErr(s string, n int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// RecordScheduledTaskRun stores how one pass of a scheduled task ended.
// runErr nil means it succeeded.
func (s *Store) RecordScheduledTaskRun(ctx context.Context, task string, started time.Time, took time.Duration, runErr error) error {
	if runErr == nil {
		_, err := s.Pool.Exec(ctx, `
			INSERT INTO scheduled_task_runs (task, last_started_at, last_ok_at, last_duration_ms, failures_in_row)
			VALUES ($1, $2, now(), $3, 0)
			ON CONFLICT (task) DO UPDATE SET
				last_started_at = EXCLUDED.last_started_at,
				last_ok_at = EXCLUDED.last_ok_at,
				last_duration_ms = EXCLUDED.last_duration_ms,
				failures_in_row = 0`,
			task, started, int(took.Milliseconds()))
		return wrapErr("RecordScheduledTaskRun: insert into scheduled_task_runs", err)
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO scheduled_task_runs (task, last_started_at, last_error_at, last_error, last_duration_ms, failures_in_row)
		VALUES ($1, $2, now(), $3, $4, 1)
		ON CONFLICT (task) DO UPDATE SET
			last_started_at = EXCLUDED.last_started_at,
			last_error_at = EXCLUDED.last_error_at,
			last_error = EXCLUDED.last_error,
			last_duration_ms = EXCLUDED.last_duration_ms,
			failures_in_row = scheduled_task_runs.failures_in_row + 1`,
		task, started, clipErr(runErr.Error(), 1000), int(took.Milliseconds()))
	return wrapErr("RecordScheduledTaskRun: insert into scheduled_task_runs", err)
}

// ScheduledTaskRuns returns every task's last run, by task name.
func (s *Store) ScheduledTaskRuns(ctx context.Context) ([]ScheduledTaskRun, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT task, last_started_at, last_ok_at, last_error_at, last_error, last_duration_ms, failures_in_row
		FROM scheduled_task_runs ORDER BY task`)
	if err != nil {
		return nil, wrapErr("ScheduledTaskRuns: select from scheduled_task_runs", err)
	}
	defer rows.Close()
	out := []ScheduledTaskRun{}
	for rows.Next() {
		var r ScheduledTaskRun
		if err := rows.Scan(&r.Task, &r.LastStartedAt, &r.LastOKAt, &r.LastErrorAt, &r.LastError,
			&r.LastDurationMS, &r.FailuresInRow); err != nil {
			return nil, wrapErr("ScheduledTaskRuns: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- River queue health ----

// JobQueueHealth summarises River's job table.
type JobQueueHealth struct {
	// WorkerAlive is true while a worker holds River's leadership. It
	// renews every few seconds, so false means no worker is running.
	WorkerAlive bool       `json:"workerAlive"`
	LeaderSince *time.Time `json:"leaderSince,omitempty"`
	// Counts is jobs by kind and state, as River keeps them (finished jobs
	// for about a day, discarded ones for a week).
	Counts []JobStateCount `json:"counts"`
	// OldestWaiting is per queue: how long the oldest job that's due has
	// waited for a worker.
	OldestWaiting []QueueWait `json:"oldestWaiting"`
	// Problems is the newest jobs that gave up (discarded), were stopped
	// by their worker as hopeless (cancelled, e.g. a recording that can't
	// be transcribed) or are waiting to retry, with their last error.
	Problems []JobProblem `json:"problems"`
}

type JobStateCount struct {
	Kind  string `json:"kind"`
	State string `json:"state"`
	Count int64  `json:"count"`
}

type QueueWait struct {
	Queue      string  `json:"queue"`
	Waiting    int64   `json:"waiting"`
	OldestSecs float64 `json:"oldestSecs"`
}

type JobProblem struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	Task        string     `json:"task,omitempty"`
	State       string     `json:"state"`
	Attempt     int        `json:"attempt"`
	MaxAttempts int        `json:"maxAttempts"`
	At          time.Time  `json:"at"`
	NextTry     *time.Time `json:"nextTry,omitempty"`
	LastError   string     `json:"lastError"`
}

// JobQueueHealth reads River's tables. Job arguments aren't returned
// (emails carry links meant only for their recipient), except a
// scheduled task's name.
func (s *Store) JobQueueHealth(ctx context.Context) (JobQueueHealth, error) {
	var h JobQueueHealth
	err := s.Pool.QueryRow(ctx,
		`SELECT elected_at FROM river_leader WHERE expires_at > now() LIMIT 1`).Scan(&h.LeaderSince)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return h, wrapErr("JobQueueHealth: select from river_leader", err)
	}
	h.WorkerAlive = h.LeaderSince != nil

	rows, err := s.Pool.Query(ctx, `
		SELECT kind, state::text, count(*)
		FROM river_job GROUP BY kind, state ORDER BY kind, state`)
	if err != nil {
		return h, wrapErr("JobQueueHealth: select from river_job", err)
	}
	h.Counts = []JobStateCount{}
	for rows.Next() {
		var c JobStateCount
		if err := rows.Scan(&c.Kind, &c.State, &c.Count); err != nil {
			rows.Close()
			return h, wrapErr("JobQueueHealth: read row", err)
		}
		h.Counts = append(h.Counts, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return h, wrapErr("JobQueueHealth: read rows", err)
	}

	rows, err = s.Pool.Query(ctx, `
		SELECT queue, count(*), EXTRACT(EPOCH FROM now() - min(scheduled_at))::float8
		FROM river_job
		WHERE state = 'available' AND scheduled_at <= now()
		GROUP BY queue ORDER BY queue`)
	if err != nil {
		return h, wrapErr("JobQueueHealth: select from river_job", err)
	}
	h.OldestWaiting = []QueueWait{}
	for rows.Next() {
		var q QueueWait
		if err := rows.Scan(&q.Queue, &q.Waiting, &q.OldestSecs); err != nil {
			rows.Close()
			return h, wrapErr("JobQueueHealth: read row", err)
		}
		h.OldestWaiting = append(h.OldestWaiting, q)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return h, wrapErr("JobQueueHealth: read rows", err)
	}

	rows, err = s.Pool.Query(ctx, `
		SELECT id, kind, COALESCE(args->>'task', ''), state::text, attempt, max_attempts,
		       COALESCE(finalized_at, attempted_at, created_at),
		       CASE WHEN state = 'retryable' THEN scheduled_at END,
		       COALESCE(errors[array_length(errors, 1)]->>'error', '')
		FROM river_job
		WHERE state IN ('discarded', 'retryable', 'cancelled')
		ORDER BY COALESCE(finalized_at, attempted_at, created_at) DESC
		LIMIT 50`)
	if err != nil {
		return h, wrapErr("JobQueueHealth: select from river_job", err)
	}
	defer rows.Close()
	h.Problems = []JobProblem{}
	for rows.Next() {
		var p JobProblem
		if err := rows.Scan(&p.ID, &p.Kind, &p.Task, &p.State, &p.Attempt, &p.MaxAttempts,
			&p.At, &p.NextTry, &p.LastError); err != nil {
			return h, wrapErr("JobQueueHealth: read row", err)
		}
		p.LastError = clipErr(p.LastError, 500)
		h.Problems = append(h.Problems, p)
	}
	return h, rows.Err()
}

// ---- reel extraction health ----

// ExtractionHealth summarises link_extractions (saved reels and posts).
type ExtractionHealth struct {
	ByStatus24h []ExtractionCount `json:"byStatus24h"`
	Pending     int64             `json:"pending"`
	OldestDue   float64           `json:"oldestDueSecs"`
	// Stuck is extractions marked processing for over 30 minutes; the
	// requeue task resets them after 10, so these mean it isn't running.
	Stuck        int64               `json:"stuck"`
	RecentFailed []ExtractionFailure `json:"recentFailed"`
	// Cookies is the Instagram cookie check's last result (reel_queue.go);
	// nil before the first check.
	Cookies *ReelCookieHealth `json:"cookies,omitempty"`
}

type ExtractionCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

type ExtractionFailure struct {
	URL       string    `json:"url"`
	Platform  string    `json:"platform"`
	Status    string    `json:"status"`
	Attempts  int       `json:"attempts"`
	Error     string    `json:"error"`
	UpdatedAt time.Time `json:"updatedAt"`
	Savers    int64     `json:"savers"`
}

// ExtractionHealth reports the last day's extraction results and the
// newest failures (failed, or partial with an error).
func (s *Store) ExtractionHealth(ctx context.Context) (ExtractionHealth, error) {
	var h ExtractionHealth
	if c, err := s.ReelCookieHealth(ctx, "instagram"); err == nil {
		h.Cookies = &c
	} else if !errors.Is(err, ErrNotFound) {
		return h, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT status, count(*) FROM link_extractions
		WHERE updated_at > now() - interval '24 hours'
		GROUP BY status ORDER BY status`)
	if err != nil {
		return h, wrapErr("ExtractionHealth: select from link_extractions", err)
	}
	h.ByStatus24h = []ExtractionCount{}
	for rows.Next() {
		var c ExtractionCount
		if err := rows.Scan(&c.Status, &c.Count); err != nil {
			rows.Close()
			return h, wrapErr("ExtractionHealth: read row", err)
		}
		h.ByStatus24h = append(h.ByStatus24h, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return h, wrapErr("ExtractionHealth: read rows", err)
	}

	if err := s.Pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(EXTRACT(EPOCH FROM now() - min(next_attempt_at))::float8, 0)
		FROM link_extractions WHERE status = 'pending' AND next_attempt_at <= now()`).Scan(&h.Pending, &h.OldestDue); err != nil {
		return h, wrapErr("ExtractionHealth: select from link_extractions", err)
	}
	if err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM link_extractions
		WHERE status = 'processing' AND updated_at < now() - interval '30 minutes'`).Scan(&h.Stuck); err != nil {
		return h, wrapErr("ExtractionHealth: select from link_extractions", err)
	}

	rows, err = s.Pool.Query(ctx, `
		SELECT e.canonical_url, e.platform, e.status, e.attempts, e.error, e.updated_at,
		       (SELECT count(*) FROM inspiration_links l WHERE l.canonical_url = e.canonical_url)
		FROM link_extractions e
		WHERE e.status = 'failed' OR (e.status = 'partial' AND e.error <> '')
		ORDER BY e.updated_at DESC
		LIMIT 50`)
	if err != nil {
		return h, wrapErr("ExtractionHealth: select from link_extractions", err)
	}
	defer rows.Close()
	h.RecentFailed = []ExtractionFailure{}
	for rows.Next() {
		var f ExtractionFailure
		if err := rows.Scan(&f.URL, &f.Platform, &f.Status, &f.Attempts, &f.Error, &f.UpdatedAt, &f.Savers); err != nil {
			return h, wrapErr("ExtractionHealth: read row", err)
		}
		f.Error = clipErr(f.Error, 500)
		h.RecentFailed = append(h.RecentFailed, f)
	}
	return h, rows.Err()
}

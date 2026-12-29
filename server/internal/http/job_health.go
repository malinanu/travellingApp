package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/store/postgres"
)

const (
	// jobBacklogLimit is how long a due job may wait for a worker before
	// the queue counts as backed up.
	jobBacklogLimit = 10 * time.Minute
	// extractionFailingMin is the fewest finished extractions in a day
	// before a high failure share counts as a problem.
	extractionFailingMin = 10
)

// Problem codes in the job-health report. Stable: monitors match on them.
const (
	problemWorkerDown        = "worker_down"
	problemQueueBacklog      = "queue_backlog"
	problemTaskFailing       = "scheduled_task_failing"
	problemTaskOverdue       = "scheduled_task_overdue"
	problemExtractionStuck   = "extraction_stuck"
	problemExtractionFailing = "extraction_failing"
	problemReelCookiesDead   = "reel_cookies_dead"
	problemReelCookiesExpire = "reel_cookies_expiring"
)

// JobProblemReport is one thing wrong with background work.
type JobProblemReport struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// recordScheduledRun stores how a scheduled pass ended. A failure to record
// is logged, never returned: it mustn't fail the pass itself.
func (s *Server) recordScheduledRun(ctx context.Context, task string, started time.Time, runErr error) {
	if s.Store == nil || s.Store.Pool == nil {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.Store.RecordScheduledTaskRun(rctx, task, started, time.Since(started), runErr); err != nil {
		log.Printf("scheduled %s: record run: %v", task, err)
	}
}

// taskExpectedEvery is how often a scheduled task should run, or 0 for a
// calendar schedule or a task that's turned off or paused.
func taskExpectedEvery(t scheduledTask, set *postgres.JobSetting) time.Duration {
	if t.schedule != nil || (set != nil && set.Paused) {
		return 0
	}
	every, ok := effectiveEvery(t, set)
	if !ok {
		return 0
	}
	return every
}

// evaluateJobHealth turns the raw readings into problems.
// settings are the admin overrides (nil: none).
func (s *Server) evaluateJobHealth(now time.Time, q postgres.JobQueueHealth, runs []postgres.ScheduledTaskRun, ex postgres.ExtractionHealth, settings map[string]postgres.JobSetting) []JobProblemReport {
	problems := []JobProblemReport{}
	if !q.WorkerAlive {
		problems = append(problems, JobProblemReport{problemWorkerDown, "no worker holds the job queue's leadership, so no background job or scheduled task is running"})
	}
	for _, w := range q.OldestWaiting {
		if w.OldestSecs > jobBacklogLimit.Seconds() {
			problems = append(problems, JobProblemReport{problemQueueBacklog,
				fmt.Sprintf("queue %s: %d jobs due, the oldest waiting %s", w.Queue, w.Waiting, time.Duration(w.OldestSecs*float64(time.Second)).Round(time.Second))})
		}
	}
	byName := map[string]postgres.ScheduledTaskRun{}
	for _, r := range runs {
		byName[r.Task] = r
	}
	for _, t := range s.scheduledTasks() {
		r, ok := byName[t.name]
		if !ok {
			continue // never ran: a new task, or a fresh database
		}
		if r.FailuresInRow >= 3 {
			problems = append(problems, JobProblemReport{problemTaskFailing,
				fmt.Sprintf("%s failed %d times in a row: %s", t.name, r.FailuresInRow, r.LastError)})
		}
		every := taskExpectedEvery(t, settingFor(settings, t.name))
		if every == 0 {
			continue
		}
		late := 3 * every
		if late < every+10*time.Minute {
			late = every + 10*time.Minute
		}
		if now.Sub(r.LastStartedAt) > late {
			problems = append(problems, JobProblemReport{problemTaskOverdue,
				fmt.Sprintf("%s should run every %s but last started %s ago", t.name, every, now.Sub(r.LastStartedAt).Round(time.Minute))})
		}
	}
	if ex.Stuck > 0 {
		problems = append(problems, JobProblemReport{problemExtractionStuck,
			fmt.Sprintf("%d saved links have been processing for over 30 minutes", ex.Stuck)})
	}
	var finished, failed int64
	for _, c := range ex.ByStatus24h {
		switch c.Status {
		case "done", "partial":
			finished += c.Count
		case "failed":
			finished += c.Count
			failed += c.Count
		}
	}
	if finished >= extractionFailingMin && failed*2 >= finished {
		problems = append(problems, JobProblemReport{problemExtractionFailing,
			fmt.Sprintf("%d of %d saved links failed to extract in the last 24 hours", failed, finished)})
	}
	if c := ex.Cookies; c != nil {
		switch c.State {
		case "dead":
			problems = append(problems, JobProblemReport{problemReelCookiesDead, "Instagram reel cookies: " + c.Detail})
		case "expiring":
			problems = append(problems, JobProblemReport{problemReelCookiesExpire, "Instagram reel cookies: " + c.Detail})
		}
	}
	return problems
}

type jobHealthReport struct {
	OK         bool                         `json:"ok"`
	Problems   []JobProblemReport           `json:"problems"`
	Queue      postgres.JobQueueHealth      `json:"queue"`
	Scheduled  []scheduledTaskView          `json:"scheduled"`
	Extraction postgres.ExtractionHealth    `json:"extraction"`
	Outbox     []postgres.OutboxStatusCount `json:"outbox"`
	CheckedAt  time.Time                    `json:"checkedAt"`
}

type scheduledTaskView struct {
	Task      string `json:"task"`
	EverySecs int64  `json:"everySecs,omitempty"` // 0: calendar schedule or off
	Off       bool   `json:"off,omitempty"`
	// Admin controls (job_settings.go). DefaultEverySecs is the env/code
	// interval; Overridden means EverySecs comes from admin. Min/Max are
	// the range admin may set (interval tasks only).
	Paused           bool  `json:"paused,omitempty"`
	Overridden       bool  `json:"overridden,omitempty"`
	DefaultEverySecs int64 `json:"defaultEverySecs,omitempty"`
	MinEverySecs     int64 `json:"minEverySecs,omitempty"`
	MaxEverySecs     int64 `json:"maxEverySecs,omitempty"`
	*postgres.ScheduledTaskRun
}

func (s *Server) jobHealth(ctx context.Context) (jobHealthReport, error) {
	now := time.Now()
	q, err := s.Store.JobQueueHealth(ctx)
	if err != nil {
		return jobHealthReport{}, fmt.Errorf("queue: %w", err)
	}
	runs, err := s.Store.ScheduledTaskRuns(ctx)
	if err != nil {
		return jobHealthReport{}, fmt.Errorf("scheduled runs: %w", err)
	}
	ex, err := s.Store.ExtractionHealth(ctx)
	if err != nil {
		return jobHealthReport{}, fmt.Errorf("extractions: %w", err)
	}
	outbox, err := s.Store.OutboxStats(ctx)
	if err != nil {
		return jobHealthReport{}, fmt.Errorf("outbox: %w", err)
	}
	settings, err := s.Store.JobSettings(ctx)
	if err != nil {
		// The view still works without overrides; don't fail the check.
		log.Printf("job health: read job settings: %v", err)
		settings = nil
	}
	byName := map[string]*postgres.ScheduledTaskRun{}
	for i := range runs {
		byName[runs[i].Task] = &runs[i]
	}
	views := []scheduledTaskView{}
	for _, t := range s.scheduledTasks() {
		set := settingFor(settings, t.name)
		v := scheduledTaskView{Task: t.name, ScheduledTaskRun: byName[t.name], Paused: set != nil && set.Paused}
		if t.schedule == nil {
			if def, ok := taskInterval(t.name, t.every); ok {
				every, _ := effectiveEvery(t, set)
				b := taskBounds(t)
				v.EverySecs = int64(every / time.Second)
				v.DefaultEverySecs = int64(def / time.Second)
				v.Overridden = set != nil && set.IntervalSecs != nil
				v.MinEverySecs, v.MaxEverySecs = int64(b.min/time.Second), int64(b.max/time.Second)
			} else {
				v.Off = true
			}
		}
		views = append(views, v)
	}
	problems := s.evaluateJobHealth(now, q, runs, ex, settings)
	problems = append(problems, s.smsJobProblems(ctx, now)...) // sms_health.go
	return jobHealthReport{
		OK: len(problems) == 0, Problems: problems, Queue: q, Scheduled: views,
		Extraction: ex, Outbox: outbox, CheckedAt: now,
	}, nil
}

// handleAdminJobs is the admin job-health view.
func (s *Server) handleAdminJobs(w http.ResponseWriter, r *http.Request) {
	rep, err := s.jobHealth(r.Context())
	if err != nil {
		writeInternalErr(w, err, "build job health report")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// jobsReadyTTL bounds how often the public check reads the database,
// however often it's called.
const jobsReadyTTL = 15 * time.Second

// jobsReadyCache holds the last public job-health answer.
type jobsReadyCache struct {
	sync.Mutex
	at     time.Time
	status int
	body   map[string]any
}

// handleJobsReady is for an uptime monitor: 200 when background work is
// healthy, 503 with problem codes (no details) when not. Public, so the
// answer is cached for jobsReadyTTL.
func (s *Server) handleJobsReady(w http.ResponseWriter, r *http.Request) {
	c := &s.jobsReady
	c.Lock()
	defer c.Unlock()
	if time.Since(c.at) < jobsReadyTTL && c.body != nil {
		writeJSON(w, c.status, c.body)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	status, body := http.StatusOK, map[string]any{"status": "ok"}
	if rep, err := s.jobHealth(ctx); err != nil {
		log.Printf("readyz/jobs: build job health report: %v", err)
		status, body = http.StatusServiceUnavailable, map[string]any{"status": "error", "problems": []string{"check_failed"}}
	} else if !rep.OK {
		codes := []string{}
		seen := map[string]bool{}
		for _, p := range rep.Problems {
			if !seen[p.Code] {
				seen[p.Code] = true
				codes = append(codes, p.Code)
			}
		}
		status, body = http.StatusServiceUnavailable, map[string]any{"status": "degraded", "problems": codes}
	}
	c.at, c.status, c.body = time.Now(), status, body
	writeJSON(w, status, body)
}

// handleAdminRetryJob retries one job that gave up or is waiting to retry.
func (s *Server) handleAdminRetryJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "That job id isn't valid.")
		return
	}
	if s.River == nil {
		writeErr(w, http.StatusServiceUnavailable, "The job queue isn't configured on this server.")
		return
	}
	var state, kind string
	err = s.Store.Pool.QueryRow(r.Context(), `SELECT state::text, kind FROM river_job WHERE id = $1`, id).Scan(&state, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "That job couldn't be found. Finished jobs are kept for about a day.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	switch state {
	case "discarded", "retryable", "cancelled":
	default:
		writeErr(w, http.StatusConflict, "Only a job that gave up, was cancelled or is waiting to retry can be retried. This one is "+state+".")
		return
	}
	if _, err := s.River.JobRetry(r.Context(), id); err != nil {
		if errors.Is(err, rivertype.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "That job couldn't be found.")
			return
		}
		writeInternalErr(w, err, fmt.Sprintf("retry job %d (%s)", id, kind))
		return
	}
	s.logAdminAction(r.Context(), "jobs.retry", "job", strconv.FormatInt(id, 10), map[string]any{"kind": kind, "from": state})
	writeJSON(w, http.StatusOK, map[string]any{"retried": id})
}

// handleAdminRunTask queues one pass of a scheduled task now. A no-op while
// a pass is already queued or running.
func (s *Server) handleAdminRunTask(w http.ResponseWriter, r *http.Request) {
	task := chi.URLParam(r, "task")
	known := false
	for _, t := range s.scheduledTasks() {
		if t.name == task {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "That scheduled task couldn't be found.")
		return
	}
	if s.River == nil {
		writeErr(w, http.StatusServiceUnavailable, "The job queue isn't configured on this server.")
		return
	}
	s.runScheduledNow(r.Context(), task)
	s.logAdminAction(r.Context(), "jobs.run_task", "scheduled_task", task, nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": task})
}

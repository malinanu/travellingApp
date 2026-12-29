package httpapi

// Admin control of the worker's scheduled tasks (river_jobs.go): pause or
// resume one, or run it on another interval, without a redeploy.
//
// Settings live in job_settings (migration 161). Precedence for a task's
// interval: an admin override (clamped to the task's safe bounds) wins,
// else JOB_INTERVAL_<NAME>, else the code default. JOB_INTERVAL_<NAME>=off
// stays a deploy-level kill switch the admin page can't undo.
//
// Every worker re-reads the table every JOB_SETTINGS_POLL (default 30s)
// and swaps a task's River periodic job when its interval changed. A
// paused task stays scheduled, but each pass checks the flag first and
// skips; a Run now from admin still runs once.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/store/postgres"
)

// intervalBounds is the range an admin may set a task's interval to.
type intervalBounds struct{ min, max time.Duration }

// taskIntervalBounds are the safe limits per scheduled task, next to the
// defaults in scheduledTasks. Each can be moved with
// JOB_INTERVAL_MIN_<NAME> / JOB_INTERVAL_MAX_<NAME>. A task missing here
// gets defaultIntervalBounds.
var taskIntervalBounds = map[string]intervalBounds{
	"holiday_check":             {time.Hour, 7 * 24 * time.Hour},      // default 12h
	"weather_warm":              {10 * time.Minute, 6 * time.Hour},    // default 45m
	"br_cert":                   {time.Minute, time.Hour},             // default 2m
	"booking_reminders":         {15 * time.Minute, 3 * time.Hour},    // default 1h; longer and reminders go out late
	"booking_holds":             {30 * time.Second, 15 * time.Minute}, // default 1m; unpaid holds block slots
	"email_retention":           {time.Hour, 7 * 24 * time.Hour},      // default 24h
	"offer_schedules":           {30 * time.Second, 15 * time.Minute}, // default 1m; offers start/stop on time
	"place_hours":               {time.Minute, time.Hour},             // default 5m
	"vendor_reports":            {15 * time.Minute, 24 * time.Hour},   // default 1h
	"billing_expiry":            {15 * time.Minute, 12 * time.Hour},   // default 1h
	dealsFreePeriodTask:         {15 * time.Minute, 12 * time.Hour},   // default 1h
	"housekeeping":              {15 * time.Minute, 24 * time.Hour},   // default 1h
	"outbox_retention":          {15 * time.Minute, 24 * time.Hour},   // default 1h
	"presence_prune":            {time.Hour, 7 * 24 * time.Hour},      // default 24h
	seedPhotoPurgeTask:          {time.Hour, 24 * time.Hour},          // default 6h
	"thumbnails":                {5 * time.Second, 30 * time.Minute},  // default 10s
	"embeddings":                {30 * time.Second, time.Hour},        // default 2m
	"inspiration":               {2 * time.Second, 10 * time.Minute},  // default 5s
	"inspiration_requeue_stuck": {time.Minute, time.Hour},             // default 5m
	"fx_refresh":                {time.Hour, 48 * time.Hour},          // default 6h
	"analytics_mv":              {time.Minute, time.Hour},             // default 5m
	"push_campaigns":            {30 * time.Second, 15 * time.Minute}, // default 1m; scheduled pushes go out on time
	"transcript_backfill":       {time.Minute, 6 * time.Hour},         // default 10m
	reelCookieTask:              {5 * time.Minute, 24 * time.Hour},    // default 30m
}

// defaultIntervalBounds is for a task without its own entry: a quarter to
// twelve times its default, never under a second.
func defaultIntervalBounds(every time.Duration) intervalBounds {
	b := intervalBounds{min: every / 4, max: every * 12}
	if b.min < time.Second {
		b.min = time.Second
	}
	if b.max < b.min {
		b.max = b.min
	}
	return b
}

// taskBounds returns a task's safe interval range, env overrides applied.
func taskBounds(t scheduledTask) intervalBounds {
	b, ok := taskIntervalBounds[t.name]
	if !ok {
		b = defaultIntervalBounds(t.every)
	}
	name := strings.ToUpper(t.name)
	if d, ok := envDuration("JOB_INTERVAL_MIN_" + name); ok {
		b.min = d
	}
	if d, ok := envDuration("JOB_INTERVAL_MAX_" + name); ok {
		b.max = d
	}
	if b.max < b.min {
		log.Printf("worker: JOB_INTERVAL_MAX_%s is below the minimum, using the minimum", name)
		b.max = b.min
	}
	return b
}

// envDuration reads a Go duration of at least 1s; anything else is ignored.
func envDuration(key string) (time.Duration, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Second {
		log.Printf("worker: ignoring %s=%q (want a Go duration of at least 1s)", key, raw)
		return 0, false
	}
	return d, true
}

// clamp keeps d within the bounds.
func (b intervalBounds) clamp(d time.Duration) time.Duration {
	if d < b.min {
		return b.min
	}
	if d > b.max {
		return b.max
	}
	return d
}

// effectiveEvery is how often an interval task runs: the admin override
// (clamped) if set, else JOB_INTERVAL_<NAME> or the default. ok is false
// when JOB_INTERVAL_<NAME> turns it off. Pausing doesn't change it.
func effectiveEvery(t scheduledTask, set *postgres.JobSetting) (time.Duration, bool) {
	every, ok := taskInterval(t.name, t.every)
	if !ok {
		return 0, false
	}
	if set != nil && set.IntervalSecs != nil {
		return taskBounds(t).clamp(time.Duration(*set.IntervalSecs) * time.Second), true
	}
	return every, true
}

// settingFor returns a task's override, or nil.
func settingFor(settings map[string]postgres.JobSetting, task string) *postgres.JobSetting {
	if set, ok := settings[task]; ok {
		return &set
	}
	return nil
}

// jobSettingsPoll is how often a worker re-reads job_settings
// (JOB_SETTINGS_POLL, default 30s, at least 5s).
func jobSettingsPoll() time.Duration {
	const def, floor = 30 * time.Second, 5 * time.Second
	d, ok := envDuration("JOB_SETTINGS_POLL")
	if !ok {
		return def
	}
	if d < floor {
		return floor
	}
	return d
}

// jobSettingsState is the worker's view of job_settings: what each
// task's periodic job was registered with, and the last paused flags read
// (the fallback when the database can't be read at run time).
type jobSettingsState struct {
	mu      sync.Mutex
	applied map[string]time.Duration
	paused  map[string]bool
}

func (st *jobSettingsState) setApplied(task string, every time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.applied == nil {
		st.applied = map[string]time.Duration{}
	}
	st.applied[task] = every
}

func (st *jobSettingsState) appliedEvery(task string) (time.Duration, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	d, ok := st.applied[task]
	return d, ok
}

func (st *jobSettingsState) setPaused(settings map[string]postgres.JobSetting) {
	p := map[string]bool{}
	for k, v := range settings {
		if v.Paused {
			p[k] = true
		}
	}
	st.mu.Lock()
	st.paused = p
	st.mu.Unlock()
}

func (st *jobSettingsState) cachedPaused(task string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.paused[task]
}

// startupJobSettings reads the overrides once as the worker builds its
// periodic jobs. On error it starts from env defaults; the first poll
// applies the overrides.
func (s *Server) startupJobSettings() map[string]postgres.JobSetting {
	if s.Store == nil || s.Store.Pool == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	settings, err := s.Store.JobSettings(ctx)
	if err != nil {
		log.Printf("worker: read job settings at start: %v (using env defaults until the next poll)", err)
		return nil
	}
	s.jobSettings.setPaused(settings)
	return settings
}

// taskPaused is checked at the start of each scheduled pass. It reads the
// flag fresh; if the database can't answer, the last polled value decides.
func (s *Server) taskPaused(ctx context.Context, task string) bool {
	if s.Store == nil || s.Store.Pool == nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	paused, err := s.Store.JobPaused(rctx, task)
	if err != nil {
		log.Printf("scheduled %s: read paused flag: %v (using last known)", task, err)
		return s.jobSettings.cachedPaused(task)
	}
	return paused
}

// periodicBundle is the part of River's PeriodicJobBundle the watcher uses.
type periodicBundle interface {
	RemoveByID(id string) bool
	Add(job *river.PeriodicJob) rivertype.PeriodicJobHandle
}

// newScheduledPeriodicJob is one task's periodic job, keyed by task name.
func newScheduledPeriodicJob(task string, schedule river.PeriodicSchedule, runOnStart bool) *river.PeriodicJob {
	return river.NewPeriodicJob(schedule,
		func() (river.JobArgs, *river.InsertOpts) { return bgjobs.Scheduled{Task: task}, nil },
		&river.PeriodicJobOpts{ID: task, RunOnStart: runOnStart})
}

// syncPeriodicIntervals re-registers each interval task whose effective
// interval differs from what it runs on. Returns the tasks changed.
func (s *Server) syncPeriodicIntervals(bundle periodicBundle, settings map[string]postgres.JobSetting) []string {
	var changed []string
	for _, t := range s.scheduledTasks() {
		if t.schedule != nil {
			continue // calendar schedule: only pause applies
		}
		every, ok := effectiveEvery(t, settingFor(settings, t.name))
		if !ok {
			continue // off by env; never registered
		}
		cur, registered := s.jobSettings.appliedEvery(t.name)
		if !registered || cur == every {
			continue
		}
		bundle.RemoveByID(t.name)
		bundle.Add(newScheduledPeriodicJob(t.name, river.PeriodicInterval(every), false))
		s.jobSettings.setApplied(t.name, every)
		log.Printf("worker: scheduled task %s now runs every %s (was %s)", t.name, every, cur)
		changed = append(changed, t.name)
	}
	return changed
}

// WatchJobSettings keeps this worker's periodic jobs in step with
// job_settings until ctx ends. Run it in the worker process only.
func (s *Server) WatchJobSettings(ctx context.Context, client *river.Client[pgx.Tx]) {
	if client == nil || s.Store == nil || s.Store.Pool == nil {
		return
	}
	poll := jobSettingsPoll()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		settings, err := s.Store.JobSettings(rctx)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("worker: poll job settings: %v", err)
			}
			continue
		}
		s.jobSettings.setPaused(settings)
		s.syncPeriodicIntervals(client.PeriodicJobs(), settings)
	}
}

// ---- admin API ----

// registerJobSettingsAdminRoutes adds pause/resume and interval routes to
// the admin group (server.go).
func (s *Server) registerJobSettingsAdminRoutes(r chi.Router) {
	manage := r.With(s.RequireAdminPermission(PermJobsManage))
	manage.Post("/admin/system/scheduled/{task}/pause", s.handleAdminPauseTask(true))
	manage.Post("/admin/system/scheduled/{task}/resume", s.handleAdminPauseTask(false))
	manage.Put("/admin/system/scheduled/{task}/interval", s.handleAdminSetTaskInterval)
	manage.Delete("/admin/system/scheduled/{task}/interval", s.handleAdminClearTaskInterval)
}

// scheduledTaskByName finds a task, or writes 404.
func (s *Server) scheduledTaskByName(w http.ResponseWriter, name string) (scheduledTask, bool) {
	for _, t := range s.scheduledTasks() {
		if t.name == name {
			return t, true
		}
	}
	writeErr(w, http.StatusNotFound, "That scheduled task couldn't be found.")
	return scheduledTask{}, false
}

func adminSubject(r *http.Request) string {
	if c := auth.FromContext(r.Context()); c != nil {
		return c.Subject
	}
	return ""
}

// handleAdminPauseTask: POST /admin/system/scheduled/{task}/pause|resume.
func (s *Server) handleAdminPauseTask(paused bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := s.scheduledTaskByName(w, chi.URLParam(r, "task"))
		if !ok {
			return
		}
		if err := s.Store.SetJobPaused(r.Context(), t.name, paused, adminSubject(r)); err != nil {
			writeInternalErr(w, err, fmt.Sprintf("set paused=%v for scheduled task %s", paused, t.name))
			return
		}
		action := "jobs.resume_task"
		if paused {
			action = "jobs.pause_task"
		}
		s.logAdminAction(r.Context(), action, "scheduled_task", t.name, nil)
		writeJSON(w, http.StatusOK, map[string]any{"task": t.name, "paused": paused})
	}
}

// validateTaskInterval checks an admin's interval against the task.
func validateTaskInterval(t scheduledTask, secs int) error {
	if t.schedule != nil {
		return errors.New("This task runs on a calendar schedule, so it can only be paused or resumed.")
	}
	if _, ok := taskInterval(t.name, t.every); !ok {
		return errors.New("This task is switched off in the server settings, so its interval can't be changed here.") // JOB_INTERVAL_<NAME>=off
	}
	b := taskBounds(t)
	d := time.Duration(secs) * time.Second
	if secs <= 0 || d < b.min || d > b.max {
		return fmt.Errorf("The interval must be between %s and %s.", b.min, b.max)
	}
	return nil
}

// handleAdminSetTaskInterval: PUT /admin/system/scheduled/{task}/interval
// with {"everySecs": n}.
func (s *Server) handleAdminSetTaskInterval(w http.ResponseWriter, r *http.Request) {
	t, ok := s.scheduledTaskByName(w, chi.URLParam(r, "task"))
	if !ok {
		return
	}
	var body struct {
		EverySecs int `json:"everySecs"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Send the interval as {\"everySecs\": number}.")
		return
	}
	if err := validateTaskInterval(t, body.EverySecs); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	prev, _ := taskInterval(t.name, t.every)
	if cur, err := s.Store.JobSettings(r.Context()); err == nil {
		prev, _ = effectiveEvery(t, settingFor(cur, t.name))
	} else {
		log.Printf("admin jobs: load settings for the audit log's old interval of %s: %v", t.name, err)
	}
	secs := body.EverySecs
	if err := s.Store.SetJobInterval(r.Context(), t.name, &secs, adminSubject(r)); err != nil {
		writeInternalErr(w, err, fmt.Sprintf("set interval %ds for scheduled task %s", secs, t.name))
		return
	}
	s.logAdminAction(r.Context(), "jobs.set_interval", "scheduled_task", t.name,
		map[string]any{"fromSecs": int64(prev / time.Second), "toSecs": secs})
	writeJSON(w, http.StatusOK, map[string]any{"task": t.name, "everySecs": secs})
}

// handleAdminClearTaskInterval: DELETE /admin/system/scheduled/{task}/interval
// goes back to JOB_INTERVAL_<NAME> or the code default.
func (s *Server) handleAdminClearTaskInterval(w http.ResponseWriter, r *http.Request) {
	t, ok := s.scheduledTaskByName(w, chi.URLParam(r, "task"))
	if !ok {
		return
	}
	if err := s.Store.SetJobInterval(r.Context(), t.name, nil, adminSubject(r)); err != nil {
		writeInternalErr(w, err, "clear interval for scheduled task "+t.name)
		return
	}
	s.logAdminAction(r.Context(), "jobs.clear_interval", "scheduled_task", t.name, nil)
	def, _ := taskInterval(t.name, t.every)
	writeJSON(w, http.StatusOK, map[string]any{"task": t.name, "everySecs": int64(def / time.Second)})
}

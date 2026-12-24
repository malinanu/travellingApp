package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/store/postgres"
)

func secsPtr(n int) *int { return &n }

func TestEffectiveEvery(t *testing.T) {
	task := scheduledTask{name: "housekeeping", every: time.Hour} // bounds 15m..24h
	cases := []struct {
		name   string
		env    string
		set    *postgres.JobSetting
		want   time.Duration
		wantOK bool
	}{
		{"default", "", nil, time.Hour, true},
		{"env", "2h", nil, 2 * time.Hour, true},
		{"admin wins over env", "2h", &postgres.JobSetting{IntervalSecs: secsPtr(1800)}, 30 * time.Minute, true},
		{"below min clamps", "", &postgres.JobSetting{IntervalSecs: secsPtr(60)}, 15 * time.Minute, true},
		{"above max clamps", "", &postgres.JobSetting{IntervalSecs: secsPtr(7 * 24 * 3600)}, 24 * time.Hour, true},
		{"pause alone keeps interval", "", &postgres.JobSetting{Paused: true}, time.Hour, true},
		{"env off beats admin", "off", &postgres.JobSetting{IntervalSecs: secsPtr(1800)}, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("JOB_INTERVAL_HOUSEKEEPING", c.env)
			got, ok := effectiveEvery(task, c.set)
			if got != c.want || ok != c.wantOK {
				t.Fatalf("got (%v, %v), want (%v, %v)", got, ok, c.want, c.wantOK)
			}
		})
	}
}

func TestTaskBounds(t *testing.T) {
	// A task with no entry gets a quarter to twelve times its default.
	if b := taskBounds(scheduledTask{name: "no_such_task", every: time.Hour}); b.min != 15*time.Minute || b.max != 12*time.Hour {
		t.Fatalf("fallback bounds = %+v", b)
	}
	if b := taskBounds(scheduledTask{name: "no_such_task", every: 2 * time.Second}); b.min != time.Second {
		t.Fatalf("fallback min under 1s: %+v", b)
	}
	t.Setenv("JOB_INTERVAL_MIN_HOUSEKEEPING", "5m")
	t.Setenv("JOB_INTERVAL_MAX_HOUSEKEEPING", "48h")
	if b := taskBounds(scheduledTask{name: "housekeeping", every: time.Hour}); b.min != 5*time.Minute || b.max != 48*time.Hour {
		t.Fatalf("env bounds = %+v", b)
	}
	t.Setenv("JOB_INTERVAL_MAX_HOUSEKEEPING", "1m") // below min: max = min
	if b := taskBounds(scheduledTask{name: "housekeeping", every: time.Hour}); b.max != b.min {
		t.Fatalf("max below min not fixed: %+v", b)
	}
	t.Setenv("JOB_INTERVAL_MIN_HOUSEKEEPING", "soon") // ignored
	if b := taskBounds(scheduledTask{name: "housekeeping", every: time.Hour}); b.min != 15*time.Minute {
		t.Fatalf("bad env not ignored: %+v", b)
	}
}

// Each interval task's default must sit inside its own safe range, so an
// admin can always set it back.
func TestEveryTaskDefaultWithinBounds(t *testing.T) {
	srv := New(nil, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	for _, task := range srv.scheduledTasks() {
		if task.schedule != nil {
			continue
		}
		b := taskBounds(task)
		if b.min < time.Second || task.every < b.min || task.every > b.max {
			t.Errorf("%s: default %s outside bounds %s..%s", task.name, task.every, b.min, b.max)
		}
	}
	for name := range taskIntervalBounds {
		found := false
		for _, task := range srv.scheduledTasks() {
			found = found || task.name == name
		}
		if !found {
			t.Errorf("bounds for unknown task %q", name)
		}
	}
}

func TestValidateTaskInterval(t *testing.T) {
	hk := scheduledTask{name: "housekeeping", every: time.Hour}
	if err := validateTaskInterval(hk, 1800); err != nil {
		t.Fatalf("30m rejected: %v", err)
	}
	for _, secs := range []int{0, -5, 60, 3 * 24 * 3600} {
		if err := validateTaskInterval(hk, secs); err == nil {
			t.Errorf("%ds accepted", secs)
		}
	}
	if err := validateTaskInterval(scheduledTask{name: "payouts", schedule: payoutSchedule{}}, 3600); err == nil || !strings.Contains(err.Error(), "calendar") {
		t.Errorf("calendar task interval: %v", err)
	}
	t.Setenv("JOB_INTERVAL_HOUSEKEEPING", "off")
	if err := validateTaskInterval(hk, 1800); err == nil {
		t.Error("interval accepted for a task that's off")
	}
}

type fakeBundle struct {
	removed []string
	added   int
}

func (f *fakeBundle) RemoveByID(id string) bool { f.removed = append(f.removed, id); return true }
func (f *fakeBundle) Add(*river.PeriodicJob) rivertype.PeriodicJobHandle {
	f.added++
	return 0
}

// The watcher swaps only tasks whose interval changed, and swaps back when
// an override is cleared.
func TestSyncPeriodicIntervals(t *testing.T) {
	srv := New(nil, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	for _, task := range srv.scheduledTasks() {
		if task.schedule == nil {
			srv.jobSettings.setApplied(task.name, task.every)
		}
	}
	b := &fakeBundle{}
	if changed := srv.syncPeriodicIntervals(b, nil); len(changed) != 0 {
		t.Fatalf("no overrides changed %v", changed)
	}
	settings := map[string]postgres.JobSetting{
		"housekeeping": {Kind: "housekeeping", IntervalSecs: secsPtr(1800)},
		"weather_warm": {Kind: "weather_warm", Paused: true},           // pause alone: no swap
		"payouts":      {Kind: "payouts", IntervalSecs: secsPtr(3600)}, // calendar: ignored
	}
	changed := srv.syncPeriodicIntervals(b, settings)
	if len(changed) != 1 || changed[0] != "housekeeping" || len(b.removed) != 1 || b.removed[0] != "housekeeping" || b.added != 1 {
		t.Fatalf("changed=%v removed=%v added=%v", changed, b.removed, b.added)
	}
	if d, _ := srv.jobSettings.appliedEvery("housekeeping"); d != 30*time.Minute {
		t.Fatalf("applied = %v", d)
	}
	if again := srv.syncPeriodicIntervals(b, settings); len(again) != 0 {
		t.Fatalf("second sync changed %v", again)
	}
	if back := srv.syncPeriodicIntervals(b, nil); len(back) != 1 {
		t.Fatalf("clearing the override changed %v", back)
	}
	if d, _ := srv.jobSettings.appliedEvery("housekeeping"); d != time.Hour {
		t.Fatalf("after clear applied = %v", d)
	}
}

// A paused task's periodic pass is skipped (and not recorded as a run); an
// admin's Run now still runs.
func TestScheduledWorkerSkipsPaused(t *testing.T) {
	ran, recorded := 0, 0
	w := &scheduledWorker{
		tasks:  map[string]scheduledTask{"t": {name: "t", run: func(context.Context) error { ran++; return nil }}},
		record: func(context.Context, string, time.Time, error) { recorded++ },
		paused: func(_ context.Context, task string) bool { return task == "t" },
	}
	ctx := context.Background()
	if err := w.Work(ctx, &river.Job[bgjobs.Scheduled]{JobRow: &rivertype.JobRow{}, Args: bgjobs.Scheduled{Task: "t"}}); err != nil {
		t.Fatal(err)
	}
	if ran != 0 || recorded != 0 {
		t.Fatalf("paused pass ran=%d recorded=%d", ran, recorded)
	}
	if err := w.Work(ctx, &river.Job[bgjobs.Scheduled]{JobRow: &rivertype.JobRow{}, Args: bgjobs.Scheduled{Task: "t", Manual: true}}); err != nil {
		t.Fatal(err)
	}
	if ran != 1 || recorded != 1 {
		t.Fatalf("manual pass ran=%d recorded=%d", ran, recorded)
	}
}

func TestJobSettingsPoll(t *testing.T) {
	if d := jobSettingsPoll(); d != 30*time.Second {
		t.Fatalf("default poll %v", d)
	}
	t.Setenv("JOB_SETTINGS_POLL", "2s")
	if d := jobSettingsPoll(); d != 5*time.Second {
		t.Fatalf("poll below floor %v", d)
	}
	t.Setenv("JOB_SETTINGS_POLL", "1m")
	if d := jobSettingsPoll(); d != time.Minute {
		t.Fatalf("poll %v", d)
	}
}

// A paused task is never reported overdue, and an override sets the
// interval it's judged by.
func TestJobHealthHonoursSettings(t *testing.T) {
	s := &Server{}
	now := time.Now()
	runs := []postgres.ScheduledTaskRun{{Task: "housekeeping", LastStartedAt: now.Add(-5 * time.Hour)}}
	q := postgres.JobQueueHealth{WorkerAlive: true}
	paused := map[string]postgres.JobSetting{"housekeeping": {Paused: true}}
	if got := problemCodes(s.evaluateJobHealth(now, q, runs, postgres.ExtractionHealth{}, paused)); got[problemTaskOverdue] != 0 {
		t.Error("paused task reported overdue")
	}
	slower := map[string]postgres.JobSetting{"housekeeping": {IntervalSecs: secsPtr(12 * 3600)}}
	if got := problemCodes(s.evaluateJobHealth(now, q, runs, postgres.ExtractionHealth{}, slower)); got[problemTaskOverdue] != 0 {
		t.Error("task on a 12h override reported overdue after 5h")
	}
}

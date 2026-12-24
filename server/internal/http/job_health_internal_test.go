package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/store/postgres"
)

func problemCodes(ps []JobProblemReport) map[string]int {
	out := map[string]int{}
	for _, p := range ps {
		out[p.Code]++
	}
	return out
}

func TestEvaluateJobHealth(t *testing.T) {
	s := &Server{}
	now := time.Now()

	healthy := s.evaluateJobHealth(now,
		postgres.JobQueueHealth{WorkerAlive: true, OldestWaiting: []postgres.QueueWait{{Queue: "default", Waiting: 3, OldestSecs: 20}}},
		[]postgres.ScheduledTaskRun{{Task: "housekeeping", LastStartedAt: now.Add(-30 * time.Minute)}},
		postgres.ExtractionHealth{ByStatus24h: []postgres.ExtractionCount{{Status: "done", Count: 40}, {Status: "failed", Count: 5}}}, nil)
	if len(healthy) != 0 {
		t.Fatalf("healthy readings gave problems: %+v", healthy)
	}

	got := problemCodes(s.evaluateJobHealth(now,
		postgres.JobQueueHealth{WorkerAlive: false, OldestWaiting: []postgres.QueueWait{{Queue: "default", Waiting: 9, OldestSecs: 700}}},
		[]postgres.ScheduledTaskRun{
			// Hourly, last started 4 hours ago and failing.
			{Task: "housekeeping", LastStartedAt: now.Add(-4 * time.Hour), FailuresInRow: 3, LastError: "boom"},
			// Weekly calendar schedule: never overdue by interval.
			{Task: "payouts", LastStartedAt: now.Add(-6 * 24 * time.Hour)},
			// Every minute, so late after 11 minutes, not 3.
			{Task: "booking_holds", LastStartedAt: now.Add(-5 * time.Minute)},
		},
		postgres.ExtractionHealth{Stuck: 2, ByStatus24h: []postgres.ExtractionCount{{Status: "done", Count: 4}, {Status: "failed", Count: 6}}}, nil))
	want := map[string]int{
		problemWorkerDown: 1, problemQueueBacklog: 1, problemTaskFailing: 1, problemTaskOverdue: 1,
		problemExtractionStuck: 1, problemExtractionFailing: 1,
	}
	for code, n := range want {
		if got[code] != n {
			t.Errorf("%s: %d problems, want %d (all: %v)", code, got[code], n, got)
		}
	}

	// A task turned off with JOB_INTERVAL_<NAME>=off isn't overdue.
	t.Setenv("JOB_INTERVAL_HOUSEKEEPING", "off")
	got = problemCodes(s.evaluateJobHealth(now, postgres.JobQueueHealth{WorkerAlive: true},
		[]postgres.ScheduledTaskRun{{Task: "housekeeping", LastStartedAt: now.Add(-48 * time.Hour)}}, postgres.ExtractionHealth{}, nil))
	if got[problemTaskOverdue] != 0 {
		t.Errorf("a task that's off was reported overdue")
	}
}

// Every scheduled pass reports how it ended, success or failure.
func TestScheduledWorkerRecordsRuns(t *testing.T) {
	type rec struct {
		task string
		err  error
	}
	var got []rec
	boom := errors.New("boom")
	w := &scheduledWorker{
		tasks: map[string]scheduledTask{
			"ok":   {name: "ok", run: func(context.Context) error { return nil }},
			"fail": {name: "fail", run: func(context.Context) error { return boom }},
		},
		record: func(_ context.Context, task string, _ time.Time, err error) { got = append(got, rec{task, err}) },
	}
	ctx := context.Background()
	if err := w.Work(ctx, &river.Job[bgjobs.Scheduled]{JobRow: &rivertype.JobRow{}, Args: bgjobs.Scheduled{Task: "ok"}}); err != nil {
		t.Fatalf("ok task: %v", err)
	}
	if err := w.Work(ctx, &river.Job[bgjobs.Scheduled]{JobRow: &rivertype.JobRow{}, Args: bgjobs.Scheduled{Task: "fail"}}); !errors.Is(err, boom) {
		t.Fatalf("failing task returned %v", err)
	}
	if len(got) != 2 || got[0] != (rec{"ok", nil}) || got[1].task != "fail" || !errors.Is(got[1].err, boom) {
		t.Fatalf("recorded %+v", got)
	}
}

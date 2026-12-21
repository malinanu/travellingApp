package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/config"
)

func TestTaskInterval(t *testing.T) {
	cases := []struct {
		env    string
		want   time.Duration
		wantOK bool
	}{
		{"", 5 * time.Minute, true},
		{"30s", 30 * time.Second, true},
		{" 2h ", 2 * time.Hour, true},
		{"off", 0, false},
		{"OFF", 0, false},
		{"0", 0, false},
		{"false", 0, false},
		{"500ms", 5 * time.Minute, true}, // under 1s: ignored
		{"soon", 5 * time.Minute, true},  // not a duration: ignored
	}
	for _, c := range cases {
		t.Setenv("JOB_INTERVAL_TEST_TASK", c.env)
		got, ok := taskInterval("test_task", 5*time.Minute)
		if got != c.want || ok != c.wantOK {
			t.Errorf("JOB_INTERVAL_TEST_TASK=%q: got (%v, %v), want (%v, %v)", c.env, got, ok, c.want, c.wantOK)
		}
	}
}

// Payouts run every Monday at 03:00 Sri Lanka time, and the schedule always
// moves forward.
func TestPayoutSchedule(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) // a Monday, after 03:00 in Colombo
	next := payoutSchedule{}.Next(now)
	local := inSriLanka(next)
	if local.Weekday() != time.Monday || local.Hour() != 3 || local.Minute() != 0 {
		t.Fatalf("next payout = %v (local %v), want Monday 03:00", next, local)
	}
	if !next.After(now) || next.Sub(now) > 7*24*time.Hour {
		t.Fatalf("next payout %v not within a week after %v", next, now)
	}
	if again := (payoutSchedule{}).Next(next); again.Sub(next) != 7*24*time.Hour {
		t.Fatalf("payout after %v = %v, want a week later", next, again)
	}
}

// Every scheduled task needs a unique name (it is the job's unique key and
// its JOB_INTERVAL_ name), something to run, a schedule and a timeout.
func TestScheduledTasksWellFormed(t *testing.T) {
	srv := New(nil, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	seen := map[string]bool{}
	for _, task := range srv.scheduledTasks() {
		if task.name == "" || seen[task.name] {
			t.Errorf("task name %q empty or repeated", task.name)
		}
		seen[task.name] = true
		if task.run == nil {
			t.Errorf("task %s has no run func", task.name)
		}
		if task.schedule == nil && task.every <= 0 {
			t.Errorf("task %s has no schedule", task.name)
		}
		if task.timeout <= 0 {
			t.Errorf("task %s has no timeout", task.name)
		}
	}
	if len(seen) == 0 {
		t.Fatal("no scheduled tasks")
	}
}

// A pass of a task that a newer release removed is cancelled, not retried.
func TestScheduledWorkerUnknownTask(t *testing.T) {
	w := &scheduledWorker{tasks: map[string]scheduledTask{}}
	err := w.Work(context.Background(), &river.Job[bgjobs.Scheduled]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 3},
		Args:   bgjobs.Scheduled{Task: "gone"},
	})
	var cancel *rivertype.JobCancelError
	if !errors.As(err, &cancel) {
		t.Fatalf("err = %v, want a JobCancelError", err)
	}
}

// The worker client must build with every worker and periodic job, and a
// scheduled task can only be queued once while a pass is waiting or running,
// whichever worker replica queues it.
func TestWorkerClientAndScheduledUniqueness(t *testing.T) {
	store := connectTestStore(t)
	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	if srv.River == nil || store.Jobs == nil {
		t.Fatal("API server has no insert-only River client, or the store can't queue jobs")
	}
	client, err := srv.NewWorkerClient()
	if err != nil {
		t.Fatalf("worker client: %v", err)
	}
	ctx := context.Background()
	task := "test_" + newID("t")
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = 'scheduled' AND args->>'task' = $1`, task)
	})
	first, err := client.Insert(ctx, bgjobs.Scheduled{Task: task}, nil)
	if err != nil || first.UniqueSkippedAsDuplicate {
		t.Fatalf("first insert: %+v, %v", first, err)
	}
	second, err := client.Insert(ctx, bgjobs.Scheduled{Task: task}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !second.UniqueSkippedAsDuplicate || second.Job.ID != first.Job.ID {
		t.Fatalf("second insert of %s was not skipped as a duplicate", task)
	}
	if first.Job.Queue != bgjobs.QueueScheduled {
		t.Fatalf("scheduled job queue = %q", first.Job.Queue)
	}
}

// A booking reminder is queued under the booking's dedupe key, so queueing
// it again (a pass that died before marking the booking) sends nothing new.
func TestEmailDedupeKey(t *testing.T) {
	store := connectTestStore(t)
	client := newInsertOnlyClient(store)
	ctx := context.Background()
	key := "booking_reminder:" + newID("t")
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = 'email.send' AND args->>'dedupe_key' = $1`, key)
	})
	first, err := client.Insert(ctx, bgjobs.Email{To: "a@example.com", Subject: "s", HTML: "<p>one</p>", DedupeKey: key}, bgjobs.DedupeOpts())
	if err != nil || first.UniqueSkippedAsDuplicate {
		t.Fatalf("first insert: %+v, %v", first, err)
	}
	// Different body, same booking: still one email.
	second, err := client.Insert(ctx, bgjobs.Email{To: "a@example.com", Subject: "s", HTML: "<p>two</p>", DedupeKey: key}, bgjobs.DedupeOpts())
	if err != nil {
		t.Fatal(err)
	}
	if !second.UniqueSkippedAsDuplicate {
		t.Fatal("second reminder for the same booking was queued")
	}
	// Plain emails (no options) are never deduplicated.
	for i := 0; i < 2; i++ {
		res, err := client.Insert(ctx, bgjobs.Email{To: "a@example.com", Subject: "s", HTML: "x", DedupeKey: key + ":plain"}, nil)
		if err != nil || res.UniqueSkippedAsDuplicate {
			t.Fatalf("plain email %d: %+v, %v", i, res, err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = 'email.send' AND args->>'dedupe_key' = $1`, key+":plain")
	})
}

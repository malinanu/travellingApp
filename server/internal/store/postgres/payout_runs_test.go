package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// testPayoutWeek is a Monday slot far in the future, unique per call, so
// payouts and runs made by other tests in a shared database never count
// as this week's run.
func testPayoutWeek(t *testing.T, store *Store) time.Time {
	t.Helper()
	base := time.Date(2200, 1, 6, 21, 30, 0, 0, time.UTC) // a Monday 03:00 in Colombo
	week := base.AddDate(0, 0, 7*int(time.Now().UnixNano()%50000))
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM payout_runs WHERE period_start=$1`, week)
	})
	return week
}

// A week is claimed once; a second claimer is told it's busy, and after
// the run succeeds every later claim finds the week done.
func TestClaimPayoutPeriodOnce(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	week := testPayoutWeek(t, store)

	run, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 5)
	if err != nil || outcome != PayoutClaimed {
		t.Fatalf("first claim = %v, %v", outcome, err)
	}
	if run.Status != PayoutRunRunning || run.Attempt != 1 || run.Trigger != PayoutTriggerCatchUp || run.PeriodStart == nil || !run.PeriodStart.Equal(week) {
		t.Fatalf("claimed run = %+v", run)
	}
	if _, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerScheduled, "worker", time.Hour, 5); err != nil || outcome != PayoutPeriodBusy {
		t.Fatalf("claim while running = %v, %v; want busy", outcome, err)
	}
	done, err := store.FinishPayoutRun(ctx, run.ID, PayoutRunResult{Created: []Payout{{AmountMinor: 150000}, {AmountMinor: 250000}}, NoAccount: []string{"v1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != PayoutRunSucceeded || done.DraftedCount != 2 || done.DraftedTotalMinor != 400000 || done.NoAccountCount != 1 || done.FinishedAt == nil {
		t.Fatalf("finished run = %+v", done)
	}
	if _, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 5); err != nil || outcome != PayoutPeriodDone {
		t.Fatalf("claim after success = %v, %v; want done", outcome, err)
	}
}

// Many workers racing for the same week: exactly one gets it.
func TestClaimPayoutPeriodRace(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	week := testPayoutWeek(t, store)

	var mu sync.Mutex
	counts := map[PayoutClaim]int{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 5)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			counts[outcome]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if counts[PayoutClaimed] != 1 || counts[PayoutPeriodBusy]+counts[PayoutClaimed] != 8 {
		t.Fatalf("claims = %v, want exactly one claimed", counts)
	}
}

// A failed run frees the week for another attempt, numbered on; after
// maxAttempts failures the worker gives up.
func TestClaimPayoutPeriodRetriesThenGivesUp(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	week := testPayoutWeek(t, store)

	for attempt := 1; attempt <= 3; attempt++ {
		run, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 3)
		if err != nil || outcome != PayoutClaimed || run.Attempt != attempt {
			t.Fatalf("attempt %d: %v %v %+v", attempt, outcome, err, run)
		}
		failed, err := store.FinishPayoutRun(ctx, run.ID, PayoutRunResult{}, errors.New("boom"))
		if err != nil || failed.Status != PayoutRunFailed || failed.Error != "boom" {
			t.Fatalf("finish failed: %+v %v", failed, err)
		}
	}
	if _, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 3); err != nil || outcome != PayoutPeriodGaveUp {
		t.Fatalf("after 3 failures = %v, %v; want gave_up", outcome, err)
	}
}

// A run whose worker died is marked interrupted, reported, and the week
// can be claimed again.
func TestClaimPayoutPeriodRecoversInterruptedRun(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	week := testPayoutWeek(t, store)

	run, _, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerScheduled, "worker", time.Hour, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `UPDATE payout_runs SET started_at = now() - interval '2 hours' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	again, outcome, interrupted, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 5)
	if err != nil || outcome != PayoutClaimed || again.Attempt != 2 {
		t.Fatalf("reclaim = %v %v %+v", outcome, err, again)
	}
	var found bool
	for _, r := range interrupted {
		if r.ID == run.ID {
			found = r.Status == PayoutRunFailed && r.Error == interruptedRunError
		}
	}
	if !found {
		t.Fatalf("interrupted run not reported as failed: %+v", interrupted)
	}
}

// A manual run after the slot counts as the week's run; one before it
// doesn't. Runs show newest first in the history.
func TestManualRunCountsForTheWeek(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	// A week in the past this time, so a manual run started now is after it.
	// Other tests may also have run payouts since; that only makes it done.
	week := time.Now().Add(-time.Hour)
	manual, err := store.StartManualPayoutRun(ctx, "admin:usr_test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM payout_runs WHERE id=$1`, manual.ID)
	})
	if manual.Trigger != PayoutTriggerManual || manual.PeriodStart != nil || manual.TriggeredBy != "admin:usr_test" {
		t.Fatalf("manual run = %+v", manual)
	}
	if _, err := store.FinishPayoutRun(ctx, manual.ID, PayoutRunResult{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, outcome, _, err := store.ClaimPayoutPeriod(ctx, week, PayoutTriggerCatchUp, "worker", time.Hour, 5); err != nil || outcome != PayoutPeriodDone {
		t.Fatalf("after a manual run = %v, %v; want done", outcome, err)
	}
	runs, err := store.PayoutRuns(ctx, 500)
	if err != nil {
		t.Fatal(err)
	}
	var listed bool
	for i, r := range runs {
		if i > 0 && r.StartedAt.After(runs[i-1].StartedAt) {
			t.Fatal("runs should be newest first")
		}
		listed = listed || r.ID == manual.ID
	}
	if !listed {
		t.Error("manual run missing from the history")
	}
}

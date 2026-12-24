package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Pause and interval overrides keep each other, and a row that overrides
// nothing is removed.
func TestJobSettingsRoundTrip(t *testing.T) {
	store := testStore(t)
	defer store.Close()
	ctx := context.Background()
	kind := fmt.Sprintf("test_task_%d", time.Now().UnixNano())
	t.Cleanup(func() { store.Pool.Exec(ctx, `DELETE FROM job_settings WHERE kind=$1`, kind) })

	if p, err := store.JobPaused(ctx, kind); err != nil || p {
		t.Fatalf("no row: paused=%v err=%v", p, err)
	}
	if err := store.SetJobPaused(ctx, kind, true, "usr_a"); err != nil {
		t.Fatal(err)
	}
	secs := 600
	if err := store.SetJobInterval(ctx, kind, &secs, "usr_b"); err != nil {
		t.Fatal(err)
	}
	all, err := store.JobSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := all[kind]
	if !got.Paused || got.IntervalSecs == nil || *got.IntervalSecs != 600 || got.UpdatedBy != "usr_b" {
		t.Fatalf("setting = %+v", got)
	}
	if err := store.SetJobPaused(ctx, kind, false, "usr_a"); err != nil {
		t.Fatal(err)
	}
	if p, _ := store.JobPaused(ctx, kind); p {
		t.Fatal("still paused after resume")
	}
	if err := store.SetJobInterval(ctx, kind, nil, "usr_a"); err != nil {
		t.Fatal(err)
	}
	all, _ = store.JobSettings(ctx)
	if _, ok := all[kind]; ok {
		t.Fatal("empty override row was kept")
	}
}

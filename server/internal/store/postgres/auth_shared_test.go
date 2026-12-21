package postgres

import (
	"context"
	"testing"
	"time"
)

func TestAuthAttemptWindow(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	key := "test-" + time.Now().Format("150405.000000000")
	t.Cleanup(func() { _ = s.AuthAttemptReset(ctx, key) })

	for want := 1; want <= 3; want++ {
		n, err := s.AuthAttemptRecord(ctx, key, time.Minute)
		if err != nil || n != want {
			t.Fatalf("record #%d = %d, %v", want, n, err)
		}
	}
	if n, err := s.AuthAttemptCount(ctx, key); err != nil || n != 3 {
		t.Fatalf("count = %d, %v; want 3", n, err)
	}

	// Once the window has passed, the count is 0 and the next failure
	// starts a fresh window, and pruning removes the old row.
	if _, err := s.Pool.Exec(ctx, `UPDATE auth_attempts SET reset_at = now() - interval '1 second' WHERE key_hash = $1`, key); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AuthAttemptCount(ctx, key); n != 0 {
		t.Fatalf("count after window = %d, want 0", n)
	}
	if n, err := s.AuthAttemptRecord(ctx, key, time.Minute); err != nil || n != 1 {
		t.Fatalf("record after window = %d, %v; want 1", n, err)
	}
	if err := s.AuthAttemptReset(ctx, key); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AuthAttemptCount(ctx, key); n != 0 {
		t.Fatalf("count after reset = %d, want 0", n)
	}

	if _, err := s.AuthAttemptRecord(ctx, key, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE auth_attempts SET reset_at = now() - interval '1 second' WHERE key_hash = $1`, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneAuthState(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM auth_attempts WHERE key_hash = $1`, key).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows after prune = %d, %v", left, err)
	}
}

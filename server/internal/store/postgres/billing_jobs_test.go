package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/spotto/server/internal/bgjobs"
)

// The PayHere cancel for a replaced plan is queued in the same transaction
// as the payment that replaced it: it exists once that commits, never when
// it rolls back, and a repeat for the same subscription queues nothing new.
func TestCommitWithCancelQueuesInTransaction(t *testing.T) {
	store := testStore(t)
	client, err := river.NewClient(riverpgxv5.New(store.Pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store.Jobs = client
	ctx := context.Background()
	subID := fmt.Sprintf("test-sub-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(),
			`DELETE FROM river_job WHERE kind = 'payhere.cancel_subscription' AND args->>'subscription_id' = $1`, subID)
	})
	count := func() int {
		var n int
		if err := store.Pool.QueryRow(ctx,
			`SELECT count(*) FROM river_job WHERE kind = 'payhere.cancel_subscription' AND args->>'subscription_id' = $1`,
			subID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Rolled back: no job.
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Jobs.InsertTx(ctx, tx, cancelArgs(subID), nil); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	if n := count(); n != 0 {
		t.Fatalf("rolled-back payment left %d cancel jobs", n)
	}

	// Committed: exactly one job, and the outcome says so.
	for i := 0; i < 2; i++ {
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := BillingPaymentOutcome{CancelSubscriptionID: subID}
		if err := store.commitWithCancel(ctx, tx, "vendor-test", &out); err != nil {
			t.Fatal(err)
		}
		if !out.CancelQueued {
			t.Fatal("CancelQueued not set")
		}
	}
	if n := count(); n != 1 {
		t.Fatalf("cancel jobs after two commits = %d, want 1", n)
	}

	// Nothing to cancel: nothing queued.
	tx, err = store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out BillingPaymentOutcome
	if err := store.commitWithCancel(ctx, tx, "vendor-test", &out); err != nil || out.CancelQueued {
		t.Fatalf("empty outcome: queued=%v err=%v", out.CancelQueued, err)
	}
}

func cancelArgs(subID string) bgjobs.PayHereCancelSubscription {
	return bgjobs.PayHereCancelSubscription{SubscriptionID: subID, VendorID: "vendor-test"}
}

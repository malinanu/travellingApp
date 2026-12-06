package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// testStore opens and migrates the test database (SPOTTO_TEST_DATABASE_URL,
// or the local default). Without one the test is skipped, unless
// SPOTTO_REQUIRE_DB=1.
func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("SPOTTO_TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://postgres:admin123@localhost:5432/spotto?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	store, err := Connect(ctx, url)
	if err != nil {
		if os.Getenv("SPOTTO_REQUIRE_DB") == "1" {
			t.Fatalf("SPOTTO_REQUIRE_DB=1 but the test database is unreachable: %v", err)
		}
		t.Skipf("skipping: no local postgres available: %v", err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store
}

// A job moves pending → processing on claim, goes back to pending with a
// retry, and only the requeue of a finished job starts it over. The claim is
// scoped to this test's link, so other pending rows in a shared database
// neither get in the way nor get touched.
func TestExtractionQueue(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	url := fmt.Sprintf("https://www.instagram.com/reel/test%d/", time.Now().UnixNano())
	if err := store.EnsureLinkExtraction(ctx, url, "instagram"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM link_extractions WHERE canonical_url=$1`, url)
	})

	claimed, err := store.claimPendingExtraction(ctx, url)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if claimed.CanonicalURL != url || claimed.Status != domain.ExtractionProcessing || claimed.Attempts != 1 {
		t.Fatalf("claimed = %+v", claimed)
	}
	if again, err := store.claimPendingExtraction(ctx, url); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a processing job was claimed again: %+v, %v", again, err)
	}

	if err := store.RetryExtractionLater(ctx, url, "can't open", time.Hour); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.LinkExtraction(ctx, url); e.Status != domain.ExtractionPending || e.Error != "can't open" {
		t.Errorf("after retry later = %+v", e)
	}

	done := domain.LinkExtraction{CanonicalURL: url, Status: domain.ExtractionFailed, Error: "can't open"}
	if err := store.FinishExtraction(ctx, done); err != nil {
		t.Fatal(err)
	}
	if err := store.RequeueExtraction(ctx, url); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.LinkExtraction(ctx, url); e.Status != domain.ExtractionPending || e.Error != "" || e.Attempts != 0 {
		t.Errorf("after requeue = %+v", e)
	}
}

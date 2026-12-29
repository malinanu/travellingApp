// Command worker runs Spotto's background jobs: every periodic sweep and
// every job the API queues (emails, pushes, gateway calls), on River
// (internal/bgjobs, internal/http/river_jobs.go), plus the Kafka outbox
// relay when KAFKA_BROKERS is set. The API never runs jobs itself.
//
// Any number of replicas can run: River elects one leader to schedule the
// periodic tasks, each task runs at most once at a time, and queued jobs
// are locked to the worker that picked them.
package main

import (
	"context"
	"github.com/spotto/server/internal/observability"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/events"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

func main() {
	// Mask secrets and contact details in every log line, and stamp lines
	// with UTC microsecond times (internal/observability/redact.go).
	observability.InstallLogRedaction(os.Stderr)
	cfg := config.Load()
	config.MustPassProductionCheck(cfg, config.BinaryWorker)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := postgres.ConnectWithTimeouts(ctx, cfg.DatabaseURL, postgres.WorkerTimeouts())
	if err != nil {
		log.Fatalf("startup: can't connect to the database (check DATABASE_URL): %v", err)
	}
	defer store.Close()
	// Safe alongside the API's own migrate at boot (one advisory lock), and
	// it means the worker never starts against a schema without River's
	// tables, whichever process starts first.
	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("startup: database migration failed: %v", err)
	}

	cats, err := store.GetVendorCategories(ctx)
	if err != nil {
		log.Fatalf("startup: load vendor categories: %v", err)
	}
	domain.InitVendorCategories(cats)
	if segs, err := store.GetVendorSegments(ctx); err != nil {
		log.Printf("load vendor segments (using built-in segment rules): %v", err)
	} else {
		domain.InitVendorSegments(segs)
	}

	srv := httpapi.New(store, auth.NewTokens(cfg.JWTSecret), cfg)
	go srv.KeepTaxonomyListsFresh(ctx) // admin-edited interests and vibe tags (taxonomy_lists.go)
	jobs, err := srv.NewWorkerClient()
	if err != nil {
		log.Fatalf("startup: create River job client: %v", err)
	}
	if err := jobs.Start(ctx); err != nil {
		log.Fatalf("startup: start River job workers: %v", err)
	}
	go srv.WatchJobSettings(ctx, jobs) // admin pause/interval changes, no redeploy

	var wg sync.WaitGroup
	pub := events.NewPublisher(events.Config{
		Brokers:  cfg.KafkaBrokers,
		ClientID: cfg.KafkaClientID,
	})
	defer pub.Close()
	if len(cfg.KafkaBrokers) > 0 {
		relay := events.NewRelay(store, pub)
		wg.Add(1)
		go func() {
			defer wg.Done()
			relay.Start(ctx)
		}()
		log.Printf("worker: outbox relay enabled (brokers=%v)", cfg.KafkaBrokers)
	} else {
		log.Printf("worker: outbox relay disabled (KAFKA_BROKERS unset); pending outbox events older than a week are pruned")
	}

	log.Printf("spotto worker running")
	<-ctx.Done()
	log.Printf("shutdown signal received, finishing running jobs...")

	// Let running jobs finish; past the deadline, cancel them. A cancelled
	// job is retried later by whichever worker is still up.
	softCtx, softCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer softCancel()
	if err := jobs.Stop(softCtx); err != nil {
		log.Printf("river: running jobs didn't finish in time, cancelling them: %v", err)
		hardCtx, hardCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer hardCancel()
		if err := jobs.StopAndCancel(hardCtx); err != nil {
			log.Printf("river: stop and cancel: %v", err)
		}
	}
	wg.Wait()
	log.Printf("spotto worker stopped")
}

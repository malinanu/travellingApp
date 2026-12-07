// Command api runs the Spotto HTTP server.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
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
	"github.com/spotto/server/internal/seed"
	"github.com/spotto/server/internal/store/postgres"
)

func main() {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	if cfg.AdminEmail != "" {
		if err := seed.EnsureAdmin(ctx, store, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			log.Fatalf("ensure admin account: %v", err)
		}
		log.Printf("admin account %s is ready", cfg.AdminEmail)
	}
	// The demo and import logins are public knowledge (README, public
	// dataset), so production never lets them in, even on a DB that was
	// seeded once.
	if cfg.IsProduction() {
		n, err := seed.LockDemoAccounts(ctx, store, cfg.AdminEmail)
		if err != nil {
			log.Fatalf("lock demo accounts: %v", err)
		}
		if n > 0 {
			log.Printf("production: locked %d demo/import accounts", n)
		}
	}

	// Make sure the full category taxonomy exists (insert-only, never
	// overwrites admin edits), then load it into the in-memory cache.
	if added, err := store.EnsureVendorCategories(ctx, seed.InitialCategories); err != nil {
		log.Fatalf("ensure vendor categories: %v", err)
	} else if added > 0 {
		log.Printf("added %d missing vendor categories", added)
	}
	cats, err := store.GetVendorCategories(ctx)
	if err != nil {
		log.Fatalf("failed to load vendor categories: %v", err)
	}
	domain.InitVendorCategories(cats)
	// Businesses still under the catch-all "uncategorized" category get
	// their real one from their map place (a no-op once they're fixed).
	if n, err := store.RecategorizeUncategorizedVendors(ctx); err != nil {
		log.Printf("recategorize uncategorized vendors: %v", err)
	} else if n > 0 {
		log.Printf("moved %d businesses out of \"uncategorized\" into their real category", n)
	}

	// Imported businesses were named "<place> Vendor"; they get the plain
	// place name (a no-op once renamed).
	if n, err := store.DropImportedVendorNameSuffix(ctx); err != nil {
		log.Printf("drop imported vendor name suffix: %v", err)
	} else if n > 0 {
		log.Printf("renamed %d imported businesses to their place name", n)
	}

	srv := httpapi.New(store, auth.NewTokens(cfg.JWTSecret), cfg)

	var wg sync.WaitGroup
	startWorker := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}

	startWorker(srv.StartHolidayScheduler)
	startWorker(srv.StartWeatherScheduler)
	startWorker(srv.StartBRCertScheduler)
	startWorker(srv.StartBookingReminderScheduler)
	startWorker(srv.StartBookingHoldScheduler)
	startWorker(srv.StartOfferScheduler)
	startWorker(srv.StartPlaceHoursScheduler)
	startWorker(srv.StartPayoutScheduler)
	startWorker(srv.StartVendorReportScheduler)
	startWorker(srv.StartBillingScheduler)
	startWorker(srv.StartHousekeepingScheduler)
	startWorker(srv.StartPresencePruner)
	startWorker(srv.StartThumbnailWorker)
	startWorker(srv.StartEmbeddingWorker)
	startWorker(srv.StartInspirationWorker)

	pub := events.NewPublisher(events.Config{
		Brokers:  cfg.KafkaBrokers,
		ClientID: cfg.KafkaClientID,
	})
	defer pub.Close()
	if len(cfg.KafkaBrokers) > 0 {
		relay := events.NewRelay(store, pub)
		startWorker(relay.Start)
		log.Printf("outbox relay enabled (brokers=%v)", cfg.KafkaBrokers)
	} else {
		log.Printf("outbox relay disabled (KAFKA_BROKERS unset)")
	}

	// Explicit timeouts rather than the zero-value (unbounded) defaults —
	// ReadHeaderTimeout guards against slow-header (slowloris-style)
	// connections, ReadTimeout/WriteTimeout bound the rest of a request's
	// lifecycle. Uploads go straight to R2 via presigned URLs rather than
	// streaming through this server, so 30s is generous, not tight.
	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Router(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("spotto api listening on :%s", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			log.Fatalf("http server: %v", err)
		}
	case <-ctx.Done():
		log.Printf("shutdown signal received, draining HTTP server and background workers...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("http server shutdown: %v", err)
	}
	if err := srv.Jobs.Shutdown(shutdownCtx); err != nil {
		log.Printf("jobs queue shutdown: %v", err)
	}

	workersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(workersDone)
	}()
	select {
	case <-workersDone:
		log.Printf("graceful shutdown complete")
	case <-shutdownCtx.Done():
		log.Printf("graceful shutdown timed out waiting for background workers")
	}
}

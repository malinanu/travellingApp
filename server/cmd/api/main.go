// Command api runs the Spotto HTTP server.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/seed"
	"github.com/spotto/server/internal/store/postgres"
)

func main() {
	// Mask secrets and contact details in every log line, and stamp lines
	// with UTC microsecond times (internal/observability/redact.go).
	observability.InstallLogRedaction(os.Stderr)
	cfg := config.Load()
	config.MustPassProductionCheck(cfg, config.BinaryAPI)
	flushSentry := observability.InitSentry(observability.SentryConfig{
		DSN: cfg.SentryDSN, Environment: cfg.SentryEnvironment, TracesSampleRate: cfg.SentryTracesSampleRate,
	})
	defer flushSentry()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := postgres.ConnectWithTimeouts(ctx, cfg.DatabaseURL, postgres.APITimeouts())
	if err != nil {
		log.Fatalf("startup: can't connect to the database (check DATABASE_URL): %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("startup: database migration failed: %v", err)
	}

	if cfg.AdminEmail != "" {
		if err := seed.EnsureAdmin(ctx, store, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			log.Fatalf("startup: ensure admin account (ADMIN_EMAIL=%s): %v", observability.MaskEmail(cfg.AdminEmail), err)
		}
		log.Printf("admin account %s is ready", observability.MaskEmail(cfg.AdminEmail))
	}
	// The demo and import logins are public knowledge (README, public
	// dataset), so production never lets them in, even on a DB that was
	// seeded once.
	if cfg.IsProduction() {
		n, err := seed.LockDemoAccounts(ctx, store, cfg.AdminEmail)
		if err != nil {
			log.Fatalf("startup: lock demo accounts: %v", err)
		}
		if n > 0 {
			log.Printf("production: locked %d demo/import accounts", n)
		}
	}

	// Make sure the full category taxonomy exists (insert-only, never
	// overwrites admin edits), then load it into the in-memory cache.
	if added, err := store.EnsureVendorCategories(ctx, seed.InitialCategories); err != nil {
		log.Fatalf("startup: ensure vendor categories: %v", err)
	} else if added > 0 {
		log.Printf("added %d missing vendor categories", added)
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

	// The API runs no background jobs: it only queues them (srv.River is an
	// insert-only client), and cmd/worker works them. The Kafka outbox relay
	// runs in the worker too.
	if os.Getenv("DISABLE_WORKERS") != "" {
		log.Printf("DISABLE_WORKERS is no longer used: the API never runs background jobs, run cmd/worker")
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
			log.Fatalf("http server on :%s stopped: %v", cfg.Port, err)
		}
	case <-ctx.Done():
		log.Printf("shutdown signal received, draining HTTP server...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("http server shutdown: %v", err)
	}
	log.Printf("graceful shutdown complete")
}

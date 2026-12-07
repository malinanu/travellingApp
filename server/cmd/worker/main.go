// Command worker runs Spotto's background schedulers and async workers
// independently of the HTTP API server for horizontal scaling.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/events"
	httpapi "github.com/spotto/server/internal/http"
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

	cats, err := store.GetVendorCategories(ctx)
	if err != nil {
		log.Fatalf("failed to load vendor categories: %v", err)
	}
	domain.InitVendorCategories(cats)

	srv := httpapi.New(store, auth.NewTokens(cfg.JWTSecret), cfg)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		srv.StartWorkers(ctx)
	}()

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
	}

	log.Printf("spotto worker running")
	<-ctx.Done()
	wg.Wait()
	log.Printf("spotto worker stopped")
}

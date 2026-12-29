package events

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/spotto/server/internal/domain"
)

// RelayStore is the Postgres outbox persistence interface used by Relay.
type RelayStore interface {
	ClaimPendingOutboxEvents(ctx context.Context, limit int) ([]domain.OutboxEvent, error)
	MarkOutboxPublished(ctx context.Context, id string) error
	MarkOutboxFailed(ctx context.Context, id, errMsg string, maxAttempts int) error
}

// Relay polls outbox_events and publishes pending domain events to Kafka.
type Relay struct {
	store        RelayStore
	pub          Publisher
	pollInterval time.Duration
	batchSize    int
	maxAttempts  int
}

// RelayOption customizes Relay behavior.
type RelayOption func(*Relay)

func WithPollInterval(d time.Duration) RelayOption {
	return func(r *Relay) {
		if d > 0 {
			r.pollInterval = d
		}
	}
}

func WithBatchSize(n int) RelayOption {
	return func(r *Relay) {
		if n > 0 {
			r.batchSize = n
		}
	}
}

func WithMaxAttempts(n int) RelayOption {
	return func(r *Relay) {
		if n > 0 {
			r.maxAttempts = n
		}
	}
}

// NewRelay constructs an outbox relay with sensible defaults (2s poll, batch 50, 10 max attempts).
func NewRelay(store RelayStore, pub Publisher, opts ...RelayOption) *Relay {
	r := &Relay{
		store:        store,
		pub:          pub,
		pollInterval: 2 * time.Second,
		batchSize:    50,
		maxAttempts:  10,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// RunOnce claims one batch of pending outbox events and publishes each to the
// configured Publisher, marking rows published or failed with backoff.
func (r *Relay) RunOnce(ctx context.Context) (published int, failed int, err error) {
	batch, err := r.store.ClaimPendingOutboxEvents(ctx, r.batchSize)
	if err != nil {
		return 0, 0, fmt.Errorf("claim pending outbox events: %w", err)
	}
	for _, ev := range batch {
		if ctx.Err() != nil {
			return published, failed, ctx.Err()
		}
		if err := r.pub.Publish(ctx, ev.Topic, ev.EventKey, ev.Payload); err != nil {
			failed++
			if markErr := r.store.MarkOutboxFailed(ctx, ev.ID, err.Error(), r.maxAttempts); markErr != nil {
				log.Printf("outbox relay: publish of event %s (topic=%s) failed (%v), and marking it failed also failed: %v", ev.ID, ev.Topic, err, markErr)
			}
			continue
		}
		if markErr := r.store.MarkOutboxPublished(ctx, ev.ID); markErr != nil {
			log.Printf("outbox relay: event %s (topic=%s) published but marking it published failed (it may be sent again): %v", ev.ID, ev.Topic, markErr)
			continue
		}
		published++
	}
	return published, failed, nil
}

// Start runs the outbox relay loop until ctx is cancelled.
func (r *Relay) Start(ctx context.Context) {
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()
	for {
		for {
			if ctx.Err() != nil {
				return
			}
			pub, fail, err := r.RunOnce(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("outbox relay: %v", err)
				}
				break
			}
			// If we processed a full batch without failures, drain immediately.
			if pub+fail < r.batchSize || fail > 0 {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

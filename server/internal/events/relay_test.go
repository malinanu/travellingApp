package events

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

type mockRelayStore struct {
	mu        sync.Mutex
	pending   []domain.OutboxEvent
	published []string
	failed    map[string]string
	claimErr  error
}

func newMockRelayStore(events ...domain.OutboxEvent) *mockRelayStore {
	return &mockRelayStore{
		pending: events,
		failed:  make(map[string]string),
	}
}

func (m *mockRelayStore) ClaimPendingOutboxEvents(_ context.Context, limit int) ([]domain.OutboxEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimErr != nil {
		return nil, m.claimErr
	}
	if len(m.pending) == 0 {
		return nil, nil
	}
	if limit > len(m.pending) {
		limit = len(m.pending)
	}
	batch := append([]domain.OutboxEvent(nil), m.pending[:limit]...)
	m.pending = m.pending[limit:]
	return batch, nil
}

func (m *mockRelayStore) MarkOutboxPublished(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.published = append(m.published, id)
	return nil
}

func (m *mockRelayStore) MarkOutboxFailed(_ context.Context, id, errMsg string, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failed[id] = errMsg
	return nil
}

type mockPublisher struct {
	mu      sync.Mutex
	sent    []string
	failFor map[string]error
	closed  bool
}

func (m *mockPublisher) Publish(_ context.Context, topic, key string, _ []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err, ok := m.failFor[key]; ok {
		return err
	}
	m.sent = append(m.sent, topic+":"+key)
	return nil
}

func (m *mockPublisher) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func TestNewPublisher_NoopWhenUnset(t *testing.T) {
	pub := NewPublisher(Config{})
	if _, ok := pub.(NoopPublisher); !ok {
		t.Fatalf("expected NoopPublisher when Brokers is empty, got %T", pub)
	}
	if err := pub.Publish(context.Background(), "spotto.bookings", "k1", []byte(`{}`)); err != nil {
		t.Fatalf("NoopPublisher.Publish: %v", err)
	}
	if err := pub.Close(); err != nil {
		t.Fatalf("NoopPublisher.Close: %v", err)
	}
}

func TestRelay_RunOnce_SuccessAndPartialFailure(t *testing.T) {
	store := newMockRelayStore(
		domain.OutboxEvent{ID: "evt_1", Topic: domain.TopicBookings, EventKey: "b1", Payload: json.RawMessage(`{"id":"b1"}`)},
		domain.OutboxEvent{ID: "evt_2", Topic: domain.TopicBilling, EventKey: "bad", Payload: json.RawMessage(`{"id":"v1"}`)},
		domain.OutboxEvent{ID: "evt_3", Topic: domain.TopicAnalytics, EventKey: "p1", Payload: json.RawMessage(`{"id":"p1"}`)},
	)
	pub := &mockPublisher{failFor: map[string]error{"bad": errors.New("broker down")}}
	relay := NewRelay(store, pub, WithBatchSize(10), WithMaxAttempts(5))

	published, failed, err := relay.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if published != 2 || failed != 1 {
		t.Fatalf("got published=%d failed=%d, want 2 and 1", published, failed)
	}
	if len(store.published) != 2 || store.published[0] != "evt_1" || store.published[1] != "evt_3" {
		t.Fatalf("unexpected published IDs: %v", store.published)
	}
	if store.failed["evt_2"] != "broker down" {
		t.Fatalf("expected evt_2 failure recorded, got %v", store.failed)
	}
}

func TestRelay_StartStopsOnContextCancel(t *testing.T) {
	store := newMockRelayStore(
		domain.OutboxEvent{ID: "evt_1", Topic: domain.TopicBookings, EventKey: "b1", Payload: json.RawMessage(`{}`)},
	)
	pub := &mockPublisher{}
	relay := NewRelay(store, pub, WithPollInterval(10*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		relay.Start(ctx)
		close(done)
	}()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		store.mu.Lock()
		n := len(store.published)
		store.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Relay.Start did not exit on context cancel")
	}
}

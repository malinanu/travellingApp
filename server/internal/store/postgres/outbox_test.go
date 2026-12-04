package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestOutboxBackoff(t *testing.T) {
	cases := []struct {
		attempts int
		want     time.Duration
	}{
		{0, 5 * time.Second},
		{1, 5 * time.Second},
		{2, 10 * time.Second},
		{3, 20 * time.Second},
		{4, 40 * time.Second},
		{10, 15 * time.Minute},
		{99, 15 * time.Minute},
	}
	for _, tc := range cases {
		if got := OutboxBackoff(tc.attempts); got != tc.want {
			t.Errorf("OutboxBackoff(%d) = %v, want %v", tc.attempts, got, tc.want)
		}
	}
}

func TestBuildEventPayload(t *testing.T) {
	raw, err := BuildEventPayload("evt_123", "booking.created", map[string]any{
		"bookingId": "bk_1",
		"amount":    2500,
	})
	if err != nil {
		t.Fatalf("BuildEventPayload: %v", err)
	}
	var env domain.EventEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.ID != "evt_123" || env.Type != "booking.created" || env.Source != "spotto-api" {
		t.Fatalf("unexpected envelope metadata: %+v", env)
	}
	if env.OccurredAt.IsZero() {
		t.Fatal("expected non-zero OccurredAt")
	}
}

func TestInsertOutboxEvent_RequiresTopic(t *testing.T) {
	if _, err := insertOutboxEvent(context.Background(), nil, "", "k", "t", nil); err == nil {
		t.Fatal("expected error for empty topic")
	}
}

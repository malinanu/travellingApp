package domain

import (
	"encoding/json"
	"time"
)

const (
	TopicBookings  = "spotto.bookings"
	TopicBilling   = "spotto.billing"
	TopicAnalytics = "spotto.analytics"
)

const (
	OutboxPending   = "pending"
	OutboxPublished = "published"
	OutboxFailed    = "failed"
)

// OutboxEvent is a durable domain event persisted in Postgres inside the
// same transaction as the state change it describes, then asynchronously
// relayed to Kafka/Redpanda.
type OutboxEvent struct {
	ID            string          `json:"id"`
	Topic         string          `json:"topic"`
	EventKey      string          `json:"eventKey"`
	Payload       json.RawMessage `json:"payload"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	NextAttemptAt time.Time       `json:"nextAttemptAt"`
	CreatedAt     time.Time       `json:"createdAt"`
	PublishedAt   *time.Time      `json:"publishedAt,omitempty"`
	LastError     string          `json:"lastError,omitempty"`
}

// EventEnvelope is the canonical JSON payload published to Kafka topics.
type EventEnvelope struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Source     string    `json:"source"`
	OccurredAt time.Time `json:"occurredAt"`
	Data       any       `json:"data"`
}

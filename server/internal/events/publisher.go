// Package events provides a Kafka-compatible event publisher, consumer, and
// transactional outbox relay configured via KAFKA_BROKERS.
//
// When KAFKA_BROKERS is unset, NewPublisher returns a NoopPublisher so
// deployments without a broker continue working uninterrupted.
package events

import (
	"context"
	"strings"
	"time"
)

// Publisher publishes keyed event payloads to a topic.
type Publisher interface {
	Publish(ctx context.Context, topic, key string, value []byte) error
	Close() error
}

// Config configures the Kafka/Redpanda publisher and consumer.
type Config struct {
	Brokers        []string
	ClientID       string
	DialTimeout    time.Duration
	RequestTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if c.ClientID == "" {
		c.ClientID = "spotto-api"
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 5 * time.Second
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 10 * time.Second
	}
	var cleaned []string
	for _, b := range c.Brokers {
		if t := strings.TrimSpace(b); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	c.Brokers = cleaned
	return c
}

// NoopPublisher is a safe no-op Publisher used when KAFKA_BROKERS is unset.
type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, string, string, []byte) error { return nil }
func (NoopPublisher) Close() error                                          { return nil }

// NewPublisher returns a KafkaPublisher if cfg.Brokers is non-empty, or a
// NoopPublisher otherwise.
func NewPublisher(cfg Config) Publisher {
	cfg = cfg.withDefaults()
	if len(cfg.Brokers) == 0 {
		return NoopPublisher{}
	}
	return newKafkaPublisher(cfg)
}

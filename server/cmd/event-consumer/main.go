// Command event-consumer is a standalone example microservice that subscribes
// to Spotto's Kafka/Redpanda domain event topics (spotto.bookings,
// spotto.billing, spotto.analytics) without modifying or redeploying the API.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/events"
)

func main() {
	brokers := splitCSV(getenv("KAFKA_BROKERS", "localhost:19092"))
	clientID := getenv("KAFKA_CLIENT_ID", "spotto-event-consumer")
	topics := splitCSV(getenv("KAFKA_TOPICS", strings.Join([]string{
		domain.TopicBookings,
		domain.TopicBilling,
		domain.TopicAnalytics,
	}, ",")))
	fromBeginning := strings.EqualFold(getenv("KAFKA_FROM_BEGINNING", "false"), "true")

	consumer, err := events.NewConsumer(events.Config{
		Brokers:  brokers,
		ClientID: clientID,
	}, topics, fromBeginning)
	if err != nil {
		log.Fatalf("consumer init: %v", err)
	}
	defer consumer.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("event-consumer listening on brokers=%v topics=%v (fromBeginning=%v)", brokers, topics, fromBeginning)
	for ctx.Err() == nil {
		recs, err := consumer.Poll(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			log.Printf("poll error: %v", err)
			select {
			case <-ctx.Done():
				break
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if len(recs) == 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		for _, rec := range recs {
			var env domain.EventEnvelope
			if err := json.Unmarshal(rec.Value, &env); err == nil && env.Type != "" {
				log.Printf("[%s p=%d off=%d] key=%s type=%s id=%s",
					rec.Topic, rec.Partition, rec.Offset, string(rec.Key), env.Type, env.ID)
			} else {
				log.Printf("[%s p=%d off=%d] key=%s payload=%s",
					rec.Topic, rec.Partition, rec.Offset, string(rec.Key), string(rec.Value))
			}
		}
	}
	log.Printf("event-consumer stopped")
}

func getenv(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"
)

const (
	outboxRetentionInterval = time.Hour
	// outboxPublishedRetention keeps published events this long for debugging.
	outboxPublishedRetention = 7 * 24 * time.Hour
	// outboxFailedRetention keeps events that ran out of retries long enough
	// for an admin to see and requeue them.
	outboxFailedRetention = 30 * 24 * time.Hour
	// outboxUnrelayedRetention applies only when no relay runs (KAFKA_BROKERS
	// unset): nothing will publish those rows, so they'd otherwise grow by
	// one per domain event forever. A week covers switching a relay on.
	outboxUnrelayedRetention = 7 * 24 * time.Hour
)

// RunOutboxRetention prunes the transactional outbox at now. Exported for
// tests.
func (s *Server) RunOutboxRetention(ctx context.Context, now time.Time) error {
	var unrelayed time.Time
	if !s.OutboxRelay {
		unrelayed = now.Add(-outboxUnrelayedRetention)
	}
	res, err := s.Store.PruneOutbox(ctx,
		now.Add(-outboxPublishedRetention),
		now.Add(-outboxFailedRetention),
		unrelayed)
	if err != nil {
		return err
	}
	if res.Published+res.Failed+res.Unrelayed > 0 {
		log.Printf("outbox retention: pruned %d published, %d failed, %d never relayed",
			res.Published, res.Failed, res.Unrelayed)
	}
	return nil
}

// handleAdminOutbox reports the outbox: counts per status, whether a relay
// publishes it, and the newest failed events (without payloads).
func (s *Server) handleAdminOutbox(w http.ResponseWriter, r *http.Request) {
	stats, err := s.Store.OutboxStats(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	failed, err := s.Store.FailedOutboxEvents(r.Context(), 50)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"relayEnabled": s.OutboxRelay,
		"counts":       stats,
		"failed":       failed,
		"retention": map[string]any{
			"publishedDays": int(outboxPublishedRetention / (24 * time.Hour)),
			"failedDays":    int(outboxFailedRetention / (24 * time.Hour)),
			"unrelayedDays": int(outboxUnrelayedRetention / (24 * time.Hour)),
		},
	})
}

// handleAdminOutboxRequeue moves failed events back to pending. Body
// {"ids": [...]} requeues those; an empty body or list requeues all.
func (s *Server) handleAdminOutboxRequeue(w http.ResponseWriter, r *http.Request) {
	if !s.OutboxRelay {
		writeErr(w, http.StatusConflict, "No outbox relay is running on this server, so requeued events would never be published.") // KAFKA_BROKERS is unset
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "The request body isn't valid JSON.")
		return
	}
	if len(req.IDs) > 500 {
		writeErr(w, http.StatusBadRequest, "Requeue at most 500 events at a time, or send none to requeue every failed event.")
		return
	}
	n, err := s.Store.RequeueFailedOutbox(r.Context(), req.IDs)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "outbox.requeue", "outbox", "failed", map[string]any{
		"ids": req.IDs, "requeued": n,
	})
	writeJSON(w, http.StatusOK, map[string]any{"requeued": n})
}

// Admin permissions for background jobs and the outbox.
const (
	PermJobsView   = "jobs.view"
	PermJobsManage = "jobs.manage"
)

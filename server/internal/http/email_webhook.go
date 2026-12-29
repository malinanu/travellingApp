package httpapi

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

// resendEventStatus maps a Resend event type to an email log status.
// Opens and clicks aren't tracked.
var resendEventStatus = map[string]string{
	"email.sent":             postgres.EmailSent,
	"email.delivered":        postgres.EmailDelivered,
	"email.delivery_delayed": postgres.EmailDeliveryDelayed,
	"email.bounced":          postgres.EmailBounced,
	"email.complained":       postgres.EmailComplained,
	"email.failed":           postgres.EmailFailed,
}

const maxResendWebhookBody = 256 << 10

// handleResendWebhook records Resend's delivery events (POST
// /webhooks/resend). Every request must carry a valid Svix signature made
// with RESEND_WEBHOOK_SECRET. A hard bounce or a spam complaint puts the
// address on the suppression list, even for mail this log doesn't know.
// A 5xx makes Resend retry, so it's only returned when the database fails.
func (s *Server) handleResendWebhook(w http.ResponseWriter, r *http.Request) {
	if s.ResendWebhookSecret == "" {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxResendWebhookBody))
	if err != nil {
		log.Printf("resend webhook: read body from %s: %v", clientIP(r), err)
		writeErr(w, http.StatusRequestEntityTooLarge, "The webhook body is too large or couldn't be read.")
		return
	}
	if err := mail.VerifyWebhook(s.ResendWebhookSecret, r.Header, body, time.Now()); err != nil {
		log.Printf("resend webhook: rejected from %s: %v", clientIP(r), err)
		writeErr(w, http.StatusUnauthorized, "The webhook signature is missing or doesn't match.")
		return
	}
	ev, err := mail.ParseWebhookEvent(body)
	if err != nil {
		log.Printf("resend webhook: unreadable event (%d bytes): %v", len(body), err)
		writeErr(w, http.StatusBadRequest, "The webhook event couldn't be read.")
		return
	}
	ctx := r.Context()
	if status, ok := resendEventStatus[ev.Type]; ok && ev.Data.EmailID != "" {
		found, err := s.Store.ApplyEmailEvent(ctx, ev.Data.EmailID, status, ev.Detail(), ev.CreatedAt)
		if err != nil {
			log.Printf("resend webhook: record %s for provider_email_id=%s: %v", ev.Type, ev.Data.EmailID, err)
			writeErr(w, http.StatusInternalServerError, "We couldn't record this event. Please retry.")
			return
		}
		if !found {
			log.Printf("resend webhook: %s for provider_email_id=%s, which isn't in the email log", ev.Type, ev.Data.EmailID)
		}
	}
	reason := ""
	switch {
	case ev.PermanentBounce():
		reason = postgres.SuppressHardBounce
	case ev.Type == "email.complained":
		reason = postgres.SuppressComplaint
	}
	if reason != "" {
		for _, to := range ev.Data.To {
			if err := s.Store.AddEmailSuppression(ctx, to, reason, "resend_webhook", ev.Detail(), ""); err != nil {
				log.Printf("resend webhook: add %s to suppression list (reason=%s): %v", observability.MaskEmail(to), reason, err)
				writeErr(w, http.StatusInternalServerError, "We couldn't record this suppression. Please retry.")
				return
			}
			log.Printf("email: suppressed %s (reason=%s)", observability.MaskEmail(to), reason)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Email log retention: bodies hold reset links and personal details, so
// they go after 30 days; the row (who, what, when, outcome) stays a year.
const (
	emailBodyRetention = 30 * 24 * time.Hour
	emailRowRetention  = 365 * 24 * time.Hour
)

func (s *Server) runEmailRetention(ctx context.Context) error {
	cleared, deleted, err := s.Store.PruneEmailLog(ctx, emailBodyRetention, emailRowRetention)
	if err != nil {
		return fmt.Errorf("email retention: %w", err)
	}
	if cleared > 0 || deleted > 0 {
		log.Printf("email retention: cleared %d bodies, deleted %d old log rows", cleared, deleted)
	}
	return nil
}

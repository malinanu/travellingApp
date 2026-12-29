package httpapi

// Payment notifications turned away before anything was applied are logged
// as one structured line ("webhook rejected ...", for log alerts) and kept
// in payment_webhook_rejections for finance to read in admin. A burst of
// junk requests can't flood the table: past the limiter, rejections are
// only logged.

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/time/rate"

	"github.com/spotto/server/internal/store/postgres"
)

// Endpoints a rejection can come from.
const (
	webhookBookings  = "bookings"
	webhookBilling   = "billing"
	webhookPurchases = "purchases"
)

// Reasons a notification is turned away.
const (
	rejectBadSignature   = "bad_signature"
	rejectBadRequest     = "bad_request"
	rejectUnknownGateway = "unknown_gateway"
	rejectUnverified     = "verify_failed"
	rejectUnknownOrder   = "unknown_order"
	rejectAmountMismatch = "amount_mismatch"
)

// webhookRejectionRetention is how long rejections are kept.
const webhookRejectionRetention = 90 * 24 * time.Hour

// webhookRejectionStore: one row a second on average, bursts of 60.
var webhookRejectionStore = rate.NewLimiter(rate.Every(time.Second), 60)

// recordWebhookRejection logs a rejected notification and, within the
// limiter, stores it. orderRef and detail are whatever the request claimed,
// never trusted beyond display.
func (s *Server) recordWebhookRejection(r *http.Request, endpoint, gateway, reason, orderRef string, detail error) {
	msg := ""
	if detail != nil {
		msg = detail.Error()
	}
	noteWebhookRejected(r, reason, orderRef, msg)
	ip := clientIP(r)
	log.Printf("webhook rejected endpoint=%s gateway=%s reason=%s order=%q ip=%s detail=%q",
		endpoint, gateway, reason, orderRef, ip, msg)
	if s.Store == nil || !webhookRejectionStore.Allow() {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	if err := s.Store.RecordWebhookRejection(ctx, postgres.WebhookRejection{
		Endpoint: endpoint, Gateway: gateway, Reason: reason, Detail: msg, OrderRef: orderRef, RemoteIP: ip,
	}); err != nil {
		log.Printf("webhook rejected: save rejection row failed (endpoint=%s gateway=%s reason=%s): %v", endpoint, gateway, reason, err)
	}
}

// notifyOrderRef is the order id a form-encoded notification claims, if
// its form was read (PayHere and the test gateway post forms; PayPal's
// JSON body isn't kept once verified).
func notifyOrderRef(r *http.Request) string {
	if r.PostForm == nil {
		return ""
	}
	return r.PostForm.Get("order_id")
}

// handleAdminWebhookRejections lists rejected payment notifications from
// the last ?days (default 7, at most 90), newest first, with counts.
func (s *Server) handleAdminWebhookRejections(w http.ResponseWriter, r *http.Request) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	list, counts, err := s.Store.WebhookRejections(r.Context(), since, 200)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "rejections": list, "counts": counts})
}

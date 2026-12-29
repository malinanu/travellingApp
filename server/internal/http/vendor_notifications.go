package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
)

// vendorNotificationTime is the display time of a vendor notification, in
// Sri Lankan time whatever the server's clock zone.
func vendorNotificationTime(t time.Time) string {
	return inSriLanka(t).Format("Jan 2, 3:04 PM")
}

// newVendorNotification fills in the shared fields of a vendor notification
// happening now.
func newVendorNotification(icon, tone, title, sub string) domain.VendorNotification {
	now := time.Now()
	return domain.VendorNotification{
		ID:        "vnotif_" + randomHex(8),
		Icon:      icon,
		Tone:      tone,
		Title:     title,
		Sub:       sub,
		Time:      vendorNotificationTime(now),
		Unread:    true,
		CreatedAt: &now,
	}
}

// TriggerClaimNotification emits a notification when an offer is claimed.
func (s *Server) TriggerClaimNotification(ctx context.Context, vendorID, travellerName, offerTitle string) error {
	n := newVendorNotification("Ticket", "teal", "New offer claim!", fmt.Sprintf("%s claimed: %s", travellerName, offerTitle))
	if err := s.Store.UpsertVendorNotification(ctx, vendorID, n); err != nil {
		return fmt.Errorf("save claim notification for vendor %s: %w", vendorID, err)
	}
	s.dispatchVendorPush(ctx, vendorID, bgjobs.PushPrefRedemptions, n.Title, n.Sub, map[string]string{"type": "claim"})
	return nil
}

// TriggerReviewNotification emits a notification when a new review is posted.
func (s *Server) TriggerReviewNotification(ctx context.Context, vendorID, travellerName string, rating int) error {
	n := newVendorNotification("Star", "sun", fmt.Sprintf("New %d-star review", rating), fmt.Sprintf("%s left a %d-star rating.", travellerName, rating))
	if err := s.Store.UpsertVendorNotification(ctx, vendorID, n); err != nil {
		return fmt.Errorf("save review notification for vendor %s: %w", vendorID, err)
	}
	s.dispatchVendorPush(ctx, vendorID, bgjobs.PushPrefReviews, n.Title, n.Sub, map[string]string{"type": "review"})
	return nil
}

// TriggerOfferLimitNotification emits an alert when an offer reaches its claim limit.
func (s *Server) TriggerOfferLimitNotification(ctx context.Context, vendorID, offerTitle string) error {
	n := newVendorNotification("Zap", "coral", "Offer claim limit reached", fmt.Sprintf("'%s' has reached its claim limit.", offerTitle))
	if err := s.Store.UpsertVendorNotification(ctx, vendorID, n); err != nil {
		return fmt.Errorf("save offer-limit notification for vendor %s: %w", vendorID, err)
	}
	s.dispatchVendorPush(ctx, vendorID, bgjobs.PushPrefRedemptions, n.Title, n.Sub, map[string]string{"type": "limit"})
	return nil
}

// dispatchVendorPush queues a push to the vendor's team members who have
// pref switched on (their in-app notification is stored either way).
func (s *Server) dispatchVendorPush(ctx context.Context, vendorID, pref, title, body string, data map[string]string) {
	s.enqueue(ctx, bgjobs.VendorTeamPush{VendorID: vendorID, Pref: pref, Title: title, Body: body, Data: data}, nil)
}

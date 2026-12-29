package httpapi

import (
	"context"
	"net/http"
	"time"

	"firebase.google.com/go/v4/messaging"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

// handleRegisterPushToken saves a user's device push notification token.
func (s *Server) handleRegisterPushToken(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		DeviceToken string `json:"deviceToken"`
		Platform    string `json:"platform"` // android | ios | web
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.DeviceToken == "" {
		writeErr(w, http.StatusBadRequest, "The device's notification token is missing.")
		return
	}
	if req.Platform == "" {
		req.Platform = "android"
	}

	token := domain.UserPushToken{
		ID:          newID("ptok"),
		UserID:      c.Subject,
		DeviceToken: req.DeviceToken,
		Platform:    req.Platform,
		CreatedAt:   time.Now(),
	}

	if err := s.Store.UpsertUserPushToken(r.Context(), token); err != nil {
		writeInternalErr(w, err, "push: save device token user="+c.Subject+" platform="+req.Platform)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleUnregisterPushToken deletes a user's device push notification token on sign out.
func (s *Server) handleUnregisterPushToken(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		DeviceToken string `json:"deviceToken"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.DeviceToken == "" {
		writeErr(w, http.StatusBadRequest, "The device's notification token is missing.")
		return
	}

	if err := s.Store.DeleteUserPushToken(r.Context(), c.Subject, req.DeviceToken); err != nil {
		writeInternalErr(w, err, "push: delete device token user="+c.Subject)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// pushSender is the part of the FCM client SendUserPushNotification needs;
// tests swap in a fake.
type pushSender interface {
	SendEachForMulticast(ctx context.Context, message *messaging.MulticastMessage) (*messaging.BatchResponse, error)
}

// pushClient returns the FCM client, or nil when push isn't configured.
func (s *Server) pushClient(ctx context.Context) (pushSender, error) {
	if s.pushSenderOverride != nil {
		return s.pushSenderOverride, nil
	}
	if s.FirebaseApp == nil {
		return nil, nil
	}
	return s.FirebaseApp.Messaging(ctx)
}

// SendUserPushNotification sends a push notification to every registered
// device of a user through the shared send helper (push_delivery.go),
// which prunes dead tokens and writes the delivery log. It returns an
// error only when every device failed for a reason worth retrying.
func (s *Server) SendUserPushNotification(ctx context.Context, userID, title, body string, data map[string]string) error {
	return s.sendUserPush(ctx, userID, "", PushMessage{Title: title, Body: body, Data: data})
}

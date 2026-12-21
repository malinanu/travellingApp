package httpapi

import (
	"context"
	"fmt"
	"log"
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
		writeErr(w, http.StatusBadRequest, "deviceToken required")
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
		writeErr(w, http.StatusInternalServerError, "could not save push token")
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
		writeErr(w, http.StatusBadRequest, "deviceToken required")
		return
	}

	if err := s.Store.DeleteUserPushToken(r.Context(), c.Subject, req.DeviceToken); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not unregister push token")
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
// device of a user. It uses FCM's per-message send (SendEachForMulticast):
// the old multipart batch endpoint behind SendMulticast was shut down by
// Google, so sends through it fail.
//
// Tokens FCM reports as gone (app uninstalled, token rotated, wrong
// project) are deleted so later sends don't keep paying for them. An
// invalid-argument error only removes a token when another token in the
// same send succeeded, which shows the message itself was fine.
//
// It returns an error only when every device failed for a reason worth
// retrying (FCM unavailable, quota, auth), so a River retry never sends a
// second copy to a device that already got the first.
func (s *Server) SendUserPushNotification(ctx context.Context, userID, title, body string, data map[string]string) error {
	client, err := s.pushClient(ctx)
	if err != nil {
		return fmt.Errorf("push: messaging client: %w", err)
	}
	if client == nil {
		return nil // push not configured
	}
	tokens, err := s.Store.UserPushTokens(ctx, userID)
	if err != nil {
		return fmt.Errorf("push: load tokens: %w", err)
	}
	if len(tokens) == 0 {
		return nil
	}
	// FCM accepts at most 500 tokens per multicast.
	var sent, retryable int
	var lastErr error
	for start := 0; start < len(tokens); start += 500 {
		chunk := tokens[start:min(start+500, len(tokens))]
		resp, err := client.SendEachForMulticast(ctx, &messaging.MulticastMessage{
			Tokens:       chunk,
			Notification: &messaging.Notification{Title: title, Body: body},
			Data:         data,
		})
		if err != nil {
			retryable += len(chunk)
			lastErr = err
			continue
		}
		var dead, invalid []string
		for i, r := range resp.Responses {
			if i >= len(chunk) {
				break
			}
			switch {
			case r.Success:
				sent++
			case messaging.IsUnregistered(r.Error) || messaging.IsSenderIDMismatch(r.Error):
				dead = append(dead, chunk[i])
			case messaging.IsInvalidArgument(r.Error):
				invalid = append(invalid, chunk[i])
			default:
				retryable++
				lastErr = r.Error
			}
		}
		if resp.SuccessCount > 0 {
			dead = append(dead, invalid...)
		} else if len(invalid) > 0 {
			log.Printf("push: user=%s: %d tokens rejected as invalid and none accepted; keeping them (the message may be malformed)", userID, len(invalid))
		}
		if len(dead) > 0 {
			if n, err := s.Store.DeleteDeadPushTokens(ctx, dead); err != nil {
				log.Printf("push: user=%s: delete dead tokens: %v", userID, err)
			} else {
				log.Printf("push: user=%s: removed %d dead device tokens", userID, n)
			}
		}
	}
	if sent == 0 && retryable > 0 {
		return fmt.Errorf("push: user=%s: no device reached: %w", userID, lastErr)
	}
	if retryable > 0 {
		log.Printf("push: user=%s: %d sent, %d failed: %v", userID, sent, retryable, lastErr)
	}
	return nil
}

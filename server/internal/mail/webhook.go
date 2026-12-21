package mail

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Resend signs its webhooks the Svix way: headers svix-id,
// svix-timestamp and svix-signature, HMAC-SHA256 over
// "id.timestamp.body" with the base64 part of the whsec_ secret.
// https://docs.svix.com/receiving/verifying-payloads/how-manual

// WebhookTolerance is how far a webhook timestamp may be from now.
const WebhookTolerance = 5 * time.Minute

var (
	ErrWebhookSignature = errors.New("mail: webhook signature does not match")
	ErrWebhookStale     = errors.New("mail: webhook timestamp outside tolerance")
	ErrWebhookHeaders   = errors.New("mail: webhook signature headers missing")
)

// VerifyWebhook checks a Resend (Svix) webhook signature.
func VerifyWebhook(secret string, h http.Header, body []byte, now time.Time) error {
	id := h.Get("svix-id")
	ts := h.Get("svix-timestamp")
	sigs := h.Get("svix-signature")
	if id == "" || ts == "" || sigs == "" {
		return ErrWebhookHeaders
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrWebhookHeaders
	}
	if d := now.Sub(time.Unix(sec, 0)); d > WebhookTolerance || d < -WebhookTolerance {
		return ErrWebhookStale
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return fmt.Errorf("mail: webhook secret is not valid base64: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, part := range strings.Fields(sigs) {
		v, sig, ok := strings.Cut(part, ",")
		if !ok || v != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrWebhookSignature
}

// SignWebhook makes an svix-signature value (tests and local tools).
func SignWebhook(secret, id string, ts int64, body []byte) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + strconv.FormatInt(ts, 10) + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// WebhookEvent is the part of a Resend email event Spotto uses.
type WebhookEvent struct {
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Data      struct {
		EmailID string   `json:"email_id"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Bounce  *struct {
			Type    string `json:"type"`
			SubType string `json:"subType"`
			Message string `json:"message"`
		} `json:"bounce,omitempty"`
		Failed *struct {
			Reason string `json:"reason"`
		} `json:"failed,omitempty"`
	} `json:"data"`
}

// ParseWebhookEvent decodes an event body.
func ParseWebhookEvent(body []byte) (WebhookEvent, error) {
	var ev WebhookEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return ev, fmt.Errorf("mail: webhook body: %w", err)
	}
	return ev, nil
}

// PermanentBounce reports whether the event is a hard bounce: the
// address doesn't exist, so sending again hurts the domain's reputation.
func (ev WebhookEvent) PermanentBounce() bool {
	return ev.Type == "email.bounced" && ev.Data.Bounce != nil && strings.EqualFold(ev.Data.Bounce.Type, "Permanent")
}

// Detail is a short human-readable reason for bounces and failures.
func (ev WebhookEvent) Detail() string {
	switch {
	case ev.Data.Bounce != nil:
		return strings.TrimSpace(ev.Data.Bounce.Type + " " + ev.Data.Bounce.SubType + ": " + ev.Data.Bounce.Message)
	case ev.Data.Failed != nil:
		return ev.Data.Failed.Reason
	}
	return ""
}

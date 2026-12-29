package messaging

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// VerifySignature checks Meta's X-Hub-Signature-256 header: "sha256="
// followed by the hex HMAC-SHA256 of the raw body, keyed with the app
// secret. An empty secret never verifies.
func VerifySignature(appSecret string, body []byte, header string) bool {
	if appSecret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// StatusUpdate is one delivery status from Meta.
type StatusUpdate struct {
	MessageID string
	Status    string // sent, delivered, read, played, failed
	Recipient string // wa_id: the number in international form, no +
	Error     string
}

// InboundMessage is one message a person sent to the business number.
type InboundMessage struct {
	From string // wa_id
	Type string
	Text string // text body, or a quick-reply button's text
}

// WebhookEvents is what one webhook POST carried.
type WebhookEvents struct {
	Statuses []StatusUpdate
	Messages []InboundMessage
}

// ParseWebhook reads a whatsapp_business_account webhook body. Fields it
// doesn't use are ignored, and an unrelated object yields nothing.
func ParseWebhook(body []byte) (WebhookEvents, error) {
	var p struct {
		Object string `json:"object"`
		Entry  []struct {
			Changes []struct {
				Field string `json:"field"`
				Value struct {
					Statuses []struct {
						ID          string `json:"id"`
						Status      string `json:"status"`
						RecipientID string `json:"recipient_id"`
						Errors      []struct {
							Code    int    `json:"code"`
							Title   string `json:"title"`
							Message string `json:"message"`
						} `json:"errors"`
					} `json:"statuses"`
					Messages []struct {
						From string `json:"from"`
						Type string `json:"type"`
						Text struct {
							Body string `json:"body"`
						} `json:"text"`
						Button struct {
							Text string `json:"text"`
						} `json:"button"`
					} `json:"messages"`
				} `json:"value"`
			} `json:"changes"`
		} `json:"entry"`
	}
	var out WebhookEvents
	if err := json.Unmarshal(body, &p); err != nil {
		return out, fmt.Errorf("messaging: WhatsApp webhook body is not valid JSON: %w", err)
	}
	if p.Object != "whatsapp_business_account" {
		return out, nil
	}
	for _, e := range p.Entry {
		for _, c := range e.Changes {
			if c.Field != "messages" {
				continue
			}
			for _, s := range c.Value.Statuses {
				u := StatusUpdate{MessageID: s.ID, Status: s.Status, Recipient: s.RecipientID}
				if len(s.Errors) > 0 {
					er := s.Errors[0]
					u.Error = strings.TrimSpace(er.Title + ": " + er.Message)
					if er.Message == "" {
						u.Error = er.Title
					}
				}
				out.Statuses = append(out.Statuses, u)
			}
			for _, m := range c.Value.Messages {
				text := m.Text.Body
				if m.Type == "button" {
					text = m.Button.Text
				}
				out.Messages = append(out.Messages, InboundMessage{From: m.From, Type: m.Type, Text: text})
			}
		}
	}
	return out, nil
}

// ConsentChange reads an inbound message as an opt-out or opt-in keyword.
// It returns (optIn, true) for a keyword and (false, false) otherwise.
func ConsentChange(text string) (optIn bool, ok bool) {
	switch strings.ToUpper(strings.Trim(strings.TrimSpace(text), ".!")) {
	case "STOP", "UNSUBSCRIBE", "STOP ALL", "OPT OUT", "OPTOUT":
		return false, true
	case "START", "SUBSCRIBE", "OPT IN", "OPTIN", "UNSTOP":
		return true, true
	}
	return false, false
}

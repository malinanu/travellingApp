package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/spotto/server/internal/upstream"
)

const resendDefaultURL = "https://api.resend.com"

// resendSender sends through Resend's HTTP API (https://resend.com/docs/api-reference/emails/send-email).
type resendSender struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func newResendSender(apiKey, baseURL string) *resendSender {
	if baseURL == "" {
		baseURL = resendDefaultURL
	}
	return &resendSender{
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (r *resendSender) Name() string { return "resend" }

var tagChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

type resendTag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func (r *resendSender) Send(ctx context.Context, m Message) (string, error) {
	headers := map[string]string{}
	for k, v := range m.Headers {
		headers[k] = v
	}
	// Resend sets its own Message-ID; ours goes in a header we can match on.
	headers["X-Entity-Ref-ID"] = m.MessageID
	body := map[string]any{
		"from":    m.From,
		"to":      []string{m.To},
		"subject": m.Subject,
		"html":    m.HTML,
		"text":    m.Text,
		"headers": headers,
	}
	if m.ReplyTo != "" {
		body["reply_to"] = m.ReplyTo
	}
	if len(m.Tags) > 0 {
		tags := make([]resendTag, 0, len(m.Tags))
		for k, v := range m.Tags {
			tags = append(tags, resendTag{Name: tagChars.ReplaceAllString(k, "_"), Value: tagChars.ReplaceAllString(v, "_")})
		}
		body["tags"] = tags
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", Permanent(fmt.Errorf("resend: encode message: %w", err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL+"/emails", bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("resend: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+r.apiKey)
	req.Header.Set("Content-Type", "application/json")
	if m.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", m.IdempotencyKey)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("resend: send request: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil || out.ID == "" {
			return "", fmt.Errorf("resend: HTTP %d but no email id in the response: %s", resp.StatusCode, upstream.Message(respBody))
		}
		return out.ID, nil
	}
	var apiErr struct {
		Name    string `json:"name"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(respBody, &apiErr)
	// Resend's message can quote the recipient; Message masks it.
	msg := upstream.Message([]byte(apiErr.Message))
	if apiErr.Message == "" {
		msg = upstream.Message(respBody)
	}
	err = fmt.Errorf("resend: HTTP %d %s: %s", resp.StatusCode, apiErr.Name, msg)
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		// The message itself was refused (bad address, missing field):
		// the same request will be refused again.
		return "", Permanent(err)
	}
	// 401/403 (key problem), 409 (idempotent request in flight), 429 and
	// 5xx can all clear up, so they're retried.
	return "", err
}

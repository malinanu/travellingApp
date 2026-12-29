// Package upstream holds small helpers for turning failures of outside
// services (PayHere, PayPal, Gemini, Google, text.lk, Resend, ...) into
// errors a developer can act on: provider, operation, HTTP status and the
// provider's own short reason, without API keys, tokens or whole response
// bodies (which can hold personal data).
package upstream

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/spotto/server/internal/observability"
)

// maxMessage caps how much of a provider's reason goes into an error.
const maxMessage = 200

// Message pulls the provider's short reason out of an error response body:
// the usual JSON fields first (error.message, error_description, message,
// msg, errors[0].message, detail), else the body text squashed onto one
// line. The result is redacted and cut to a couple of hundred characters,
// so it is safe to put in an error or a log line.
func Message(body []byte) string {
	msg := jsonMessage(body)
	if msg == "" {
		msg = string(body)
	}
	msg = strings.Join(strings.Fields(msg), " ")
	msg = observability.Redact(msg)
	if r := []rune(msg); len(r) > maxMessage {
		msg = string(r[:maxMessage]) + "…"
	}
	return msg
}

func jsonMessage(body []byte) string {
	var v map[string]any
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	str := func(x any) string { s, _ := x.(string); return strings.TrimSpace(s) }
	if e, ok := v["error"].(map[string]any); ok {
		if s := str(e["message"]); s != "" {
			return s
		}
		if s := str(e["status"]); s != "" {
			return s
		}
	}
	for _, k := range []string{"error_description", "message", "msg", "detail", "error", "name"} {
		if s := str(v[k]); s != "" {
			return s
		}
	}
	if list, ok := v["errors"].([]any); ok && len(list) > 0 {
		if e, ok := list[0].(map[string]any); ok {
			if s := str(e["message"]); s != "" {
				return s
			}
		}
		if s := str(list[0]); s != "" {
			return s
		}
	}
	return ""
}

// ScrubURL drops the query string from the address inside a *url.Error
// (what http.Client.Do returns), so an API key or token sent as a query
// parameter never ends up in an error message or a log. It returns err
// itself, still matching errors.Is/As as before.
func ScrubURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil {
			u.RawQuery = ""
			u.User = nil
			ue.URL = u.String()
		} else {
			ue.URL = "(address hidden)"
		}
	}
	return err
}

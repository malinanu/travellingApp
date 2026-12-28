package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIsProviderNotify(t *testing.T) {
	for path, want := range map[string]bool{
		"/billing/payhere/notify":   true,
		"/payments/payhere/notify":  true,
		"/payments/paypal/notify":   true,
		"/purchases/payhere/notify": true,
		"/webhooks/resend":          true,
		"/payments/x/y/notify":      false,
		"/payments/notify":          false,
		"/places":                   false,
		"/billing/payhere":          false,
		"/bookings/abc/checkout":    false,
	} {
		if got := isProviderNotify(path); got != want {
			t.Errorf("%s: got %v, want %v", path, got, want)
		}
	}
}

// A gateway's notifications all come from one address; the app's
// per-address limit must not turn them away.
func TestGatewayNotifySkipsAppRateLimit(t *testing.T) {
	s := &Server{
		globalLimit:  newDynamicRateLimiter(2, time.Minute),
		webhookLimit: newRateLimiter(5, time.Minute),
	}
	h := s.GlobalRateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	call := func(path string) int {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr = "203.0.113.7:443"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 5; i++ {
		if c := call("/billing/payhere/notify"); c != http.StatusOK {
			t.Fatalf("notify %d: status %d", i+1, c)
		}
	}
	if c := call("/payments/payhere/notify"); c != http.StatusTooManyRequests {
		t.Fatalf("6th notify in a minute should hit the webhook limit, got %d", c)
	}
	for i := 0; i < 2; i++ {
		if c := call("/places"); c != http.StatusOK {
			t.Fatalf("app call %d: status %d", i+1, c)
		}
	}
	if c := call("/places"); c != http.StatusTooManyRequests {
		t.Fatalf("app limit should still apply, got %d", c)
	}
	s.webhookLimit = nil // WEBHOOK_RATE_LIMIT_PER_MIN=0
	if c := call("/purchases/payhere/notify"); c != http.StatusOK {
		t.Fatalf("no webhook limit: status %d", c)
	}
}

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/payhere"
)

func newUnitRouter(cfg config.Config) http.Handler {
	if len(cfg.TOTPEncryptionKey) == 0 {
		cfg.TOTPEncryptionKey = make([]byte, 32)
	}
	if len(cfg.CORSOrigins) == 0 {
		cfg.CORSOrigins = []string{"http://localhost:3000"}
	}
	tokens := auth.NewTokens("test-secret-test-secret-test-secret-1234")
	srv := New(nil, tokens, cfg)
	return srv.Router(cfg)
}

// TestPayHereNotifyRoutesDisambiguated verifies that the billing/preapproval
// callback (/billing/payhere/notify) and the booking payment callback
// (/payments/{gateway}/notify) reach their respective handlers without shadowing.
func TestPayHereNotifyRoutesDisambiguated(t *testing.T) {
	// Case 1: PayHere unconfigured and no booking payment gateways registered.
	h := newUnitRouter(config.Config{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/billing/payhere/notify", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST /billing/payhere/notify (unconfigured): got %d (%s), want 503", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/payments/payhere/notify", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /payments/payhere/notify (unregistered): got %d (%s), want 404 from handlePaymentNotify", rec.Code, rec.Body.String())
	}

	// Case 2: Both PayHere billing and booking PayHere gateway configured.
	// handlePayHereNotify rejects bad md5sig with 403; handlePaymentNotify rejects bad md5sig with 400.
	h = newUnitRouter(config.Config{
		PublicAPIURL:          "https://api.example.test",
		PayHereMerchantID:     "1211149",
		PayHereMerchantSecret: "test-merchant-secret",
		PayHereSandbox:        true,
	})
	form := url.Values{
		"merchant_id":      {"1211149"},
		"order_id":         {"ord_123"},
		"payment_id":       {"ph_123"},
		"payhere_amount":   {"2900.00"},
		"payhere_currency": {"LKR"},
		"status_code":      {"2"},
		"md5sig":           {strings.Repeat("0", 32)},
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/billing/payhere/notify", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /billing/payhere/notify (bad sig): got %d (%s), want 403", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/payments/payhere/notify", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /payments/payhere/notify (bad sig): got %d (%s), want 400 from handlePaymentNotify", rec.Code, rec.Body.String())
	}
}

// TestPreapproveMissingPublicAPIURLUnit verifies that requirePayHere and
// handlePreapproveCard return 503 when PayHere is configured but PUBLIC_API_URL is empty.
func TestPreapproveMissingPublicAPIURLUnit(t *testing.T) {
	s := &Server{
		PublicAPIURL: "",
		PayHere: payhere.New(payhere.Config{
			MerchantID:     "1211149",
			MerchantSecret: "test-merchant-secret",
			Sandbox:        true,
		}),
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/me/payment-methods/preapprove", strings.NewReader("{}"))
	s.handlePreapproveCard(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("handlePreapproveCard without PUBLIC_API_URL: got %d (%s), want 503", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	if s.requirePayHere(rec) {
		t.Fatal("requirePayHere returned true with empty PublicAPIURL")
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("requirePayHere without PUBLIC_API_URL: got %d, want 503", rec.Code)
	}

	s.PublicAPIURL = "https://api.example.test"
	rec = httptest.NewRecorder()
	if !s.requirePayHere(rec) {
		t.Fatal("requirePayHere returned false when configured and PublicAPIURL set")
	}
}

// TestSavedCardsMethodNotAllowedUnit verifies that chi returns 405 Method Not Allowed
// for POST /me/payment-methods (matching TestSavedCardsNoLongerAccepted).
func TestSavedCardsMethodNotAllowedUnit(t *testing.T) {
	h := newUnitRouter(config.Config{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/me/payment-methods", strings.NewReader(`{"cardNumber":"4111111111111111"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /me/payment-methods: got %d (%s), want 405", rec.Code, rec.Body.String())
	}
}

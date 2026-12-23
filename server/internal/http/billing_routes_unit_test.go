package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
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

// TestPayHereLKRSignAndNotifyUnit verifies single LKR price catalogue defaults,
// recurring checkout hash signing, and md5sig webhook verification.
func TestPayHereLKRSignAndNotifyUnit(t *testing.T) {
	cfg := domain.DefaultPackagesConfig()
	if len(cfg.Packages) == 0 {
		t.Fatal("DefaultPackagesConfig returned no packages")
	}
	for _, pkg := range cfg.Packages {
		if pkg.Currency != "LKR" {
			t.Fatalf("package %s currency: got %q, want LKR", pkg.Slug, pkg.Currency)
		}
	}

	ph := payhere.New(payhere.Config{
		MerchantID:     "1211149",
		MerchantSecret: "test-secret-123",
		Sandbox:        true,
	})
	if !strings.Contains(ph.CheckoutURL(), "sandbox.payhere.lk") {
		t.Fatalf("expected sandbox PayHere URL, got %s", ph.CheckoutURL())
	}
	hash := ph.CheckoutHash("sub_order_1", 290000, "LKR")
	if len(hash) != 32 {
		t.Fatalf("expected 32-char md5 hex hash, got %q", hash)
	}

	form := url.Values{
		"merchant_id":      {"1211149"},
		"order_id":         {"sub_order_1"},
		"payment_id":       {"320025120001"},
		"payhere_amount":   {"2900.00"},
		"payhere_currency": {"LKR"},
		"status_code":      {"2"},
		"subscription_id":  {"ph_sub_001"},
	}
	form.Set("md5sig", ph.SignForTest(form))

	n, err := payhere.ParseNotification(form)
	if err != nil {
		t.Fatalf("ParseNotification: %v", err)
	}
	if err := ph.VerifyNotify(n); err != nil {
		t.Fatalf("VerifyNotify valid sig: %v", err)
	}

	form.Set("md5sig", "00000000000000000000000000000000")
	tampered, err := payhere.ParseNotification(form)
	if err != nil {
		t.Fatalf("ParseNotification tampered: %v", err)
	}
	if err := ph.VerifyNotify(tampered); err == nil {
		t.Fatal("VerifyNotify accepted tampered md5sig")
	}
}

func TestPayHereRecurrenceForEachIntervalUnit(t *testing.T) {
	cases := map[string]string{
		domain.IntervalMonthly:  "1 Month",
		domain.IntervalSixMonth: "6 Month",
		domain.IntervalYearly:   "1 Year",
		"":                      "1 Month",
	}
	for iv, want := range cases {
		if got := payHereRecurrence(iv); got != want {
			t.Errorf("payHereRecurrence(%q) = %q, want %q", iv, got, want)
		}
	}
	if got := planItemName("Growth", domain.IntervalSixMonth); !strings.Contains(got, "Growth plan (every 6 months)") {
		t.Errorf("planItemName = %q", got)
	}
}

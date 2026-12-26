package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/spotto/server/internal/store/postgres"
)

// SealWebhookOriginalForTest lets the DB-backed tests store an entry that
// can be replayed, as the middleware would for a notification that failed.
func SealWebhookOriginalForTest(key []byte, path string, headers map[string]string, body []byte) string {
	return sealWebhookOriginal(key, webhookOriginal{Path: path, Headers: headers, Body: body})
}

func TestMaskWebhookPayloadForm(t *testing.T) {
	body := []byte("order_id=ord_1&customer_token=tok_secret_123&card_no=4916********1234&md5sig=ABC&payment_id=320")
	got := maskWebhookPayload("application/x-www-form-urlencoded", body)
	var fields map[string]string
	if err := json.Unmarshal([]byte(got), &fields); err != nil {
		t.Fatalf("masked form isn't JSON: %q", got)
	}
	if strings.Contains(got, "tok_secret_123") || fields["customer_token"] != maskedValue {
		t.Errorf("customer_token not masked: %s", got)
	}
	if fields["card_no"] != "****1234" {
		t.Errorf("card_no = %q, want ****1234", fields["card_no"])
	}
	if fields["order_id"] != "ord_1" || fields["md5sig"] != "ABC" || fields["payment_id"] != "320" {
		t.Errorf("plain fields changed: %v", fields)
	}
}

func TestMaskWebhookPayloadJSON(t *testing.T) {
	body := []byte(`{"id":"WH-1","resource":{"amount":{"value":"20.00"},"payer":{"access_token":"A21","password":"p","n":12345678901234567890},
		"links":[{"client_secret":"cs_1","href":"https://x"}]},"api_key":42}`)
	got := maskWebhookPayload("application/json", body)
	for _, secret := range []string{"A21", `"p"`, "cs_1"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s left in %s", secret, got)
		}
	}
	if !strings.Contains(got, `"api_key":"[masked]"`) {
		t.Errorf("numeric secret not masked: %s", got)
	}
	if !strings.Contains(got, "WH-1") || !strings.Contains(got, `"20.00"`) || !strings.Contains(got, "12345678901234567890") {
		t.Errorf("plain values changed: %s", got)
	}
	if got := maskWebhookPayload("text/plain", []byte("secret=1")); strings.Contains(got, "secret=1") {
		t.Errorf("an unknown body was kept: %s", got)
	}
}

func TestMaskWebhookHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Authorization", "Bearer x")
	h.Set("Cookie", "s=1")
	h.Set("PAYPAL-TRANSMISSION-ID", "tid")
	kept := keptWebhookHeaders(h)
	if _, ok := kept["Authorization"]; ok {
		t.Error("Authorization kept")
	}
	if _, ok := kept["Cookie"]; ok {
		t.Error("Cookie kept")
	}
	if kept["Paypal-Transmission-Id"] != "tid" || kept["Content-Type"] != "application/json" {
		t.Errorf("kept = %v", kept)
	}
}

func TestWebhookOutcome(t *testing.T) {
	cases := []struct {
		note   *webhookNote
		status int
		body   string
		want   string
	}{
		{&webhookNote{outcome: rejectBadSignature}, 400, `{}`, rejectBadSignature},
		{&webhookNote{}, 500, `{}`, webhookFailed},
		{&webhookNote{}, 503, `{}`, webhookFailed},
		{&webhookNote{}, 404, `{}`, webhookRejected},
		{&webhookNote{}, 200, `{"status":"ok"}`, webhookApplied},
		{&webhookNote{}, 200, `{"status":"ok","duplicate":true}`, webhookDuplicate},
		{&webhookNote{}, 200, `{"status":"ignored"}`, webhookIgnored},
		{&webhookNote{}, 200, `{"status":"mismatch"}`, rejectAmountMismatch},
		{&webhookNote{outcome: webhookDuplicate}, 200, `{"status":"ok"}`, webhookDuplicate},
	}
	for _, c := range cases {
		if got := webhookOutcome(c.note, c.status, []byte(c.body)); got != c.want {
			t.Errorf("outcome(%+v, %d, %s) = %s, want %s", c.note, c.status, c.body, got, c.want)
		}
	}
}

func TestNoteBookingPaymentApplied(t *testing.T) {
	req := func() (*http.Request, *webhookNote) {
		n := &webhookNote{}
		r, _ := http.NewRequest(http.MethodPost, "/", nil)
		return r.WithContext(contextWithNote(r, n)), n
	}
	cases := []struct {
		out  postgres.PaymentOutcome
		err  error
		want string
	}{
		{postgres.PaymentOutcome{}, nil, webhookApplied},
		{postgres.PaymentOutcome{Duplicate: true}, nil, webhookDuplicate},
		{postgres.PaymentOutcome{Problem: "unknown order"}, nil, rejectUnknownOrder},
		{postgres.PaymentOutcome{Problem: "x"}, postgres.ErrPaymentMismatch, rejectAmountMismatch},
		{postgres.PaymentOutcome{}, errors.New("db down"), webhookFailed},
	}
	for _, c := range cases {
		r, n := req()
		noteBookingPaymentApplied(r, c.out, c.err)
		if n.outcome != c.want {
			t.Errorf("%+v %v: outcome %s, want %s", c.out, c.err, n.outcome, c.want)
		}
	}
}

func TestNoteWebhookRejectedSignature(t *testing.T) {
	for reason, want := range map[string]string{rejectBadSignature: sigInvalid, rejectUnverified: sigError,
		rejectUnknownOrder: sigValid, rejectAmountMismatch: sigValid} {
		n := &webhookNote{}
		r, _ := http.NewRequest(http.MethodPost, "/", nil)
		r = r.WithContext(contextWithNote(r, n))
		noteWebhookRejected(r, reason, "ord", "d")
		if n.signature != want || n.outcome != reason || n.orderRef != "ord" {
			t.Errorf("%s: note %+v", reason, n)
		}
	}
	// Without a note (the log isn't wrapped round the handler) nothing breaks.
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	noteWebhookRejected(r, rejectBadSignature, "", "")
	noteWebhookVerified(r, "a", "b", "c")
	noteWebhookOutcome(r, webhookApplied, "")
}

func TestSealWebhookOriginalRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	sealed := sealWebhookOriginal(key, webhookOriginal{Path: "/payments/payhere/notify",
		Headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, Body: []byte("customer_token=tok_1")})
	if sealed == "" || strings.Contains(sealed, "tok_1") {
		t.Fatalf("sealed = %q", sealed)
	}
	o, err := openWebhookOriginal(key, sealed)
	if err != nil || string(o.Body) != "customer_token=tok_1" || o.Path != "/payments/payhere/notify" {
		t.Fatalf("open = %+v, %v", o, err)
	}
	if _, err := openWebhookOriginal(bytes.Repeat([]byte{8}, 32), sealed); err == nil {
		t.Error("opened with the wrong key")
	}
	if sealWebhookOriginal(nil, webhookOriginal{}) != "" {
		t.Error("sealed without a key")
	}
}

func TestWebhookLogRetentionFromEnv(t *testing.T) {
	t.Setenv("WEBHOOK_LOG_RETENTION_DAYS", "30")
	if got := webhookLogRetention().Hours(); got != 30*24 {
		t.Errorf("retention = %vh, want 720h", got)
	}
	t.Setenv("WEBHOOK_LOG_RETENTION_DAYS", "nope")
	if got := webhookLogRetention().Hours(); got != 90*24 {
		t.Errorf("bad value: retention = %vh, want the 90-day default", got)
	}
}

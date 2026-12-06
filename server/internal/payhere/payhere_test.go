package payhere

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func testClient() *Client {
	return New(Config{MerchantID: "1211149", MerchantSecret: "test-secret"})
}

func TestNewNeedsCredentials(t *testing.T) {
	if New(Config{MerchantID: "1"}) != nil || New(Config{MerchantSecret: "x"}) != nil {
		t.Fatal("client must be nil without both merchant id and secret")
	}
	var c *Client
	if c.Configured() || c.CanManageSubscriptions() {
		t.Fatal("nil client must report unconfigured")
	}
}

func TestAmounts(t *testing.T) {
	cases := map[int64]string{0: "0.00", 5: "0.05", 290000: "2900.00", 5900050: "59000.50"}
	for cents, want := range cases {
		if got := FormatAmount(cents); got != want {
			t.Errorf("FormatAmount(%d) = %q, want %q", cents, got, want)
		}
		back, err := ParseAmount(want)
		if err != nil || back != cents {
			t.Errorf("ParseAmount(%q) = %d, %v", want, back, err)
		}
	}
	if v, err := ParseAmount("2900"); err != nil || v != 290000 {
		t.Errorf("whole rupees: %d %v", v, err)
	}
	for _, bad := range []string{"", "abc", "1.234", "-5.00", "1,000.00"} {
		if _, err := ParseAmount(bad); err == nil {
			t.Errorf("ParseAmount(%q) should fail", bad)
		}
	}
}

func TestCheckoutHashFormula(t *testing.T) {
	c := testClient()
	// UPPER(MD5("1211149" + "ord_1" + "2900.00" + "LKR" + UPPER(MD5("test-secret"))))
	want := md5Upper("1211149" + "ord_1" + "2900.00" + "LKR" + md5Upper("test-secret"))
	got := c.CheckoutHash("ord_1", 290000, "LKR")
	if got != want || len(got) != 32 || strings.ToUpper(got) != got {
		t.Fatalf("hash = %q, want %q", got, want)
	}
	if c.CheckoutHash("ord_1", 290001, "LKR") == got {
		t.Fatal("hash must change with the amount")
	}
}

func notifyForm(c *Client, mutate func(url.Values)) url.Values {
	f := url.Values{
		"merchant_id": {"1211149"}, "order_id": {"ord_1"}, "payment_id": {"320025"},
		"payhere_amount": {"2900.00"}, "payhere_currency": {"LKR"}, "status_code": {"2"},
		"method": {"VISA"}, "card_no": {"************1292"}, "recurring": {"1"}, "subscription_id": {"420075"},
	}
	f.Set("md5sig", c.SignForTest(f))
	if mutate != nil {
		mutate(f)
	}
	return f
}

func TestVerifyNotify(t *testing.T) {
	c := testClient()
	n, err := ParseNotification(notifyForm(c, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err = c.VerifyNotify(n); err != nil {
		t.Fatalf("valid notification rejected: %v", err)
	}
	if n.StatusCode != StatusSuccess || n.SubscriptionID != "420075" || !n.Recurring || n.CardNo != "************1292" {
		t.Fatalf("parsed fields wrong: %+v", n)
	}
	if _, ok := n.Raw["md5sig"]; ok {
		t.Fatal("raw fields must not keep the signature")
	}

	tampered := map[string]func(url.Values){
		"amount":    func(f url.Values) { f.Set("payhere_amount", "29.00") },
		"status":    func(f url.Values) { f.Set("status_code", "-2") },
		"order":     func(f url.Values) { f.Set("order_id", "ord_2") },
		"merchant":  func(f url.Values) { f.Set("merchant_id", "999") },
		"currency":  func(f url.Values) { f.Set("payhere_currency", "USD") },
		"no sig":    func(f url.Values) { f.Del("md5sig") },
		"wrong sig": func(f url.Values) { f.Set("md5sig", strings.Repeat("A", 32)) },
	}
	for name, mutate := range tampered {
		n, err := ParseNotification(notifyForm(c, mutate))
		if err != nil {
			continue // unparseable is also a rejection
		}
		if c.VerifyNotify(n) == nil {
			t.Errorf("%s: tampered notification accepted", name)
		}
	}

	// Signed with the mobile app's own secret: accepted when configured.
	appSigner := New(Config{MerchantID: "1211149", MerchantSecret: "app-secret"})
	withApp := New(Config{MerchantID: "1211149", MerchantSecret: "test-secret", AppMerchantSecret: "app-secret"})
	n, _ = ParseNotification(notifyForm(appSigner, nil))
	if withApp.VerifyNotify(n) != nil {
		t.Error("notification signed with the app secret rejected")
	}
	if c.VerifyNotify(n) == nil {
		t.Error("app-signed notification accepted without the app secret configured")
	}

	// Signed with a different secret.
	other := New(Config{MerchantID: "1211149", MerchantSecret: "someone-else"})
	n, _ = ParseNotification(notifyForm(other, nil))
	if c.VerifyNotify(n) == nil {
		t.Error("notification signed with another secret accepted")
	}
}

func TestChargeSuccessAndTokenCaching(t *testing.T) {
	var oauthCalls atomic.Int32
	var chargeCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/merchant/v1/oauth/token":
			oauthCalls.Add(1)
			user, pass, ok := r.BasicAuth()
			if !ok || user != "app_1" || pass != "app_secret" {
				t.Errorf("unexpected basic auth: %v %q %q", ok, user, pass)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok_abc","expires_in":3600}`))
		case "/merchant/v1/payment/charge":
			chargeCalls.Add(1)
			if got := r.Header.Get("Authorization"); got != "Bearer tok_abc" {
				t.Errorf("Authorization = %q, want Bearer tok_abc", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["type"] != "PAYMENT" || body["order_id"] != "pay_123" ||
				body["customer_token"] != "cust_tok_1" || body["currency"] != "LKR" ||
				body["amount"] != 2900.0 {
				t.Errorf("unexpected charge body: %+v", body)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":1,"msg":"Automatic payment charged successfully","data":{"order_id":"pay_123","items":"Surf lesson","currency":"LKR","amount":2900.00,"payment_id":320025071278,"status_code":2,"status_message":"Successfully completed the payment."}}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New(Config{
		MerchantID:     "1211149",
		MerchantSecret: "test-secret",
		AppID:          "app_1",
		AppSecret:      "app_secret",
		BaseURL:        srv.URL,
	})
	if !c.CanCharge() {
		t.Fatal("CanCharge must be true when AppID and AppSecret are set")
	}

	res, err := c.Charge(context.Background(), ChargeRequest{
		OrderID:       "pay_123",
		Items:         "Surf lesson",
		Currency:      "LKR",
		AmountCents:   290000,
		CustomerToken: "cust_tok_1",
		NotifyURL:     "https://api.example.com/payments/payhere/notify",
	})
	if err != nil {
		t.Fatalf("Charge failed: %v", err)
	}
	if res.Status != 1 || res.OrderID != "pay_123" || res.Amount != "2900.00" || res.PaymentID != "320025071278" || res.StatusCode != 2 {
		t.Errorf("unexpected ChargeResult: %+v", res)
	}

	// Second charge must reuse the cached OAuth token.
	if _, err := c.Charge(context.Background(), ChargeRequest{
		OrderID:       "pay_123",
		Items:         "Surf lesson",
		Currency:      "LKR",
		AmountCents:   290000,
		CustomerToken: "cust_tok_1",
	}); err != nil {
		t.Fatalf("second Charge failed: %v", err)
	}
	if oauthCalls.Load() != 1 {
		t.Errorf("expected 1 oauth call due to caching, got %d", oauthCalls.Load())
	}
	if chargeCalls.Load() != 2 {
		t.Errorf("expected 2 charge calls, got %d", chargeCalls.Load())
	}
}

func TestChargeDeclinedAndValidation(t *testing.T) {
	cNoApp := testClient()
	if cNoApp.CanCharge() {
		t.Fatal("CanCharge must be false without AppID/AppSecret")
	}
	if _, err := cNoApp.Charge(context.Background(), ChargeRequest{
		OrderID: "o1", Items: "item", Currency: "LKR", AmountCents: 1000, CustomerToken: "t",
	}); err == nil {
		t.Fatal("expected error when AppID/AppSecret missing")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/merchant/v1/oauth/token" {
			_, _ = w.Write([]byte(`{"access_token":"tok_abc","expires_in":3600}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":-1,"msg":"Insufficient funds"}`))
	}))
	defer srv.Close()

	c := New(Config{
		MerchantID:     "1211149",
		MerchantSecret: "test-secret",
		AppID:          "app_1",
		AppSecret:      "app_secret",
		BaseURL:        srv.URL,
		HTTPClient:     srv.Client(),
	})
	if _, err := c.Charge(context.Background(), ChargeRequest{OrderID: ""}); err == nil {
		t.Fatal("expected validation error for empty ChargeRequest")
	}
	_, err := c.Charge(context.Background(), ChargeRequest{
		OrderID: "o1", Items: "item", Currency: "LKR", AmountCents: 1000, CustomerToken: "t",
	})
	if !errors.Is(err, ErrChargeFailed) {
		t.Fatalf("expected ErrChargeFailed, got %v", err)
	}
}

// TestChargeStatusCodes: the top-level status only says PayHere accepted the
// request; data.status_code is the payment outcome.
func TestChargeStatusCodes(t *testing.T) {
	cases := []struct {
		data string
		want error
	}{
		{`"status_code":2`, nil},
		{`"status_code":0`, ErrChargePending},
		{``, ErrChargePending}, // no outcome yet: wait for the notify
		{`"status_code":-1`, ErrChargeFailed},
		{`"status_code":-2`, ErrChargeFailed},
		{`"status_code":-3`, ErrChargeFailed},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/merchant/v1/oauth/token" {
				_, _ = w.Write([]byte(`{"access_token":"tok_abc","expires_in":3600}`))
				return
			}
			sep := ""
			if tc.data != "" {
				sep = ","
			}
			_, _ = w.Write([]byte(`{"status":1,"msg":"ok","data":{"order_id":"o1","currency":"LKR","amount":10.00,"payment_id":42` + sep + tc.data + `}}`))
		}))
		c := New(Config{MerchantID: "1211149", MerchantSecret: "s", AppID: "a", AppSecret: "b", BaseURL: srv.URL})
		res, err := c.Charge(context.Background(), ChargeRequest{OrderID: "o1", Items: "i", Currency: "LKR", AmountCents: 1000, CustomerToken: "t"})
		srv.Close()
		if tc.want == nil {
			if err != nil || res.PaymentID != "42" {
				t.Errorf("%q: want success with payment_id 42, got %+v %v", tc.data, res, err)
			}
			continue
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("%q: want %v, got %v", tc.data, tc.want, err)
		}
	}
}

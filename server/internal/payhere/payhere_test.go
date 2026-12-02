package payhere

import (
	"net/url"
	"strings"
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

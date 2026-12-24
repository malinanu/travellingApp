package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/store/postgres"
)

func TestDecideCheckout(t *testing.T) {
	paid := func(id string, amount int64, cur string) payments.LookupPayment {
		return payments.LookupPayment{GatewayPaymentID: id, Status: payments.LookupPaid, RawStatus: "RECEIVED", AmountMinor: amount, Currency: cur}
	}
	cases := []struct {
		name      string
		res       payments.LookupResult
		autoApply bool
		verdict   reconVerdict
		problem   string
	}{
		{"nothing paid", payments.LookupResult{Status: payments.LookupNotPaid}, true, verdictMarkNotPaid, ""},
		{"paid, may apply", payments.LookupResult{Status: payments.LookupPaid, Payments: []payments.LookupPayment{paid("p1", 150000, "LKR")}},
			true, verdictApplyPaid, ""},
		{"paid, a person applies", payments.LookupResult{Status: payments.LookupPaid, Payments: []payments.LookupPayment{paid("p1", 150000, "LKR")}},
			false, verdictFlag, reconPaidNotRecorded},
		{"paid another amount", payments.LookupResult{Status: payments.LookupPaid, Payments: []payments.LookupPayment{paid("p1", 140000, "LKR")}},
			true, verdictFlag, reconAmountMismatch},
		{"paid another currency", payments.LookupResult{Status: payments.LookupPaid, Payments: []payments.LookupPayment{paid("p1", 150000, "USD")}},
			true, verdictFlag, reconAmountMismatch},
		{"paid twice", payments.LookupResult{Status: payments.LookupPaid, Payments: []payments.LookupPayment{paid("p1", 150000, "LKR"), paid("p2", 150000, "LKR")}},
			true, verdictFlag, reconPaidMoreThanOnce},
		{"approved, never captured", payments.LookupResult{Status: payments.LookupApproved}, true, verdictFlag, reconApprovedNotCapture},
		{"pending", payments.LookupResult{Status: payments.LookupPending}, true, verdictFlag, reconGatewayPending},
		{"refunded", payments.LookupResult{Status: payments.LookupRefunded}, true, verdictFlag, reconRefundedAtGateway},
		{"chargeback", payments.LookupResult{Status: payments.LookupChargeback}, true, verdictFlag, reconChargebackAtGW},
		{"unknown", payments.LookupResult{Status: payments.LookupUnknown, RawStatus: "WEIRD"}, true, verdictFlag, reconUnknownStatus},
	}
	for _, c := range cases {
		d := decideCheckout(c.res, 150000, "LKR", c.autoApply)
		if d.Verdict != c.verdict || d.Problem != c.problem {
			t.Errorf("%s: got verdict %d problem %q, want %d %q", c.name, d.Verdict, d.Problem, c.verdict, c.problem)
		}
		if d.Verdict == verdictFlag && d.Detail == "" {
			t.Errorf("%s: a flag needs a detail", c.name)
		}
	}
}

func TestReconActionTextCoversEveryProblem(t *testing.T) {
	fallback := reconActionText("", "something_else")
	for _, p := range []string{reconPaidNotRecorded, reconPaidMoreThanOnce, reconAmountMismatch, reconApprovedNotCapture,
		reconGatewayPending, reconRefundedAtGateway, reconChargebackAtGW, reconRenewalMissing, reconLookupUnavailable} {
		if got := reconActionText(postgres.ReconKindPurchase, p); got == "" || (got == fallback && p != reconUnknownStatus) {
			t.Errorf("problem %s has no action text of its own", p)
		}
	}
	if reconActionText(postgres.ReconKindBookingPayment, reconPaidNotRecorded) == reconActionText(postgres.ReconKindPurchase, reconPaidNotRecorded) {
		t.Error("a booking payment's action should point at Apply payment")
	}
}

func TestReconConfigFromEnv(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if c := reconConfigFromEnv(get); c != defaultReconConfig() {
		t.Fatalf("defaults: %+v", c)
	}
	env = map[string]string{
		"PAYMENT_RECON_STUCK_AFTER":        "8h",
		"PAYMENT_RECON_RENEWAL_LATE_AFTER": "48h",
		"PAYMENT_RECON_LOOKBACK":           "240h",
		"PAYMENT_RECON_BATCH":              "50",
		"PAYMENT_RECON_RETENTION":          "720h",
		"PAYMENT_RECON_LOOKUP_TIMEOUT":     "5s",
	}
	c := reconConfigFromEnv(get)
	if c.StuckAfter != 8*time.Hour || c.RenewalLateAfter != 48*time.Hour || c.LookBack != 240*time.Hour ||
		c.Batch != 50 || c.Retention != 720*time.Hour || c.LookupTimeout != 5*time.Second {
		t.Fatalf("parsed: %+v", c)
	}
	// Bad values keep the defaults; a stuck threshold under 30 minutes could
	// touch a traveller still paying.
	env = map[string]string{"PAYMENT_RECON_STUCK_AFTER": "5m", "PAYMENT_RECON_BATCH": "0", "PAYMENT_RECON_LOOKBACK": "soon"}
	c = reconConfigFromEnv(get)
	d := defaultReconConfig()
	if c.StuckAfter != d.StuckAfter || c.Batch != d.Batch || c.LookBack != d.LookBack {
		t.Fatalf("bad values should keep defaults: %+v", c)
	}
	// The look-back always reaches past the stuck threshold.
	env = map[string]string{"PAYMENT_RECON_STUCK_AFTER": "72h", "PAYMENT_RECON_LOOKBACK": "48h"}
	if c := reconConfigFromEnv(get); c.LookBack <= c.StuckAfter {
		t.Fatalf("look-back %s must exceed stuck-after %s", c.LookBack, c.StuckAfter)
	}
}

func TestPayPalOrderFromURL(t *testing.T) {
	if got := paypalOrderFromURL("https://www.sandbox.paypal.com/checkoutnow?token=5O190127TN364715T"); got != "5O190127TN364715T" {
		t.Fatalf("got %q", got)
	}
	if got := paypalOrderFromURL("::bad"); got != "" {
		t.Fatalf("bad URL gave %q", got)
	}
}

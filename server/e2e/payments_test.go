//go:build e2e

package e2e

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func md5Upper(s string) string {
	sum := md5.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// payHereNotice is PayHere's server-to-server notice that a payment went
// through, signed the way PayHere signs it (or with a wrong secret).
func payHereNotice(orderID, amount, subscriptionID string, goodSignature bool) url.Values {
	secret := payHereMerchantSecret
	if !goodSignature {
		secret = "not-the-merchant-secret"
	}
	f := url.Values{
		"merchant_id":      {payHereMerchantID},
		"order_id":         {orderID},
		"payment_id":       {"ph_" + orderID},
		"payhere_amount":   {amount},
		"payhere_currency": {"LKR"},
		"status_code":      {"2"},
		"md5sig":           {md5Upper(payHereMerchantID + orderID + amount + "LKR" + "2" + md5Upper(secret))},
		"method":           {"VISA"},
		"card_no":          {"************4242"},
	}
	if subscriptionID != "" {
		f.Set("subscription_id", subscriptionID)
	}
	return f
}

// sendPayHere posts a notice from PayHere's side, n times at once (PayHere
// retries until it gets a 200, so the same notice can land together).
func sendPayHere(t *testing.T, path string, notice url.Values, n int) []resp {
	t.Helper()
	out := make([]resp, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := newClient(t)
			c.ip = "10.250.0.1"
			out[i] = c.post(path, notice)
		}(i)
	}
	wg.Wait()
	return out
}

func lkr(minor float64) string { return fmt.Sprintf("%.2f", minor/100) }

// TestVendorPlanPayment: a new vendor picks a plan and pays with PayHere.
func TestVendorPlanPayment(t *testing.T) {
	v := signUpVendor(t, "coffee")
	co := v.mustPost("/vendor/billing/checkout", map[string]string{"interval": "monthly"}).M(t)
	orderID, amount := str(co, "fields.order_id"), str(co, "fields.amount")
	if orderID == "" || amount == "" || !strings.Contains(str(co, "action"), "sandbox.payhere.lk") {
		t.Fatalf("checkout: %v", co)
	}

	t.Run("a notice with a bad signature is refused", func(t *testing.T) {
		r := sendPayHere(t, "/billing/payhere/notify", payHereNotice(orderID, amount, "sub_"+orderID, false), 1)[0]
		must(t, r, http.StatusForbidden)
		if s := str(v.in(t).mustGet("/vendor/billing").M(t), "subscription.status"); s == "active" {
			t.Fatalf("forged notice turned the plan on")
		}
	})

	t.Run("a notice for the wrong amount does not turn the plan on", func(t *testing.T) {
		r := sendPayHere(t, "/billing/payhere/notify", payHereNotice(orderID, "1.00", "sub_"+orderID, true), 1)[0]
		must(t, r, http.StatusOK)
		if got := str(r.M(t), "status"); got != "mismatch" {
			t.Fatalf("wrong amount answered %q", got)
		}
		if s := str(v.in(t).mustGet("/vendor/billing").M(t), "subscription.status"); s == "active" {
			t.Fatalf("underpaid notice turned the plan on")
		}
	})

	t.Run("the paid notice, delivered three times at once, turns the plan on once", func(t *testing.T) {
		v := v.in(t)
		for _, r := range sendPayHere(t, "/billing/payhere/notify", payHereNotice(orderID, amount, "sub_"+orderID, true), 3) {
			must(t, r, http.StatusOK)
		}
		b := v.mustGet("/vendor/billing").M(t)
		if str(b, "subscription.status") != "active" {
			t.Fatalf("plan after payment: %v", b)
		}
		var payments int
		if err := db.QueryRow(t.Context(), `SELECT count(*) FROM payment_transactions WHERE order_id=$1`, orderID).Scan(&payments); err != nil {
			t.Fatalf("count payments: %v", err)
		} else if payments != 1 {
			t.Fatalf("one payment recorded %d times", payments)
		}
		latestEmail(t, v.Email, "plan is active")
	})

	t.Run("paying for the same plan again is refused", func(t *testing.T) {
		r := v.in(t).post("/vendor/billing/checkout", map[string]string{"interval": "monthly"})
		must(t, r, http.StatusConflict)
	})

	t.Run("a vendor cannot pay for a package other than the one the team set", func(t *testing.T) {
		other := signUpVendor(t, "coffee")
		must(t, other.post("/vendor/billing/checkout", map[string]string{"package": "no-such-package"}), http.StatusConflict)
	})
}

// buyBoost starts a paid boost and returns its purchase id and amount.
func buyBoost(t *testing.T, v *account) (string, string) {
	t.Helper()
	r := v.mustPost("/vendor/promotions/boost", map[string]bool{"useIncluded": false}).M(t)
	id := str(r, "checkout.purchaseId")
	if id == "" || str(r, "checkout.gateway") != "payhere" {
		t.Fatalf("boost checkout: %v", r)
	}
	return id, lkr(num(r, "checkout.amountMinor"))
}

func boostedUntil(t *testing.T, v *account) time.Time {
	t.Helper()
	s := str(v.mustGet("/vendor/promotions").M(t), "boostedUntil")
	if s == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("boostedUntil %q: %v", s, err)
	}
	return at
}

// TestPaidBoosts: a vendor pays for profile boosts; a second boost runs
// after the first instead of overlapping it.
func TestPaidBoosts(t *testing.T) {
	near := func(got, want time.Time) bool { d := got.Sub(want); return d > -time.Minute && d < time.Minute }

	t.Run("one boost, paid, runs for the boost days", func(t *testing.T) {
		v := liveVendor(t)
		days := num(v.mustGet("/vendor/promotions").M(t), "boostDays")
		id, amt := buyBoost(t, v)
		if !boostedUntil(t, v).IsZero() {
			t.Fatalf("boost ran before it was paid")
		}
		for _, r := range sendPayHere(t, "/purchases/payhere/notify", payHereNotice(id, amt, "", true), 2) {
			must(t, r, http.StatusOK)
		}
		want := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		if got := boostedUntil(t, v); !near(got, want) {
			t.Fatalf("boosted until %s, want about %s", got, want)
		}
	})

	t.Run("a second boost bought later adds its days after the first", func(t *testing.T) {
		v := liveVendor(t)
		days := num(v.mustGet("/vendor/promotions").M(t), "boostDays")
		id1, amt1 := buyBoost(t, v)
		sendPayHere(t, "/purchases/payhere/notify", payHereNotice(id1, amt1, "", true), 1)
		id2, amt2 := buyBoost(t, v)
		sendPayHere(t, "/purchases/payhere/notify", payHereNotice(id2, amt2, "", true), 1)
		want := time.Now().Add(time.Duration(2*days) * 24 * time.Hour)
		if got := boostedUntil(t, v); !near(got, want) {
			t.Fatalf("two boosts run until %s, want about %s (%v days each)", got, want, days)
		}
	})

	t.Run("two boosts paid at the same moment still add up", func(t *testing.T) {
		v := liveVendor(t)
		days := num(v.mustGet("/vendor/promotions").M(t), "boostDays")
		id1, amt1 := buyBoost(t, v)
		id2, amt2 := buyBoost(t, v)
		var wg sync.WaitGroup
		for _, p := range [][2]string{{id1, amt1}, {id2, amt2}} {
			wg.Add(1)
			go func(id, amt string) {
				defer wg.Done()
				sendPayHere(t, "/purchases/payhere/notify", payHereNotice(id, amt, "", true), 2)
			}(p[0], p[1])
		}
		wg.Wait()
		want := time.Now().Add(time.Duration(2*days) * 24 * time.Hour)
		if got := boostedUntil(t, v); !near(got, want) {
			t.Fatalf("two boosts paid together run until %s, want about %s", got, want)
		}
	})

	t.Run("a forged boost payment is refused", func(t *testing.T) {
		v := liveVendor(t)
		id, amt := buyBoost(t, v)
		r := sendPayHere(t, "/purchases/payhere/notify", payHereNotice(id, amt, "", false), 1)[0]
		if r.Status < 400 {
			t.Fatalf("forged notice accepted: %d %s", r.Status, truncate(r.Body))
		}
		if !boostedUntil(t, v).IsZero() {
			t.Fatalf("forged notice started the boost")
		}
	})
}

package httpapi_test

// The six-month seasonal package (scope 14.2): off until an admin prices it,
// sold through PayHere as a native "6 Month" recurring plan, and renewed
// from the end of the paid period.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// priceSixMonth gives a package a six-month price, the way the admin
// packages page saves it.
func (f *billingFixture) priceSixMonth(t *testing.T, slug string, price int) {
	t.Helper()
	ctx := context.Background()
	cfg, err := f.store.GetVendorPackages(ctx)
	must(t, err)
	for i := range cfg.Packages {
		if cfg.Packages[i].Slug == slug {
			cfg.Packages[i].SixMonthPrice = price
		}
	}
	must(t, f.store.SaveVendorPackages(ctx, cfg))
}

func TestSixMonthPackageCheckoutAndRenewal(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()
	f.setTier(t, "growth")

	// Off by default: no admin price, no six-month checkout.
	if s, _ := f.checkout(t, "growth", domain.IntervalSixMonth); s != http.StatusBadRequest {
		t.Fatalf("unpriced six-month checkout: status %d, want 400", s)
	}
	if s, _ := f.checkout(t, "growth", "quarterly"); s != http.StatusBadRequest {
		t.Fatalf("unknown interval: status %d, want 400", s)
	}

	f.priceSixMonth(t, "growth", 15000)
	status, fields := f.checkout(t, "growth", domain.IntervalSixMonth)
	if status != http.StatusOK {
		t.Fatalf("six-month checkout status %d", status)
	}
	if fields["amount"] != "15000.00" || fields["currency"] != "LKR" || fields["recurrence"] != "6 Month" ||
		fields["duration"] != "Forever" || !strings.Contains(fields["items"], "every 6 months") {
		t.Fatalf("six-month checkout fields wrong: %v", fields)
	}
	if fields["hash"] != f.ph.CheckoutHash(fields["order_id"], 1500000, "LKR") {
		t.Fatal("six-month checkout hash doesn't match the PayHere formula")
	}

	before := time.Now()
	paid := map[string]string{"order_id": fields["order_id"], "payment_id": "six1", "payhere_amount": "15000.00",
		"status_code": "2", "subscription_id": "sub-six", "recurring": "1", "method": "VISA"}
	if s := f.notify(t, paid, true); s != http.StatusOK {
		t.Fatalf("notify status %d", s)
	}
	sub := f.sub(t)
	if sub.Interval != domain.IntervalSixMonth || sub.Amount != 15000 || sub.Status != domain.SubActive || f.tier(t) != "growth" {
		t.Fatalf("after first six-month payment: %+v tier %s", sub, f.tier(t))
	}
	if sub.MonthlyAmount() != 2500 {
		t.Fatalf("six-month MRR = %d, want 2500", sub.MonthlyAmount())
	}
	lo, hi := domain.AddInterval(before, domain.IntervalSixMonth), domain.AddInterval(time.Now(), domain.IntervalSixMonth)
	if sub.CurrentPeriodEnd == nil || sub.CurrentPeriodEnd.Before(lo.Add(-time.Second)) || sub.CurrentPeriodEnd.After(hi.Add(time.Second)) {
		t.Fatalf("period end %v, want about six months from now (%v)", sub.CurrentPeriodEnd, lo)
	}

	// PayHere's renewal six months later extends from the paid period end.
	firstEnd := *sub.CurrentPeriodEnd
	renew := map[string]string{"order_id": fields["order_id"], "payment_id": "six2", "payhere_amount": "15000.00",
		"status_code": "2", "subscription_id": "sub-six", "recurring": "1", "method": "VISA"}
	if s := f.notify(t, renew, true); s != http.StatusOK {
		t.Fatalf("renewal notify status %d", s)
	}
	if got, want := *f.sub(t).CurrentPeriodEnd, domain.AddInterval(firstEnd, domain.IntervalSixMonth); !got.Equal(want) {
		t.Fatalf("renewed period end %v, want %v", got, want)
	}

	// The payment record names the period.
	txs, err := f.store.TransactionsByVendor(ctx, f.vendorID, 5)
	must(t, err)
	if len(txs) == 0 || !strings.Contains(txs[0].Description, "every 6 months") {
		t.Fatalf("transaction description doesn't name the period: %+v", txs)
	}

	// Same plan again is refused; switching to monthly is a new checkout.
	if s, _ := f.checkout(t, "growth", domain.IntervalSixMonth); s != http.StatusConflict {
		t.Fatalf("re-buying the current six-month plan: status %d, want 409", s)
	}
	if s, m := f.checkout(t, "growth", domain.IntervalMonthly); s != http.StatusOK || m["recurrence"] != "1 Month" {
		t.Fatalf("switch to monthly: %d %v", s, m)
	}

	// The vendor's billing page carries the six-month price.
	var billing struct {
		Packages []domain.VendorPackage `json:"packages"`
	}
	if s := getAuthJSON(t, f.srv, "/vendor/billing", f.ownerTok, &billing); s != http.StatusOK {
		t.Fatalf("vendor billing status %d", s)
	}
	found := false
	for _, p := range billing.Packages {
		if p.Slug == "growth" {
			found = p.SixMonthPrice == 15000
		}
	}
	if !found {
		t.Fatalf("vendor billing doesn't show the Growth six-month price: %+v", billing.Packages)
	}
}

func TestSixMonthPackageAdminPricingAndPublicAPI(t *testing.T) {
	f := newBillingFixture(t, false)
	grantAllAdmin(t, f.store, bilPrefix+"super")

	get := func() domain.PackagesConfig {
		t.Helper()
		var cfg domain.PackagesConfig
		if s := getAuthJSON(t, f.srv, "/admin/packages", f.superTok, &cfg); s != http.StatusOK {
			t.Fatalf("admin packages status %d", s)
		}
		return cfg
	}
	put := func(cfg domain.PackagesConfig) int {
		t.Helper()
		b, _ := json.Marshal(cfg)
		req, _ := http.NewRequest(http.MethodPut, f.srv.URL+"/admin/packages", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+f.superTok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	set := func(cfg domain.PackagesConfig, slug string, price int) domain.PackagesConfig {
		for i := range cfg.Packages {
			if cfg.Packages[i].Slug == slug {
				cfg.Packages[i].SixMonthPrice = price
			}
		}
		return cfg
	}

	// Every tier needs a price; a six-month-only tier is fine.
	unpriced := get()
	for i := range unpriced.Packages {
		if unpriced.Packages[i].Slug == "starter" {
			unpriced.Packages[i].MonthlyPrice, unpriced.Packages[i].YearlyPrice, unpriced.Packages[i].SixMonthPrice = 0, 0, 0
		}
	}
	if s := put(unpriced); s != http.StatusBadRequest {
		t.Fatalf("a tier with no price: status %d, want 400", s)
	}
	if s := put(set(get(), "growth", -1)); s != http.StatusBadRequest {
		t.Fatalf("negative six-month price: status %d, want 400", s)
	}
	if s := put(set(get(), "growth", 15000)); s != http.StatusOK {
		t.Fatalf("saving a six-month price: status %d", s)
	}

	res, err := http.Get(f.srv.URL + "/api/v1/packages")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var raw struct {
		Packages []map[string]any `json:"packages"`
	}
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	prices := map[string]any{}
	for _, p := range raw.Packages {
		prices[p["slug"].(string)] = p["sixMonthPrice"]
	}
	if prices["growth"] != float64(15000) || prices["pro"] != float64(0) || prices["starter"] != float64(0) {
		t.Fatalf("public sixMonthPrice = %v, want growth 15000, pro and starter 0", prices)
	}

	// Clearing the price takes the option away again.
	if s := put(set(get(), "growth", 0)); s != http.StatusOK {
		t.Fatalf("clearing the six-month price: status %d", s)
	}
	cfg := get()
	if g, _ := cfg.Package("growth"); g.Offers(domain.IntervalSixMonth) {
		t.Fatal("growth still offers six-month after the price was cleared")
	}
}

package httpapi_test

// Package promotions and analytics tiers: a free (Starter) vendor sees no
// analytics and has no included promotions but can pay for a boost; Growth
// sees basic analytics; Pro sees everything and spends its included
// promotions on boosts or a small campaign.

import (
	"encoding/json"
	"net/http"
	"testing"
)

func (f *adsFixture) setTier(vendorID, tier string) {
	f.t.Helper()
	if _, err := f.store.Pool.Exec(f.ctx, `UPDATE vendors SET tier=$2 WHERE id=$1`, vendorID, tier); err != nil {
		f.t.Fatal(err)
	}
}

func (f *adsFixture) placeData(vendorID string) map[string]any {
	f.t.Helper()
	p, err := f.store.PlaceByVendorID(f.ctx, vendorID)
	must(f.t, err)
	var m map[string]any
	must(f.t, json.Unmarshal(p.Data, &m))
	return m
}

func TestAnalyticsFollowThePackage(t *testing.T) {
	f := newAdsFixture(t)
	free, freeTok := f.vendor("Free Cafe", "coffee", 5.97, 80.43)
	growth, growthTok := f.vendor("Growth Cafe", "coffee", 5.97, 80.43)
	pro, proTok := f.vendor("Pro Cafe", "coffee", 5.97, 80.43)
	f.setTier(growth, "growth")
	f.setTier(pro, "pro")
	_ = free

	// Free: the dashboard keeps only Active Offers, reports are locked.
	st, body := call(t, f.srv, http.MethodGet, "/vendor/dashboard", freeTok, nil)
	if st != http.StatusOK || body["analytics"] != "none" {
		t.Fatalf("free dashboard: %d %v", st, body["analytics"])
	}
	kpis, _ := body["kpis"].([]any)
	if len(kpis) != 1 || kpis[0].(map[string]any)["id"] != "offers" {
		t.Fatalf("free kpis: %v", kpis)
	}
	st, body = call(t, f.srv, http.MethodGet, "/vendor/reports", freeTok, nil)
	if st != http.StatusOK || body["locked"] != true {
		t.Fatalf("free reports: %d %v", st, body)
	}
	for _, path := range []string{"/vendor/insights/search-trends", "/vendor/performance"} {
		if st, _ := call(t, f.srv, http.MethodGet, path, freeTok, nil); st != http.StatusPaymentRequired {
			t.Errorf("free %s: want 402, got %d", path, st)
		}
	}

	// Growth: basic analytics, no hourly or category trend, no full reports.
	st, body = call(t, f.srv, http.MethodGet, "/vendor/dashboard", growthTok, nil)
	if st != http.StatusOK || body["analytics"] != "basic" {
		t.Fatalf("growth dashboard: %d %v", st, body["analytics"])
	}
	if kpis, _ := body["kpis"].([]any); len(kpis) < 2 {
		t.Fatalf("growth should see its KPIs, got %v", kpis)
	}
	st, body = call(t, f.srv, http.MethodGet, "/vendor/reports", growthTok, nil)
	if st != http.StatusOK || body["analytics"] != "basic" || body["locked"] == true {
		t.Fatalf("growth reports: %d %v", st, body)
	}
	if pop, _ := body["popular"].([]any); len(pop) != 0 {
		t.Fatalf("growth should not get busiest hours: %v", pop)
	}
	for _, path := range []string{"/vendor/insights/search-trends", "/vendor/performance"} {
		if st, _ := call(t, f.srv, http.MethodGet, path, growthTok, nil); st != http.StatusPaymentRequired {
			t.Errorf("growth %s: want 402, got %d", path, st)
		}
	}

	// Pro: everything.
	st, body = call(t, f.srv, http.MethodGet, "/vendor/reports", proTok, nil)
	if st != http.StatusOK || body["analytics"] != "full" {
		t.Fatalf("pro reports: %d %v", st, body["analytics"])
	}
	if pop, _ := body["popular"].([]any); len(pop) != 24 {
		t.Fatalf("pro busiest hours: %d points", len(pop))
	}
	if st, b := call(t, f.srv, http.MethodGet, "/vendor/performance", proTok, nil); st != http.StatusOK || b["totals"] == nil {
		t.Fatalf("pro performance: %d %v", st, b)
	}
	if st, _ := call(t, f.srv, http.MethodGet, "/vendor/insights/search-trends", proTok, nil); st != http.StatusOK {
		t.Fatalf("pro search trends: %d", st)
	}

	// The entitlements the vendor app reads say the same.
	st, body = call(t, f.srv, http.MethodGet, "/vendor/entitlements", growthTok, nil)
	if ent, _ := body["entitlements"].(map[string]any); st != http.StatusOK || ent["analytics"] != "basic" {
		t.Fatalf("growth entitlements: %d %v", st, body)
	}
}

func TestFreeVendorPaysForABoost(t *testing.T) {
	f := newAdsFixture(t)
	vid, vtok := f.vendor("Boost Bar", "coffee", 5.97, 80.43)

	st, body := call(t, f.srv, http.MethodGet, "/vendor/promotions", vtok, nil)
	if st != http.StatusOK || body["includedPerMonth"] != float64(0) || body["boostPriceLkr"] != float64(1500) ||
		body["boostDays"] != float64(7) || body["paymentsEnabled"] != true {
		t.Fatalf("promotions: %d %v", st, body)
	}
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/promotions/boost", vtok, map[string]any{"useIncluded": true}); st != http.StatusPaymentRequired {
		t.Fatalf("free plan has no included promotions: want 402, got %d", st)
	}
	if d := f.placeData(vid); d["isSponsored"] == true || d["isBoosted"] == true {
		t.Fatalf("not boosted yet: %v %v", d["isSponsored"], d["isBoosted"])
	}

	st, body = call(t, f.srv, http.MethodPost, "/vendor/promotions/boost", vtok, map[string]any{})
	if st != http.StatusOK {
		t.Fatalf("paid boost: %d %v", st, body)
	}
	checkout, _ := body["checkout"].(map[string]any)
	pid, _ := checkout["purchaseId"].(string)
	if pid == "" || checkout["amountMinor"] != float64(150000) {
		t.Fatalf("checkout: %v", checkout)
	}
	// Nothing changes until the payment lands.
	if d := f.placeData(vid); d["isBoosted"] == true {
		t.Fatal("boost must wait for payment")
	}
	if st := f.payFake(pid, 150000); st != http.StatusOK {
		t.Fatalf("notify: %d", st)
	}
	d := f.placeData(vid)
	if d["isSponsored"] != true || d["isBoosted"] != true || d["boostedUntil"] == nil {
		t.Fatalf("after payment: sponsored %v boosted %v until %v", d["isSponsored"], d["isBoosted"], d["boostedUntil"])
	}
	_, body = call(t, f.srv, http.MethodGet, "/vendor/promotions", vtok, nil)
	if body["boostedUntil"] == nil {
		t.Fatalf("promotions should show the boost: %v", body)
	}
}

func TestProSpendsIncludedPromotions(t *testing.T) {
	f := newAdsFixture(t)
	vid, vtok := f.vendor("Pro Bar", "coffee", 5.97, 80.43)
	f.setTier(vid, "pro")

	// A small campaign paid with an included promotion.
	st, body := call(t, f.srv, http.MethodPost, "/vendor/ads", vtok, campaignBody("vendor", []string{"spots_feed"}, nil))
	if st != http.StatusCreated {
		t.Fatalf("create: %d %v", st, body)
	}
	cid := body["id"].(string)
	f.creative(cid, vtok, "/vendor/ads")
	if st, b := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/submit", vtok, nil); st != http.StatusOK {
		t.Fatalf("submit: %d %v", st, b)
	}
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/use-credit", vtok, nil); st != http.StatusConflict {
		t.Fatalf("use credit before approval: want 409, got %d", st)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/admin/ads/"+cid+"/approve", f.admin, map[string]any{}); st != http.StatusOK {
		t.Fatalf("approve: %d %v", st, b)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/use-credit", vtok, nil); st != http.StatusOK || b["status"] != "scheduled" {
		t.Fatalf("use credit: %d %v", st, b)
	}

	// Then a boost with the second, and the third is refused.
	if st, b := call(t, f.srv, http.MethodPost, "/vendor/promotions/boost", vtok, map[string]any{"useIncluded": true}); st != http.StatusOK {
		t.Fatalf("included boost: %d %v", st, b)
	}
	if d := f.placeData(vid); d["isBoosted"] != true {
		t.Fatal("included boost should boost the place straight away")
	}
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/promotions/boost", vtok, map[string]any{"useIncluded": true}); st != http.StatusConflict {
		t.Fatalf("third included promotion: want 409, got %d", st)
	}
	_, body = call(t, f.srv, http.MethodGet, "/vendor/promotions", vtok, nil)
	if body["includedPerMonth"] != float64(2) || body["usedThisMonth"] != float64(2) || body["remaining"] != float64(0) {
		t.Fatalf("promotions after spending: %v", body)
	}
}

// The admin package builder sets each package's included promotions and
// the boost price; a save from an older screen without promotion settings
// keeps the saved ones.
func TestAdminSetsPromotionsInPackageBuilder(t *testing.T) {
	f := newAdsFixture(t)
	reset := func() { _, _ = f.store.Pool.Exec(f.ctx, `DELETE FROM platform_settings WHERE key = 'vendor_packages'`) }
	reset()
	t.Cleanup(reset)
	vid, vtok := f.vendor("Admin Set Bar", "coffee", 5.97, 80.43)
	f.setTier(vid, "growth")

	st, cfg := call(t, f.srv, http.MethodGet, "/admin/packages", f.admin, nil)
	if st != http.StatusOK || cfg["catalogueVersion"] == nil || cfg["promotions"] == nil {
		t.Fatalf("get packages: %d %v", st, cfg)
	}
	pkgs := cfg["packages"].([]any)
	for _, p := range pkgs {
		if m := p.(map[string]any); m["slug"] == "growth" {
			m["includedPromotionsPerMonth"] = 1
		}
	}
	cfg["promotions"] = map[string]any{"boostPrice": 2500, "boostDays": 5, "campaignCreditImpressions": 3000}
	if st, b := call(t, f.srv, http.MethodPut, "/admin/packages", f.admin, cfg); st != http.StatusOK {
		t.Fatalf("save: %d %v", st, b)
	}
	_, body := call(t, f.srv, http.MethodGet, "/vendor/promotions", vtok, nil)
	if body["includedPerMonth"] != float64(1) || body["boostPriceLkr"] != float64(2500) || body["boostDays"] != float64(5) ||
		body["campaignCreditImpressions"] != float64(3000) {
		t.Fatalf("vendor sees: %v", body)
	}

	bad := map[string]any{}
	for k, v := range cfg {
		bad[k] = v
	}
	bad["promotions"] = map[string]any{"boostPrice": 2500, "boostDays": 99}
	if st, _ := call(t, f.srv, http.MethodPut, "/admin/packages", f.admin, bad); st != http.StatusBadRequest {
		t.Fatalf("boost of 99 days: want 400, got %d", st)
	}

	delete(cfg, "promotions")
	if st, b := call(t, f.srv, http.MethodPut, "/admin/packages", f.admin, cfg); st != http.StatusOK {
		t.Fatalf("save without promotions: %d %v", st, b)
	}
	_, body = call(t, f.srv, http.MethodGet, "/vendor/promotions", vtok, nil)
	if body["boostPriceLkr"] != float64(2500) {
		t.Fatalf("a save without promotions must keep them: %v", body)
	}
}

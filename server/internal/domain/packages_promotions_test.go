package domain

import "testing"

func hasFeature(p VendorPackage, id string) bool {
	for _, f := range p.Features {
		if f.ID == id {
			return true
		}
	}
	return false
}

func pkgBySlug(cfg PackagesConfig, slug string) VendorPackage {
	for _, p := range cfg.Packages {
		if p.Slug == slug {
			return p
		}
	}
	return VendorPackage{}
}

// A catalogue saved before analytics tiers existed gains the new features
// on the default packages, Pro gets its included promotions, and admin
// changes and custom packages stay as they were.
func TestUpgradeCatalogueKeepsAdminEdits(t *testing.T) {
	old := DefaultPackagesConfig()
	old.CatalogueVersion = 0
	old.Promotions = PromotionSettings{}
	strip := func(fs []PackageFeature) []PackageFeature {
		var out []PackageFeature
		for _, f := range fs {
			if f.ID != FeatAnalyticsBasic && f.ID != FeatAnalyticsFull {
				out = append(out, f)
			}
		}
		return out
	}
	old.FeaturePool = strip(old.FeaturePool)
	for i := range old.Packages {
		old.Packages[i].Features = strip(old.Packages[i].Features)
		old.Packages[i].IncludedPromotionsPerMonth = 0
		if old.Packages[i].Slug == "growth" {
			old.Packages[i].ActiveOffers = 7 // an admin edit
		}
	}
	old.Packages = append(old.Packages, VendorPackage{ID: "pkg_custom", Slug: "custom", Name: "Custom"})

	cfg := UpgradeCatalogue(old)
	if cfg.CatalogueVersion != CurrentCatalogueVersion {
		t.Fatalf("version %d", cfg.CatalogueVersion)
	}
	if cfg.Promotions != DefaultPromotionSettings() {
		t.Fatalf("promotions %+v", cfg.Promotions)
	}
	growth, pro, starter, custom := pkgBySlug(cfg, "growth"), pkgBySlug(cfg, "pro"), pkgBySlug(cfg, "starter"), pkgBySlug(cfg, "custom")
	if !hasFeature(growth, FeatAnalyticsBasic) || hasFeature(growth, FeatAnalyticsFull) || growth.ActiveOffers != 7 {
		t.Fatalf("growth %+v", growth)
	}
	if !hasFeature(pro, FeatAnalyticsFull) || pro.IncludedPromotionsPerMonth != 2 {
		t.Fatalf("pro %+v", pro)
	}
	if hasFeature(starter, FeatAnalyticsBasic) || hasFeature(starter, FeatAnalyticsFull) || starter.IncludedPromotionsPerMonth != 0 {
		t.Fatalf("starter %+v", starter)
	}
	if len(custom.Features) != 0 || custom.IncludedPromotionsPerMonth != 0 {
		t.Fatalf("custom package must be untouched: %+v", custom)
	}
	found := 0
	for _, f := range cfg.FeaturePool {
		if f.ID == FeatAnalyticsBasic || f.ID == FeatAnalyticsFull {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("master features missing analytics: %d", found)
	}

	// Once upgraded, an admin who takes analytics off Growth keeps it off.
	for i := range cfg.Packages {
		if cfg.Packages[i].Slug == "growth" {
			cfg.Packages[i].Features = strip(cfg.Packages[i].Features)
		}
	}
	again := UpgradeCatalogue(cfg)
	if hasFeature(pkgBySlug(again, "growth"), FeatAnalyticsBasic) {
		t.Fatal("upgrade must not run twice")
	}
}

func TestPromotionSettingsValidate(t *testing.T) {
	if msg := DefaultPromotionSettings().Validate(); msg != "" {
		t.Fatalf("defaults invalid: %s", msg)
	}
	for _, bad := range []PromotionSettings{
		{BoostPrice: -1, BoostDays: 7},
		{BoostPrice: 100, BoostDays: 0},
		{BoostPrice: 100, BoostDays: MaxBoostDays + 1},
		{BoostPrice: MaxBoostPrice + 1, BoostDays: 7},
		{BoostPrice: 100, BoostDays: 7, CampaignCreditImpressions: -1},
		{BoostPrice: 100, BoostDays: 7, CampaignCreditImpressions: MaxCampaignCreditImpressions + 1},
	} {
		if bad.Validate() == "" {
			t.Errorf("%+v should be invalid", bad)
		}
	}
	if (PromotionSettings{BoostPrice: 0, BoostDays: 7}).Validate() != "" {
		t.Error("price 0 turns paid boosts off and is valid")
	}
}

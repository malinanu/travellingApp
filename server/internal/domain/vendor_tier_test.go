package domain

import "testing"

// legacyV1Catalogue is a catalogue saved before vendor tiers: Free,
// Growth LKR 2,900 and Pro LKR 5,900, with Priority Category Ranking.
func legacyV1Catalogue() PackagesConfig {
	ranking := PackageFeature{ID: LegacyFeatPriorityRanking, Name: "Priority Category Ranking"}
	pool := []PackageFeature{{ID: "feat_map_pin", Name: "Map pin"}, ranking}
	return PackagesConfig{
		CatalogueVersion: 1,
		FeaturePool:      pool,
		Promotions:       DefaultPromotionSettings(),
		Packages: []VendorPackage{
			{Slug: "starter", Name: "Free", Tagline: "For getting verified and visible on the map", Currency: PackageCurrency},
			{Slug: "growth", Name: "Growth", Tagline: "For busy spots driving recurring footfall and flash sales", Currency: PackageCurrency,
				MonthlyPrice: 2900, YearlyPrice: 29000, Badge: "Most Popular", Highlighted: true,
				Features: []PackageFeature{{ID: "feat_map_pin"}, ranking}},
			// The admin had renamed and repriced Pro, and set its included
			// promotions to none.
			{Slug: "pro", Name: "Premier", Currency: PackageCurrency, MonthlyPrice: 7500, YearlyPrice: 75000,
				ExcludedFeatures: []string{LegacyFeatPriorityRanking}, IncludedPromotionsPerMonth: 0},
		},
	}
}

func TestUpgradeCatalogueToTiers(t *testing.T) {
	cfg := UpgradeCatalogue(legacyV1Catalogue())
	if cfg.CatalogueVersion != CurrentCatalogueVersion {
		t.Fatalf("version %d", cfg.CatalogueVersion)
	}
	starter, _ := cfg.Package("starter")
	growth, _ := cfg.Package("growth")
	pro, _ := cfg.Package("pro")
	if starter.Name != "Small cafe" || starter.MonthlyPrice != 3000 || starter.YearlyPrice != 30000 {
		t.Errorf("starter: %+v", starter)
	}
	if growth.Name != "Mid-range" || growth.MonthlyPrice != 6000 || growth.Badge != "" || growth.Highlighted {
		t.Errorf("growth: %+v", growth)
	}
	// The admin's own name, price and promotions are kept.
	if pro.Name != "Premier" || pro.MonthlyPrice != 7500 || pro.IncludedPromotionsPerMonth != 0 {
		t.Errorf("pro lost admin edits: %+v", pro)
	}
	// Ranking is gone everywhere; growth keeps the sponsored slot it gave.
	for _, f := range cfg.FeaturePool {
		if SellsRanking(f) {
			t.Errorf("pool still has %+v", f)
		}
	}
	has := func(p VendorPackage, id string) bool {
		for _, f := range p.Features {
			if f.ID == id {
				return true
			}
		}
		return false
	}
	if !has(growth, FeatSponsoredSlot) || has(growth, LegacyFeatPriorityRanking) {
		t.Errorf("growth features: %+v", growth.Features)
	}
	if len(pro.ExcludedFeatures) != 1 || pro.ExcludedFeatures[0] != FeatSponsoredSlot {
		t.Errorf("pro excluded: %v", pro.ExcludedFeatures)
	}
	// Upgrading again changes nothing.
	again := UpgradeCatalogue(cfg)
	if a, _ := again.Package("pro"); a.Name != "Premier" || len(again.FeaturePool) != len(cfg.FeaturePool) {
		t.Errorf("second upgrade changed the catalogue")
	}
}

func TestUpgradeCatalogueFromV0AddsNoSponsoredSlot(t *testing.T) {
	// A v0 catalogue whose admin had taken ranking out of growth: the
	// upgrade mustn't hand growth a sponsored slot it never had.
	cfg := legacyV1Catalogue()
	cfg.CatalogueVersion = 0
	cfg.FeaturePool = []PackageFeature{{ID: "feat_map_pin"}}
	cfg.Packages[1].Features = []PackageFeature{{ID: "feat_map_pin"}}
	cfg = UpgradeCatalogue(cfg)
	growth, _ := cfg.Package("growth")
	for _, f := range growth.Features {
		if f.ID == FeatSponsoredSlot || SellsRanking(f) {
			t.Fatalf("growth got %s", f.ID)
		}
	}
}

func TestDefaultTiersSellNoRanking(t *testing.T) {
	cfg := DefaultPackagesConfig()
	if len(cfg.Packages) != 3 {
		t.Fatalf("%d default tiers", len(cfg.Packages))
	}
	for _, p := range cfg.Packages {
		if p.MonthlyPrice <= 0 {
			t.Errorf("%s has no monthly price", p.Slug)
		}
		for _, f := range p.Features {
			if SellsRanking(f) {
				t.Errorf("%s sells ranking: %s", p.Slug, f.ID)
			}
		}
	}
	for _, f := range cfg.FeaturePool {
		if SellsRanking(f) {
			t.Errorf("pool sells ranking: %s", f.ID)
		}
	}
	if !SellsRanking(PackageFeature{ID: "x", Name: "Top Ranking"}) || SellsRanking(PackageFeature{ID: FeatSponsoredSlot, Name: "Sponsored Slot"}) {
		t.Error("SellsRanking misjudged")
	}
}

func TestCatalogueTierLookup(t *testing.T) {
	cfg := DefaultPackagesConfig()
	if p, ok := cfg.Tier("pro"); !ok || p.Name != "Upper range" {
		t.Errorf("pro: %v %+v", ok, p)
	}
	// Anything that isn't a tier reads as the default tier.
	for _, slug := range []string{"", "Free", "gone"} {
		if p, ok := cfg.Tier(slug); ok || p.Slug != DefaultTierSlug {
			t.Errorf("%q: %v %s", slug, ok, p.Slug)
		}
	}
	if got := cfg.TierPrice("growth", IntervalYearly); got != 60000 {
		t.Errorf("growth yearly = %d", got)
	}
}

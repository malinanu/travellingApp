package domain

import "time"

// PackageFeature represents a distinct feature capability that can be allocated
// to a vendor tier or held in the master feature pool.
type PackageFeature struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"` // discovery | marketing | loyalty | operations | insights | trust
	Icon        string `json:"icon"`
}

// VendorPackage represents a subscription tier for local business vendors.
type VendorPackage struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"` // starter | growth | pro
	Name    string `json:"name"` // Free | Growth | Pro
	Tagline string `json:"tagline"`
	// Prices are whole rupees in Currency (always LKR, what PayHere charges).
	// The starter package must stay free: it's where lapsed plans land.
	Currency     string `json:"currency"`
	MonthlyPrice int    `json:"monthlyPrice"` // 0 | 2900 | 5900
	YearlyPrice  int    `json:"yearlyPrice"`  // 0 | 29000 | 59000
	// SixMonthPrice is the seasonal package: one charge for six months.
	// 0 means the package isn't offered on six-month billing, which is the
	// default until an admin sets a price.
	SixMonthPrice      int              `json:"sixMonthPrice"`
	Badge              string           `json:"badge,omitempty"` // "Most Popular" | "Best Value"
	Highlighted        bool             `json:"highlighted"`
	ActiveOffers       int              `json:"activeOffers"`       // 1, 5, -1 (unlimited)
	FlashSalesPerMonth int              `json:"flashSalesPerMonth"` // 0, 2, -1 (unlimited)
	TeamSeats          int              `json:"teamSeats"`          // 1, 3, -1 (unlimited)
	Features           []PackageFeature `json:"features"`
	ExcludedFeatures   []string         `json:"excludedFeatures,omitempty"`
	SortOrder          int              `json:"sortOrder"`

	// ActiveEvents caps upcoming published events and GalleryPhotos caps
	// listing gallery photos (-1 unlimited). nil means "not set yet" (a
	// catalogue saved before these existed) and resolves to the tier's
	// default; see package_limits.go.
	ActiveEvents  *int `json:"activeEvents,omitempty"`
	GalleryPhotos *int `json:"galleryPhotos,omitempty"`
	// IncludedPromotionsPerMonth is how many promotions (a profile boost,
	// or an ad campaign up to PromotionSettings.CampaignCreditImpressions)
	// the plan includes each calendar month, Sri Lanka time. 0 = none,
	// -1 = unlimited. Anything beyond is paid for one at a time.
	IncludedPromotionsPerMonth int `json:"includedPromotionsPerMonth"`
}

// PromotionSettings are the admin-set prices and sizes of one-off
// promotions, which any vendor, free plan included, can buy.
type PromotionSettings struct {
	// BoostPrice is what one profile boost costs, in whole rupees (LKR).
	// 0 means boosts aren't sold (plans' included boosts still work).
	BoostPrice int `json:"boostPrice"`
	// BoostDays is how long one boost lasts.
	BoostDays int `json:"boostDays"`
	// CampaignCreditImpressions is the largest ad campaign (in
	// impressions) one included promotion pays for. 0 means included
	// promotions can't be spent on ad campaigns.
	CampaignCreditImpressions int `json:"campaignCreditImpressions"`
}

// Bounds the admin can set promotion settings within.
const (
	MaxBoostDays                 = 30
	MaxBoostPrice                = 1_000_000
	MaxCampaignCreditImpressions = 5_000_000
	MaxIncludedPromotionsPlan    = 100
)

// DefaultPromotionSettings: LKR 1,500 for a 7-day boost; an included
// promotion covers an ad campaign of up to 5,000 impressions.
func DefaultPromotionSettings() PromotionSettings {
	return PromotionSettings{BoostPrice: 1500, BoostDays: 7, CampaignCreditImpressions: 5000}
}

// Validate reports what's wrong with admin-entered settings ("" = fine).
func (p PromotionSettings) Validate() string {
	switch {
	case p.BoostPrice < 0 || p.BoostPrice > MaxBoostPrice:
		return "boost price must be between 0 and 1,000,000 rupees"
	case p.BoostDays < 1 || p.BoostDays > MaxBoostDays:
		return "a boost must last between 1 and 30 days"
	case p.CampaignCreditImpressions < 0 || p.CampaignCreditImpressions > MaxCampaignCreditImpressions:
		return "included campaign impressions must be between 0 and 5,000,000"
	}
	return ""
}

// PackagesConfig represents the complete package configuration stored in platform_settings.
type PackagesConfig struct {
	Packages    []VendorPackage  `json:"packages"`
	FeaturePool []PackageFeature `json:"featurePool"`
	// Promotions are the one-off promotion prices (profile boosts).
	Promotions PromotionSettings `json:"promotions"`
	// CatalogueVersion says which catalogue features a saved config knows
	// about; UpgradeCatalogue brings an older one up to date.
	CatalogueVersion int       `json:"catalogueVersion"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// CurrentCatalogueVersion: 1 added the analytics features, included
// promotions and promotion settings.
const CurrentCatalogueVersion = 1

// DefaultMasterFeatures provides the canonical master pool of all Spotto features.
func DefaultMasterFeatures() []PackageFeature {
	return []PackageFeature{
		{
			ID:          "feat_map_pin",
			Name:        "Verified Map Pin & Profile",
			Description: "Pin on the traveller discovery map, photos, operating hours, tags, and contact links.",
			Category:    "discovery",
			Icon:        "MapPin",
		},
		{
			ID:          "feat_br_badge",
			Name:        "BR Verification Badge",
			Description: "Official business registration trust checkmark verified against government records.",
			Category:    "trust",
			Icon:        "ShieldCheck",
		},
		{
			ID:          "feat_active_offers_1",
			Name:        "1 Active Always-On Deal / Offer",
			Description: "Publish 1 deal or discount visible to all nearby travellers.",
			Category:    "marketing",
			Icon:        "Tag",
		},
		{
			ID:          "feat_active_offers_5",
			Name:        "Up to 5 Active Offers",
			Description: "Run 5 concurrent promotions (happy hours, combo lunches, sunset specials).",
			Category:    "marketing",
			Icon:        "Layers",
		},
		{
			ID:          "feat_active_offers_unlimited",
			Name:        "Unlimited Active Offers",
			Description: "Uncapped simultaneous deals, seasonal tasting menus, and event specials.",
			Category:    "marketing",
			Icon:        "Infinity",
		},
		{
			ID:          "feat_qr_scanner",
			Name:        "Single-Use QR Scanner",
			Description: "Anti-fraud scanner tool for verifying and redeeming traveller voucher claims.",
			Category:    "operations",
			Icon:        "QrCode",
		},
		{
			ID:          "feat_staff_seat_1",
			Name:        "1 Staff Scanner Seat",
			Description: "Single staff login credential for counter redemption scans.",
			Category:    "operations",
			Icon:        "User",
		},
		{
			ID:          "feat_stamp_cards",
			Name:        "Digital Stamp Cards",
			Description: "Automated loyalty stamps on traveller smartphones driving repeat visits.",
			Category:    "loyalty",
			Icon:        "Award",
		},
		{
			ID:          "feat_flash_sales_2",
			Name:        "2 Geofenced 3km Flash Sales / mo",
			Description: "Broadcast high-urgency notifications to active travellers within 3km of your venue.",
			Category:    "marketing",
			Icon:        "Zap",
		},
		{
			ID:          "feat_flash_sales_unlimited",
			Name:        "Unlimited Geofenced Flash Sales",
			Description: "Real-time flash sales push whenever you have open tables or empty surf slots.",
			Category:    "marketing",
			Icon:        "Radio",
		},
		{
			ID:          "feat_reservations",
			Name:        "Table & Session Reservations",
			Description: "Accept direct bookings for tables, surf sessions, or tours with confirmation SMS.",
			Category:    "operations",
			Icon:        "Calendar",
		},
		{
			ID:          "feat_promo_reel",
			Name:        "Behind-the-Scenes Promo Reel",
			Description: "Featured short video in travellers' daily inspiration feed highlighting your venue.",
			Category:    "marketing",
			Icon:        "Film",
		},
		{
			ID:          "feat_team_seats_3",
			Name:        "3 Team Seats (1 Manager + 2 Scanners)",
			Description: "Multi-staff access with separate permissions for shift leads and cashiers.",
			Category:    "operations",
			Icon:        "Users",
		},
		{
			ID:          "feat_priority_ranking",
			Name:        "Priority Category Ranking",
			Description: "Promoted placement near the top of category lists (e.g. #1 cafe in Mirissa).",
			Category:    "discovery",
			Icon:        "TrendingUp",
		},
		{
			ID:          "feat_quest_sponsorship",
			Name:        "Town Daily Quest Sponsorship Priority",
			Description: "Featured as a primary checkpoint on travellers' gamified island quest trails.",
			Category:    "marketing",
			Icon:        "Compass",
		},
		{
			ID:          "feat_vip_top_spot",
			Name:        "VIP Top-Spot Map Pin",
			Description: "Prominent golden map marker with pulsing halo that stands out at all zoom levels.",
			Category:    "discovery",
			Icon:        "Crown",
		},
		{
			ID:          "feat_geo_heatmap",
			Name:        "Geo Demand Heatmap Analytics",
			Description: "Live traveller footfall density, competitor trends, and seasonal tourist influx maps.",
			Category:    "insights",
			Icon:        "BarChart3",
		},
		{
			ID:          FeatAnalyticsBasic,
			Name:        "Performance Analytics",
			Description: "Profile views, map appearances, direction, call and website taps, and the 7-day traffic chart.",
			Category:    "insights",
			Icon:        "LineChart",
		},
		{
			ID:          FeatAnalyticsFull,
			Name:        "Advanced Analytics & Business Report",
			Description: "Unique visitors, people nearby, busiest hours, category benchmark, search trends and comparison with nearby spots.",
			Category:    "insights",
			Icon:        "PieChart",
		},
		{
			ID:          "feat_team_seats_unlimited",
			Name:        "Up to 5 Managers + Unlimited Staff",
			Description: "Full enterprise governance, multi-shift scanner accounts, and audit log tracking.",
			Category:    "operations",
			Icon:        "ShieldAlert",
		},
	}
}

// Catalogue features that unlock vendor analytics. An admin allocates
// them to packages in the package builder like any other feature.
const (
	FeatAnalyticsBasic = "feat_analytics_basic"
	FeatAnalyticsFull  = "feat_analytics_full"
)

// Package slugs and billing constants.
const (
	PackageCurrency = "LKR"
	// FreePackageSlug is the tier every vendor starts on and falls back to
	// when a paid plan lapses.
	FreePackageSlug = "starter"
)

// Package returns the package with this slug.
func (c PackagesConfig) Package(slug string) (VendorPackage, bool) {
	for _, p := range c.Packages {
		if p.Slug == slug {
			return p, true
		}
	}
	return VendorPackage{}, false
}

// Price is the package price for one billing interval (monthly, six_month
// or yearly). 0 means the package isn't sold on that interval.
func (p VendorPackage) Price(interval string) int {
	switch interval {
	case IntervalYearly:
		return p.YearlyPrice
	case IntervalSixMonth:
		return p.SixMonthPrice
	}
	return p.MonthlyPrice
}

// Offers reports whether the package can be bought on this interval.
func (p VendorPackage) Offers(interval string) bool {
	return ValidInterval(interval) && p.Price(interval) > 0
}

// DefaultPackagesConfig generates the default vendor packages (Free,
// LKR 2,900 and LKR 5,900 a month; yearly is 10x monthly) and their
// initial feature allocations.
func DefaultPackagesConfig() PackagesConfig {
	features := DefaultMasterFeatures()
	fMap := make(map[string]PackageFeature, len(features))
	for _, f := range features {
		fMap[f.ID] = f
	}

	starterFeatures := []PackageFeature{
		fMap["feat_map_pin"],
		fMap["feat_br_badge"],
		fMap["feat_active_offers_1"],
		fMap["feat_qr_scanner"],
		fMap["feat_staff_seat_1"],
	}

	growthFeatures := []PackageFeature{
		fMap["feat_map_pin"],
		fMap["feat_br_badge"],
		fMap["feat_active_offers_5"],
		fMap["feat_qr_scanner"],
		fMap["feat_stamp_cards"],
		fMap["feat_flash_sales_2"],
		fMap["feat_reservations"],
		fMap["feat_promo_reel"],
		fMap["feat_team_seats_3"],
		fMap["feat_priority_ranking"],
		fMap[FeatAnalyticsBasic],
	}

	proFeatures := []PackageFeature{
		fMap["feat_map_pin"],
		fMap["feat_br_badge"],
		fMap["feat_active_offers_unlimited"],
		fMap["feat_qr_scanner"],
		fMap["feat_stamp_cards"],
		fMap["feat_flash_sales_unlimited"],
		fMap["feat_reservations"],
		fMap["feat_promo_reel"],
		fMap["feat_quest_sponsorship"],
		fMap["feat_vip_top_spot"],
		fMap["feat_geo_heatmap"],
		fMap[FeatAnalyticsBasic],
		fMap[FeatAnalyticsFull],
		fMap["feat_team_seats_unlimited"],
	}

	cfg := PackagesConfig{
		Packages: []VendorPackage{
			{
				ID:                 "pkg_starter",
				Slug:               "starter",
				Name:               "Free",
				Tagline:            "For getting verified and visible on the map",
				Currency:           PackageCurrency,
				MonthlyPrice:       0,
				YearlyPrice:        0,
				Badge:              "",
				Highlighted:        false,
				ActiveOffers:       1,
				FlashSalesPerMonth: 0,
				TeamSeats:          1,
				Features:           starterFeatures,
				ExcludedFeatures: []string{
					"feat_stamp_cards",
					"feat_flash_sales_2",
					"feat_reservations",
					"feat_geo_heatmap",
					"feat_vip_top_spot",
					FeatAnalyticsBasic,
					FeatAnalyticsFull,
				},
				SortOrder: 1,
			},
			{
				ID:                 "pkg_growth",
				Slug:               "growth",
				Name:               "Growth",
				Tagline:            "For busy spots driving recurring footfall and flash sales",
				Currency:           PackageCurrency,
				MonthlyPrice:       2900,
				YearlyPrice:        29000,
				Badge:              "Most Popular",
				Highlighted:        true,
				ActiveOffers:       5,
				FlashSalesPerMonth: 2,
				TeamSeats:          3,
				Features:           growthFeatures,
				ExcludedFeatures: []string{
					"feat_flash_sales_unlimited",
					"feat_vip_top_spot",
					"feat_geo_heatmap",
					"feat_quest_sponsorship",
					FeatAnalyticsFull,
				},
				SortOrder: 2,
			},
			{
				ID:                 "pkg_pro",
				Slug:               "pro",
				Name:               "Pro",
				Tagline:            "For premier venues seeking regional leadership and quest fame",
				Currency:           PackageCurrency,
				MonthlyPrice:       5900,
				YearlyPrice:        59000,
				Badge:              "Best Value",
				Highlighted:        false,
				ActiveOffers:       -1, // unlimited
				FlashSalesPerMonth: -1, // unlimited
				TeamSeats:          -1, // unlimited staff, 5 managers
				Features:           proFeatures,
				ExcludedFeatures:   []string{},
				SortOrder:          3,
				// Pro includes two promotions a month: profile boosts or
				// small ad campaigns, the vendor's pick.
				IncludedPromotionsPerMonth: 2,
			},
		},
		FeaturePool:      features,
		Promotions:       DefaultPromotionSettings(),
		CatalogueVersion: CurrentCatalogueVersion,
		UpdatedAt:        time.Now(),
	}
	FillPackageLimitDefaults(&cfg)
	return cfg
}

// UpgradeCatalogue brings a config saved before CurrentCatalogueVersion up
// to date without undoing the admin's edits: catalogue features the saved
// pool lacks are added to it, and to each default package (by slug) that
// gets them by default, unless the admin excluded them there; included
// promotions and promotion settings get their defaults. A config that is
// already current is returned unchanged. Packages the admin created get
// no new features: what they include is the admin's call.
func UpgradeCatalogue(cfg PackagesConfig) PackagesConfig {
	if cfg.CatalogueVersion >= CurrentCatalogueVersion {
		return cfg
	}
	def := DefaultPackagesConfig()
	inPool := map[string]bool{}
	for _, f := range cfg.FeaturePool {
		inPool[f.ID] = true
	}
	added := map[string]PackageFeature{}
	for _, f := range def.FeaturePool {
		if !inPool[f.ID] {
			cfg.FeaturePool = append(cfg.FeaturePool, f)
			added[f.ID] = f
		}
	}
	pkgs := make([]VendorPackage, len(cfg.Packages))
	copy(pkgs, cfg.Packages)
	for i := range pkgs {
		p := &pkgs[i]
		d, ok := def.Package(p.Slug)
		if !ok {
			continue
		}
		has := map[string]bool{}
		for _, f := range p.Features {
			has[f.ID] = true
		}
		excluded := map[string]bool{}
		for _, id := range p.ExcludedFeatures {
			excluded[id] = true
		}
		feats := append([]PackageFeature(nil), p.Features...)
		for _, f := range d.Features {
			if _, isNew := added[f.ID]; isNew && !has[f.ID] && !excluded[f.ID] {
				feats = append(feats, f)
			}
		}
		p.Features = feats
		ex := append([]string(nil), p.ExcludedFeatures...)
		for _, id := range d.ExcludedFeatures {
			if _, isNew := added[id]; isNew && !excluded[id] && !has[id] {
				ex = append(ex, id)
			}
		}
		p.ExcludedFeatures = ex
		if p.IncludedPromotionsPerMonth == 0 {
			p.IncludedPromotionsPerMonth = d.IncludedPromotionsPerMonth
		}
	}
	cfg.Packages = pkgs
	if cfg.Promotions == (PromotionSettings{}) {
		cfg.Promotions = DefaultPromotionSettings()
	}
	cfg.CatalogueVersion = CurrentCatalogueVersion
	return cfg
}

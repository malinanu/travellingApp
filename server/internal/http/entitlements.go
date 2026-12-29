package httpapi

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
)

// VendorEntitlements summarizes the active feature limits and flags for a
// vendor's current subscription tier from the admin-managed package catalogue.
type VendorEntitlements struct {
	Tier               string   `json:"tier"`
	ActiveOffersLimit  int      `json:"activeOffersLimit"`  // -1 = unlimited
	FlashSalesPerMonth int      `json:"flashSalesPerMonth"` // -1 = unlimited
	TeamSeats          int      `json:"teamSeats"`          // -1 = unlimited
	ActiveEventsLimit  int      `json:"activeEventsLimit"`  // upcoming published events, -1 = unlimited
	GalleryPhotosLimit int      `json:"galleryPhotosLimit"` // -1 = unlimited
	PromoReel          bool     `json:"promoReel"`          // may upload a promo video
	SponsoredSlot      bool     `json:"sponsoredSlot"`
	FeatureIDs         []string `json:"featureIds"`
	// Analytics is how much of the vendor analytics the plan shows:
	// "none", "basic" or "full" (see analyticsLevel).
	Analytics string `json:"analytics"`
	// IncludedPromotionsPerMonth: boosts or small campaigns the plan
	// includes each month (-1 = unlimited).
	IncludedPromotionsPerMonth int `json:"includedPromotionsPerMonth"`
}

// Vendor analytics levels.
const (
	AnalyticsNone  = "none"
	AnalyticsBasic = "basic"
	AnalyticsFull  = "full"
)

// analyticsLevel: the full level comes with the advanced analytics
// feature (or the older geo demand heatmap feature Pro already had); the
// basic level with the performance analytics feature.
func analyticsLevel(featureIDs []string) string {
	level := AnalyticsNone
	for _, id := range featureIDs {
		switch strings.ToLower(id) {
		case domain.FeatAnalyticsFull, "feat_geo_heatmap":
			return AnalyticsFull
		case domain.FeatAnalyticsBasic:
			level = AnalyticsBasic
		}
	}
	return level
}

// AtLeast reports whether the plan's analytics level is level or more.
func (e VendorEntitlements) AtLeast(level string) bool {
	rank := map[string]int{AnalyticsNone: 0, AnalyticsBasic: 1, AnalyticsFull: 2}
	return rank[e.Analytics] >= rank[level]
}

func (s *Server) resolveVendorEntitlements(ctx context.Context, v domain.Vendor) VendorEntitlements {
	cfg := domain.DefaultPackagesConfig()
	if loaded, err := s.Store.GetVendorPackages(ctx); err != nil {
		log.Printf("entitlements: load package catalogue for vendor=%s, using the default catalogue: %v", v.ID, err)
	} else if len(loaded.Packages) > 0 {
		cfg = loaded
	}
	return ResolveEntitlementsForPackages(string(v.Tier), cfg)
}

// ResolveEntitlementsForPackages resolves a vendor's tier limits and sponsored-slot
// eligibility from the given package catalogue.
func ResolveEntitlementsForPackages(rawTier string, cfg domain.PackagesConfig) VendorEntitlements {
	tier := strings.ToLower(strings.TrimSpace(rawTier))
	if tier == "" {
		tier = domain.DefaultTierSlug
	}

	var matched *domain.VendorPackage
	for i := range cfg.Packages {
		p := &cfg.Packages[i]
		if strings.EqualFold(p.Slug, tier) || strings.EqualFold(p.ID, tier) {
			matched = p
			break
		}
	}
	if matched == nil && len(cfg.Packages) > 0 {
		matched = &cfg.Packages[0]
	}

	ent := VendorEntitlements{
		Tier:               tier,
		ActiveOffersLimit:  1,
		FlashSalesPerMonth: 0,
		TeamSeats:          1,
		ActiveEventsLimit:  domain.DefaultActiveEvents(tier),
		GalleryPhotosLimit: domain.DefaultGalleryPhotos(tier),
		SponsoredSlot:      tier == "growth" || tier == "pro",
		Analytics:          AnalyticsNone,
	}
	if matched == nil {
		return ent
	}
	ent.IncludedPromotionsPerMonth = matched.IncludedPromotionsPerMonth

	ent.ActiveOffersLimit = matched.ActiveOffers
	ent.FlashSalesPerMonth = matched.FlashSalesPerMonth
	ent.TeamSeats = matched.TeamSeats
	ent.ActiveEventsLimit = matched.EventsLimit()
	ent.GalleryPhotosLimit = matched.GalleryLimit()
	// The sponsored slot follows the package's features, so an admin who
	// edits the catalogue controls it (it used to be hardcoded to growth/pro).
	ent.SponsoredSlot = false
	for _, f := range matched.Features {
		ent.FeatureIDs = append(ent.FeatureIDs, f.ID)
		if sponsoredFeature(f.ID) {
			ent.SponsoredSlot = true
		}
		if strings.EqualFold(f.ID, featPromoReel) {
			ent.PromoReel = true
		}
	}
	ent.Analytics = analyticsLevel(ent.FeatureIDs)
	return ent
}

// handleVendorEntitlements returns the calling vendor's active tier limits and
// current usage counts.
func (s *Server) handleVendorEntitlements(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ent := s.resolveVendorEntitlements(r.Context(), v)
	ctx := r.Context()
	activeOffers, _ := s.Store.ActiveOfferCount(ctx, v.ID)
	flashSales, _ := s.Store.FlashSalesSince(ctx, v.ID, colomboMonthStart(time.Now()))
	seats, _ := s.Store.VendorSeatsInUse(ctx, v.ID)
	promos, _ := s.Store.PromotionCreditsUsedSince(ctx, v.ID, colomboMonthStart(time.Now()))
	events, _ := s.Store.UpcomingPublishedEventCount(ctx, v.ID, "", time.Now())
	gallery, _ := s.Store.VendorMediaCount(ctx, v.ID, mediaRoleGallery)
	writeJSON(w, http.StatusOK, map[string]any{
		"entitlements": ent,
		"usage": map[string]any{
			"activeOffers":        activeOffers,
			"flashSalesThisMonth": flashSales,
			"teamSeats":           seats,
			"promotionsThisMonth": promos,
			"activeEvents":        events,
			"galleryPhotos":       gallery,
		},
	})
}

// Feature IDs from the package catalogue that unlock a capability. An
// admin who edits a package's features in the catalogue changes these.
const featReservations = "feat_reservations"

// Has reports whether the vendor's plan includes the catalogue feature id.
func (e VendorEntitlements) Has(featureID string) bool {
	for _, f := range e.FeatureIDs {
		if strings.EqualFold(f, featureID) {
			return true
		}
	}
	return false
}

// colomboMonthStart is midnight on the 1st of now's month in Sri Lanka,
// when monthly plan allowances (flash sales) reset.
func colomboMonthStart(now time.Time) time.Time {
	t := now.In(domain.ColomboTZ)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, domain.ColomboTZ)
}

// requireFeature writes a 402 with msg and returns false when the vendor's
// plan doesn't include featureID.
func (s *Server) requireFeature(w http.ResponseWriter, r *http.Request, v domain.Vendor, featureID, msg string) bool {
	if s.resolveVendorEntitlements(r.Context(), v).Has(featureID) {
		return true
	}
	writeErr(w, http.StatusPaymentRequired, msg)
	return false
}

// sponsoredFeature reports whether a package feature makes the vendor
// eligible for the labelled sponsored slot (domain.FeatSponsoredSlot, and
// older sponsor/featured/top-spot features). It never moves a place within
// ranked results: the slot is separate (sponsored_slot.go).
func sponsoredFeature(id string) bool {
	fid := strings.ToLower(id)
	for _, k := range []string{"sponsor", "featured", "top_spot"} {
		if strings.Contains(fid, k) {
			return true
		}
	}
	return false
}

package httpapi

import (
	"fmt"
	"log"
	"net/http"

	"github.com/spotto/server/internal/domain"
)

// handlePublicPackages returns the active vendor packages for marketing website pricing page.
func (s *Server) handlePublicPackages(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetVendorPackages(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	// The pricing page also says how long deals are free.
	deals := s.dealsSettings(r.Context())
	writeJSON(w, http.StatusOK, struct {
		domain.PackagesConfig
		FreePeriod publicFreePeriod `json:"freePeriod"`
	}{cfg, publicFreePeriod{VisitsPerMonth: deals.FreeVisitsPerMonth, Months: deals.FreeMonths}})
}

// handleAdminGetPackages returns the full package configuration and feature pool for the Command Center.
func (s *Server) handleAdminGetPackages(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetVendorPackages(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// handleAdminSavePackages updates packages, feature allocations, and pricing.
func (s *Server) handleAdminSavePackages(w http.ResponseWriter, r *http.Request) {
	var req domain.PackagesConfig
	if !readJSON(w, r, &req) {
		return
	}

	if len(req.Packages) == 0 {
		writeErr(w, http.StatusBadRequest, "Add at least one package.")
		return
	}

	// Validate and sanitize each package
	seenSlugs := make(map[string]bool, len(req.Packages))
	for i := range req.Packages {
		pkg := &req.Packages[i]
		if pkg.Slug == "" || pkg.Name == "" {
			writeErr(w, http.StatusBadRequest, "Every package needs a slug and a name.")
			return
		}
		if seenSlugs[pkg.Slug] {
			writeErr(w, http.StatusBadRequest, "Two packages use the slug \""+pkg.Slug+"\". Each slug must be unique.")
			return
		}
		seenSlugs[pkg.Slug] = true

		if pkg.MonthlyPrice < 0 || pkg.YearlyPrice < 0 || pkg.SixMonthPrice < 0 {
			writeErr(w, http.StatusBadRequest, "Package prices can't be negative.")
			return
		}
		pkg.Currency = domain.PackageCurrency
		// Every package is a vendor tier, and the tier sets what the vendor
		// pays, so each needs a price.
		if pkg.MonthlyPrice == 0 && pkg.YearlyPrice == 0 && pkg.SixMonthPrice == 0 {
			writeErr(w, http.StatusBadRequest, "Each tier needs a price, and "+pkg.Name+" has none.")
			return
		}
		for _, f := range pkg.Features {
			if domain.SellsRanking(f) {
				writeErr(w, http.StatusBadRequest, "No tier can offer better ranking. Remove \""+f.Name+"\" from "+pkg.Name+". Paying never changes where a place ranks; use the sponsored slot instead.")
				return
			}
		}
		if pkg.ActiveOffers < -1 {
			pkg.ActiveOffers = -1
		}
		if pkg.FlashSalesPerMonth < -1 {
			pkg.FlashSalesPerMonth = -1
		}
		if pkg.TeamSeats < -1 {
			pkg.TeamSeats = -1
		}
		if pkg.IncludedPromotionsPerMonth < -1 {
			pkg.IncludedPromotionsPerMonth = -1
		}
		if pkg.IncludedPromotionsPerMonth > domain.MaxIncludedPromotionsPlan {
			writeErr(w, http.StatusBadRequest, "A package can include at most 100 promotions a month, or unlimited.")
			return
		}
		if pkg.ID == "" {
			pkg.ID = "pkg_" + pkg.Slug
		}
		// Always synchronize sortOrder to array sequence
		pkg.SortOrder = i + 1

		// Sanitize ExcludedFeatures: remove any feature that is included in Features
		if len(pkg.ExcludedFeatures) > 0 {
			included := make(map[string]bool, len(pkg.Features))
			for _, f := range pkg.Features {
				included[f.ID] = true
			}
			cleanExcluded := make([]string, 0, len(pkg.ExcludedFeatures))
			for _, exID := range pkg.ExcludedFeatures {
				if !included[exID] {
					cleanExcluded = append(cleanExcluded, exID)
				}
			}
			pkg.ExcludedFeatures = cleanExcluded
		}
	}

	if !seenSlugs[domain.DefaultTierSlug] {
		writeErr(w, http.StatusBadRequest, "The "+domain.DefaultTierSlug+" tier can't be removed because new vendors start on it.")
		return
	}
	// Every vendor has exactly one tier, so a tier with vendors on it stays
	// until they're moved.
	counts, err := s.Store.VendorCountsByTier(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if cur, err := s.Store.GetVendorPackages(r.Context()); err != nil {
		// Without the current catalogue the "tier still has vendors" check
		// can't run, so don't save blind.
		writeInternalErr(w, err, "load current package catalogue before saving")
		return
	} else {
		for _, p := range cur.Packages {
			if !seenSlugs[p.Slug] && counts[p.Slug] > 0 {
				writeErr(w, http.StatusConflict, fmt.Sprintf("%d vendors are on the %s tier. Move them to another tier before removing it.", counts[p.Slug], p.Name))
				return
			}
		}
	}

	if len(req.FeaturePool) == 0 {
		req.FeaturePool = domain.DefaultMasterFeatures()
	}
	// The pool only offers features a tier may have.
	pool := req.FeaturePool[:0:0]
	for _, f := range req.FeaturePool {
		if !domain.SellsRanking(f) {
			pool = append(pool, f)
		}
	}
	req.FeaturePool = pool

	// A save without promotion settings (an older admin screen) keeps the
	// ones already saved rather than wiping them.
	if req.Promotions == (domain.PromotionSettings{}) {
		if cur, err := s.Store.GetVendorPackages(r.Context()); err == nil {
			req.Promotions = cur.Promotions
		} else {
			log.Printf("packages: load saved promotion settings (saving the defaults): %v", err)
			req.Promotions = domain.DefaultPromotionSettings()
		}
	}
	if msg := req.Promotions.Validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, asSentence(msg))
		return
	}
	req.CatalogueVersion = domain.CurrentCatalogueVersion

	if err := s.Store.SaveVendorPackages(r.Context(), req); err != nil {
		storeErr(w, err)
		return
	}

	s.logAdminAction(r.Context(), "packages.update", "system", "packages", map[string]any{
		"packageCount":     len(req.Packages),
		"featurePoolCount": len(req.FeaturePool),
		"promotions":       req.Promotions,
	})

	writeJSON(w, http.StatusOK, req)
}

// HandleAdminSavePackagesForTest exposes the save handler for unit tests without network overhead.
func (s *Server) HandleAdminSavePackagesForTest(w http.ResponseWriter, r *http.Request) {
	s.handleAdminSavePackages(w, r)
}


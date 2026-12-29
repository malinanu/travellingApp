package httpapi

// Vendor tiers. Every vendor is in exactly one tier: a package in the
// admin package catalogue (small cafe, mid-range, upper range by default),
// stored as vendors.tier. The tier sets the price the vendor pays and the
// plan limits (entitlements.go). Admins pick it when approving a vendor and
// change it later, one vendor at a time or in bulk; every change is kept
// with when and who (vendor_tier_changes) and shown on the vendor detail.
// The tier never affects ranking: paying never changes where a place
// ranks.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// tierSummary is one tier as the admin vendor screens show it.
type tierSummary struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Currency      string `json:"currency"`
	MonthlyPrice  int    `json:"monthlyPrice"`
	YearlyPrice   int    `json:"yearlyPrice"`
	SixMonthPrice int    `json:"sixMonthPrice"`
	Vendors       int    `json:"vendors"`
}

// handleAdminVendorTiers: GET /admin/vendor-tiers, the tiers an admin can
// put a vendor into, with how many vendors each has.
func (s *Server) handleAdminVendorTiers(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetVendorPackages(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	counts, err := s.Store.VendorCountsByTier(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	out := make([]tierSummary, 0, len(cfg.Packages))
	for _, p := range cfg.Packages {
		out = append(out, tierSummary{Slug: p.Slug, Name: p.Name, Currency: p.Currency, MonthlyPrice: p.MonthlyPrice,
			YearlyPrice: p.YearlyPrice, SixMonthPrice: p.SixMonthPrice, Vendors: counts[p.Slug]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tiers": out, "defaultTier": domain.DefaultTierSlug})
}

// tierInCatalogue returns the catalogue package for slug, writing a 400
// when it isn't a tier.
func (s *Server) tierInCatalogue(w http.ResponseWriter, ctx context.Context, slug string) (domain.VendorPackage, bool) {
	cfg, err := s.Store.GetVendorPackages(ctx)
	if err != nil {
		storeErr(w, err)
		return domain.VendorPackage{}, false
	}
	p, ok := cfg.Package(strings.TrimSpace(slug))
	if !ok {
		writeErr(w, http.StatusBadRequest, "That package doesn't exist. Reload the page and pick one from the list.")
		return domain.VendorPackage{}, false
	}
	return p, true
}

// setTiers changes the vendors' tier as the calling admin, then logs each
// change in the admin audit log and refreshes the traveller-facing place
// (the sponsored-slot eligibility follows the tier's features).
func (s *Server) setTiers(ctx context.Context, ids []string, tier domain.VendorPackage, source, reason string) (postgres.TierChangeResult, error) {
	ch := postgres.TierChange{VendorIDs: ids, Tier: tier.Slug, Source: source, Reason: reason}
	if c := auth.FromContext(ctx); c != nil {
		ch.ActorID = c.Subject
		if u, err := s.Store.UserByID(ctx, c.Subject); err == nil {
			ch.ActorEmail, ch.ActorName = u.Email, u.Name
		} else {
			log.Printf("vendor tiers: load acting admin failed, history shows id only (user_id=%s): %v", c.Subject, err)
		}
	}
	res, err := s.Store.SetVendorTiers(ctx, ch)
	if err != nil {
		return res, err
	}
	for _, c := range res.Changed {
		meta := map[string]any{"from": c.FromTier, "to": c.ToTier, "source": source}
		if reason != "" {
			meta["reason"] = reason
		}
		s.logAdminAction(ctx, "vendor.tier_change", "vendor", c.VendorID, meta)
		s.resyncVendorPlaceByID(ctx, c.VendorID)
	}
	return res, nil
}

type tierRequest struct {
	Tier   string `json:"tier"`
	Reason string `json:"reason"`
}

// handleAdminSetVendorTier: PUT /admin/vendors/{id}/tier {tier, reason}.
func (s *Server) handleAdminSetVendorTier(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req tierRequest
	if !readJSON(w, r, &req) {
		return
	}
	tier, ok := s.tierInCatalogue(w, r.Context(), req.Tier)
	if !ok {
		return
	}
	res, err := s.setTiers(r.Context(), []string{id}, tier, domain.TierSourceAdmin, sanitizeText(req.Reason, domain.TierReasonMax))
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(res.Missing) > 0 {
		writeErr(w, http.StatusNotFound, "That vendor couldn't be found.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "tier": tier.Slug, "changed": len(res.Changed) > 0})
}

// handleAdminBulkVendorTier: POST /admin/vendors/tier {vendorIds, tier,
// reason} moves several vendors at once. Unknown ids are reported back,
// not fatal, so one deleted vendor doesn't block the rest.
func (s *Server) handleAdminBulkVendorTier(w http.ResponseWriter, r *http.Request) {
	var req struct {
		tierRequest
		VendorIDs []string `json:"vendorIds"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ids := make([]string, 0, len(req.VendorIDs))
	seen := map[string]bool{}
	for _, id := range req.VendorIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		writeErr(w, http.StatusBadRequest, "Choose at least one vendor.")
		return
	}
	if len(ids) > domain.MaxBulkTierMove {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("You can move up to %d vendors at a time.", domain.MaxBulkTierMove))
		return
	}
	tier, ok := s.tierInCatalogue(w, r.Context(), req.Tier)
	if !ok {
		return
	}
	res, err := s.setTiers(r.Context(), ids, tier, domain.TierSourceBulk, sanitizeText(req.Reason, domain.TierReasonMax))
	if err != nil {
		storeErr(w, err)
		return
	}
	missing := res.Missing
	if missing == nil {
		missing = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier": tier.Slug, "moved": len(res.Changed), "unchanged": res.Unchanged, "missing": missing,
	})
}

// handleAdminVendorTierHistory: GET /admin/vendors/{id}/tier-history.
func (s *Server) handleAdminVendorTierHistory(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.VendorTierHistory(r.Context(), chi.URLParam(r, "id"), 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

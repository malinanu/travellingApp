package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Package promotions. Each package includes a number of promotions per
// Colombo calendar month (admin-set in the package builder, Pro defaults to
// 2). A vendor spends one on a profile boost, or on an ad campaign up to the
// admin-set impression size. Any vendor, free plan included, can also pay
// for a boost one-off at the admin-set price; ad campaigns were already
// payable by anyone.

func (s *Server) promotionSettings(ctx context.Context) domain.PromotionSettings {
	cfg, err := s.Store.GetVendorPackages(ctx)
	if err != nil {
		log.Printf("promotions: load package settings failed, using default promotion settings: %v", err)
		return domain.DefaultPromotionSettings()
	}
	if cfg.Promotions == (domain.PromotionSettings{}) {
		return domain.DefaultPromotionSettings()
	}
	return cfg.Promotions
}

// promotionsSummary is what the vendor app shows on the ads page.
type promotionsSummary struct {
	IncludedPerMonth          int        `json:"includedPerMonth"` // -1 unlimited
	UsedThisMonth             int        `json:"usedThisMonth"`
	Remaining                 int        `json:"remaining"` // -1 unlimited
	BoostedUntil              *time.Time `json:"boostedUntil,omitempty"`
	BoostPriceLKR             int        `json:"boostPriceLkr"` // 0: paid boosts are off
	BoostDays                 int        `json:"boostDays"`
	CampaignCreditImpressions int        `json:"campaignCreditImpressions"`
	PaymentsEnabled           bool       `json:"paymentsEnabled"`
}

func remainingPromotions(included, used int) int {
	switch {
	case included < 0:
		return -1
	case used >= included:
		return 0
	default:
		return included - used
	}
}

func (s *Server) vendorPromotionsSummary(ctx context.Context, v domain.Vendor) (promotionsSummary, error) {
	ent := s.resolveVendorEntitlements(ctx, v)
	set := s.promotionSettings(ctx)
	used, err := s.Store.PromotionCreditsUsedSince(ctx, v.ID, colomboMonthStart(time.Now()))
	if err != nil {
		return promotionsSummary{}, fmt.Errorf("count promotion credits used by vendor %s: %w", v.ID, err)
	}
	until, err := s.Store.BoostedUntil(ctx, v.ID)
	if err != nil {
		return promotionsSummary{}, fmt.Errorf("load boost end for vendor %s: %w", v.ID, err)
	}
	return promotionsSummary{
		IncludedPerMonth:          ent.IncludedPromotionsPerMonth,
		UsedThisMonth:             used,
		Remaining:                 remainingPromotions(ent.IncludedPromotionsPerMonth, used),
		BoostedUntil:              until,
		BoostPriceLKR:             set.BoostPrice,
		BoostDays:                 set.BoostDays,
		CampaignCreditImpressions: set.CampaignCreditImpressions,
		PaymentsEnabled:           s.purchaseGateway("LKR") != nil,
	}, nil
}

// handleVendorPromotions returns the vendor's included promotions, their
// boost and the boost price.
func (s *Server) handleVendorPromotions(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	sum, err := s.vendorPromotionsSummary(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// handleVendorBoost boosts the vendor's profile: with an included promotion
// when useIncluded is set, otherwise by a one-off payment.
func (s *Server) handleVendorBoost(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		UseIncluded bool `json:"useIncluded"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	c := auth.FromContext(ctx)
	set := s.promotionSettings(ctx)
	days := set.BoostDays
	if days <= 0 {
		days = domain.DefaultPromotionSettings().BoostDays
	}

	if req.UseIncluded {
		ent := s.resolveVendorEntitlements(ctx, v)
		b, err := s.Store.UseIncludedBoost(ctx, newID("bst"), newID("pcr"), v.ID, c.Subject, days,
			ent.IncludedPromotionsPerMonth, colomboMonthStart(time.Now()))
		if err != nil {
			writePromotionErr(w, err)
			return
		}
		s.resyncVendorPlaceByID(ctx, v.ID)
		writeJSON(w, http.StatusOK, map[string]any{"boost": b})
		return
	}

	if set.BoostPrice <= 0 {
		writeErr(w, http.StatusConflict, "Paid boosts aren't available right now.")
		return
	}
	b, err := s.Store.CreatePendingBoost(ctx, newID("bst"), v.ID, c.Subject, days)
	if err != nil {
		storeErr(w, err)
		return
	}
	desc := brand.Name + " profile boost: " + strconv.Itoa(days) + " days"
	info, err := s.startPurchase(r, c.Subject, postgres.PurchaseVendorBoost, b.ID, desc, int64(set.BoostPrice)*100, "LKR")
	if err != nil {
		writePurchaseErr(w, err)
		return
	}
	if err := s.Store.SetBoostPurchase(ctx, b.ID, info.PurchaseID); err != nil {
		log.Printf("promotions: link boost to purchase failed, payment may not start the boost (boost_id=%s purchase_id=%s vendor_id=%s): %v", b.ID, info.PurchaseID, v.ID, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"boost": b, "checkout": info})
}

// handleVendorAdUseCredit pays for a campaign that is waiting for payment
// with one of the month's included promotions.
func (s *Server) handleVendorAdUseCredit(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ent := s.resolveVendorEntitlements(ctx, v)
	set := s.promotionSettings(ctx)
	if err := s.Store.UseIncludedCampaign(ctx, newID("pcr"), v.ID, camp.ID, set.CampaignCreditImpressions,
		ent.IncludedPromotionsPerMonth, colomboMonthStart(time.Now())); err != nil {
		if errors.Is(err, postgres.ErrCampaignTooLarge) && set.CampaignCreditImpressions > 0 {
			writeErr(w, http.StatusConflict, "An included promotion covers campaigns up to "+
				strconv.Itoa(set.CampaignCreditImpressions)+" impressions. Pay for this one, or make it smaller.")
			return
		}
		writePromotionErr(w, err)
		return
	}
	updated, err := s.Store.AdCampaignByID(ctx, camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.signCampaign(updated))
}

func writePromotionErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, postgres.ErrNoIncludedPromotions):
		writeErr(w, http.StatusPaymentRequired, "Your plan doesn't include promotions. You can pay for this one, or see the Subscription page.")
	case errors.Is(err, postgres.ErrPromotionLimit):
		writeErr(w, http.StatusConflict, "You've used this month's included promotions. You can pay for this one instead.")
	case errors.Is(err, postgres.ErrCampaignTooLarge):
		writeErr(w, http.StatusConflict, "Included promotions can't be used on ad campaigns right now.")
	case errors.Is(err, postgres.ErrCampaignNotPayable):
		writeErr(w, http.StatusConflict, "This campaign isn't waiting for payment.")
	default:
		storeErr(w, err)
	}
}

// expireVendorBoosts ends boosts whose days are up and refreshes those
// vendors' places so they drop out of the boosted spot.
func (s *Server) expireVendorBoosts(ctx context.Context, now time.Time) {
	ids, err := s.Store.EndExpiredBoosts(ctx, now)
	if err != nil {
		log.Printf("promotions: end expired boosts failed: %v", err)
		return
	}
	for _, id := range ids {
		s.resyncVendorPlaceByID(ctx, id)
	}
}

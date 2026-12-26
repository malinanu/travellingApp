package httpapi

// Plan limits on vendor content: upcoming published events, listing gallery
// photos and the promo reel. Allowances come from the admin-managed package
// catalogue (see VendorEntitlements); nothing here hard-codes a number.

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

const (
	// featPromoReel is the catalogue feature that lets a vendor add a promo
	// video to their listing.
	featPromoReel = "feat_promo_reel"

	mediaRoleGallery = "gallery"
	mediaRolePromo   = "promo"

	// upgradePath is the vendor portal page where a plan is changed.
	upgradePath = "/subscription"
)

// writePlanLimit writes a 402 the vendor portal can show as is. code is
// always "plan_limit"; limit names which allowance was hit, and
// upgradePath is where the vendor can change plan.
func writePlanLimit(w http.ResponseWriter, limit, msg string) {
	writeJSON(w, http.StatusPaymentRequired, map[string]string{
		"error":       msg,
		"code":        "plan_limit",
		"limit":       limit,
		"upgradePath": upgradePath,
	})
}

// eventCountsTowardLimit reports whether an event takes one of the plan's
// event slots: it's published and still upcoming (recurring, or its end, or
// its start when it has no end, isn't past). Drafts, cancelled and past
// events are free.
func eventCountsTowardLimit(ev domain.Event, now time.Time) bool {
	if ev.Status != domain.EventPublished {
		return false
	}
	if strings.TrimSpace(ev.RecurrenceRule) != "" {
		return true
	}
	end := ev.StartsAt
	if ev.EndsAt != nil {
		end = *ev.EndsAt
	}
	return !end.Before(now)
}

// eventWithinPlan enforces the plan's event allowance for ev about to be
// saved. excludeID is the event being edited. It writes the error and
// returns false when the save must be refused; a failed count refuses too.
func (s *Server) eventWithinPlan(w http.ResponseWriter, r *http.Request, v domain.Vendor, ev domain.Event, excludeID string) bool {
	now := time.Now()
	if !eventCountsTowardLimit(ev, now) {
		return true
	}
	limit := s.resolveVendorEntitlements(r.Context(), v).ActiveEventsLimit
	if limit < 0 {
		return true
	}
	if limit == 0 {
		writePlanLimit(w, "events", "Your plan doesn't include published events; save it as a draft, or upgrade on the Subscription page to publish it")
		return false
	}
	n, err := s.Store.UpcomingPublishedEventCount(r.Context(), v.ID, excludeID, now)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return false
	}
	if n >= limit {
		writePlanLimit(w, "events", fmt.Sprintf(
			"Your plan includes %d upcoming published event%s and they're all in use; save this one as a draft, unpublish another, or upgrade on the Subscription page",
			limit, plural(limit)))
		return false
	}
	return true
}

// vendorMediaWithinPlan enforces the plan on a vendor's own listing media:
// the promo reel needs a plan with that feature, and gallery photos are
// capped. Admins and every other owner type pass. It writes the error and
// returns false when the upload must be refused.
func (s *Server) vendorMediaWithinPlan(w http.ResponseWriter, r *http.Request, c *auth.Claims, ownerType, ownerID, role string) bool {
	if ownerType != "vendor" || c.Role == domain.RoleAdmin || (role != mediaRolePromo && role != mediaRoleGallery) {
		return true
	}
	v, err := s.Store.VendorByID(r.Context(), ownerID)
	if err != nil {
		storeErr(w, err)
		return false
	}
	ent := s.resolveVendorEntitlements(r.Context(), v)
	if role == mediaRolePromo {
		if ent.PromoReel {
			return true
		}
		writePlanLimit(w, "promo_reel", "Your plan doesn't include a promo video; upgrade on the Subscription page to add one")
		return false
	}
	limit := ent.GalleryPhotosLimit
	if limit < 0 {
		return true
	}
	if limit == 0 {
		writePlanLimit(w, "gallery_photos", "Your plan doesn't include gallery photos; upgrade on the Subscription page to add them")
		return false
	}
	n, err := s.Store.VendorMediaCount(r.Context(), ownerID, mediaRoleGallery)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return false
	}
	if n >= limit {
		writePlanLimit(w, "gallery_photos", fmt.Sprintf(
			"Your plan includes %d gallery photo%s and they're all used; delete one, or upgrade on the Subscription page to add more",
			limit, plural(limit)))
		return false
	}
	return true
}

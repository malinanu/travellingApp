package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

// handleAdminKPIs: command-bar numbers. MRR and paying vendors come from
// real PayHere plans only (comped plans bring in nothing), in LKR.
func (s *Server) handleAdminKPIs(w http.ResponseWriter, r *http.Request) {
	pending, err := s.Store.CountPendingVendors(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	rev, err := s.Store.RevenueSummary(r.Context(), time.Now())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pendingVendors": pending,
		"mrr":            rev.MRR,
		"activeSubs":     rev.PayingVendors,
		"currency":       domain.PackageCurrency,
		"revenue":        rev,
	})
}

func (s *Server) handleAdminAnalytics(w http.ResponseWriter, r *http.Request) {
	cfg, _ := investorMetricsConfig()
	analytics, err := s.Store.PlatformAnalytics(r.Context(), cfg)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, analytics)
}

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, r *http.Request) {
	limit, err := s.Store.GetRateLimitRPM(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"rateLimitRPM": limit})
}

func (s *Server) handleAdminPutSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RateLimitRPM int `json:"rateLimitRPM"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request body isn't valid JSON.")
		return
	}
	if body.RateLimitRPM < 1 {
		writeErr(w, http.StatusBadRequest, "The rate limit must be at least 1 request per minute.")
		return
	}
	before, err := s.Store.GetRateLimitRPM(r.Context())
	if err != nil {
		log.Printf("admin rate limit: read current value for the audit log: %v", err)
	}
	if err := s.Store.SetRateLimitRPM(r.Context(), body.RateLimitRPM); err != nil {
		storeErr(w, err)
		return
	}
	s.globalLimit.setMax(body.RateLimitRPM)
	s.logAdminAction(r.Context(), "settings.rate_limit", "settings", "rate_limit_rpm",
		map[string]int{"from": before, "to": body.RateLimitRPM})
	writeJSON(w, http.StatusOK, map[string]int{"rateLimitRPM": body.RateLimitRPM})
}

// handleAdminVendors lists vendors, optionally by ?status= and ?tier= (a
// tier slug).
func (s *Server) handleAdminVendors(w http.ResponseWriter, r *http.Request) {
	vendors, err := s.Store.AdminVendors(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.fillDealsAccess(r.Context(), vendors); err != nil {
		storeErr(w, err)
		return
	}
	out := []domain.Vendor{}
	tier := strings.TrimSpace(r.URL.Query().Get("tier"))
	// ?deals= not_started | free | subscribed | needs_subscription
	// (domain.VendorDealsAccess.Status).
	deals := strings.TrimSpace(r.URL.Query().Get("deals"))
	for _, v := range vendors {
		if tier != "" && !strings.EqualFold(v.Tier, tier) {
			continue
		}
		if deals != "" && (v.DealsAccess == nil || v.DealsAccess.Status != deals) {
			continue
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAdminVendorsMap powers the geo page's vendor pins: every vendor with
// real coordinates, plus a computed badReviewCount/flagged.
func (s *Server) handleAdminVendorsMap(w http.ResponseWriter, r *http.Request) {
	vendors, err := s.Store.VendorsForMap(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if vendors == nil {
		vendors = []domain.Vendor{}
	}
	writeJSON(w, http.StatusOK, vendors)
}

// handleAdminVendorReviews lists a vendor's reviews. Default is the bad
// (<=2 star) reviews behind the geo map's flag; ?all=1 returns every review
// for the vendor-detail Reviews tab.
func (s *Server) handleAdminVendorReviews(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var reviews []domain.Review
	var err error
	if r.URL.Query().Get("all") == "1" {
		reviews, err = s.Store.ReviewsByVendor(r.Context(), id)
	} else {
		reviews, err = s.Store.ReviewsByVendorBad(r.Context(), id)
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if reviews == nil {
		reviews = []domain.Review{}
	}
	writeJSON(w, http.StatusOK, reviews)
}

// handleAdminVendorStats powers the Vendors page monitor pane â€” one
// vendor's live activity roll-up (redemptions, check-ins, reviews, offers,
// content, subscription, team).
func (s *Server) handleAdminVendorStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.Store.VendorStats(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleAdminVendorVibe returns the crowdsourced Current Vibe reading for a
// vendor's synced place â€” lazy per-vendor detail, same convention as
// handleAdminVendorStats/Offers/Redemptions, not attached to the bulk
// GET /admin/vendors list to avoid adding an N+1 query there. Best-effort:
// a vendor with no synced place yet (never approved, or syncVendorPlace
// hasn't run) gets a zero-value vibe rather than an error, same as the
// vendor's own GET /vendor/business view.
func (s *Server) handleAdminVendorVibe(w http.ResponseWriter, r *http.Request) {
	place, err := s.Store.PlaceByVendorID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("admin vendor vibe: load place vendor=%s: %v", chi.URLParam(r, "id"), err)
		}
		writeJSON(w, http.StatusOK, domain.VibeAggregate{})
		return
	}
	vibe, err := s.Store.VibeAggregate(r.Context(), place.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vibe)
}

// handleAdminVendorSummary powers the Vendors page's aggregate band â€” the
// network-wide roll-up across every vendor (status breakdown, redemptions,
// check-ins, rating, offers, subscriptions).
func (s *Server) handleAdminVendorSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.Store.VendorSummary(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// handleAdminVendorOffers lists a vendor's offers with live claimed/
// redeemed/views counts, for the vendor-detail Offers tab.
func (s *Server) handleAdminVendorOffers(w http.ResponseWriter, r *http.Request) {
	offers, err := s.Store.OffersByVendor(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if offers == nil {
		offers = []domain.Offer{}
	}
	writeJSON(w, http.StatusOK, offers)
}

// handleAdminOffers lists offers across all vendors for the admin live-offers
// monitor queue, filtered by ?status=live|ending|draft|ended|all and ?q=.
func (s *Server) handleAdminOffers(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, counts, err := s.Store.ListAdminOffers(r.Context(), status, q)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"counts": counts,
	})
}

// handleAdminOfferTakedown ends a live/ending offer from the admin monitor
// queue, refreshes the vendor's Place headline deal, and records an audit event.
func (s *Server) handleAdminOfferTakedown(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}

	offer, err := s.Store.OfferByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.TakeDownOffer(r.Context(), offer.ID); err != nil {
		storeErr(w, err)
		return
	}
	if v, err := s.Store.VendorByID(r.Context(), offer.VendorID); err == nil {
		s.syncVendorPlaceBestEffort(r.Context(), v)
	}
	reason := sanitizeText(req.Reason, adminReasonMax)
	s.logAdminAction(r.Context(), "offer.takedown", "offer", offer.ID, map[string]any{
		"vendorId": offer.VendorID,
		"title":    offer.Title,
		"reason":   reason,
	})
	// Only an offer that was still running is news to the vendor.
	if offer.Status != domain.OfferEnded {
		s.emailOfferTakenDown(r.Context(), offer, reason)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": string(domain.OfferEnded)})
}

// handleAdminVendorRedemptions lists a vendor's recent redeemed claims
// (traveller, offer, timestamp) for the vendor-detail Activity tab.
func (s *Server) handleAdminVendorRedemptions(w http.ResponseWriter, r *http.Request) {
	claims, err := s.Store.RedemptionsByVendor(r.Context(), chi.URLParam(r, "id"), nil)
	if err != nil {
		storeErr(w, err)
		return
	}
	if claims == nil {
		claims = []domain.Claim{}
	}
	writeJSON(w, http.StatusOK, claims)
}

// handleAdminDeleteReview allows an admin to delete an abusive or fake review.
func (s *Server) handleAdminDeleteReview(w http.ResponseWriter, r *http.Request) {
	reviewID := chi.URLParam(r, "id")
	if err := s.Store.DeleteReview(r.Context(), reviewID); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// adminVendorTeamResponse is the vendor-detail Team tab payload: staff roster,
// still-pending invites, and any active/pending profile-access grants.
type adminVendorTeamResponse struct {
	Members []domain.User                   `json:"members"`
	Invites []domain.VendorInvite           `json:"invites"`
	Grants  []postgres.AdminVendorGrantView `json:"grants"`
}

func (s *Server) handleAdminVendorTeam(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	members, err := s.Store.VendorTeamMembers(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	invites, err := s.Store.VendorInvites(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	allGrants, err := s.Store.AdminListVendorProfileGrants(r.Context(), "")
	if err != nil {
		storeErr(w, err)
		return
	}
	resp := adminVendorTeamResponse{
		Members: members,
		Invites: invites,
		Grants:  []postgres.AdminVendorGrantView{},
	}
	if resp.Members == nil {
		resp.Members = []domain.User{}
	}
	if resp.Invites == nil {
		resp.Invites = []domain.VendorInvite{}
	}
	for _, g := range allGrants {
		if g.VendorID == id {
			resp.Grants = append(resp.Grants, g)
		}
	}
	for i := range resp.Members {
		resp.Members[i].AvatarURL = s.signMediaPath(resp.Members[i].AvatarURL)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAdminVendorAudit returns the admin-action history for one vendor â€”
// the vendor-detail History tab.
func (s *Server) handleAdminVendorAudit(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Store.AuditLogsByTarget(r.Context(), "vendor", chi.URLParam(r, "id"), 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// handleAdminVendorEdit is the admin override-edit path: it patches any
// provided vendor field (identity, internal note/flags/priority, the profile
// blob, and the menu) regardless of the vendor's status, then re-syncs the
// traveller-facing place so corrections show immediately.
func (s *Server) handleAdminVendorEdit(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Name     *string         `json:"name"`
		Category *string         `json:"category"`
		Town     *string         `json:"town"`
		Country  *string         `json:"country"`
		Priority *string         `json:"priority"`
		Note     *string         `json:"note"`
		Flags    *[]string       `json:"flags"`
		Profile  json.RawMessage `json:"profile"`
		Menu     json.RawMessage `json:"menu"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	v, err := s.Store.VendorByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	changed := []string{}
	if req.Name != nil {
		v.Name, changed = *req.Name, append(changed, "name")
	}
	if req.Category != nil {
		if !domain.ValidCategoryID(*req.Category) {
			writeErr(w, http.StatusBadRequest, "Please pick a business category from the list.")
			return
		}
		v.Category, changed = *req.Category, append(changed, "category")
	}
	if req.Town != nil {
		v.Town, changed = *req.Town, append(changed, "town")
	}
	if req.Country != nil {
		v.Country, changed = *req.Country, append(changed, "country")
	}
	if req.Priority != nil {
		v.Priority, changed = *req.Priority, append(changed, "priority")
	}
	if req.Note != nil {
		v.Note, changed = *req.Note, append(changed, "note")
	}
	if req.Flags != nil {
		v.Flags, changed = *req.Flags, append(changed, "flags")
	}
	if len(req.Profile) > 0 {
		v.Profile, changed = req.Profile, append(changed, "profile")
	}
	if len(req.Menu) > 0 {
		v.Menu, changed = req.Menu, append(changed, "menu")
	}
	if len(changed) == 0 {
		writeErr(w, http.StatusBadRequest, "Nothing to save: change at least one field first.")
		return
	}
	if err := s.Store.UpsertVendor(r.Context(), v); err != nil {
		storeErr(w, err)
		return
	}
	s.syncVendorPlaceBestEffort(r.Context(), v)
	s.logAdminAction(r.Context(), "vendor.admin_edit", "vendor", id, map[string]any{"changed": changed})
	writeJSON(w, http.StatusOK, v)
}

// handleAdminVendorTakedown is the emergency control: it suspends the vendor
// (which pulls its place from the traveller feed via placeVisibleWhere) and
// records the mandatory reason in the audit log.
func (s *Server) handleAdminVendorTakedown(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason for the takedown.")
		return
	}
	reason := sanitizeText(req.Reason, adminReasonMax)
	prev, err := s.Store.ChangeVendorStatus(r.Context(), id, domain.VendorSuspended)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "vendor.takedown", "vendor", id, map[string]any{"reason": reason, "from": string(prev)})
	s.emailVendorStatusChange(r.Context(), id, prev, domain.VendorSuspended, reason)
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": string(domain.VendorSuspended)})
}

// vendorStatusHandler is shared by approve/reject/request-edits/suspend/
// reinstate â€” action is a distinct audit-log label per call site even
// though approve and reinstate both resolve to VendorApproved (server.go).
func (s *Server) vendorStatusHandler(status domain.VendorStatus, action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		// An optional note to the business, sent in the status email, and
		// (approval only) the tier the admin picked for the vendor.
		var req struct {
			Reason string `json:"reason"`
			Tier   string `json:"tier"`
		}
		if r.ContentLength != 0 && !readJSON(w, r, &req) {
			return
		}
		reason := sanitizeText(req.Reason, adminReasonMax)
		if action == "vendor.approve" && strings.TrimSpace(req.Tier) != "" {
			tier, ok := s.tierInCatalogue(w, r.Context(), req.Tier)
			if !ok {
				return
			}
			res, err := s.setTiers(r.Context(), []string{id}, tier, domain.TierSourceApproval, "")
			if err != nil {
				storeErr(w, err)
				return
			}
			if len(res.Missing) > 0 {
				writeErr(w, http.StatusNotFound, "That vendor couldn't be found.")
				return
			}
		}
		prev, err := s.Store.ChangeVendorStatus(r.Context(), id, status)
		if err != nil {
			storeErr(w, err)
			return
		}
		meta := map[string]any{"from": string(prev)}
		if reason != "" {
			meta["reason"] = reason
		}
		s.logAdminAction(r.Context(), action, "vendor", id, meta)
		// The "Verified by Spotto" badge needs the vendor live as well as
		// field-checked, so it follows status changes. Approving also makes
		// the business's spot if it has none yet: a business approved
		// straight after sign-up (no offer, no profile edit) had no spot,
		// though the approval email tells it people can now find it.
		if status == domain.VendorApproved {
			s.resyncVendorPlaceByID(r.Context(), id)
			s.invalidatePlaces(r.Context())
		} else {
			s.refreshPlaceVerification(r.Context(), id)
		}
		s.emailVendorStatusChange(r.Context(), id, prev, status, reason)
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": string(status)})
	}
}

// regionMaxKm: points further than this from every region centre (abroad,
// or test data) belong to no region. Every spot in Sri Lanka is well within
// it of one of the seeded towns.
const regionMaxKm = 100

// nearestRegion is the index of the region whose centre is closest to
// lat/lng, or -1 when none is within regionMaxKm.
func nearestRegion(regions []domain.Region, lat, lng float64) int {
	best, bestKm := -1, float64(regionMaxKm)
	for i, rg := range regions {
		if km := geo.HaversineKm(lat, lng, rg.Lat, rg.Lng); km <= bestKm {
			best, bestKm = i, km
		}
	}
	return best
}

func (s *Server) handleAdminSubscriptions(w http.ResponseWriter, r *http.Request) {
	subs, err := s.Store.Subscriptions(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if subs == nil {
		subs = []domain.Subscription{}
	}
	writeJSON(w, http.StatusOK, subs)
}

// handleAdminSearch powers the command bar's âŒ˜K search â€” see
// Store.AdminSearch for the query shape.
func (s *Server) handleAdminSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, postgres.AdminSearchResults{
			Vendors: []domain.Vendor{}, Subscriptions: []domain.Subscription{},
		})
		return
	}
	results, err := s.Store.AdminSearch(r.Context(), q, 8)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

// handleAdminNotifications powers the command-center bell â€” see
// Store.AdminNotifications for how buckets are derived and marked unread.
func (s *Server) handleAdminNotifications(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	notifs, err := s.Store.AdminNotifications(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	// Ops buckets (failed jobs, rejected webhooks, open tickets, ...), each
	// only for admins who can open the page it links to. A failure here
	// shouldn't hide the vendor buckets, so it's logged and skipped.
	if u, err := s.Store.UserByID(r.Context(), c.Subject); err != nil {
		log.Printf("admin notifications: load user=%s: %v", c.Subject, err)
	} else if items, err := s.opsAttentionItems(r.Context(), u.ID, u.Email); err != nil {
		log.Printf("admin notifications: load ops items user=%s: %v", c.Subject, err)
	} else if lastRead, err := s.Store.AdminNotificationsLastRead(r.Context(), c.Subject); err != nil {
		log.Printf("admin notifications: load last read user=%s: %v", c.Subject, err)
	} else {
		notifs = append(notifs, s.opsNotifications(items, lastRead)...)
	}
	writeJSON(w, http.StatusOK, notifs)
}

func (s *Server) handleAdminNotificationsRead(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.MarkAdminNotificationsRead(r.Context(), c.Subject); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleAdminVoidClaim allows admins to void or reverse an offer claim/redemption.
func (s *Server) handleAdminVoidClaim(w http.ResponseWriter, r *http.Request) {
	claimID := chi.URLParam(r, "id")
	if err := s.Store.VoidClaim(r.Context(), claimID); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

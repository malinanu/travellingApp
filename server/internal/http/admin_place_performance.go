package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/store/postgres"
)

// Business performance report (admin Spots > Business performance): what
// Spotto users did with one spot, registered business or not, in a form
// staff can show the owner on a sales visit. Every count is deduped (see
// place_event_dedupe.go), the same counts the vendor dashboard uses.

// performanceDays are the report lengths staff can pick.
var performanceDays = map[int]bool{7: true, 30: true, 90: true}

const defaultPerformanceDays = 30

func (s *Server) handleAdminPlacePerformance(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	days := defaultPerformanceDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || !performanceDays[n] {
			writeErr(w, http.StatusBadRequest, "days must be 7, 30 or 90")
			return
		}
		days = n
	}
	p, err := s.Store.AdminPlaceByID(ctx, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	period := postgres.NewReportPeriod(time.Now(), days)
	prev := period.Previous()

	cur, err := s.Store.PlaceEventTotalsBetween(ctx, p.ID, period.From, period.To)
	if err != nil {
		storeErr(w, err)
		return
	}
	before, err := s.Store.PlaceEventTotalsBetween(ctx, p.ID, prev.From, prev.To)
	if err != nil {
		storeErr(w, err)
		return
	}
	daily, err := s.Store.PlaceDailySeries(ctx, p.ID, period.From, period.To)
	if err != nil {
		storeErr(w, err)
		return
	}
	category := p.CategoryID
	if category == "" {
		category = p.Type
	}
	peers, err := s.Store.PlacePeerComparison(ctx, p.ID, p.Lat, p.Lng, category, cur.ProfileViews, cur.Actions(), period.From, period.To)
	if err != nil {
		storeErr(w, err)
		return
	}
	area, err := s.Store.PlaceAreaAudience(ctx, p.Lat, p.Lng, period.From, period.LastDay())
	if err != nil {
		storeErr(w, err)
		return
	}
	dedupe, err := s.Store.DedupeMinutes(ctx)
	if err != nil {
		dedupe = postgres.DefaultDedupeMinutes
	}

	var vendor any // null for a spot no business has claimed
	if p.VendorID != nil {
		v, ok, err := s.Store.PlaceVendor(ctx, *p.VendorID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if ok {
			vendor = v
		}
	}
	hasOwner := false
	if p.VendorID != nil {
		// Imported spots get a placeholder vendor; only a real member
		// account means the business has actually signed up.
		hasOwner, _ = s.Store.PlaceHasBusinessOwner(ctx, *p.VendorID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"place": map[string]any{
			"id": p.ID, "name": p.Name, "category": category, "town": p.Town, "address": p.Address,
			"lat": p.Lat, "lng": p.Lng, "hidden": p.HiddenAt != nil, "merged": p.MergedInto != nil,
		},
		"vendor":     vendor,
		"registered": hasOwner,
		"period": map[string]any{
			"days": days,
			"from": period.From.Format("2006-01-02"),
			"to":   period.LastDay().Format("2006-01-02"),
		},
		"totals":         totalsJSON(cur),
		"previousTotals": totalsJSON(before),
		"daily":          daily,
		"peers":          peers,
		"area":           area,
		"dedupeMinutes":  dedupe,
		"generatedAt":    time.Now().UTC(),
	})
}

func totalsJSON(t postgres.PlaceEventTotals) map[string]int {
	return map[string]int{
		"impressions": t.Impressions, "profileViews": t.ProfileViews, "uniqueVisitors": t.UniqueVisitors,
		"directions": t.Directions, "calls": t.Calls, "websites": t.Websites, "socials": t.Socials,
		"offerViews": t.OfferViews, "actions": t.Actions(),
	}
}

// handleAdminAnalyticsSettings returns the repeat-tap window.
func (s *Server) handleAdminAnalyticsSettings(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.DedupeMinutes(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"dedupeMinutes": m, "maxDedupeMinutes": postgres.MaxDedupeMinutes})
}

// handleAdminPutAnalyticsSettings changes the repeat-tap window. 0 turns
// merging off; it applies to events written from then on.
func (s *Server) handleAdminPutAnalyticsSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DedupeMinutes *int `json:"dedupeMinutes"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.DedupeMinutes == nil || *body.DedupeMinutes < 0 || *body.DedupeMinutes > postgres.MaxDedupeMinutes {
		writeErr(w, http.StatusBadRequest, "dedupeMinutes must be between 0 and 1440")
		return
	}
	before, _ := s.Store.DedupeMinutes(r.Context())
	if err := s.Store.SetDedupeMinutes(r.Context(), *body.DedupeMinutes); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.analytics_dedupe", "settings", "analytics_dedupe_minutes",
		map[string]int{"from": before, "to": *body.DedupeMinutes})
	writeJSON(w, http.StatusOK, map[string]int{"dedupeMinutes": *body.DedupeMinutes, "maxDedupeMinutes": postgres.MaxDedupeMinutes})
}

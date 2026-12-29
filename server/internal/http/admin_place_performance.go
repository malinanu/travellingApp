package httpapi

import (
	"context"
	"fmt"
	"log"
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
	days, ok := parsePerformanceDays(w, r)
	if !ok {
		return
	}
	p, err := s.Store.AdminPlaceByID(ctx, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	category := p.CategoryID
	if category == "" {
		category = p.Type
	}
	report, err := s.placePerformanceReport(ctx, p.ID, p.Lat, p.Lng, category, days)
	if err != nil {
		storeErr(w, err)
		return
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
		var err error
		if hasOwner, err = s.Store.PlaceHasBusinessOwner(ctx, *p.VendorID); err != nil {
			log.Printf("admin place performance place=%s vendor=%s: check business owner: %v", p.ID, *p.VendorID, err)
		}
	}

	report["place"] = map[string]any{
		"id": p.ID, "name": p.Name, "category": category, "town": p.Town, "address": p.Address,
		"lat": p.Lat, "lng": p.Lng, "hidden": p.HiddenAt != nil, "merged": p.MergedInto != nil,
	}
	report["vendor"] = vendor
	report["registered"] = hasOwner
	writeJSON(w, http.StatusOK, report)
}

// parsePerformanceDays reads ?days= (7, 30 or 90; 30 when absent).
func parsePerformanceDays(w http.ResponseWriter, r *http.Request) (int, bool) {
	days := defaultPerformanceDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || !performanceDays[n] {
			writeErr(w, http.StatusBadRequest, "The period (days) must be 7, 30 or 90.")
			return 0, false
		}
		days = n
	}
	return days, true
}

// placePerformanceReport is the body of the business performance report
// for one spot: this period's and the previous period's deduped totals,
// the daily chart, the comparison with nearby spots of its category and
// the people around it. The admin report and the vendor's own report
// (full analytics plans) both use it.
func (s *Server) placePerformanceReport(ctx context.Context, placeID string, lat, lng float64, category string, days int) (map[string]any, error) {
	period := postgres.NewReportPeriod(time.Now(), days)
	prev := period.Previous()
	cur, err := s.Store.PlaceEventTotalsBetween(ctx, placeID, period.From, period.To)
	if err != nil {
		return nil, fmt.Errorf("place report place=%s: load totals: %w", placeID, err)
	}
	before, err := s.Store.PlaceEventTotalsBetween(ctx, placeID, prev.From, prev.To)
	if err != nil {
		return nil, fmt.Errorf("place report place=%s: load previous totals: %w", placeID, err)
	}
	daily, err := s.Store.PlaceDailySeries(ctx, placeID, period.From, period.To)
	if err != nil {
		return nil, fmt.Errorf("place report place=%s: load daily series: %w", placeID, err)
	}
	peers, err := s.Store.PlacePeerComparison(ctx, placeID, lat, lng, category, cur.ProfileViews, cur.Actions(), period.From, period.To)
	if err != nil {
		return nil, fmt.Errorf("place report place=%s: load peer comparison: %w", placeID, err)
	}
	area, err := s.Store.PlaceAreaAudience(ctx, lat, lng, period.From, period.LastDay())
	if err != nil {
		return nil, fmt.Errorf("place report place=%s: load area audience: %w", placeID, err)
	}
	dedupe, err := s.Store.DedupeMinutes(ctx)
	if err != nil {
		log.Printf("place report place=%s: read dedupe minutes, using default %d: %v", placeID, postgres.DefaultDedupeMinutes, err)
		dedupe = postgres.DefaultDedupeMinutes
	}
	return map[string]any{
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
	}, nil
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
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("The repeat-tap window must be between 0 and %d minutes.", postgres.MaxDedupeMinutes))
		return
	}
	before, err := s.Store.DedupeMinutes(r.Context())
	if err != nil {
		log.Printf("admin analytics settings: read current dedupe minutes for the audit log: %v", err)
	}
	if err := s.Store.SetDedupeMinutes(r.Context(), *body.DedupeMinutes); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.analytics_dedupe", "settings", "analytics_dedupe_minutes",
		map[string]int{"from": before, "to": *body.DedupeMinutes})
	writeJSON(w, http.StatusOK, map[string]int{"dedupeMinutes": *body.DedupeMinutes, "maxDedupeMinutes": postgres.MaxDedupeMinutes})
}

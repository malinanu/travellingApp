package httpapi

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/taxonomy"
	"github.com/spotto/server/internal/weather"
)

// The trip day planner over HTTP (internal/matching dayplan.go): POST
// /api/v1/trip-plan/day plans one day of a tourist's trip at one stop, as
// time slots each with the top places from the same matching engine as
// /match. Staff tune the visitor side at /admin/settings/matching-visitor.

// registerTripPlanRoutes adds the public day planner route.
func (s *Server) registerTripPlanRoutes(r chi.Router) {
	r.With(s.optionalAuth).Post("/api/v1/trip-plan/day", s.handleTripPlanDay)
}

// registerTripPlanAdminRoutes adds the visitor matching settings routes;
// r is the admin group (signed-in admin with two-factor, writes audited).
func (s *Server) registerTripPlanAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/matching-visitor", s.handleAdminMatchVisitorSettings)
	r.With(s.RequireAdminPermission("settings.edit")).Put("/admin/settings/matching-visitor", s.handleAdminPutMatchVisitorSettings)
}

type tripPlanDayRequest struct {
	Date            string   `json:"date"` // YYYY-MM-DD, Sri Lanka date
	DestinationID   string   `json:"destinationId"`
	Lat             *float64 `json:"lat"`
	Lng             *float64 `json:"lng"`
	RadiusKm        float64  `json:"radiusKm"`
	Party           string   `json:"party"`
	Interests       []string `json:"interests"`
	BudgetTier      int      `json:"budgetTier"`
	Pace            string   `json:"pace"`
	Slots           []string `json:"slots"`
	ExcludePlaceIDs []string `json:"excludePlaceIds"`
	BoostTags       []string `json:"boostTags"`
	AvoidTags       []string `json:"avoidTags"`
	// TripID is one of the signed-in traveller's trips: its stop on the
	// day, party, interests, budget and pace fill what the request leaves
	// out, its items and skips are left out, and its picks lean the
	// scoring (trip_plan_trip.go). Anyone else's trip id is ignored.
	TripID string `json:"tripId"`
}

type tripPlanPickJSON struct {
	matchResultJSON
	Occasion string `json:"occasion"`
}

type tripPlanSlotJSON struct {
	Slot     string             `json:"slot"`
	Time     string             `json:"time"`
	Occasion string             `json:"occasion"`
	Picks    []tripPlanPickJSON `json:"picks"`
}

type tripPlanWeatherSlot struct {
	Slot              string  `json:"slot"`
	Condition         string  `json:"condition"`
	TempC             float64 `json:"tempC"`
	PrecipProbability int     `json:"precipProbability"`
	Rain              bool    `json:"rain"`
}

type tripPlanWeatherJSON struct {
	Slots []tripPlanWeatherSlot `json:"slots"`
}

type tripPlanDayResponse struct {
	Date          string               `json:"date"`
	DestinationID string               `json:"destinationId"`
	TripID        string               `json:"tripId,omitempty"` // the trip used, when one was
	Slots         []tripPlanSlotJSON   `json:"slots"`
	Weather       *tripPlanWeatherJSON `json:"weather,omitempty"`
	ProfileUsed   string               `json:"profileUsed"`
}

const (
	// tripPlanMaxDaysAhead: a trip day can be planned up to this many days
	// ahead (plain /match stays at a week).
	tripPlanMaxDaysAhead = 400
	// tripPlanWeatherDays: the forecast is only looked up for days this
	// close; the snapshot's own hours then decide which slots it covers.
	tripPlanWeatherDays = 6
	tripPlanMaxList     = 500
)

// tripPlanWeather fetches the forecast for the day's base (nil on any
// failure). A variable so tests can stub it.
var tripPlanWeather = func(s *Server, ctx context.Context, lat, lng float64) *weather.Snapshot {
	ctx, cancel := context.WithTimeout(ctx, matchRainLookup)
	defer cancel()
	snap, _, err := s.getOrFetchWeather(ctx, lat, lng)
	if err != nil {
		return nil
	}
	return snap
}

// forecastAt is the forecast hour nearest t when the snapshot covers t
// (within an hour of its hourly points); ok is false outside the forecast.
func forecastAt(snap *weather.Snapshot, t time.Time) (weather.HourlyPoint, bool) {
	if snap == nil || len(snap.Hourly) == 0 {
		return weather.HourlyPoint{}, false
	}
	var best weather.HourlyPoint
	bestGap := time.Duration(-1)
	for _, h := range snap.Hourly {
		gap := h.Time.Sub(t).Abs()
		if bestGap < 0 || gap < bestGap {
			best, bestGap = h, gap
		}
	}
	return best, bestGap >= 0 && bestGap <= matchRainWindow
}

// cleanIDs trims, drops empties and duplicates, and keeps at most max ids
// that pass keep.
func cleanIDs(ids []string, max int, keep func(string) bool) []string {
	out := []string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 100 || slices.Contains(out, id) || (keep != nil && !keep(id)) {
			continue
		}
		out = append(out, id)
		if len(out) >= max {
			break
		}
	}
	return out
}

// handleTripPlanDay: POST /api/v1/trip-plan/day.
func (s *Server) handleTripPlanDay(w http.ResponseWriter, r *http.Request) {
	var req tripPlanDayRequest
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	loc := taxonomy.Colombo()
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(req.Date), loc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "The date must be a day like 2027-02-14.")
		return
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if day.Before(today) || day.After(today.AddDate(0, 0, tripPlanMaxDaysAhead)) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Pick a day from today to %d days ahead.", tripPlanMaxDaysAhead))
		return
	}
	if (req.Lat == nil) != (req.Lng == nil) {
		writeErr(w, http.StatusBadRequest, "Send lat and lng for where the day starts.")
		return
	}
	if req.Lat != nil && !validLatLng(*req.Lat, *req.Lng) {
		writeErr(w, http.StatusBadRequest, "The location is out of range (lat -90 to 90, lng -180 to 180).")
		return
	}
	if req.RadiusKm < 0 || req.RadiusKm > 100 {
		writeErr(w, http.StatusBadRequest, "The search radius must be between 0 and 100 km.")
		return
	}
	if req.Party != "" && matching.PartyCompany(req.Party) == "" {
		writeErr(w, http.StatusBadRequest, "Choose who's going: solo, couple, family or friends.")
		return
	}
	switch req.Pace {
	case "", matching.PaceRelaxed, matching.PaceBalanced, matching.PacePacked:
	default:
		writeErr(w, http.StatusBadRequest, "Choose a pace: relaxed, balanced or packed.")
		return
	}

	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		log.Printf("trip plan: read match settings failed, using defaults: %v", err)
		cfg = matching.Defaults()
	}
	vcfg, err := s.Store.MatchVisitorSettings(ctx)
	if err != nil {
		log.Printf("trip plan: read visitor settings failed, using defaults: %v", err)
		vcfg = matching.VisitorDefaults()
	}
	slots := cleanIDs(req.Slots, 10, vcfg.HasSlot)
	if len(req.Slots) > 0 && len(slots) == 0 {
		writeErr(w, http.StatusBadRequest, "None of those slots exist.")
		return
	}

	userID := ""
	if c := auth.FromContext(ctx); c != nil {
		userID = c.Subject
	}
	profile, used, err := s.tripPlanProfile(ctx, userID)
	if err != nil {
		writeInternalErr(w, err, "trip plan: load profile")
		return
	}

	// The stored trip, when it is the traveller's own; request fields win.
	date := day.Format("2006-01-02")
	td, tripID, err := s.loadTripDay(ctx, req.TripID, date)
	if err != nil {
		writeInternalErr(w, err, "trip plan: load trip day "+date)
		return
	}
	destID := strings.TrimSpace(req.DestinationID)
	if destID == "" {
		destID = td.DestinationID
	}
	// Where the day starts: the request's lat/lng, else its destination,
	// else the trip's stop (its lat/lng, else its destination). A
	// destination that gives the base gives the radius too.
	radiusKm := req.RadiusKm
	var lat, lng float64
	fromDest := ""
	switch {
	case req.Lat != nil:
		lat, lng = *req.Lat, *req.Lng
	case strings.TrimSpace(req.DestinationID) != "":
		fromDest = destID
	case td.Lat != nil:
		lat, lng = *td.Lat, *td.Lng
	case td.DestinationID != "":
		fromDest = td.DestinationID
	default:
		writeErr(w, http.StatusBadRequest, "Send lat and lng for where the day starts, a destinationId, or a tripId with a stop on that day.")
		return
	}
	if fromDest != "" {
		d, ok, err := s.destinationByID(ctx, fromDest)
		if err != nil {
			writeInternalErr(w, err, "trip plan: load destination "+fromDest)
			return
		}
		if !ok {
			writeErr(w, http.StatusBadRequest, "That destination doesn't exist.")
			return
		}
		lat, lng = d.Lat, d.Lng
		if radiusKm == 0 && d.RadiusKm > 0 {
			radiusKm = min(d.RadiusKm, 100)
		}
	}

	tc := matching.TripContext{
		Date:          day,
		DestinationID: destID,
		BaseLat:       lat, BaseLng: lng,
		Party:           req.Party,
		Interests:       cleanIDs(req.Interests, 20, matching.KnownInterest),
		Pace:            req.Pace,
		ExcludePlaceIDs: cleanIDs(append(slices.Clone(req.ExcludePlaceIDs), td.Exclude...), tripPlanMaxList, nil),
		BoostTags:       cleanIDs(req.BoostTags, 20, matching.TripTagOK),
		AvoidTags:       cleanIDs(req.AvoidTags, 20, matching.TripTagOK),
	}
	if tc.Party == "" {
		tc.Party = td.Party
	}
	if len(tc.Interests) == 0 {
		tc.Interests = cleanIDs(td.Interests, 20, matching.KnownInterest)
	}
	if tc.Pace == "" {
		tc.Pace = td.Pace
	}
	if req.BudgetTier >= 1 && req.BudgetTier <= 4 {
		tc.BudgetTier = req.BudgetTier
	} else if td.BudgetTier >= 1 && td.BudgetTier <= 4 {
		tc.BudgetTier = td.BudgetTier
	}
	in := matching.DayPlanInput{Trip: tc, Slots: slots, RadiusKm: radiusKm}

	dp, err := s.runTripDayPlan(ctx, in, td.Picked, matchingProfile(profile), cfg, vcfg, today)
	if err != nil {
		writeInternalErr(w, err, "trip plan: plan day "+date)
		return
	}
	plan, maps, snap := dp.Slots, dp.Maps, dp.Weather

	resp := tripPlanDayResponse{
		Date: date, DestinationID: tc.DestinationID, TripID: tripID,
		Slots: make([]tripPlanSlotJSON, 0, len(plan)), ProfileUsed: used,
	}
	var ws []tripPlanWeatherSlot
	for _, sp := range plan {
		sj := tripPlanSlotJSON{Slot: sp.Slot, Time: sp.Time, Occasion: sp.Occasion, Picks: make([]tripPlanPickJSON, 0, len(sp.Picks))}
		for _, pk := range sp.Picks {
			place := maps[pk.PlaceID]
			if place != nil {
				place["distanceKm"] = pk.DistanceKm
			}
			sj.Picks = append(sj.Picks, tripPlanPickJSON{matchResultJSON: matchResultJSON{Result: pk.Result, Place: place}, Occasion: pk.Occasion})
		}
		resp.Slots = append(resp.Slots, sj)
		if h, ok := forecastAt(snap, sp.At); ok {
			ws = append(ws, tripPlanWeatherSlot{Slot: sp.Slot, Condition: h.Condition, TempC: h.Temp, PrecipProbability: h.PrecipProbability, Rain: sp.Rain})
		}
	}
	if len(ws) > 0 {
		resp.Weather = &tripPlanWeatherJSON{Slots: ws}
	}
	writeJSON(w, http.StatusOK, resp)
}

// tripCandidates fits /match's candidates to a day that may be far ahead:
// each place's visit data is attached, and a place without a vendor (whose
// only hours signal is "open now", true only for today) counts as open at
// any time rather than shut all day because it's shut right now.
func tripCandidates(cands []matching.Candidate, maps map[string]map[string]any) []matching.Candidate {
	for i := range cands {
		c := &cands[i]
		if m := maps[c.PlaceID]; m != nil {
			c.Visit = matching.ParsePlaceVisit(m["visit"])
		}
		if c.VendorID == "" {
			c.OpenAt = func(time.Time) (bool, bool) { return false, false }
		}
	}
	return cands
}

// Admin: the visitor matching settings.

type adminMatchVisitorSettings struct {
	Config   matching.VisitorConfig `json:"config"`
	Defaults matching.VisitorConfig `json:"defaults"`
}

// handleAdminMatchVisitorSettings: GET /admin/settings/matching-visitor.
func (s *Server) handleAdminMatchVisitorSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.MatchVisitorSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminMatchVisitorSettings{Config: cfg, Defaults: matching.VisitorDefaults()})
}

// handleAdminPutMatchVisitorSettings: PUT /admin/settings/matching-visitor.
// The whole config is sent.
func (s *Server) handleAdminPutMatchVisitorSettings(w http.ResponseWriter, r *http.Request) {
	var cfg matching.VisitorConfig
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	before, err := s.Store.MatchVisitorSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetMatchVisitorSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.matching_visitor", "settings", matching.VisitorSettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminMatchVisitorSettings(w, r)
}

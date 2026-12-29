package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/weather"
)

// The day planner's wiring to stored trips (trips.go) and destinations
// (destinations.go): a request with a tripId of the signed-in traveller
// plans that trip's stop on the day, with the trip's party, interests,
// budget and pace, leaves out what the trip already holds or the
// traveller skipped, and leans towards what they picked. The Local Guide
// planner (guide_planner_day.go) runs the same planning.

// storedTripDay is what a stored trip says about one of its days.
type storedTripDay struct {
	// HasStop: a stop covers the day; DestinationID, Lat and Lng are its.
	HasStop       bool
	DestinationID string
	Lat, Lng      *float64
	Party         string
	Interests     []string
	BudgetTier    int
	Pace          string
	// Exclude: places already in the trip's items, and places whose last
	// feedback on the trip is a skip or a swap (swapped out).
	Exclude []string
	// Picked: places whose last feedback on the trip is a pick.
	Picked []string
}

// tripDayFrom reads a trip's defaults for date (YYYY-MM-DD). The stop
// covering the date is the first whose start..end holds it (a stop with no
// end date covers its start day only). fb is oldest first.
func tripDayFrom(t domain.UserTrip, fb []domain.TripFeedback, date string) storedTripDay {
	out := storedTripDay{Party: t.Party, Interests: t.Interests, Pace: t.Pace, Exclude: []string{}, Picked: []string{}}
	if t.BudgetTier != nil {
		out.BudgetTier = *t.BudgetTier
	}
	for _, st := range t.Stops {
		end := st.EndDate
		if end == "" {
			end = st.StartDate
		}
		if st.StartDate != "" && st.StartDate <= date && date <= end {
			out.HasStop, out.DestinationID = true, st.DestinationID
			if st.Lat != nil && st.Lng != nil && validLatLng(*st.Lat, *st.Lng) {
				out.Lat, out.Lng = st.Lat, st.Lng
			}
			break
		}
	}
	for _, it := range t.Items {
		if it.PlaceID != "" && !slices.Contains(out.Exclude, it.PlaceID) {
			out.Exclude = append(out.Exclude, it.PlaceID)
		}
	}
	last := map[string]string{}
	order := []string{}
	for _, f := range fb {
		if f.PlaceID == "" {
			continue
		}
		if _, ok := last[f.PlaceID]; !ok {
			order = append(order, f.PlaceID)
		}
		last[f.PlaceID] = f.Action
	}
	for _, id := range order {
		switch last[id] {
		case "pick":
			out.Picked = append(out.Picked, id)
		case "skip", "swap":
			if !slices.Contains(out.Exclude, id) {
				out.Exclude = append(out.Exclude, id)
			}
		}
	}
	return out
}

// loadTripDay reads the signed-in traveller's trip for date, with the
// trip's id. Nothing comes back (no error, id "") when there is no
// signed-in user, no such trip, or the trip is someone else's.
func (s *Server) loadTripDay(ctx context.Context, tripID, date string) (storedTripDay, string, error) {
	c := auth.FromContext(ctx)
	tripID = strings.TrimSpace(tripID)
	if c == nil || c.Subject == "" || tripID == "" || len(tripID) > 100 {
		return storedTripDay{}, "", nil
	}
	t, err := s.Store.UserTripByID(ctx, c.Subject, tripID)
	if errors.Is(err, postgres.ErrNotFound) {
		return storedTripDay{}, "", nil
	}
	if err != nil {
		return storedTripDay{}, "", fmt.Errorf("load trip %s: %w", tripID, err)
	}
	fb, err := s.Store.TripFeedbackFor(ctx, c.Subject, t.ID)
	if err != nil {
		return storedTripDay{}, "", fmt.Errorf("load feedback for trip %s: %w", t.ID, err)
	}
	return tripDayFrom(t, fb, date), t.ID, nil
}

// destinationByID is an active destination (cached list), ok false when
// there is none with that id.
func (s *Server) destinationByID(ctx context.Context, id string) (domain.Destination, bool, error) {
	if id == "" {
		return domain.Destination{}, false, nil
	}
	list, err := s.activeDestinations(ctx)
	if err != nil {
		return domain.Destination{}, false, fmt.Errorf("load destinations: %w", err)
	}
	for _, d := range list {
		if d.ID == id {
			return d, true, nil
		}
	}
	return domain.Destination{}, false, nil
}

// pickedPlaceTags are the top tags of the picked places: from their
// candidates when they are near the day's base, else from their catalog
// data (category and visit occasions; a vendor's cuisines and values are
// only known for places near the base).
func pickedPlaceTags(cands []matching.Candidate, maps map[string]map[string]any, picked []string, n int) []string {
	if len(picked) == 0 || n <= 0 {
		return nil
	}
	byID := make(map[string]*matching.Candidate, len(cands))
	for i := range cands {
		byID[cands[i].PlaceID] = &cands[i]
	}
	lists := [][]string{}
	for _, id := range picked {
		if c := byID[id]; c != nil {
			lists = append(lists, matching.CandidateTags(*c))
			continue
		}
		m := maps[id]
		if m == nil {
			continue
		}
		category, _ := m["categoryId"].(string)
		fb := matching.FallbackMode(category, placeSpend(m))
		lists = append(lists, matching.CandidateTags(matching.Candidate{Fallback: &fb, Visit: matching.ParsePlaceVisit(m["visit"])}))
	}
	return matching.TopPickedTags(lists, n)
}

// tripDayPlan is one planned day with the place maps its picks point at
// and the forecast it used (nil outside the forecast).
type tripDayPlan struct {
	Slots   []matching.SlotPlan
	Maps    map[string]map[string]any
	Weather *weather.Snapshot
}

// runTripDayPlan plans one trip day with the one engine: the forecast
// when the day is close, the candidates around the base, the picked
// places' tags, then matching.PlanDay.
func (s *Server) runTripDayPlan(ctx context.Context, in matching.DayPlanInput, picked []string, p matching.Profile,
	cfg matching.Config, vcfg matching.VisitorConfig, today time.Time) (tripDayPlan, error) {
	tc := in.Trip
	var snap *weather.Snapshot
	if cfg.WeatherEnabled && tc.Date.Sub(today) <= tripPlanWeatherDays*24*time.Hour {
		snap = tripPlanWeather(s, ctx, tc.BaseLat, tc.BaseLng)
	}
	if snap != nil {
		in.Rain = func(t time.Time) bool {
			h, ok := forecastAt(snap, t)
			return ok && h.Condition == "rainy"
		}
	}

	vcfg = vcfg.Normalize()
	maxKm := vcfg.RadiusStepsKm[len(vcfg.RadiusStepsKm)-1]
	if in.RadiusKm > 0 {
		maxKm = min(in.RadiusKm, 50)
	}
	cands, maps, err := s.matchCandidates(ctx, tc.BaseLat, tc.BaseLng, maxKm)
	if err != nil {
		return tripDayPlan{}, fmt.Errorf("load candidate places: %w", err)
	}
	cands = tripCandidates(cands, maps)
	in.Trip.PickedTags = pickedPlaceTags(cands, maps, picked, vcfg.PickedTagCount)
	return tripDayPlan{Slots: matching.PlanDay(cands, in, p, cfg, vcfg), Maps: maps, Weather: snap}, nil
}

// tripPlanProfile is the user's match profile, or the defaults for a
// guest or a user without one.
func (s *Server) tripPlanProfile(ctx context.Context, userID string) (matchprofile.Profile, string, error) {
	if userID == "" {
		return matchprofile.Defaults(), "defaults", nil
	}
	row, err := s.Store.MatchProfile(ctx, userID)
	switch {
	case err == nil:
		return row.Profile, "match_profile", nil
	case errors.Is(err, postgres.ErrNotFound):
		return matchprofile.Defaults(), "defaults", nil
	}
	return matchprofile.Profile{}, "", fmt.Errorf("load match profile for user %s: %w", userID, err)
}

package httpapi

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/taxonomy"
)

// The Local Guide's trip plans take their Spotto catalog places from the
// day planner (trip_plan_trip.go), the same engine as /trip-plan/day and
// /match: the model lays out the days and times, and for each stop the
// planner's top place for that time slot goes in. A stop keeps the model's
// own place (a Google Places result or a catalog place) only when the
// catalog has nothing for its slot, or when it is the planner's top place
// anyway (then the model's note stays too).

// plannerPick is a planner place ready to put in a plan.
type plannerPick struct {
	Place       guidePlanPlace
	Note        string
	DurationMin int
}

// mergeDayPicks puts the planner's places into a day's stops. slots[i] is
// stop i's slot ("" = none), picks the planner's place ids per slot, best
// first. used holds the catalog places already in the plan; it is updated.
// resolve turns a place id into a stop's place (false drops that pick).
func mergeDayPicks(stops []guidePlanStop, slots []string, picks map[string][]string, used map[string]bool,
	resolve func(id string) (plannerPick, bool)) []guidePlanStop {
	out := make([]guidePlanStop, 0, len(stops))
	for i, st := range stops {
		slot := ""
		if i < len(slots) {
			slot = slots[i]
		}
		var free []string
		for _, id := range picks[slot] {
			if !used[id] {
				free = append(free, id)
			}
		}
		own := st.Place.PlaceID
		switch {
		case own != "" && len(free) > 0 && free[0] == own:
			// The model's catalog place is the planner's top one too.
			used[own] = true
			out = append(out, st)
			continue
		case len(free) > 0:
			replaced := false
			for _, id := range free {
				pk, ok := resolve(id)
				if !ok {
					continue
				}
				used[id] = true
				st.Place, st.Note = pk.Place, pk.Note
				if pk.DurationMin > 0 {
					st.DurationMin = pk.DurationMin
				}
				out = append(out, st)
				replaced = true
				break
			}
			if replaced {
				continue
			}
		}
		// Nothing from the catalog for this slot: the model's stop stays,
		// unless it repeats a catalog place already in the plan.
		if own != "" {
			if used[own] {
				continue
			}
			used[own] = true
		}
		out = append(out, st)
	}
	return out
}

// areaDestination is the destination a plan's area names ("Ella",
// "Nuwara Eliya, Sri Lanka", "nuwara-eliya"), by id or name.
func areaDestination(list []domain.Destination, area string) (domain.Destination, bool) {
	a := strings.ToLower(strings.TrimSpace(area))
	if i := strings.Index(a, ","); i >= 0 {
		a = strings.TrimSpace(a[:i])
	}
	if a == "" {
		return domain.Destination{}, false
	}
	slug := strings.Join(strings.Fields(a), "-")
	for _, d := range list {
		if d.ID == slug || strings.ToLower(d.Name) == a {
			return d, true
		}
	}
	return domain.Destination{}, false
}

// onSriLankaMap is a rough box around the island: the catalog only has places
// there, so a day elsewhere isn't planned from it.
func onSriLankaMap(lat, lng float64) bool {
	return lat >= 5.7 && lat <= 10.1 && lng >= 79.4 && lng <= 82.1
}

// dayCentre is the middle of a day's stops that are in Sri Lanka.
func dayCentre(stops []guidePlanStop) (lat, lng float64, ok bool) {
	n := 0
	for _, st := range stops {
		if onSriLankaMap(st.Place.Lat, st.Place.Lng) {
			lat += st.Place.Lat
			lng += st.Place.Lng
			n++
		}
	}
	if n == 0 {
		return 0, 0, false
	}
	return lat / float64(n), lng / float64(n), true
}

// clockMinutes parses "HH:mm" (validClock's output).
func clockMinutes(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return hh*60 + mm, true
}

// pickNote is a planner place's note: its reason chips, or its label.
func pickNote(r matching.Result) string {
	reasons := r.ReasonTexts
	if len(reasons) > 2 {
		reasons = reasons[:2]
	}
	if len(reasons) > 0 {
		return strings.Join(reasons, " · ") + "."
	}
	return r.LabelText
}

// fillPlanFromDayPlanner fills each day's catalog places from the day
// planner. A day is planned at the plan's destination, else at the middle
// of its stops; a day outside Sri Lanka, too far ahead or with no timed
// stops keeps the model's stops. Any failure leaves the plan as it was.
func (s *Server) fillPlanFromDayPlanner(ctx context.Context, turn *guideTurn, plan *guidePlan) {
	if s.Store == nil || plan == nil || len(plan.Days) == 0 {
		return
	}
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		log.Printf("guide: day planner, load match settings (using defaults): %v", err)
		cfg = matching.Defaults()
	}
	vcfg, err := s.Store.MatchVisitorSettings(ctx)
	if err != nil {
		log.Printf("guide: day planner, load visitor settings (using defaults): %v", err)
		vcfg = matching.VisitorDefaults()
	}
	vcfg = vcfg.Normalize()
	profile, _, err := s.tripPlanProfile(ctx, turn.travellerID)
	if err != nil {
		log.Printf("guide: day planner, load trip profile user=%s (plan left as the model made it): %v", orDash(turn.travellerID), err)
		return
	}
	var dest domain.Destination
	hasDest := false
	if list, err := s.activeDestinations(ctx); err == nil {
		dest, hasDest = areaDestination(list, plan.Area)
	}
	loc := taxonomy.Colombo()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	interests := cleanIDs(turn.interests, 20, matching.KnownInterest)

	used := map[string]bool{}
	for i := range plan.Days {
		day := &plan.Days[i]
		date := today.AddDate(0, 0, i)
		if day.Date != "" {
			if d, err := time.ParseInLocation("2006-01-02", day.Date, loc); err == nil {
				date = d
			}
		}
		lat, lng, ok := dest.Lat, dest.Lng, hasDest
		if !ok {
			lat, lng, ok = dayCentre(day.Stops)
		}
		slots := make([]string, len(day.Stops))
		var slotIDs []string
		for j, st := range day.Stops {
			if m, ok := clockMinutes(st.Time); ok {
				slots[j] = vcfg.NearestSlot(m)
				if slots[j] != "" && !slices.Contains(slotIDs, slots[j]) {
					slotIDs = append(slotIDs, slots[j])
				}
			}
		}
		if !ok || len(slotIDs) == 0 || date.Before(today) || date.After(today.AddDate(0, 0, tripPlanMaxDaysAhead)) {
			day.Stops = mergeDayPicks(day.Stops, nil, nil, used, nil)
			continue
		}
		exclude := append([]string{}, turn.avoidIDs...)
		for id := range used {
			exclude = append(exclude, id)
		}
		tc := matching.TripContext{
			Date: date, DestinationID: dest.ID, BaseLat: lat, BaseLng: lng,
			Interests: interests, ExcludePlaceIDs: exclude,
		}
		in := matching.DayPlanInput{Trip: tc, Slots: slotIDs}
		if hasDest && dest.RadiusKm > 0 {
			in.RadiusKm = dest.RadiusKm
		}
		dp, err := s.runTripDayPlan(ctx, in, nil, matchingProfile(profile), cfg, vcfg, today)
		if err != nil {
			log.Printf("guide: day planner, plan day %d user=%s (keeping the model's stops): %v", i+1, orDash(turn.travellerID), err)
			day.Stops = mergeDayPicks(day.Stops, nil, nil, used, nil)
			continue
		}
		picks := map[string][]string{}
		results := map[string]matching.Result{}
		for _, sp := range dp.Slots {
			for _, pk := range sp.Picks {
				picks[sp.Slot] = append(picks[sp.Slot], pk.PlaceID)
				results[pk.PlaceID] = pk.Result
			}
		}
		day.Stops = mergeDayPicks(day.Stops, slots, picks, used, func(id string) (plannerPick, bool) {
			p, err := s.resolvePlanRef(ctx, "p:"+id)
			if err != nil {
				return plannerPick{}, false
			}
			pk := plannerPick{Place: p, Note: pickNote(results[id])}
			if v := matching.ParsePlaceVisit(dp.Maps[id]["visit"]); v != nil {
				pk.DurationMin = v.VisitMinutes
			}
			return pk, true
		})
	}
}

package matching

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// A Tuesday in March 2027 (not a Poya day or holiday) in Kandy.
var tripDay = time.Date(2027, 3, 9, 0, 0, 0, 0, taxonomy.Colombo())

const kandyLat, kandyLng = 7.2906, 80.6337

// kandyAt returns a point km north of the Kandy base.
func kandyAt(km float64) (float64, float64) {
	lat, _ := north(km)
	return kandyLat + (lat - userLat), kandyLng
}

// fallbackPlace is a place with no vendor, matched on its category.
func fallbackPlace(id, category string, km float64, visit *PlaceVisit) Candidate {
	lat, lng := kandyAt(km)
	fb := FallbackMode(category, 0)
	return Candidate{PlaceID: id, Name: id, Lat: lat, Lng: lng, Live: true, Fallback: &fb, Visit: visit}
}

// kandyCandidates: sights for the day slots and restaurants for meals.
func kandyCandidates() []Candidate {
	return []Candidate{
		fallbackPlace("temple", "attractions", 1, &PlaceVisit{Highlight: true, BestTime: "morning", VisitMinutes: 90, Occasions: []string{"occ_heritage", "occ_sightseeing"}}),
		fallbackPlace("garden", "parks", 6, &PlaceVisit{BestTime: "morning", VisitMinutes: 120, Occasions: []string{"occ_nature_hike", "occ_sightseeing"}}),
		fallbackPlace("museum", "museums", 2, &PlaceVisit{BestTime: "afternoon", VisitMinutes: 60, Occasions: []string{"occ_heritage", "occ_sightseeing"}}),
		fallbackPlace("market", "attractions", 1.5, &PlaceVisit{BestTime: "afternoon", Occasions: []string{"occ_market"}}),
		fallbackPlace("lookout", "attractions", 3, &PlaceVisit{BestTime: "sunset", Occasions: []string{"occ_viewpoint", "occ_sunset"}}),
		fallbackPlace("lakeside", "parks", 0.8, &PlaceVisit{BestTime: "sunset", Occasions: []string{"occ_sunset"}}),
		fallbackPlace("dance", "attractions", 1.2, &PlaceVisit{BestTime: "evening", Occasions: []string{"occ_culture_show"}}),
		fallbackPlace("rice1", "restaurants", 0.5, nil),
		fallbackPlace("rice2", "restaurants", 1, nil),
		fallbackPlace("rice3", "restaurants", 2, nil),
		fallbackPlace("rice4", "restaurants", 3, nil),
		fallbackPlace("rice5", "restaurants", 4, nil),
		fallbackPlace("cafe", "coffee", 0.7, nil),
	}
}

func tripCtx() TripContext {
	return TripContext{Date: tripDay, DestinationID: "kandy", BaseLat: kandyLat, BaseLng: kandyLng, Party: PartyCouple, Pace: PaceBalanced}
}

func slotIDs(plan []SlotPlan) []string {
	out := []string{}
	for _, s := range plan {
		out = append(out, s.Slot)
	}
	return out
}

func TestSlotTemplateAndPace(t *testing.T) {
	v := VisitorDefaults()
	ids := func(s []SlotDef) []string {
		out := []string{}
		for _, d := range s {
			out = append(out, d.ID)
		}
		return out
	}
	for _, tc := range []struct {
		pace string
		want []string
	}{
		{"", []string{"slot_morning", "slot_lunch", "slot_afternoon", "slot_sunset", "slot_dinner"}},
		{PaceBalanced, []string{"slot_morning", "slot_lunch", "slot_afternoon", "slot_sunset", "slot_dinner"}},
		{PaceRelaxed, []string{"slot_morning", "slot_lunch", "slot_sunset", "slot_dinner"}},
		{PacePacked, []string{"slot_early", "slot_morning", "slot_lunch", "slot_afternoon", "slot_sunset", "slot_dinner"}},
	} {
		if got := ids(v.SlotsFor(tc.pace, nil)); !slices.Equal(got, tc.want) {
			t.Errorf("pace %q: slots %v, want %v", tc.pace, got, tc.want)
		}
	}
	// Asked-for slots come back in day order, whatever the pace.
	if got := ids(v.SlotsFor(PaceRelaxed, []string{"slot_dinner", "slot_afternoon"})); !slices.Equal(got, []string{"slot_afternoon", "slot_dinner"}) {
		t.Errorf("requested slots = %v", got)
	}
	times := map[string]string{"slot_early": "06:30", "slot_morning": "09:00", "slot_lunch": "12:30", "slot_afternoon": "15:00", "slot_sunset": "17:45", "slot_dinner": "19:30"}
	for _, s := range v.Slots {
		if times[s.ID] != s.Time {
			t.Errorf("%s at %s, want %s", s.ID, s.Time, times[s.ID])
		}
	}

	plan := PlanDay(kandyCandidates(), DayPlanInput{Trip: func() TripContext { tc := tripCtx(); tc.Pace = PaceRelaxed; return tc }()}, Profile{}, Defaults(), v)
	if got := slotIDs(plan); !slices.Equal(got, []string{"slot_morning", "slot_lunch", "slot_sunset", "slot_dinner"}) {
		t.Fatalf("relaxed plan slots = %v", got)
	}
	if plan[0].At != time.Date(2027, 3, 9, 9, 0, 0, 0, taxonomy.Colombo()) || plan[0].Time != "09:00" {
		t.Errorf("morning at %v (%s)", plan[0].At, plan[0].Time)
	}
}

func TestPlanDayNoRepeatsAndSlotsFilled(t *testing.T) {
	plan := PlanDay(kandyCandidates(), DayPlanInput{Trip: tripCtx()}, Profile{}, Defaults(), VisitorDefaults())
	if len(plan) != 5 {
		t.Fatalf("balanced day has %d slots, want 5", len(plan))
	}
	seen := map[string]string{}
	for _, s := range plan {
		if len(s.Picks) == 0 {
			t.Errorf("%s has no picks", s.Slot)
		}
		if len(s.Picks) > 3 {
			t.Errorf("%s has %d picks, want at most 3", s.Slot, len(s.Picks))
		}
		for _, p := range s.Picks {
			if prev, dup := seen[p.PlaceID]; dup {
				t.Errorf("%s picked in %s and %s", p.PlaceID, prev, s.Slot)
			}
			seen[p.PlaceID] = s.Slot
			if !slices.Contains(VisitorDefaults().Slots[slices.IndexFunc(VisitorDefaults().Slots, func(d SlotDef) bool { return d.ID == s.Slot })].Occasions, p.Occasion) {
				t.Errorf("%s pick %s matched for %s, not one of the slot's occasions", s.Slot, p.PlaceID, p.Occasion)
			}
			if p.Visitor == nil {
				t.Errorf("%s pick %s has no visitor scoring", s.Slot, p.PlaceID)
			}
		}
	}
	// The highlighted temple, best in the morning, leads the morning.
	if plan[0].Picks[0].PlaceID != "temple" {
		t.Errorf("morning top pick = %s, want temple", plan[0].Picks[0].PlaceID)
	}
	if plan[0].Occasion != plan[0].Picks[0].Occasion {
		t.Errorf("morning occasion %s, top pick's %s", plan[0].Occasion, plan[0].Picks[0].Occasion)
	}
	// Lunch and dinner are restaurants; dinner can't reuse lunch's.
	for _, p := range plan[1].Picks {
		if !strings.HasPrefix(p.PlaceID, "rice") {
			t.Errorf("lunch pick %s", p.PlaceID)
		}
	}
}

func TestPlanDayExclusions(t *testing.T) {
	tc := tripCtx()
	tc.ExcludePlaceIDs = []string{"temple", "rice1"}
	plan := PlanDay(kandyCandidates(), DayPlanInput{Trip: tc}, Profile{}, Defaults(), VisitorDefaults())
	for _, s := range plan {
		for _, p := range s.Picks {
			if p.PlaceID == "temple" || p.PlaceID == "rice1" {
				t.Errorf("%s picked %s, which the trip already has", s.Slot, p.PlaceID)
			}
		}
	}
}

func TestPlanDayFarFutureDate(t *testing.T) {
	tc := tripCtx()
	tc.Date = time.Now().In(taxonomy.Colombo()).AddDate(0, 0, 390)
	plan := PlanDay(kandyCandidates(), DayPlanInput{Trip: tc}, Profile{}, Defaults(), VisitorDefaults())
	if len(plan) != 5 || len(plan[0].Picks) == 0 {
		t.Fatalf("far-future day not planned: %+v", slotIDs(plan))
	}
	if y, m, d := plan[0].At.Date(); y != tc.Date.Year() || m != tc.Date.Month() || d != tc.Date.Day() {
		t.Errorf("morning on %v, want %v", plan[0].At, tc.Date)
	}
}

func TestPlanDayRainOnlyWhereReported(t *testing.T) {
	in := DayPlanInput{Trip: tripCtx(), Rain: func(at time.Time) bool { return at.Hour() == 15 }}
	plan := PlanDay(kandyCandidates(), in, Profile{}, Defaults(), VisitorDefaults())
	for _, s := range plan {
		if s.Rain != (s.Slot == "slot_afternoon") {
			t.Errorf("%s rain = %v", s.Slot, s.Rain)
		}
	}
}

// Locals: without a trip, visit data and the trip code change nothing.
func TestLocalsUnchangedWithoutTrip(t *testing.T) {
	plain := append(workedCandidates(), kandylessFallbacks()...)
	withVisit := append(workedCandidates(), kandylessFallbacks()...)
	for i := range withVisit {
		withVisit[i].Visit = &PlaceVisit{Highlight: true, BestTime: "evening", VisitMinutes: 600, BestMonths: []int{6}, Occasions: []string{"occ_sunset", "occ_heritage"}}
	}
	for _, occ := range []string{"occ_sunset", "occ_drinks", "occ_dinner", ""} {
		in := workedInput()
		in.Occasion = occ
		a := Run(plain, in, workedProfile(), Defaults())
		b := Run(withVisit, in, workedProfile(), Defaults())
		if !reflect.DeepEqual(a, b) {
			t.Errorf("occasion %q: results differ with visit data and no trip:\n%+v\n%+v", occ, a.Results, b.Results)
		}
		for _, r := range b.Results {
			if r.Visitor != nil {
				t.Errorf("occasion %q: %s has visitor parts without a trip", occ, r.PlaceID)
			}
		}
		raw, _ := json.Marshal(b)
		if strings.Contains(string(raw), `"visitor"`) {
			t.Errorf("locals JSON carries visitor parts")
		}
	}
}

// kandylessFallbacks are open-hours places near the worked example's user.
func kandylessFallbacks() []Candidate {
	out := []Candidate{}
	for i, cat := range []string{"restaurants", "bars", "attractions", "coffee"} {
		lat, lng := north(float64(i+1) * 0.7)
		fb := FallbackMode(cat, 1500*(i+1))
		out = append(out, Candidate{PlaceID: "fb-" + cat, Name: cat, Lat: lat, Lng: lng, Live: true, Fallback: &fb, RatingSum: 4.2 * 10, RatingCount: 10})
	}
	return out
}

func TestVisitorScoringParts(t *testing.T) {
	at := time.Date(2027, 3, 9, 9, 0, 0, 0, taxonomy.Colombo())
	tc := tripCtx()
	tc.Weights = VisitorDefaults().Weights
	tc.DistanceHalfLifeKm = 10
	tc.SlotMinutes = 60
	tc.Interests = []string{"int_heritage_temples"}
	tc.AvoidTags = []string{"occ_market"}
	tc.UsedOccasions = []string{"occ_nature_hike"}

	cands := TripCandidates([]Candidate{
		fallbackPlace("temple", "attractions", 1, &PlaceVisit{Highlight: true, BestTime: "morning", VisitMinutes: 60, BestMonths: []int{3}, Occasions: []string{"occ_heritage", "occ_sightseeing"}}),
		fallbackPlace("hike", "parks", 1, &PlaceVisit{BestTime: "sunset", VisitMinutes: 180, BestMonths: []int{7}, Occasions: []string{"occ_nature_hike", "occ_sightseeing"}}),
		fallbackPlace("market", "attractions", 1, &PlaceVisit{Occasions: []string{"occ_market", "occ_sightseeing"}}),
		fallbackPlace("plain", "restaurants", 1, nil),
	}, nil)
	// "plain" has no visit data and a category with no visitor fallback
	// occasions, so nothing makes it a sightseeing place. (An untagged
	// "attractions" place does suit sightseeing through its category; see
	// TestFallbackOccasionsAddVisitorOccasions.)
	out := Run(cands, TripInput(tc, at, "occ_sightseeing", false), Profile{}, Defaults())
	got := map[string]Result{}
	for _, r := range out.Results {
		got[r.PlaceID] = r
	}
	if _, ok := got["plain"]; ok {
		t.Errorf("a place with no sightseeing occasion matched sightseeing")
	}
	temple, hike, market := got["temple"].Visitor, got["hike"].Visitor, got["market"].Visitor
	if temple == nil || hike == nil || market == nil {
		t.Fatalf("missing visitor parts: %+v", out.Results)
	}
	near(t, "temple highlight", temple.Highlight, 10, 0.001)
	near(t, "temple best time", temple.BestTime, 6, 0.001)
	near(t, "temple season", temple.Season, 4, 0.001)
	near(t, "temple interest", temple.Interest, 8, 0.001)
	near(t, "temple visit length", temple.VisitLength, 0, 0.001)
	near(t, "hike best time", hike.BestTime, -3, 0.001)       // sunset place at 9 am
	near(t, "hike visit length", hike.VisitLength, -5, 0.001) // 3 h in a 1 h slot
	near(t, "hike season", hike.Season, -4, 0.001)
	near(t, "hike no repeat", hike.NoRepeat, -6, 0.001)
	near(t, "market avoid", market.Avoid, -20, 0.001)
	near(t, "distance from base at ~1.3 km", temple.DistanceFromBase, 6*0.914, 0.05)
	if out.Results[0].PlaceID != "temple" {
		t.Errorf("top = %s, want temple", out.Results[0].PlaceID)
	}
	if got["temple"].MatchPercent != min(100, temple.BaseMatchPercent+int(temple.Points+0.5)) {
		t.Errorf("temple %d%% = base %d + %.1f points?", got["temple"].MatchPercent, temple.BaseMatchPercent, temple.Points)
	}

	// Switched off, the same run has no visitor parts.
	tc.Disabled = true
	for _, r := range Run(cands, TripInput(tc, at, "occ_sightseeing", false), Profile{}, Defaults()).Results {
		if r.Visitor != nil {
			t.Errorf("%s scored as a visitor with visitor scoring off", r.PlaceID)
		}
	}
}

func TestBestTimeFit(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2027, 3, 9, h, m, 0, 0, taxonomy.Colombo()) }
	for _, tc := range []struct {
		best string
		t    time.Time
		want float64
	}{
		{"morning", at(9, 0), 1},
		{"early", at(9, 0), 0.25},
		{"sunset", at(9, 0), -0.5},
		{"any", at(9, 0), 0},
		{"", at(9, 0), 0},
		{"sunset", at(17, 45), 1},
		{"evening", at(19, 30), 1},
		{"afternoon", at(12, 30), 1},
	} {
		if got := BestTimeFit(tc.best, tc.t); got != tc.want {
			t.Errorf("BestTimeFit(%q, %s) = %v, want %v", tc.best, tc.t.Format("15:04"), got, tc.want)
		}
	}
}

func TestInterestTagsFallBackToVisitorChips(t *testing.T) {
	tags := InterestTags([]string{"int_heritage_temples", "int_coffee", "int_unknown"})
	if !slices.Contains(tags, "occ_heritage") || !slices.Contains(tags, "occ_coffee") {
		t.Errorf("interest tags = %v", tags)
	}
	if !KnownInterest("int_wildlife") || KnownInterest("int_unknown") {
		t.Errorf("KnownInterest wrong")
	}
	if !TripTagOK("occ_surf") || !TripTagOK("feat_sea_view") || TripTagOK("occ_nope") {
		t.Errorf("TripTagOK wrong")
	}
}

func TestVisitorConfigValidation(t *testing.T) {
	if err := VisitorDefaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	bad := map[string]func(c *VisitorConfig){
		"negative weight":       func(c *VisitorConfig) { c.Weights.Highlight = -1 },
		"huge weight":           func(c *VisitorConfig) { c.Weights.Avoid = 31 },
		"half-life":             func(c *VisitorConfig) { c.DistanceHalfLifeKm = 0.5 },
		"radius order":          func(c *VisitorConfig) { c.RadiusStepsKm = []float64{25, 10} },
		"radius too far":        func(c *VisitorConfig) { c.RadiusStepsKm = []float64{10, 60} },
		"picks":                 func(c *VisitorConfig) { c.PicksPerSlot = 6 },
		"last slot":             func(c *VisitorConfig) { c.LastSlotMinutes = 10 },
		"no slots":              func(c *VisitorConfig) { c.Slots = nil },
		"slot id":               func(c *VisitorConfig) { c.Slots[1].ID = "morning" },
		"duplicate slot":        func(c *VisitorConfig) { c.Slots[2].ID = c.Slots[1].ID },
		"bad time":              func(c *VisitorConfig) { c.Slots[1].Time = "9am" },
		"time order":            func(c *VisitorConfig) { c.Slots[1].Time = "13:00" },
		"no occasions":          func(c *VisitorConfig) { c.Slots[1].Occasions = nil },
		"bad occasion":          func(c *VisitorConfig) { c.Slots[1].Occasions = []string{"sightseeing"} },
		"repeated occasion":     func(c *VisitorConfig) { c.Slots[2].Occasions = []string{"occ_lunch_long", "occ_lunch_long"} },
		"unknown pace":          func(c *VisitorConfig) { c.Slots[1].Paces = []string{"fast"} },
		"pace without any slot": func(c *VisitorConfig) { c.Slots[0].Paces = []string{PaceBalanced}; removePace(c, PacePacked) },
	}
	for name, mutate := range bad {
		c := VisitorDefaults()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: saved without an error", name)
		}
		if n := c.Normalize(); name != "radius order" && !reflect.DeepEqual(n, VisitorDefaults()) {
			t.Errorf("%s: a broken config didn't fall back to the defaults", name)
		}
	}
	// An older stored config missing keys keeps the defaults for them.
	var old VisitorConfig
	_ = json.Unmarshal([]byte(`{"enabled":false,"weights":{"highlight":12}}`), &old)
	n := old.Normalize()
	if n.Enabled || n.Weights.Highlight != 12 || len(n.Slots) != 6 || n.PicksPerSlot != 3 {
		t.Errorf("normalized old config = %+v", n)
	}
}

func removePace(c *VisitorConfig, pace string) {
	for i := range c.Slots {
		c.Slots[i].Paces = slices.DeleteFunc(slices.Clone(c.Slots[i].Paces), func(p string) bool { return p == pace })
		if len(c.Slots[i].Paces) == 0 {
			c.Slots[i].Paces = []string{PaceBalanced}
		}
	}
}

func TestTripRadiusSteps(t *testing.T) {
	steps := []float64{10, 25, 40}
	for _, tc := range []struct {
		max  float64
		want []float64
	}{
		{0, []float64{10, 25, 40}},
		{30, []float64{10, 25, 30}},
		{5, []float64{5}},
		{80, []float64{10, 25, 40, 50}},
	} {
		if got := tripRadiusSteps(steps, tc.max); !slices.Equal(got, tc.want) {
			t.Errorf("max %v: %v, want %v", tc.max, got, tc.want)
		}
	}
}

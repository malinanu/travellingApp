package matching

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/taxonomy"
)

// Friday 8 January 2027, 18:30 Sri Lanka time: not a Poya day or holiday.
var friday1830 = time.Date(2027, 1, 8, 18, 30, 0, 0, taxonomy.Colombo())

const userLat, userLng = 6.9000, 79.8600

// north returns a point km straight-line kilometres north of the user.
func north(km float64) (float64, float64) {
	return userLat + km/(6371*math.Pi/180), userLng
}

func tp(t time.Time) *time.Time { return &t }

func workedProfile() Profile {
	return Profile{
		Energy: 3, Style: 2, Crowd: 2, BudgetTier: 2, Alcohol: "sometimes",
		Affinity:       map[string]float64{"feat_live_music": 0.8, "occ_sunset": 0.6},
		DefaultCompany: "comp_friends",
	}
}

func vmode(id string, occ []string, e, s, c, spend int, facts ...string) domain.VendorMode {
	return domain.VendorMode{
		ID: id, Name: id, Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
		Start: "16:00", End: "23:30", Occasions: occ, Company: []string{"comp_friends", "comp_couple"},
		Energy: e, Style: s, Crowd: c, VibeTags: []string{}, ModeFacts: facts,
		SpendPerPersonLKR: spend, BudgetTier: taxonomy.BudgetTierForSpend(spend),
	}
}

// The worked example's two places. Distances in the spec (2 km, 1 km) are
// the travel distance d, so the straight line is d / 1.3.
func workedCandidates() []Candidate {
	aLat, aLng := north(2 / 1.3)
	bLat, bLng := north(1 / 1.3)
	happyStart := time.Date(2027, 1, 8, 17, 0, 0, 0, taxonomy.Colombo())
	return []Candidate{
		{
			PlaceID: "A", Name: "Beach bar", Lat: aLat, Lng: aLng, Live: true,
			Modes: []domain.VendorMode{vmode("a-bar", []string{"occ_sunset", "occ_drinks", "occ_live_music"}, 3, 2, 3, 3000, "feat_live_music")},
			Deals: []Deal{{ID: "hh", Title: "Happy hour", Type: "Percentage", Percent: 15,
				StartsAt: tp(happyStart), EndsAt: tp(happyStart.Add(2 * time.Hour))}},
			RatingSum: 40 * 4.4, RatingCount: 40,
		},
		{
			PlaceID: "B", Name: "Rooftop bar", Lat: bLat, Lng: bLng, Live: true,
			Modes:     []domain.VendorMode{vmode("b-bar", []string{"occ_drinks", "occ_date_night", "occ_sunset"}, 4, 4, 4, 6000)},
			RatingSum: 120 * 4.6, RatingCount: 120,
		},
	}
}

func workedInput() MomentInput {
	return MomentInput{TargetTime: friday1830, Lat: userLat, Lng: userLng, Occasion: "occ_sunset", Company: "comp_friends"}
}

func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4f, want %.3f", name, got, want)
	}
}

// Spec section 8, "Worked example (use as a unit test)": A = 86, B = 64.
func TestWorkedExampleScores(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	m := ResolveMoment(workedInput(), p, cfg)
	active := StageOne(workedCandidates(), m, cfg)
	if len(active) != 2 {
		t.Fatalf("stage 1 kept %d places, want 2", len(active))
	}
	a := Score(active[0], m, p, cfg, 5)
	b := Score(active[1], m, p, cfg, 5)

	near(t, "A.O", a.Parts.O, 1.00, 0.001)
	near(t, "A.S", a.Parts.S, 0.917, 0.001)
	near(t, "A.T", a.Parts.T, 0.467, 0.001)
	near(t, "A.V", a.Parts.V, 0.737, 0.001)
	near(t, "A.D", a.Parts.D, 0.60, 0.001)
	near(t, "A.P", a.Parts.P, 1.00, 0.001)
	near(t, "A.Q", a.Parts.Q, 0.830, 0.001)
	if a.MatchPercent != 86 {
		t.Errorf("A = %d, want 86", a.MatchPercent)
	}

	near(t, "B.O", b.Parts.O, 0.80, 0.001)
	near(t, "B.S", b.Parts.S, 0.583, 0.001)
	near(t, "B.T", b.Parts.T, 0.200, 0.001)
	near(t, "B.V", b.Parts.V, 0.430, 0.001)
	near(t, "B.D", b.Parts.D, 0.80, 0.001)
	near(t, "B.P", b.Parts.P, 0.30, 0.001)
	near(t, "B.Q", b.Parts.Q, 0.888, 0.001)
	if b.MatchPercent != 64 {
		t.Errorf("B = %d, want 64", b.MatchPercent)
	}
}

// The same example through Run: A ranks above B though B is nearer and
// better rated.
func TestWorkedExampleRun(t *testing.T) {
	cfg := Defaults()
	cfg.MinCandidates = 2 // only two places exist, so R stays at 5 km
	out := Run(workedCandidates(), workedInput(), workedProfile(), cfg)
	if out.RadiusKm != 5 {
		t.Fatalf("radius = %v, want 5", out.RadiusKm)
	}
	if len(out.Results) != 2 || out.Results[0].PlaceID != "A" || out.Results[1].PlaceID != "B" {
		t.Fatalf("results = %+v", out.Results)
	}
	if out.Results[0].MatchPercent != 86 || out.Results[1].MatchPercent != 64 {
		t.Errorf("A=%d B=%d, want 86 and 64", out.Results[0].MatchPercent, out.Results[1].MatchPercent)
	}
	if out.Results[0].Deal == nil || out.Results[0].Deal.ID != "hh" {
		t.Errorf("A deal = %+v, want the happy hour", out.Results[0].Deal)
	}
	if out.Results[0].Mode.ID != "a-bar" {
		t.Errorf("A mode = %q", out.Results[0].Mode.ID)
	}
	kinds := []string{}
	for _, r := range out.Results[0].Reasons {
		kinds = append(kinds, r.Kind)
	}
	if !slices.Equal(kinds, []string{ReasonDeal, ReasonOccasion, ReasonVibe, ReasonDistance}) {
		t.Errorf("A reasons = %v", kinds)
	}
}

func spread(n int, startKm, stepKm float64) []Candidate {
	out := []Candidate{}
	for i := range n {
		lat, lng := north((startKm + stepKm*float64(i)) / 1.3)
		out = append(out, Candidate{
			PlaceID: string(rune('a' + i)), Lat: lat, Lng: lng, Live: true,
			Modes: []domain.VendorMode{vmode("m", []string{"occ_sunset"}, 3, 3, 3, 2000)},
		})
	}
	return out
}

func TestRadiusWidens(t *testing.T) {
	cfg := Defaults()
	in := workedInput()
	p := workedProfile()

	// 5 places within 5 km: stays at 5.
	if out := Run(spread(5, 1, 0.5), in, p, cfg); out.RadiusKm != 5 || len(out.Results) != 5 {
		t.Errorf("5 near: radius %v, %d results", out.RadiusKm, len(out.Results))
	}
	// 2 within 5 km, 3 more by 10 km: widens to 10.
	cands := append(spread(2, 1, 1), spread(3, 6, 1)...)
	if out := Run(cands, in, p, cfg); out.RadiusKm != 10 || len(out.Results) != 5 {
		t.Errorf("widen to 10: radius %v, %d results", out.RadiusKm, len(out.Results))
	}
	// Only 3 places, the farthest at 15 km: widens to 20 and shows all 3.
	cands = append(spread(1, 1, 0), spread(2, 12, 3)...)
	if out := Run(cands, in, p, cfg); out.RadiusKm != 20 || len(out.Results) != 3 {
		t.Errorf("widen to 20: radius %v, %d results", out.RadiusKm, len(out.Results))
	}
	// Beyond the widest step: never shown.
	if out := Run(spread(1, 25, 0), in, p, cfg); len(out.Results) != 0 {
		t.Errorf("25 km away should not match, got %d", len(out.Results))
	}
	// Staff change the steps in config.
	cfg.RadiusStepsKm = []float64{2, 30}
	if out := Run(spread(1, 25, 0), in, p, cfg); out.RadiusKm != 30 || len(out.Results) != 1 {
		t.Errorf("custom steps: radius %v, %d results", out.RadiusKm, len(out.Results))
	}
}

func TestStillOpen45Minutes(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	m := func(end string) []Candidate {
		c := spread(1, 1, 0)
		c[0].Modes[0].Start, c[0].Modes[0].End = "16:00", end
		return c
	}
	in := workedInput() // 18:30
	if got := StageOne(m("19:16"), ResolveMoment(in, p, cfg), cfg); len(got) != 1 {
		t.Errorf("mode until 19:16 is still on at 19:15, got %d", len(got))
	}
	// End times are exclusive: a mode until 19:15 is off at 19:15.
	if got := StageOne(m("19:15"), ResolveMoment(in, p, cfg), cfg); len(got) != 0 {
		t.Errorf("mode until 19:15 closes inside 45 minutes, got %d", len(got))
	}
	// A mode that runs past midnight.
	late := in
	late.TargetTime = time.Date(2027, 1, 9, 0, 30, 0, 0, taxonomy.Colombo())
	c := m("02:00")
	c[0].Modes[0].Start = "18:00"
	if got := StageOne(c, ResolveMoment(late, p, cfg), cfg); len(got) != 1 {
		t.Errorf("18:00–02:00 mode at 00:30, got %d", len(got))
	}
	// Staff can change the 45 minutes.
	cfg.StillOpenMinutes = 0
	if got := StageOne(m("19:14"), ResolveMoment(in, p, cfg), cfg); len(got) != 1 {
		t.Errorf("with 0 minutes the mode counts, got %d", len(got))
	}
}

func TestFallbackUsesOpeningHours(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	in := workedInput()
	lat, lng := north(1)
	fb := FallbackMode("bars", 0)
	closesAt := func(h, min int) func(time.Time) (bool, bool) {
		return func(t time.Time) (bool, bool) {
			lt := t.In(taxonomy.Colombo())
			return lt.Hour()*60+lt.Minute() < h*60+min && lt.Hour() >= 10, true
		}
	}
	cands := []Candidate{
		{PlaceID: "open", Lat: lat, Lng: lng, Live: true, Fallback: &fb, OpenAt: closesAt(23, 0)},
		{PlaceID: "closing", Lat: lat, Lng: lng, Live: true, Fallback: &fb, OpenAt: closesAt(19, 0)},
		{PlaceID: "no-hours", Lat: lat, Lng: lng, Live: true, Fallback: &fb,
			OpenAt: func(time.Time) (bool, bool) { return false, false }},
		{PlaceID: "not-live", Lat: lat, Lng: lng, Live: false, Fallback: &fb},
		{PlaceID: "modes-off", Lat: lat, Lng: lng, Live: true, Fallback: &fb,
			Modes: []domain.VendorMode{vmode("brunch", []string{"occ_brunch"}, 3, 3, 3, 2000)}},
	}
	cands[4].Modes[0].Start, cands[4].Modes[0].End = "08:00", "12:00"
	got := []string{}
	for _, a := range StageOne(cands, ResolveMoment(in, p, cfg), cfg) {
		got = append(got, a.PlaceID)
		if !a.Mode.Fallback || a.Mode.Name != FallbackModeName {
			t.Errorf("%s mode = %+v", a.PlaceID, a.Mode)
		}
	}
	if !slices.Equal(got, []string{"open", "no-hours"}) {
		t.Errorf("fallback candidates = %v, want [open no-hours]", got)
	}
	// Bars score on drinks; a sunset request is only adjacent.
	out := Run(cands, MomentInput{TargetTime: friday1830, Lat: userLat, Lng: userLng, Occasion: "occ_drinks"}, p, cfg)
	if len(out.Results) != 2 || out.Results[0].Parts.OccasionMatch != 1 {
		t.Errorf("fallback results = %+v", out.Results)
	}
}

func TestWeightsFromConfig(t *testing.T) {
	cfg := Defaults()
	cfg.MinCandidates = 2
	in := workedInput()
	p := workedProfile()
	if out := Run(workedCandidates(), in, p, cfg); out.Results[0].PlaceID != "A" {
		t.Fatalf("default ranking should put A first")
	}
	// All weight on distance and quality: the nearer, better-rated B wins.
	cfg.Weights = Weights{Distance: 0.5, Quality: 0.5}
	out := Run(workedCandidates(), in, p, cfg)
	if out.Results[0].PlaceID != "B" {
		t.Errorf("with distance and quality weights B should be first, got %+v", out.Results)
	}
	want := int(math.Round(100 * (0.5*0.8 + 0.5*0.888)))
	if out.Results[0].MatchPercent != want {
		t.Errorf("B = %d, want %d", out.Results[0].MatchPercent, want)
	}
}

func TestWeatherAdjustment(t *testing.T) {
	cfg := Defaults()
	cfg.MinCandidates = 1
	p := workedProfile()
	base := spread(3, 1, 0)
	base[0].PlaceID, base[0].PlaceFacts = "ac", []string{"feat_ac", "feat_outdoor"}
	base[1].PlaceID, base[1].PlaceFacts = "outdoor", []string{"feat_outdoor"}
	base[2].PlaceID = "plain"
	in := workedInput()
	dry := Run(base, in, p, cfg)
	in.Rain = true
	wet := Run(base, in, p, cfg)
	score := func(o Output, id string) int {
		for _, r := range o.Results {
			if r.PlaceID == id {
				return r.MatchPercent
			}
		}
		t.Fatalf("%s missing", id)
		return 0
	}
	if d := score(wet, "ac") - score(dry, "ac"); d != 5 {
		t.Errorf("AC in the rain: %+d, want +5", d)
	}
	if d := score(wet, "outdoor") - score(dry, "outdoor"); d != -5 {
		t.Errorf("outdoor in the rain: %+d, want -5", d)
	}
	if score(wet, "plain") != score(dry, "plain") {
		t.Errorf("plain place changed in the rain")
	}
	// Weather switched off in config: no W.
	cfg.WeatherEnabled = false
	if off := Run(base, in, p, cfg); score(off, "ac") != score(dry, "ac") || off.Moment.Rain {
		t.Errorf("weather off should ignore rain")
	}
}

func TestQualityAndDeals(t *testing.T) {
	near(t, "new vendor Q", Quality(0, 0), 0.75, 1e-9)
	start := friday1830.Add(-time.Hour)
	d := []Deal{
		{ID: "small", Type: "Percentage", Percent: 10},
		{ID: "big", Type: "Percentage", Percent: 25},
	}
	if best, s := bestDeal(d, friday1830, 0); best.ID != "big" || s != 1 {
		t.Errorf("best = %+v %v", best, s)
	}
	if _, s := bestDeal(d[:1], friday1830, 0); s != 0.5 {
		t.Errorf("10%% deal = %v, want 0.5", s)
	}
	amt := []Deal{{ID: "amt", Type: "Amount", Amount: 1000}}
	if _, s := bestDeal(amt, friday1830, 4000); s != 1 {
		t.Errorf("Rs 1,000 off a Rs 4,000 spend is 25%%: %v", s)
	}
	ended := []Deal{{ID: "x", Type: "Percentage", Percent: 50, StartsAt: tp(start), EndsAt: tp(start.Add(30 * time.Minute))}}
	if best, s := bestDeal(ended, friday1830, 0); best != nil || s != 0 {
		t.Errorf("ended deal counted")
	}
}

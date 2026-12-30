package taste

import (
	"fmt"
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

func on() Config { c := Defaults(); c.Enabled = true; return c }

func TestDefaultsValidate(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (Config{}).Validate(); err != nil {
		t.Fatalf("zero config should mean defaults: %v", err)
	}
	bad := Defaults()
	bad.MinGroupSize = 2
	if bad.Validate() == nil {
		t.Fatal("groups under 5 must be refused")
	}
	bad = Defaults()
	bad.MinPlaceVisitors = 50 // more than the smallest group
	if bad.Validate() == nil {
		t.Fatal("place visitors above group size must be refused")
	}
	if got := bad.Normalize(); got.MinPlaceVisitors != Defaults().MinPlaceVisitors || got.Enabled {
		t.Fatalf("broken stored config must fall back to defaults, got %+v", got)
	}
}

func TestStepDwell(t *testing.T) {
	c := Defaults()
	cases := []struct {
		min  any
		want float64
	}{
		{float64(5), 0}, {float64(30), c.DwellStep}, {float64(120), 2 * c.DwellStep}, {float64(2000), 0}, {"x", 0}, {nil, 0},
	}
	for _, tc := range cases {
		got := c.Step(Event{Kind: KindDwell, Data: map[string]any{"minutes": tc.min}})
		if got != tc.want {
			t.Errorf("minutes %v: step %v, want %v", tc.min, got, tc.want)
		}
	}
	if got := c.Step(Event{Kind: KindFeedback, Data: map[string]any{"wouldReturn": false}}); got != -c.NotForMeStep {
		t.Errorf("not for me: %v", got)
	}
	if got := c.Step(Event{Kind: KindFeedback, Data: map[string]any{"wouldReturn": true, "rating": float64(5)}}); got != c.LovedStep {
		t.Errorf("loved: %v", got)
	}
	if got := c.Step(Event{Kind: "impression"}); got != 0 {
		t.Errorf("impressions must teach nothing: %v", got)
	}
}

func TestLearnUsualAndMood(t *testing.T) {
	c := on()
	var p Profile
	c.Learn(&p, Event{Kind: KindSave, At: t0, Tags: []string{"surf", "beach", "surf"}})
	if p.Usual["surf"] != c.SaveStep || p.Usual["beach"] != c.SaveStep {
		t.Fatalf("usual %v", p.Usual)
	}
	if want := c.SaveStep * c.MoodFactor; math.Abs(p.Mood["surf"]-want) > 1e-9 {
		t.Fatalf("mood %v, want %v", p.Mood["surf"], want)
	}
	// One half-life later the mood has halved; usual hasn't moved.
	c.FadeMood(&p, t0.Add(time.Duration(c.MoodHalfLifeHours)*time.Hour))
	if want := round4(c.SaveStep * c.MoodFactor / 2); p.Mood["surf"] != want {
		t.Fatalf("faded mood %v, want %v", p.Mood["surf"], want)
	}
	if p.Usual["surf"] != c.SaveStep {
		t.Fatal("usual must not fade with mood")
	}
	// A week of fading drops it entirely.
	c.FadeMood(&p, t0.Add(10*24*time.Hour))
	if len(p.Mood) != 0 {
		t.Fatalf("mood should have faded out: %v", p.Mood)
	}
	// Caps.
	for i := 0; i < 100; i++ {
		c.Learn(&p, Event{Kind: KindReservation, At: t0.Add(11 * 24 * time.Hour), Tags: []string{"nightlife"}})
	}
	if p.Usual["nightlife"] != c.MaxUsual || p.Mood["nightlife"] != c.MaxMood {
		t.Fatalf("caps not applied: usual %v mood %v", p.Usual["nightlife"], p.Mood["nightlife"])
	}
	// "Wouldn't go back" takes off.
	c.Learn(&p, Event{Kind: KindFeedback, At: t0.Add(12 * 24 * time.Hour), Tags: []string{"seafood"}, Data: map[string]any{"wouldReturn": false}})
	if p.Usual["seafood"] >= 0 {
		t.Fatalf("not for me should be negative: %v", p.Usual["seafood"])
	}
}

func TestDecayWeekly(t *testing.T) {
	c := on()
	p := Profile{Usual: map[string]float64{"surf": 0.5, "tiny": 0.01}}
	c.DecayWeekly(&p)
	if p.Usual["surf"] != round4(0.5*(1-c.WeeklyDecay)) {
		t.Fatalf("decay %v", p.Usual)
	}
	if _, ok := p.Usual["tiny"]; ok {
		t.Fatal("negligible values should drop")
	}
}

func TestUsualNowAndFit(t *testing.T) {
	c := on()
	p := Profile{Usual: map[string]float64{"hiking": 0.2, "retired": 0.9, "seafood": -0.8}}
	active := map[string]bool{"surf": true, "hiking": true, "seafood": true, "nightlife": true}
	u := c.Usual([]string{"surf", "hiking"}, p, active)
	if u["surf"] != 0.5 || u["hiking"] != 0.7 {
		t.Fatalf("usual %v", u)
	}
	if _, ok := u["retired"]; ok {
		t.Fatal("inactive tags must drop out")
	}
	if _, ok := u["seafood"]; ok {
		t.Fatal("negative taste is not shown as a taste")
	}
	// Mood shifts the blend towards nightlife right now.
	p.Mood = map[string]float64{"nightlife": c.MaxMood}
	p.MoodAt = t0
	now := c.Now([]string{"surf", "hiking"}, p, active, t0)
	if now["nightlife"] <= 0 || now["surf"] >= u["surf"] {
		t.Fatalf("mood not blended: %v", now)
	}
	if f := Fit(now, []string{"nightlife", "unknown"}); f <= 0 || f > 1 {
		t.Fatalf("fit %v", f)
	}
	if Fit(map[string]float64{}, []string{"surf"}) != 0 || Fit(now, nil) != 0 {
		t.Fatal("empty fit must be 0")
	}
	if got := Top(map[string]float64{"a": 0.2, "b": 0.9, "c": 0.5, "d": -1}, 2); fmt.Sprint(got) != "[b c]" {
		t.Fatalf("top %v", got)
	}
}

// members makes n beach people and n hiking people, with a little noise.
func members(n int) []Member {
	var out []Member
	for i := 0; i < n; i++ {
		x := float64(i%5) / 50
		out = append(out,
			Member{UserID: fmt.Sprintf("b%03d", i), Taste: map[string]float64{"beach": 0.9 - x, "nightlife": 0.6 + x, "hiking": 0.05}},
			Member{UserID: fmt.Sprintf("h%03d", i), Taste: map[string]float64{"hiking": 0.9 - x, "culture": 0.5 + x, "beach": 0.05}},
		)
	}
	return out
}

func idGen() func() string {
	n := 0
	return func() string { n++; return fmt.Sprintf("tt_%d", n) }
}

func TestGroupFindsTypes(t *testing.T) {
	c := on()
	c.MinGroupSize = 20
	labels := map[string]string{"beach": "Beach", "nightlife": "Nightlife", "hiking": "Hiking", "culture": "Culture"}
	types := c.Group(members(30), nil, labels, idGen())
	if len(types) != 2 {
		t.Fatalf("want 2 types, got %d", len(types))
	}
	for _, ty := range types {
		if len(ty.Members) < c.MinGroupSize {
			t.Fatalf("type %s too small: %d", ty.Label, len(ty.Members))
		}
		first := ty.Members[0].UserID[:1]
		for _, m := range ty.Members {
			if m.UserID[:1] != first {
				t.Fatalf("type %s mixes groups", ty.Label)
			}
		}
	}
	if types[0].Label == types[1].Label {
		t.Fatal("labels must be unique")
	}
	// Same input, same output; previous ids are kept.
	again := c.Group(members(30), types, labels, idGen())
	ids := map[string]bool{types[0].ID: true, types[1].ID: true}
	for _, ty := range again {
		if !ids[ty.ID] {
			t.Fatalf("type id not stable: %s", ty.ID)
		}
	}
}

func TestGroupMinimumSize(t *testing.T) {
	c := on()
	c.MinGroupSize = 20
	// 30 people: not enough for two groups of 20, so no types at all.
	if got := c.Group(members(15), nil, nil, idGen()); len(got) != 0 {
		t.Fatalf("want no types, got %d", len(got))
	}
	// Empty tastes are left out.
	ms := append(members(20), Member{UserID: "zzz", Taste: map[string]float64{}})
	types := c.Group(ms, nil, nil, idGen())
	for _, ty := range types {
		for _, m := range ty.Members {
			if m.UserID == "zzz" {
				t.Fatal("empty taste must not get a type")
			}
		}
	}
}

func TestLabel(t *testing.T) {
	l := map[string]string{"beach": "Beach", "street_food": "Street food"}
	if got := Label([]string{"beach", "street_food"}, l); got != "Beach & street food lovers" {
		t.Fatal(got)
	}
	if got := Label([]string{"surf", "beach", "street_food"}, l); got != "Surf, beach & street food lovers" {
		t.Fatal(got)
	}
	if Label(nil, l) != "Travellers" {
		t.Fatal("empty label")
	}
}

func TestClosest(t *testing.T) {
	types := []Type{{ID: "a", Centroid: map[string]float64{"beach": 1}}, {ID: "b", Centroid: map[string]float64{"hiking": 1}}}
	if id, s := Closest(map[string]float64{"hiking": 0.4, "beach": 0.1}, types); id != "b" || s <= 0 {
		t.Fatalf("closest %s %v", id, s)
	}
	if id, _ := Closest(map[string]float64{}, types); id != "" {
		t.Fatal("empty taste has no type")
	}
}

func TestHeatKAnonymity(t *testing.T) {
	c := on()
	c.MinPlaceVisitors = 5
	typeOf := map[string]string{}
	var visits []Visit
	for i := 0; i < 6; i++ {
		u := fmt.Sprintf("u%d", i)
		typeOf[u] = "beachy"
		visits = append(visits, Visit{UserID: u, PlaceID: "popular", Event: Event{Kind: KindSave}})
	}
	// One regular goes to "secret" a hundred times: never enough people.
	typeOf["loner"] = "beachy"
	for i := 0; i < 100; i++ {
		visits = append(visits, Visit{UserID: "loner", PlaceID: "secret", Event: Event{Kind: KindRedeem}})
	}
	// A negative answer never counts towards heat.
	visits = append(visits, Visit{UserID: "u0", PlaceID: "popular", Event: Event{Kind: KindFeedback, Data: map[string]any{"wouldReturn": false}}})
	// Someone with no type doesn't count.
	visits = append(visits, Visit{UserID: "stranger", PlaceID: "popular", Event: Event{Kind: KindSave}})

	heat := c.Heat(visits, typeOf)
	ps := heat["beachy"]
	if len(ps) != 1 || ps[0].PlaceID != "popular" || ps[0].Visitors != 6 || ps[0].Score != 1 {
		t.Fatalf("heat %+v", ps)
	}
}

func TestHeatPerPersonCap(t *testing.T) {
	c := on()
	c.MinPlaceVisitors = 3
	c.PerPersonCap = 0.1
	typeOf := map[string]string{"a": "t", "b": "t", "c": "t", "d": "t", "e": "t", "f": "t"}
	var visits []Visit
	// Place x: 3 people, one of whom goes 50 times.
	for _, u := range []string{"a", "b", "c"} {
		visits = append(visits, Visit{UserID: u, PlaceID: "x", Event: Event{Kind: KindSave}})
	}
	for i := 0; i < 50; i++ {
		visits = append(visits, Visit{UserID: "a", PlaceID: "x", Event: Event{Kind: KindRedeem}})
	}
	// Place y: 5 different people once each.
	typeOf["g"] = "t"
	for _, u := range []string{"c", "d", "e", "f", "g"} {
		visits = append(visits, Visit{UserID: u, PlaceID: "y", Event: Event{Kind: KindSave}})
	}
	ps := c.Heat(visits, typeOf)["t"]
	if len(ps) != 2 || ps[0].PlaceID != "y" {
		t.Fatalf("one regular must not make a favourite: %+v", ps)
	}
}

func TestPoints(t *testing.T) {
	c := Defaults()
	if c.Points(1, 1) != 0 {
		t.Fatal("off adds nothing")
	}
	c.Enabled = true
	if got := c.Points(1, 1); got != c.TastePoints+c.TypePoints {
		t.Fatalf("points %v", got)
	}
	if got := c.Points(math.NaN(), 2); got != c.TypePoints {
		t.Fatalf("clamping %v", got)
	}
}

func TestGroupPicksNumberOfTypes(t *testing.T) {
	c := on()
	c.MinGroupSize = 20
	var ms []Member
	for i := 0; i < 40; i++ {
		x := float64(i%4) / 40
		ms = append(ms,
			Member{UserID: fmt.Sprintf("a%03d", i), Taste: map[string]float64{"beach": 0.9 - x, "nightlife": 0.5}},
			Member{UserID: fmt.Sprintf("b%03d", i), Taste: map[string]float64{"hiking": 0.9 - x, "culture": 0.5}},
			Member{UserID: fmt.Sprintf("c%03d", i), Taste: map[string]float64{"seafood": 0.9 - x, "street_food": 0.5}},
		)
	}
	types := c.Group(ms, nil, nil, idGen())
	if len(types) != 3 {
		t.Fatalf("want 3 types (k could go up to 6), got %d", len(types))
	}
	total := 0
	for _, ty := range types {
		total += len(ty.Members)
	}
	if total != len(ms) {
		t.Fatalf("every member should get a type: %d of %d", total, len(ms))
	}
}

func TestGroupLargeIsQuick(t *testing.T) {
	if testing.Short() {
		t.Skip("large grouping")
	}
	c := on()
	tags := []string{"beach", "nightlife", "hiking", "culture", "seafood", "street_food", "surf", "luxury", "chill", "family"}
	var ms []Member
	for i := 0; i < 50000; i++ {
		m := map[string]float64{}
		for j := 0; j < 4; j++ {
			m[tags[(i*7+j*3)%len(tags)]] = float64((i+j)%10) / 10
		}
		ms = append(ms, Member{UserID: fmt.Sprintf("u%06d", i), Taste: m})
	}
	start := time.Now()
	types := c.Group(ms, nil, nil, idGen())
	if d := time.Since(start); d > 60*time.Second {
		t.Fatalf("grouping 50k travellers took %s", d)
	}
	for _, ty := range types {
		if len(ty.Members) < c.MinGroupSize {
			t.Fatalf("type under minimum: %d", len(ty.Members))
		}
	}
}

package matching

import (
	"math"
	"slices"
	"testing"
)

func rankIDs(rs []Ranked) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.PlaceID
	}
	return out
}

// rankCands: the worked example's A and B, B2 (B again, so A, B and B2
// cover a tie) and C, an imported pub on its opening-hours fallback.
func rankCands() []Candidate {
	cands := workedCandidates()
	b2 := cands[1]
	b2.PlaceID = "B2"
	cLat, cLng := north(3 / 1.3)
	fb := FallbackMode("bars", 2000)
	c := Candidate{PlaceID: "C", Name: "Imported pub", Lat: cLat, Lng: cLng, Live: true, Fallback: &fb}
	return append(cands, b2, c)
}

// With a moment and a location, every place's % is exactly Stage 3's Score
// at the same radius, and the order is Run's (%, then distance, then ID).
func TestRankPlacesMatchesEngineScore(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	in := workedInput()
	cands := rankCands()
	got := RankPlaces(cands, p, cfg, RankOptions{Lat: userLat, Lng: userLng, HasLocation: true, RadiusKm: 5, Moment: &in})

	m := ResolveMoment(in, p, cfg)
	want := map[string]int{}
	for i := range cands {
		c := &cands[i]
		a := Active{Candidate: c, Mode: rankMode(c, m.TargetTime), DistanceKm: haversineKm(userLat, userLng, c.Lat, c.Lng) * cfg.RoadFactor}
		want[c.PlaceID] = Score(a, m, p, cfg, 5).MatchPercent
	}
	for _, r := range got {
		if r.MatchPercent != want[r.PlaceID] {
			t.Errorf("%s: %d, engine Score %d", r.PlaceID, r.MatchPercent, want[r.PlaceID])
		}
		if r.Score != float64(r.MatchPercent)/100 {
			t.Errorf("%s: score %v for %d%%", r.PlaceID, r.Score, r.MatchPercent)
		}
	}
	if want["A"] != 86 || want["B"] != 64 {
		t.Fatalf("worked example through the adapter: A %d, B %d; want 86, 64", want["A"], want["B"])
	}
	if ids := rankIDs(got); ids[0] != "A" || !slices.Equal(ids[1:3], []string{"B", "B2"}) {
		t.Errorf("order %v: want A first, then B and B2 (tie, by ID)", ids)
	}

	// The same two places through Run come out in the same order.
	cfg.MinCandidates = 2
	run := Run(workedCandidates(), in, p, cfg)
	two := RankPlaces(workedCandidates(), p, cfg, RankOptions{Lat: userLat, Lng: userLng, HasLocation: true, RadiusKm: run.RadiusKm, Moment: &in})
	for i := range run.Results {
		if run.Results[i].PlaceID != two[i].PlaceID || run.Results[i].MatchPercent != two[i].MatchPercent {
			t.Errorf("#%d: Run %s %d%%, adapter %s %d%%", i, run.Results[i].PlaceID, run.Results[i].MatchPercent, two[i].PlaceID, two[i].MatchPercent)
		}
	}
}

// The order doesn't depend on the order places come in.
func TestRankPlacesStableOrder(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	in := workedInput()
	opt := RankOptions{Lat: userLat, Lng: userLng, HasLocation: true, RadiusKm: 5, Moment: &in}
	base := rankIDs(RankPlaces(rankCands(), p, cfg, opt))
	for _, perm := range [][]int{{3, 2, 1, 0}, {2, 0, 3, 1}, {1, 3, 0, 2}} {
		src := rankCands()
		cands := make([]Candidate, len(src))
		for i, j := range perm {
			cands[i] = src[j]
		}
		if got := rankIDs(RankPlaces(cands, p, cfg, opt)); !slices.Equal(got, base) {
			t.Errorf("perm %v: %v, want %v", perm, got, base)
		}
	}
	// Without a location either.
	noLoc := RankOptions{}
	a := rankIDs(RankPlaces(rankCands(), p, cfg, noLoc))
	rev := rankCands()
	slices.Reverse(rev)
	if b := rankIDs(RankPlaces(rev, p, cfg, noLoc)); !slices.Equal(a, b) {
		t.Errorf("no location: %v vs reversed %v", a, b)
	}
}

// No moment and no location: the occasion and distance parts are left out
// and the % is rescaled over vibe, value and quality. No travel-time chip
// and no must-have chip the place can't back up.
func TestRankPlacesWithoutMomentOrLocation(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	p.MustHaves = []string{"feat_wifi"}
	got := RankPlaces(rankCands(), p, cfg, RankOptions{At: friday1830})
	w := cfg.Weights
	for _, r := range got {
		want := int(math.Round(100 * (w.Vibe*r.Parts.V + w.Value*r.Parts.P + w.Quality*r.Parts.Q) / (w.Vibe + w.Value + w.Quality)))
		if r.MatchPercent != want {
			t.Errorf("%s: %d%%, want %d%% (rescaled)", r.PlaceID, r.MatchPercent, want)
		}
		if r.DistanceKnown {
			t.Errorf("%s: distance known without a location", r.PlaceID)
		}
		for _, rs := range r.Reasons {
			if rs.Kind == ReasonDistance || rs.Kind == ReasonMustHave {
				t.Errorf("%s: reason %+v", r.PlaceID, rs)
			}
		}
		if r.Label != LabelFor(r.MatchPercent) {
			t.Errorf("%s: label %s for %d%%", r.PlaceID, r.Label, r.MatchPercent)
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i].MatchPercent > got[i-1].MatchPercent {
			t.Errorf("not best first: %v", rankIDs(got))
		}
	}
}

// Search: a highly relevant place the engine likes less stays at the top;
// with no relevance weight the engine's favourite leads.
func TestRankPlacesSearchBlend(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	mk := func(id string, ratingSum float64, count int, spend int) Candidate {
		fb := FallbackMode("restaurants", spend)
		return Candidate{PlaceID: id, Live: true, Fallback: &fb, RatingSum: ratingSum, RatingCount: count}
	}
	cands := []Candidate{
		mk("liked", 200*4.9, 200, 1500), // great quality, in budget
		mk("other", 100*4.5, 100, 1500), // good
		mk("exact", 30*2.5, 30, 12000),  // poorly rated and pricey, but what was searched
		mk("random", 10*3.5, 10, 3000),
	}
	rel := map[string]float64{"liked": 0.58, "other": 0.6, "exact": 0.95, "random": 0.55}

	engine := RankPlaces(cands, p, cfg, RankOptions{Relevance: rel, RelevanceWeight: 0})
	if engine[0].PlaceID != "liked" || engine[len(engine)-1].PlaceID == "liked" {
		t.Fatalf("engine alone: %v, want liked first", rankIDs(engine))
	}
	exactEngine := slices.Index(rankIDs(engine), "exact")

	got := RankPlaces(cands, p, cfg, RankOptions{Relevance: rel, RelevanceWeight: RankingDefaults().SearchRelevanceWeight})
	if got[0].PlaceID != "exact" {
		t.Errorf("blend: %v, want exact first (engine alone had it #%d)", rankIDs(got), exactEngine+1)
	}
	for _, r := range got {
		want := 0.6*rel[r.PlaceID] + 0.4*float64(r.MatchPercent)/100
		if math.Abs(r.Score-want) > 1e-9 || r.Relevance != rel[r.PlaceID] {
			t.Errorf("%s: score %v relevance %v, want %v / %v", r.PlaceID, r.Score, r.Relevance, want, rel[r.PlaceID])
		}
	}

	// A place with no embedding counts as neutral relevance.
	delete(rel, "random")
	for _, r := range RankPlaces(cands, p, cfg, RankOptions{Relevance: rel, RelevanceWeight: 0.6}) {
		if r.PlaceID == "random" && r.Relevance != neutralRelevance {
			t.Errorf("missing relevance = %v, want %v", r.Relevance, neutralRelevance)
		}
	}
}

func TestRankingConfigValidate(t *testing.T) {
	if err := RankingDefaults().Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if d := RankingDefaults(); !d.Enabled || d.SearchRelevanceWeight != 0.6 || d.SearchMinScore != 0.5 {
		t.Errorf("defaults = %+v", d)
	}
	for _, bad := range []RankingConfig{
		{Enabled: true, SearchRelevanceWeight: 1.2, SearchMinScore: 0.5},
		{Enabled: true, SearchRelevanceWeight: -0.1},
		{Enabled: true, SearchRelevanceWeight: math.NaN()},
		{Enabled: true, SearchRelevanceWeight: 0.6, SearchMinScore: 1},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

func TestSemanticRelevance(t *testing.T) {
	if v, ok := SemanticRelevance([]float64{1, 2, 3}, []float64{2, 4, 6}); !ok || math.Abs(v-1) > 1e-9 {
		t.Errorf("same direction = %v %v, want 1", v, ok)
	}
	if v, ok := SemanticRelevance([]float64{1, 0}, []float64{-1, 0}); !ok || math.Abs(v) > 1e-9 {
		t.Errorf("opposite = %v %v, want 0", v, ok)
	}
	if v, ok := SemanticRelevance(nil, []float64{1}); ok || v != neutralRelevance {
		t.Errorf("missing = %v %v", v, ok)
	}
}

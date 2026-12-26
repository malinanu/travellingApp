package matching

import (
	"slices"
	"testing"
)

func TestCandidateTagsKeepTasteNotMeals(t *testing.T) {
	fb := FallbackMode("restaurants", 0)
	c := Candidate{Fallback: &fb, Cuisines: []string{"cui_sri_lankan"}, PlaceFacts: []string{"feat_parking"},
		Visit: &PlaceVisit{Occasions: []string{"occ_heritage", "occ_heritage"}}}
	got := CandidateTags(c)
	if !slices.Contains(got, "cui_sri_lankan") || !slices.Contains(got, "occ_heritage") {
		t.Errorf("tags = %v, want the cuisine and the visit occasion", got)
	}
	for _, bad := range []string{"occ_dinner", "occ_lunch_long", "feat_parking"} {
		if slices.Contains(got, bad) {
			t.Errorf("tags = %v, should leave out %s", got, bad)
		}
	}
	if len(got) != len(slices.Compact(slices.Sorted(slices.Values(got)))) {
		t.Errorf("tags repeat: %v", got)
	}
}

func TestCandidateTagsOwnVisitOverridesCategoryGuess(t *testing.T) {
	fb := FallbackMode("attractions", 0)
	stall := CandidateTags(Candidate{Fallback: &fb, Visit: &PlaceVisit{Occasions: []string{"occ_market"}}})
	if slices.Contains(stall, "occ_heritage") || slices.Contains(stall, "occ_sightseeing") || !slices.Contains(stall, "occ_market") {
		t.Errorf("stall tags = %v, want its own occ_market and not the attraction guesses", stall)
	}
	untagged := CandidateTags(Candidate{Fallback: &fb})
	if !slices.Contains(untagged, "occ_heritage") {
		t.Errorf("untagged attraction tags = %v, want the category guess occ_heritage", untagged)
	}
}

func TestTopPickedTags(t *testing.T) {
	got := TopPickedTags([][]string{
		{"occ_market", "vibe_lively", "occ_market"},
		{"occ_market", "occ_heritage"},
		{"occ_heritage", "occ_market"},
		{"vibe_lively"},
	}, 2)
	if !slices.Equal(got, []string{"occ_market", "occ_heritage"}) {
		t.Errorf("top 2 = %v, want occ_market (3 places) then occ_heritage (2, ties by name)", got)
	}
	if TopPickedTags([][]string{{"occ_market"}}, 0) != nil {
		t.Error("n=0 should give none")
	}
}

// afternoonPair: a heritage site next to the base and a market further
// out, both suited to the afternoon.
func afternoonPair() []Candidate {
	return []Candidate{
		fallbackPlace("oldfort", "attractions", 0.5, &PlaceVisit{BestTime: "afternoon", Occasions: []string{"occ_heritage", "occ_sightseeing"}}),
		fallbackPlace("bazaar", "attractions", 6, &PlaceVisit{BestTime: "afternoon", Occasions: []string{"occ_market", "occ_sightseeing"}}),
	}
}

func afternoonOrder(tc TripContext, v VisitorConfig) []string {
	plan := PlanDay(afternoonPair(), DayPlanInput{Trip: tc, Slots: []string{"slot_afternoon"}}, Profile{}, Defaults(), v)
	ids := []string{}
	for _, p := range plan[0].Picks {
		ids = append(ids, p.PlaceID)
	}
	return ids
}

func TestPickedTagsChangeTheOrder(t *testing.T) {
	v := VisitorDefaults()
	tc := tripCtx()
	before := afternoonOrder(tc, v)
	if len(before) != 2 || before[0] != "oldfort" {
		t.Fatalf("without picks = %v, want the nearer fort first", before)
	}
	tc.PickedTags = []string{"occ_market", "vibe_lively"}
	after := afternoonOrder(tc, v)
	if len(after) != 2 || after[0] != "bazaar" {
		t.Errorf("with market picks = %v, want the bazaar first", after)
	}

	// The boost is the Picked weight at most, and 0 switches it off.
	plan := PlanDay(afternoonPair(), DayPlanInput{Trip: tc, Slots: []string{"slot_afternoon"}}, Profile{}, Defaults(), v)
	for _, p := range plan[0].Picks {
		if p.Visitor == nil || p.Visitor.Picked > v.Weights.Picked {
			t.Errorf("%s picked points = %+v, cap %v", p.PlaceID, p.Visitor, v.Weights.Picked)
		}
	}
	v.Weights.Picked = 0
	if got := afternoonOrder(tc, v); got[0] != "oldfort" {
		t.Errorf("weight 0 = %v, want no boost", got)
	}
}

func TestPickedTagCountConfig(t *testing.T) {
	d := VisitorDefaults()
	if d.PickedTagCount != 6 || d.Weights.Picked != 4 {
		t.Errorf("defaults = %d tags, %v points", d.PickedTagCount, d.Weights.Picked)
	}
	c := d
	c.PickedTagCount = 0
	if c.Validate() != nil || c.Normalize().PickedTagCount != 6 {
		t.Errorf("0 should validate and mean the default")
	}
	c.PickedTagCount = 21
	if c.Validate() == nil {
		t.Error("21 picked tags should not validate")
	}
	c = d
	c.Weights.Picked = 31
	if c.Validate() == nil {
		t.Error("31 picked points should not validate")
	}
}

func TestNearestSlot(t *testing.T) {
	v := VisitorDefaults()
	for clock, want := range map[int]string{
		6*60 + 0: "slot_early", 8 * 60: "slot_morning", 13 * 60: "slot_lunch", 14*60 + 30: "slot_afternoon",
		17*60 + 30: "slot_sunset", 20 * 60: "slot_dinner", 23 * 60: "slot_dinner",
	} {
		if got := v.NearestSlot(clock); got != want {
			t.Errorf("NearestSlot(%02d:%02d) = %s, want %s", clock/60, clock%60, got, want)
		}
	}
	if (VisitorConfig{}).NearestSlot(600) != "" {
		t.Error("no slots should give none")
	}
}

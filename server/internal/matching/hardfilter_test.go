package matching

import (
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// 23 December 2026, 19:30: Unduvap Full Moon Poya Day.
var poya1930 = time.Date(2026, 12, 23, 19, 30, 0, 0, taxonomy.Colombo())

// barMode is a mode that passes every filter for the worked example's
// moment (sunset with friends, tier 2) unless a test changes it.
func barMode() Mode {
	return Mode{
		ID: "m", Name: "Bar", Occasions: []string{"occ_sunset", "occ_drinks"},
		Company: []string{"comp_friends"}, Energy: 3, Style: 2, Crowd: 2,
		VibeTags: []string{}, ModeFacts: []string{}, BudgetTier: 2,
	}
}

func act(c Candidate, mode Mode) Active {
	if c.PlaceID == "" {
		c.PlaceID = "p"
	}
	c.Live = true
	return Active{Candidate: &c, Mode: mode, DistanceKm: 1}
}

func moment(t *testing.T, in MomentInput, p Profile) Moment {
	t.Helper()
	if in.TargetTime.IsZero() {
		in.TargetTime = friday1830
	}
	if in.Occasion == "" {
		in.Occasion = "occ_sunset"
	}
	return ResolveMoment(in, p, Defaults())
}

func wantRule(t *testing.T, name string, a Active, m Moment, want string) {
	t.Helper()
	if got := HardFilter(a, m, 5); got != want {
		t.Errorf("%s: HardFilter = %q, want %q", name, got, want)
	}
}

// Filter 1. Spec acceptance: a vegan user never sees a vendor without
// diet_vegan.
func TestDietaryFilter(t *testing.T) {
	p := workedProfile()
	p.Dietary = []string{"diet_vegan", "feat_wifi"} // a non-diet ID is ignored
	m := moment(t, MomentInput{}, p)
	if !slices.Equal(m.Dietary, []string{"diet_vegan"}) {
		t.Fatalf("moment dietary = %v", m.Dietary)
	}
	wantRule(t, "vegan place", act(Candidate{Dietary: []string{"diet_vegetarian", "diet_vegan"}}, barMode()), m, "")
	wantRule(t, "vegetarian only", act(Candidate{Dietary: []string{"diet_vegetarian"}}, barMode()), m, RuleDietary)
	wantRule(t, "nothing declared", act(Candidate{}, barMode()), m, RuleDietary)

	// Two needs: both must be served.
	p.Dietary = []string{"diet_vegan", "diet_gluten_free"}
	m = moment(t, MomentInput{}, p)
	wantRule(t, "vegan, not gluten-free", act(Candidate{Dietary: []string{"diet_vegan"}}, barMode()), m, RuleDietary)

	// Through Run: only the vegan place is ever returned, at every radius.
	cands := workedCandidates()
	cands[0].Dietary = []string{"diet_vegan"}
	cands[1].Dietary = []string{"diet_vegetarian"}
	p.Dietary = []string{"diet_vegan"}
	out := Run(cands, workedInput(), p, Defaults())
	if len(out.Results) != 1 || out.Results[0].PlaceID != "A" {
		t.Errorf("vegan results = %+v", out.Results)
	}
}

// Filter 2: a must-have holds only as a verified fact that the place or
// its active mode still claims. An unverified fact is shown on the vendor
// page but never satisfies a must-have.
func TestMustHaveNeedsVerifiedFact(t *testing.T) {
	m := moment(t, MomentInput{MustHave: []string{"feat_live_music", "occ_drinks"}}, workedProfile())
	if !slices.Equal(m.MustHave, []string{"feat_live_music"}) {
		t.Fatalf("must-haves = %v (only feat_* are facts)", m.MustHave)
	}
	withMusic := barMode()
	withMusic.ModeFacts = []string{"feat_live_music"}

	wantRule(t, "verified mode fact", act(Candidate{VerifiedFacts: []string{"feat_live_music"}}, withMusic), m, "")
	wantRule(t, "unverified fact does not filter in", act(Candidate{}, withMusic), m, RuleMustHave)
	wantRule(t, "verified but not claimed now", act(Candidate{VerifiedFacts: []string{"feat_live_music"}}, barMode()), m, RuleMustHave)
	wantRule(t, "not there at all", act(Candidate{}, barMode()), m, RuleMustHave)

	m = moment(t, MomentInput{MustHave: []string{"feat_wifi"}}, workedProfile())
	wantRule(t, "verified place fact", act(Candidate{PlaceFacts: []string{"feat_wifi"}, VerifiedFacts: []string{"feat_wifi"}}, barMode()), m, "")
	wantRule(t, "claimed place fact, unverified", act(Candidate{PlaceFacts: []string{"feat_wifi"}}, barMode()), m, RuleMustHave)

	// A must-have from the profile counts too, and the matched must-have
	// is the first reason.
	p := workedProfile()
	p.MustHaves = []string{"feat_live_music"}
	cands := workedCandidates()
	cands[0].VerifiedFacts = []string{"feat_live_music"} // A's mode claims it
	cands[1].VerifiedFacts = []string{"feat_live_music"} // B's mode doesn't
	out := Run(cands, workedInput(), p, Defaults())
	if len(out.Results) != 1 || out.Results[0].PlaceID != "A" {
		t.Fatalf("results = %+v", out.Results)
	}
	if r := out.Results[0].Reasons[0]; r.Kind != ReasonMustHave || r.Tag != "feat_live_music" {
		t.Errorf("first reason = %+v", r)
	}
	// With no must-have, the place's own claims don't filter at all.
	if out := Run(workedCandidates(), workedInput(), workedProfile(), Defaults()); len(out.Results) != 2 {
		t.Errorf("no must-have: %d results", len(out.Results))
	}
}

// feat_happy_hour is set by the app from a time-limited deal, so it needs
// no field check.
func TestHappyHourMustHave(t *testing.T) {
	m := moment(t, MomentInput{MustHave: []string{"feat_happy_hour"}}, workedProfile())
	start := friday1830.Add(-time.Hour)
	happy := Deal{ID: "hh", Type: "Percentage", Percent: 15, StartsAt: tp(start), EndsAt: tp(start.Add(2 * time.Hour))}
	allWeek := Deal{ID: "w", Type: "Percentage", Percent: 15, StartsAt: tp(start.Add(-72 * time.Hour)), EndsAt: tp(start.Add(72 * time.Hour))}
	over := Deal{ID: "o", Type: "Percentage", Percent: 15, StartsAt: tp(start.Add(-3 * time.Hour)), EndsAt: tp(start.Add(-time.Hour))}
	wantRule(t, "happy hour running", act(Candidate{Deals: []Deal{happy}}, barMode()), m, "")
	wantRule(t, "long deal is no happy hour", act(Candidate{Deals: []Deal{allWeek}}, barMode()), m, RuleMustHave)
	wantRule(t, "happy hour over", act(Candidate{Deals: []Deal{over}}, barMode()), m, RuleMustHave)
}

// Filter 3: no adults-only modes for families with kids.
func TestKidsFilter(t *testing.T) {
	adults := barMode()
	adults.Occasions = []string{"occ_dinner", "occ_family_meal"}
	adults.ModeFacts = []string{"feat_adults_only"}
	kids := moment(t, MomentInput{Company: "comp_family_kids", Occasion: "occ_family_meal"}, workedProfile())
	friends := moment(t, MomentInput{Company: "comp_friends", Occasion: "occ_family_meal"}, workedProfile())
	wantRule(t, "family, adults only", act(Candidate{}, adults), kids, RuleKids)
	wantRule(t, "friends, adults only", act(Candidate{}, adults), friends, "")
	adults.ModeFacts = nil
	wantRule(t, "family, no age limit", act(Candidate{}, adults), kids, "")
}

// Filter 4 and Poya's feat_alcohol rule. Spec acceptance: on a Poya day
// bars whose rank-1 occasion is drinks are not in results.
func TestPoyaFilter(t *testing.T) {
	m := moment(t, MomentInput{TargetTime: poya1930, Occasion: "occ_dinner"}, workedProfile())
	if !m.Poya {
		t.Fatal("2026-12-23 should be Poya")
	}
	for _, occ := range []string{"occ_drinks", "occ_after_work", "occ_party"} {
		mode := barMode()
		mode.Occasions = []string{occ, "occ_dinner"}
		wantRule(t, occ+" first", act(Candidate{}, mode), m, RulePoya)
	}
	mode := barMode()
	mode.Occasions = []string{"occ_dinner", "occ_drinks"}
	wantRule(t, "dinner first, drinks second", act(Candidate{}, mode), m, "")

	// Off Poya the same drinks-first bar passes.
	drinks := barMode()
	drinks.Occasions = []string{"occ_drinks", "occ_dinner"}
	wantRule(t, "not Poya", act(Candidate{}, drinks), moment(t, MomentInput{Occasion: "occ_dinner"}, workedProfile()), "")

	// feat_alcohol is false for everyone all day: a verified must-have fails
	// and it gives no taste.
	mode.ModeFacts = []string{"feat_alcohol"}
	a := act(Candidate{VerifiedFacts: []string{"feat_alcohol"}}, mode)
	mPoya := moment(t, MomentInput{TargetTime: poya1930, Occasion: "occ_dinner", MustHave: []string{"feat_alcohol"}}, workedProfile())
	wantRule(t, "alcohol must-have on Poya", a, mPoya, RuleMustHave)
	mFri := moment(t, MomentInput{Occasion: "occ_dinner", MustHave: []string{"feat_alcohol"}}, workedProfile())
	wantRule(t, "alcohol must-have on a Friday", a, mFri, "")
	if slices.Contains(tagsOf(a, mPoya), "feat_alcohol") || !slices.Contains(tagsOf(a, mFri), "feat_alcohol") {
		t.Error("taste should drop feat_alcohol on Poya only")
	}
}

// Filter 5: a mode two or more tiers above the active tier is removed.
func TestBudgetCeiling(t *testing.T) {
	m := moment(t, MomentInput{}, workedProfile()) // tier 2
	for tier, want := range map[int]string{0: "", 1: "", 2: "", 3: "", 4: RuleBudget} {
		mode := barMode()
		mode.BudgetTier = tier
		wantRule(t, "tier "+string(rune('0'+tier)), act(Candidate{}, mode), m, want)
	}
	// A Just-now splurge to tier 3 lets tier 4 in; tier 1 keeps tier 3 out.
	mode := barMode()
	mode.BudgetTier = 4
	wantRule(t, "splurge", act(Candidate{}, mode), moment(t, MomentInput{BudgetTier: 3}, workedProfile()), "")
	mode.BudgetTier = 3
	wantRule(t, "cheap", act(Candidate{}, mode), moment(t, MomentInput{BudgetTier: 1}, workedProfile()), RuleBudget)
}

// Filter 6: the mode must offer the selected occasion or one adjacent to it.
func TestOccasionFilter(t *testing.T) {
	m := moment(t, MomentInput{Occasion: "occ_sunset"}, workedProfile())
	coffee := barMode()
	coffee.Occasions = []string{"occ_coffee", "occ_breakfast"}
	wantRule(t, "coffee for sunset", act(Candidate{}, coffee), m, RuleOccasion)
	hangout := barMode()
	hangout.Occasions = []string{"occ_hangout"} // adjacent to occ_sunset
	wantRule(t, "adjacent occasion", act(Candidate{}, hangout), m, "")
	if r := Score(act(Candidate{}, hangout), m, workedProfile(), Defaults(), 5); r.Parts.OccasionMatch != 0.5 {
		t.Errorf("adjacent occasion match = %v", r.Parts.OccasionMatch)
	}
	none := barMode()
	none.Occasions = nil
	wantRule(t, "no occasions", act(Candidate{}, none), m, RuleOccasion)
}

// The radius widens until 5 places survive every filter, not just the
// distance one.
func TestFiltersWidenTheRadius(t *testing.T) {
	cands := spread(8, 1, 2) // 1, 3, 5, ... km north
	for i := range cands {
		cands[i].Dietary = []string{"diet_halal"}
	}
	// Near places don't serve halal, so they don't count towards the 5.
	for i := 0; i < 3; i++ {
		cands[i].Dietary = nil
	}
	p := workedProfile()
	p.Dietary = []string{"diet_halal"}
	in := workedInput()
	in.Occasion = "occ_sunset"
	out := Run(cands, in, p, Defaults())
	for _, r := range out.Results {
		if r.PlaceID == cands[0].PlaceID || r.PlaceID == cands[1].PlaceID || r.PlaceID == cands[2].PlaceID {
			t.Errorf("%s served no halal but was returned", r.PlaceID)
		}
	}
	if out.RadiusKm != 20 || len(out.Results) != 5 {
		t.Errorf("radius %v with %d results, want 20 km and 5", out.RadiusKm, len(out.Results))
	}
}

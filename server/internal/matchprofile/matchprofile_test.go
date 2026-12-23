package matchprofile

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestSpecOnboardingExample(t *testing.T) {
	// Spec section 4: picks T1, T5, T7, T9; U4 = Both, left, left →
	// energy 2.9 (Easy buzz), style 1.6 (Casual), crowd 1.8 (Local favourites).
	p := Build(Answers{
		PhotoTiles: &[]string{"T1", "T5", "T7", "T9"},
		ThisOrThat: ThisOrThat{Energy: ptr(PairBoth), Style: ptr(PairLeft), Crowd: ptr(PairLeft)},
	}, DefaultHomeArea)
	if p.Energy != 2.9 || p.Style != 1.6 || p.Crowd != 1.8 {
		t.Fatalf("sliders = %v/%v/%v, want 2.9/1.6/1.8", p.Energy, p.Style, p.Crowd)
	}
	for slider, want := range map[string]string{"energy": "Easy buzz", "style": "Casual", "crowd": "Local favourites"} {
		v := map[string]float64{"energy": p.Energy, "style": p.Style, "crowd": p.Crowd}[slider]
		if got := SliderWord(slider, v); got != want {
			t.Errorf("%s word = %q, want %q", slider, got, want)
		}
	}
}

func TestSliderValueFormula(t *testing.T) {
	cases := []struct {
		name       string
		tot, photo *float64
		want       float64
	}{
		{"both", ptr(3.0), ptr(2.75), 2.9},
		{"only this-or-that", ptr(5.0), nil, 5},
		{"only photos", nil, ptr(2.5), 2.5},
		{"photos rounded to a tenth", nil, ptr(11.0 / 3), 3.7},
		{"neither", nil, nil, 3.0},
	}
	for _, c := range cases {
		if got := SliderValue(c.tot, c.photo); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPhotosT1T4T7(t *testing.T) {
	// The app's widget test uses the same picks: T1 (3/2/4), T4 (4/1/1),
	// T7 (4/2/2) with right / Both / left.
	p := Build(Answers{
		PhotoTiles: &[]string{"T1", "T4", "T7"},
		ThisOrThat: ThisOrThat{Energy: ptr(PairRight), Style: ptr(PairBoth), Crowd: ptr(PairLeft)},
	}, DefaultHomeArea)
	if p.Energy != 4.5 || p.Style != 2.5 || p.Crowd != 1.5 {
		t.Fatalf("sliders = %v/%v/%v, want 4.5/2.5/1.5", p.Energy, p.Style, p.Crowd)
	}
	got := []string{SliderWord("energy", p.Energy), SliderWord("style", p.Style), SliderWord("crowd", p.Crowd)}
	if want := []string{"Lively", "Smart casual", "Local favourites"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("words = %v, want %v", got, want)
	}
}

func TestEverythingSkippedGivesDefaults(t *testing.T) {
	p, err := Apply(nil, Update{
		Skipped:  []string{QArea, QCompany, QPhotos, QThisOrThat, QBudget, QFood, QInterests},
		Complete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.HomeArea != DefaultHomeArea || !p.HomeAreaDefaulted || p.WorkArea != nil {
		t.Errorf("area = %q defaulted=%v work=%v", p.HomeArea, p.HomeAreaDefaulted, p.WorkArea)
	}
	if p.Energy != 3 || p.Style != 3 || p.Crowd != 3 {
		t.Errorf("sliders = %v/%v/%v, want 3/3/3", p.Energy, p.Style, p.Crowd)
	}
	if !reflect.DeepEqual(p.UsualCompany, []string{"comp_friends"}) || p.DefaultCompany != "comp_friends" {
		t.Errorf("company = %v / %q", p.UsualCompany, p.DefaultCompany)
	}
	if p.BudgetTier != 2 || p.Alcohol != "sometimes" {
		t.Errorf("budget %d alcohol %q", p.BudgetTier, p.Alcohol)
	}
	// No hard filters and no taste from skipped questions.
	if len(p.Dietary) != 0 || len(p.MustHaves) != 0 || len(p.Affinity) != 0 || len(p.Values) != 0 {
		t.Errorf("want no dietary, must-haves, affinity or values: %+v", p)
	}
	if p.ProfileCompletion != 0 {
		t.Errorf("completion = %d, want 0", p.ProfileCompletion)
	}
	if want := []string{"U1", "U2", "U3", "U4", "U5", "U6", "U7"}; !reflect.DeepEqual(p.SkippedQuestions, want) {
		t.Errorf("skipped = %v, want %v", p.SkippedQuestions, want)
	}
	// JSON never carries null lists, so the app and matching can range over them.
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"usual_company", "dietary", "values", "must_haves", "skipped_questions", "affinity", "learned_affinity"} {
		if m[k] == nil {
			t.Errorf("%s is null in JSON", k)
		}
	}
}

func TestDefaultAreaFromLocation(t *testing.T) {
	// Kandy town centre.
	p, err := Apply(nil, Update{Location: &LatLng{Lat: 7.2936, Lng: 80.6350}})
	if err != nil {
		t.Fatal(err)
	}
	if p.HomeArea != "area_kandy" || !p.HomeAreaDefaulted {
		t.Fatalf("home area = %q (defaulted %v), want area_kandy", p.HomeArea, p.HomeAreaDefaulted)
	}
	// A later save without a location keeps the defaulted area.
	p2, err := Apply(&p, Update{Answers: Answers{BudgetTier: ptr(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if p2.HomeArea != "area_kandy" {
		t.Fatalf("home area after second save = %q", p2.HomeArea)
	}
	// No location at all: Colombo 3.
	p3, _ := Apply(nil, Update{})
	if p3.HomeArea != "area_colombo_03" {
		t.Fatalf("no-location default = %q", p3.HomeArea)
	}
}

func TestCompletion(t *testing.T) {
	full := Answers{
		HomeArea:   ptr("area_colombo_07"),
		Company:    &[]string{"comp_friends"},
		PhotoTiles: &[]string{"T1", "T2", "T3"},
		ThisOrThat: ThisOrThat{Energy: ptr(PairBoth), Style: ptr(PairLeft), Crowd: ptr(PairRight)},
		BudgetTier: ptr(2),
		Dietary:    &[]string{},
		Alcohol:    ptr("no"),
		Interests:  &[]string{},
	}
	if c, s := Completion(full); c != 100 || len(s) != 0 {
		t.Fatalf("full: %d %v", c, s)
	}
	// Area only: 1 of 7.
	if c, _ := Completion(Answers{HomeArea: ptr("area_galle")}); c != 14 {
		t.Fatalf("area only: %d, want 14", c)
	}
	// Area + one U4 pair + alcohol only: (1 + 1/3 + 1/2) / 7 = 26%.
	part := Answers{HomeArea: ptr("area_galle"), ThisOrThat: ThisOrThat{Style: ptr(PairLeft)}, Alcohol: ptr("yes")}
	c, s := Completion(part)
	if c != 26 {
		t.Fatalf("partial: %d, want 26", c)
	}
	if want := []string{"U2", "U3", "U4.energy", "U4.crowd", "U5", "U6.dietary", "U7"}; !reflect.DeepEqual(s, want) {
		t.Fatalf("partial skipped = %v, want %v", s, want)
	}
}

func TestIDFiltering(t *testing.T) {
	p, err := Apply(nil, Update{
		Answers: Answers{
			HomeArea:   ptr("area_colombo_07"),
			Company:    &[]string{"comp_couple", "feat_wifi", "comp_nope", "comp_couple", "comp_solo", "comp_friends", "comp_colleagues"},
			PhotoTiles: &[]string{"T2", "T99", "T2"},
			Dietary:    &[]string{"diet_vegan", "diet_unknown", "occ_coffee"},
			Interests:  &[]string{"int_coffee", "int_karaoke"},
		},
		MustHaves: &[]string{"feat_byob", "occ_coffee", "feat_nope"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"comp_couple", "comp_solo", "comp_friends"}; !reflect.DeepEqual(p.UsualCompany, want) {
		t.Errorf("company = %v, want %v (known comp_ only, max 3, in order)", p.UsualCompany, want)
	}
	if want := []string{"T2"}; !reflect.DeepEqual(*p.Answers.PhotoTiles, want) {
		t.Errorf("tiles = %v", *p.Answers.PhotoTiles)
	}
	if want := []string{"diet_vegan"}; !reflect.DeepEqual(p.Dietary, want) {
		t.Errorf("dietary = %v", p.Dietary)
	}
	if want := []string{"int_coffee"}; !reflect.DeepEqual(*p.Answers.Interests, want) {
		t.Errorf("interests = %v", *p.Answers.Interests)
	}
	if want := []string{"feat_byob"}; !reflect.DeepEqual(p.MustHaves, want) {
		t.Errorf("must-haves = %v", p.MustHaves)
	}

	for name, u := range map[string]Update{
		"area":    {Answers: Answers{HomeArea: ptr("area_atlantis")}},
		"tag":     {Answers: Answers{HomeArea: ptr("occ_coffee")}},
		"work":    {Answers: Answers{WorkArea: ptr("nowhere")}},
		"budget":  {Answers: Answers{BudgetTier: ptr(5)}},
		"pair":    {Answers: Answers{ThisOrThat: ThisOrThat{Energy: ptr("middle")}}},
		"alcohol": {Answers: Answers{Alcohol: ptr("maybe")}},
	} {
		if _, err := Apply(nil, u); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestAffinityAndValues(t *testing.T) {
	p := Build(Answers{
		// T1 and T9 both carry vibe_chill → 0.5.
		PhotoTiles: &[]string{"T1", "T9", "T12"},
		// Healthy food sets cui_healthy and val_healthy (both already 0.25
		// from T12) → 0.8; Organic & eco adds two values.
		Interests: &[]string{"int_healthy_food", "int_organic_eco"},
	}, DefaultHomeArea)
	want := map[string]float64{
		"occ_sunset": 0.25, "feat_sea_view": 0.25, "vibe_chill": 0.5,
		"occ_brunch": 0.25, "feat_garden": 0.25,
		"cui_healthy": 0.8, "val_healthy": 0.8, "val_organic": 0.8, "val_eco": 0.8,
	}
	if !reflect.DeepEqual(p.Affinity, want) {
		t.Fatalf("affinity = %v\nwant %v", p.Affinity, want)
	}
	if wantV := []string{"val_healthy", "val_organic", "val_eco"}; !reflect.DeepEqual(p.Values, wantV) {
		t.Fatalf("values = %v, want %v", p.Values, wantV)
	}
	// The +0.25 steps cap at 1.0 (five picks carrying the same tag).
	aff, _ := affinityAndValues(Answers{PhotoTiles: &[]string{"T1", "T1", "T1", "T1", "T1"}})
	if aff["vibe_chill"] != 1.0 {
		t.Fatalf("cap = %v, want 1.0", aff["vibe_chill"])
	}
}

func TestPartialUpdateAndSkipClears(t *testing.T) {
	p, err := Apply(nil, Update{Answers: Answers{
		HomeArea:   ptr("area_colombo_05"),
		BudgetTier: ptr(4),
		ThisOrThat: ThisOrThat{Energy: ptr(PairRight)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Changing one answer keeps the rest.
	p, _ = Apply(&p, Update{Answers: Answers{Alcohol: ptr("no")}})
	if p.HomeArea != "area_colombo_05" || p.BudgetTier != 4 || p.Energy != 5 || p.Alcohol != "no" {
		t.Fatalf("after partial update: %+v", p)
	}
	// Skipping a question puts it back to its default; an answer in the
	// same request wins over its skip.
	p, _ = Apply(&p, Update{Skipped: []string{QBudget, QEnergyPair, QAlcohol}, Answers: Answers{Alcohol: ptr("yes")}})
	if p.BudgetTier != 2 || p.Energy != 3 || p.Alcohol != "yes" {
		t.Fatalf("after skip: budget %d energy %v alcohol %q", p.BudgetTier, p.Energy, p.Alcohol)
	}
	// Works from home: work area answered as none.
	p, _ = Apply(&p, Update{Answers: Answers{WorkArea: ptr("")}})
	if p.WorkArea != nil || p.Answers.WorkArea == nil {
		t.Fatalf("work from home: %v / %v", p.WorkArea, p.Answers.WorkArea)
	}
}

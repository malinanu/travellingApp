package taxonomy

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestEmbeddedParsesAndCrossReferencesResolve(t *testing.T) {
	tx := Get()
	if tx.Version == "" {
		t.Fatal("version is empty")
	}
	if tx.Timezone != "Asia/Colombo" || tx.Currency != "LKR" {
		t.Fatalf("timezone/currency = %q/%q", tx.Timezone, tx.Currency)
	}
	mustKnow := func(where, id, kind string) {
		t.Helper()
		if !Has(id) {
			t.Errorf("%s: unknown id %q", where, id)
			return
		}
		if kind != "" && Kind(id) != kind {
			t.Errorf("%s: %q is a %s, want %s", where, id, Kind(id), kind)
		}
	}
	for _, o := range tx.Occasions {
		if len(o.AllowedTimeBlocks) == 0 {
			t.Errorf("%s has no allowed time blocks", o.ID)
		}
		for _, b := range o.AllowedTimeBlocks {
			mustKnow(o.ID+".allowed_time_blocks", b, KindTimeBlock)
		}
		for _, a := range o.Adjacent {
			mustKnow(o.ID+".adjacent", a, KindOccasion)
		}
	}
	for _, f := range tx.TripFocus {
		for _, id := range f.BoostedTags {
			mustKnow(f.ID+".boosted_tags", id, "")
		}
	}
	for _, p := range tx.PhotoTiles {
		for _, id := range p.Tags {
			mustKnow(p.ID+".tags", id, "")
		}
		for _, v := range []float64{p.Energy, p.Style, p.Crowd} {
			if v < 1 || v > 5 {
				t.Errorf("%s slider value %v out of 1-5", p.ID, v)
			}
		}
		if p.Image != nil {
			t.Errorf("%s: image should be empty until photos are chosen", p.ID)
		}
	}
	for _, c := range tx.InterestChips {
		for _, id := range c.Tags {
			mustKnow(c.ID+".tags", id, "")
		}
	}
}

// The phase-1 lists, exactly as in spec section 3.
func TestListsMatchSpec(t *testing.T) {
	tx := Get()
	ids := func(n int, f func(int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = f(i)
		}
		return out
	}
	items := func(l []Item) []string { return ids(len(l), func(i int) string { return l[i].ID }) }
	check := func(name string, got, want []string) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s =\n %v\nwant\n %v", name, got, want)
		}
	}
	check("time_blocks", ids(len(tx.TimeBlocks), func(i int) string { return tx.TimeBlocks[i].ID }),
		[]string{"tb_early", "tb_morning", "tb_midday", "tb_afternoon", "tb_sunset", "tb_evening", "tb_late"})
	check("occasions", ids(len(tx.Occasions), func(i int) string { return tx.Occasions[i].ID }), []string{
		"occ_coffee", "occ_breakfast", "occ_brunch", "occ_work_cafe", "occ_lunch_quick", "occ_lunch_long",
		"occ_hangout", "occ_dessert", "occ_activity", "occ_sunset", "occ_after_work", "occ_dinner",
		"occ_date_night", "occ_group_dinner", "occ_family_meal", "occ_drinks", "occ_live_music",
		"occ_party", "occ_late_bite",
		// Visitor occasions (trip layer).
		"occ_sightseeing", "occ_heritage", "occ_nature_hike", "occ_beach_day", "occ_wildlife",
		"occ_surf", "occ_tea_country", "occ_viewpoint", "occ_market", "occ_culture_show", "occ_wellness"})
	check("company", items(tx.Company), []string{"comp_solo", "comp_couple", "comp_friends",
		"comp_family_kids", "comp_colleagues", "comp_large_group"})
	check("vibe_tags", items(tx.VibeTags), []string{"vibe_chill", "vibe_romantic", "vibe_social",
		"vibe_trendy", "vibe_traditional", "vibe_nature"})
	check("cuisines", items(tx.Cuisines), []string{"cui_sri_lankan", "cui_street_food", "cui_indian",
		"cui_chinese", "cui_asian_fusion", "cui_seafood", "cui_italian_pizza", "cui_western",
		"cui_bbq_grill", "cui_cafe_bakery", "cui_healthy", "cui_dessert"})
	check("dietary", items(tx.Dietary), []string{"diet_vegetarian", "diet_vegan", "diet_halal",
		"diet_no_beef", "diet_no_pork", "diet_gluten_free"})
	check("values", items(tx.Values), []string{"val_organic", "val_eco", "val_local_owned", "val_healthy"})
	check("trip_focus", ids(len(tx.TripFocus), func(i int) string { return tx.TripFocus[i].ID }),
		[]string{"trip_party", "trip_relax", "trip_adventure", "trip_culture", "trip_food",
			"trip_wellness", "trip_nature", "trip_romance"})
	if len(tx.Facts) != 22 {
		t.Errorf("facts: %d, want 22", len(tx.Facts))
	}
	if len(tx.PhotoTiles) != 12 {
		t.Errorf("photo tiles: %d, want 12", len(tx.PhotoTiles))
	}
	if len(tx.InterestChips) != 28 {
		t.Errorf("interest chips: %d, want 28 (17 local + 11 visitor)", len(tx.InterestChips))
	}
	// 15 Colombo areas + 14 named places.
	if len(tx.Areas) != 29 {
		t.Errorf("areas: %d, want 29", len(tx.Areas))
	}
	for _, a := range tx.Areas {
		if a.Lat < 5.8 || a.Lat > 9.9 || a.Lng < 79.5 || a.Lng > 82 || a.RadiusKm <= 0 {
			t.Errorf("area %s looks outside Sri Lanka or has no radius: %+v", a.ID, a)
		}
	}
	if sl := tx.Sliders; len(sl) != 3 || sl[0].ID != "energy" || sl[1].ID != "style" || sl[2].ID != "crowd" {
		t.Errorf("sliders = %+v", sl)
	}
	if tx.TripFocusBoostMin != 0.7 {
		t.Errorf("trip_focus_boost_min = %v", tx.TripFocusBoostMin)
	}
}

// The trip layer's visitor occasions and interests: every one is marked
// for visitors, and the time blocks follow the shared spec.
func TestVisitorEntries(t *testing.T) {
	tx := Get()
	visitorOcc := []string{"occ_sightseeing", "occ_heritage", "occ_nature_hike", "occ_beach_day",
		"occ_wildlife", "occ_surf", "occ_tea_country", "occ_viewpoint", "occ_market",
		"occ_culture_show", "occ_wellness"}
	for _, id := range visitorOcc {
		o, ok := OccasionByID(id)
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if o.Audience != AudienceVisitor || o.Label == "" {
			t.Errorf("%s = %+v, want a labelled visitor occasion", id, o)
		}
	}
	for id, want := range map[string][]string{
		"occ_wildlife":     {"tb_early", "tb_morning", "tb_afternoon"},
		"occ_culture_show": {"tb_sunset", "tb_evening"},
	} {
		o, _ := OccasionByID(id)
		if !slices.Equal(o.AllowedTimeBlocks, want) {
			t.Errorf("%s allowed = %v, want %v", id, o.AllowedTimeBlocks, want)
		}
	}
	if o, _ := OccasionByID("occ_viewpoint"); !slices.Contains(o.AllowedTimeBlocks, "tb_sunset") || !slices.Contains(o.AllowedTimeBlocks, "tb_early") {
		t.Errorf("viewpoint allowed = %v", o.AllowedTimeBlocks)
	}
	// The locals' occasions keep no audience.
	if o, _ := OccasionByID("occ_coffee"); o.Audience != "" {
		t.Errorf("coffee audience = %q", o.Audience)
	}
	visitorChips := map[string]bool{}
	for _, c := range tx.InterestChips {
		if c.Audience == AudienceVisitor {
			visitorChips[c.ID] = true
			if len(c.Tags) == 0 {
				t.Errorf("%s sets no tags", c.ID)
			}
		} else if c.Audience != "" {
			t.Errorf("%s audience %q", c.ID, c.Audience)
		}
	}
	for _, id := range []string{"int_heritage_temples", "int_wildlife", "int_beaches", "int_hiking",
		"int_surfing", "int_tea_country", "int_viewpoints", "int_markets", "int_culture_shows",
		"int_wellness_ayurveda", "int_food_trails"} {
		if !visitorChips[id] {
			t.Errorf("%s missing or not a visitor chip", id)
		}
	}
	if len(visitorChips) != 11 {
		t.Errorf("visitor chips = %d, want 11", len(visitorChips))
	}
}

func TestHasAndKind(t *testing.T) {
	cases := map[string]string{
		"tb_late": KindTimeBlock, "occ_sunset": KindOccasion, "comp_friends": KindCompany,
		"vibe_chill": KindVibe, "feat_byob": KindFact, "cui_seafood": KindCuisine,
		"diet_vegan": KindDietary, "val_eco": KindValue, "trip_food": KindTripFocus,
		"area_colombo_07": KindArea,
	}
	for id, kind := range cases {
		if !Has(id) {
			t.Errorf("Has(%q) = false", id)
		}
		if got := Kind(id); got != kind {
			t.Errorf("Kind(%q) = %q, want %q", id, got, kind)
		}
	}
	for _, id := range []string{"", "occ_karaoke", "sunset", "karaoke_bar", "OCC_SUNSET"} {
		if Has(id) {
			t.Errorf("Has(%q) = true", id)
		}
	}
	if Kind("occ_karaoke") != KindOccasion {
		t.Error("Kind goes by prefix only")
	}
	if Kind("karaoke") != "" || Kind("x_y") != "" {
		t.Error("unknown prefixes have no kind")
	}
	if Label("occ_work_cafe") != "Work café" || Label("nope") != "" {
		t.Errorf("Label = %q", Label("occ_work_cafe"))
	}
}

func TestFilterKnown(t *testing.T) {
	got := FilterKnown([]string{"feat_live_music", "feat_karaoke", " occ_drinks ", "feat_live_music", "", "comp_friends"})
	want := []string{"feat_live_music", "occ_drinks", "comp_friends"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FilterKnown = %v, want %v", got, want)
	}
	if out := FilterKnown(nil); out == nil || len(out) != 0 {
		t.Errorf("FilterKnown(nil) = %#v", out)
	}
}

func TestFactLevel(t *testing.T) {
	for id, want := range map[string]string{
		"feat_live_music": LevelMode, "feat_dj": LevelMode, "feat_alcohol": LevelMode,
		"feat_byob": LevelMode, "feat_happy_hour": LevelMode, "feat_laptop_ok": LevelMode,
		"feat_adults_only": LevelMode, "feat_sports_screening": LevelMode,
		"feat_wifi": LevelPlace, "feat_ac": LevelPlace, "feat_parking": LevelPlace,
		"feat_wheelchair": LevelPlace, "occ_coffee": "", "feat_nope": "",
	} {
		if got := FactLevel(id); got != want {
			t.Errorf("FactLevel(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestBudgetTierForSpend(t *testing.T) {
	for lkr, want := range map[int]int{
		-5: 1, 0: 1, 1: 1, 1499: 1, 1500: 2, 2500: 2, 3999: 2, 4000: 3,
		8999: 3, 9000: 4, 9001: 4, 250000: 4,
	} {
		if got := BudgetTierForSpend(lkr); got != want {
			t.Errorf("BudgetTierForSpend(%d) = %d, want %d", lkr, got, want)
		}
	}
}

func TestTimeBlockAt(t *testing.T) {
	at := func(hh, mm int) time.Time { return time.Date(2026, 12, 18, hh, mm, 0, 0, Colombo()) }
	for _, c := range []struct {
		hh, mm int
		want   string
	}{
		{5, 0, "tb_early"}, {7, 59, "tb_early"},
		{8, 0, "tb_morning"}, {11, 29, "tb_morning"},
		{11, 30, "tb_midday"}, {14, 29, "tb_midday"},
		{14, 30, "tb_afternoon"}, {16, 59, "tb_afternoon"},
		{17, 0, "tb_sunset"}, {18, 59, "tb_sunset"},
		{19, 0, "tb_evening"}, {22, 29, "tb_evening"},
		{22, 30, "tb_late"}, {23, 59, "tb_late"}, {0, 0, "tb_late"}, {2, 59, "tb_late"},
		// 03:00–05:00 is in no block; the spec maps it to tb_late.
		{3, 0, "tb_late"}, {4, 0, "tb_late"}, {4, 59, "tb_late"},
	} {
		if got := TimeBlockAt(at(c.hh, c.mm)); got != c.want {
			t.Errorf("%02d:%02d = %s, want %s", c.hh, c.mm, got, c.want)
		}
	}
	// Input in another zone is converted to Sri Lanka time first:
	// 13:00 UTC is 18:30 in Colombo.
	if got := TimeBlockAt(time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC)); got != "tb_sunset" {
		t.Errorf("13:00 UTC = %s, want tb_sunset", got)
	}
}

func TestAreaAndNearestArea(t *testing.T) {
	a, ok := Area("area_colombo_07")
	if !ok || a.Name != "Colombo 7 (Cinnamon Gardens)" {
		t.Fatalf("Area(colombo_07) = %+v %v", a, ok)
	}
	if _, ok := Area("area_atlantis"); ok {
		t.Error("unknown area found")
	}
	for _, c := range []struct {
		name     string
		lat, lng float64
		want     string
	}{
		{"Galle Face Green", 6.9271, 79.8451, "area_colombo_01"},
		{"Viharamahadevi Park", 6.9122, 79.8615, "area_colombo_07"},
		{"Mount Lavinia Hotel", 6.8317, 79.8628, "area_mount_lavinia"},
		{"Temple of the Tooth", 7.2936, 80.6413, "area_kandy"},
		{"Galle Fort lighthouse", 6.0240, 80.2196, "area_galle"},
		{"Nine Arch Bridge", 6.8768, 81.0608, "area_ella"},
	} {
		got, km := NearestArea(c.lat, c.lng)
		if got.ID != c.want {
			t.Errorf("%s: nearest = %s (%.2f km), want %s", c.name, got.ID, km, c.want)
		}
		if km > 3 {
			t.Errorf("%s: %.2f km from %s centre", c.name, km, got.ID)
		}
	}
}

func TestAdjacentOccasions(t *testing.T) {
	if got := AdjacentOccasions("occ_dinner"); !reflect.DeepEqual(got,
		[]string{"occ_date_night", "occ_group_dinner", "occ_family_meal"}) {
		t.Errorf("dinner adjacent = %v", got)
	}
	if got := AdjacentOccasions("occ_activity"); got != nil {
		t.Errorf("activity adjacent = %v, want none", got)
	}
	if got := AdjacentOccasions("occ_nope"); got != nil {
		t.Errorf("unknown adjacent = %v", got)
	}
	// Callers can't change the shared taxonomy through the returned slice.
	got := AdjacentOccasions("occ_coffee")
	got[0] = "x"
	if AdjacentOccasions("occ_coffee")[0] != "occ_work_cafe" {
		t.Error("AdjacentOccasions leaked its backing array")
	}
	o, ok := OccasionByID("occ_party")
	if !ok || !slices.Equal(o.AllowedTimeBlocks, []string{"tb_late"}) {
		t.Errorf("party = %+v", o)
	}
}

// U8 summary words, including the spec's onboarding example (2.9 / 1.6 / 1.8).
func TestSliderWordFor(t *testing.T) {
	for _, c := range []struct {
		slider string
		v      float64
		want   string
	}{
		{"energy", 2.9, "Easy buzz"}, {"style", 1.6, "Casual"}, {"crowd", 1.8, "Local favourites"},
		{"energy", 1, "Calm"}, {"energy", 2.0, "Calm"}, {"energy", 2.1, "Easy buzz"},
		{"energy", 3.5, "Easy buzz"}, {"energy", 3.6, "Lively"}, {"energy", 5, "Lively"},
		{"style", 4, "Upscale"}, {"crowd", 3, "Mixed crowd"}, {"crowd", 4.2, "International"},
		{"nope", 3, ""},
	} {
		if got := SliderWordFor(c.slider, c.v); got != c.want {
			t.Errorf("SliderWordFor(%s, %v) = %q, want %q", c.slider, c.v, got, c.want)
		}
	}
}

func TestParseRejectsBadDocuments(t *testing.T) {
	for name, doc := range map[string]string{
		"not json":       `{`,
		"duplicate":      `{"vibe_tags":[{"id":"vibe_chill","label":"a"},{"id":"vibe_chill","label":"b"}]}`,
		"wrong prefix":   `{"cuisines":[{"id":"vibe_chill","label":"a"}]}`,
		"bad fact level": `{"facts":[{"id":"feat_x","label":"x","level":"venue"}]}`,
		"bad time":       `{"time_blocks":[{"id":"tb_x","label":"x","start":"25:00","end":"01:00"}]}`,
		"bad fallback":   `{"time_block_fallback":"tb_nope"}`,
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: Parse accepted it", name)
		}
	}
}

func TestETagIsStrongAndStable(t *testing.T) {
	e := ETag()
	if len(e) != 34 || e[0] != '"' || e[len(e)-1] != '"' {
		t.Errorf("ETag = %s", e)
	}
	if ETag() != e {
		t.Error("ETag changed between calls")
	}
}

// The app and the web packages ship copies of taxonomy.json. Run
// scripts/sync-taxonomy.sh after editing the server file.
func TestCopiesMatchServer(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, p := range []string{
		filepath.Join(root, "app", "assets", "taxonomy", "taxonomy.json"),
		filepath.Join(root, "web", "packages", "shared", "src", "taxonomy.json"),
	} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("read %s: %v", p, err)
			continue
		}
		if !bytes.Equal(b, Raw()) {
			t.Errorf("%s differs from server/internal/taxonomy/taxonomy.json; run scripts/sync-taxonomy.sh", p)
		}
	}
}

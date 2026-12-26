package discovery

import (
	"strings"
	"testing"
	"time"
)

func keys(list []Merged) []string {
	out := make([]string, len(list))
	for i, m := range list {
		out[i] = m.Key
	}
	return out
}

func TestMergeBuiltInsOnly(t *testing.T) {
	m := Merge(nil)
	for _, slot := range Slots {
		if len(m[slot]) == 0 {
			t.Errorf("%s: no built-in items", slot)
		}
		for _, it := range m[slot] {
			if !it.BuiltIn || it.Edited {
				t.Errorf("%s/%s: want built-in, unedited", slot, it.Key)
			}
		}
	}
	if got := strings.Join(keys(m[SlotTodaysPlan]), ","); got != "drinks_friends,dinner_date,family_dinner,coffee_work,live_music,explore" {
		t.Errorf("todays_plan order: %s", got)
	}
}

func TestMergeOverlay(t *testing.T) {
	rows := []Item{
		{Slot: SlotTodaysPlan, Key: "explore", Label: "Sights", Moment: "explore", SortOrder: 5},
		{Slot: SlotTodaysPlan, Key: "poya_temples", Label: "Poya day temples", Moment: "explore", SortOrder: 1},
		{Slot: SlotSearchSuggestion, Key: "tips", Label: "Tips", Hidden: true, SortOrder: 40},
	}
	m := Merge(rows)
	plan := m[SlotTodaysPlan]
	if plan[0].Key != "poya_temples" || plan[0].BuiltIn || !plan[0].Edited {
		t.Errorf("added item first: %+v", plan[0])
	}
	if plan[1].Key != "explore" || !plan[1].BuiltIn || !plan[1].Edited || plan[1].Label != "Sights" {
		t.Errorf("edited built-in second: %+v", plan[1])
	}
	if len(plan) != 7 {
		t.Errorf("want 7 plan items, got %d", len(plan))
	}
	var tips Merged
	for _, it := range m[SlotSearchSuggestion] {
		if it.Key == "tips" {
			tips = it
		}
	}
	if !tips.Hidden {
		t.Error("hidden built-in should stay in the admin list, hidden")
	}
	// Merging must not leak into the built-ins.
	if b, _ := BuiltIn(SlotTodaysPlan, "explore"); b.Label != "Explore & sights" {
		t.Errorf("built-in changed: %q", b.Label)
	}
}

func TestKeyFromLabel(t *testing.T) {
	for in, want := range map[string]string{
		"Poya day temples":        "poya_day_temples",
		"  New Year's Eve!! ":     "new_year_s_eve",
		"සිංහල":                   "",
		strings.Repeat("ab ", 40): strings.TrimRight(strings.Repeat("ab_", 16), "_"),
	} {
		if got := KeyFromLabel(in); got != want {
			t.Errorf("KeyFromLabel(%q) = %q, want %q", in, got, want)
		}
		if got := KeyFromLabel(in); got != "" && !ValidKey(got) {
			t.Errorf("KeyFromLabel(%q) = %q is not a valid key", in, got)
		}
	}
}

func knownArea(a string) bool { return a == "area_kandy" || a == "area_galle" }

func TestNormalizeAndValidate(t *testing.T) {
	ok := Normalize(Item{
		Slot: SlotTodaysPlan, Key: "poya_temples", Label: " Poya day temples ", Icon: "temple",
		Query: "temples", Tags: []string{" Temple ", "temple", ""}, StartsOn: "2027-01-12", EndsOn: "2027-01-13",
		Areas: []string{"area_kandy", "area_kandy"}, Translations: map[string]Translation{"SI": {Label: "පොහොය"}, "de": {}},
	})
	if err := Validate(ok, knownArea); err != nil {
		t.Fatalf("valid item rejected: %v", err)
	}
	if ok.Label != "Poya day temples" || len(ok.Tags) != 1 || len(ok.Areas) != 1 || len(ok.Translations) != 1 || ok.Translations["si"].Label == "" {
		t.Errorf("normalised: %+v", ok)
	}
	// Reusing a plan drops the phrase and keywords.
	reuse := Normalize(Item{Slot: SlotTodaysPlan, Key: "x", Label: "X", Moment: "explore", Query: "q", Tags: []string{"a"}})
	if reuse.Query != "" || len(reuse.Tags) != 0 {
		t.Errorf("reuse kept phrase/keywords: %+v", reuse)
	}
	// Guide prompts keep only the label.
	g := Normalize(Item{Slot: SlotGuidePrompt, Key: "x", Label: "Q?", Subtitle: "s", Query: "q",
		Translations: map[string]Translation{"si": {Label: "ප්‍රශ්නය?", Subtitle: "s"}}})
	if g.Subtitle != "" || g.Query != "" || g.Translations["si"].Subtitle != "" {
		t.Errorf("guide prompt kept extras: %+v", g)
	}

	bad := map[string]Item{
		"slot":           {Slot: "nope", Key: "x", Label: "X"},
		"key":            {Slot: SlotSearchSuggestion, Key: "Bad Key", Label: "X"},
		"label":          {Slot: SlotSearchSuggestion, Key: "x"},
		"long label":     {Slot: SlotSearchSuggestion, Key: "x", Label: strings.Repeat("a", MaxLabelLen+1)},
		"icon":           {Slot: SlotSearchSuggestion, Key: "x", Label: "X", Icon: "rocket"},
		"moment":         {Slot: SlotTodaysPlan, Key: "x", Label: "X", Moment: "nope"},
		"builtin moment": {Slot: SlotTodaysPlan, Key: "explore", Label: "X", Moment: "coffee_work"},
		"dates":          {Slot: SlotSearchSuggestion, Key: "x", Label: "X", StartsOn: "2027-01-02", EndsOn: "2027-01-01"},
		"bad date":       {Slot: SlotSearchSuggestion, Key: "x", Label: "X", StartsOn: "12/01/2027"},
		"area":           {Slot: SlotSearchSuggestion, Key: "x", Label: "X", Areas: []string{"area_atlantis"}},
		"language":       {Slot: SlotSearchSuggestion, Key: "x", Label: "X", Translations: map[string]Translation{"xx": {Label: "Y"}}},
		"tr label":       {Slot: SlotSearchSuggestion, Key: "x", Label: "X", Translations: map[string]Translation{"si": {Subtitle: "only"}}},
		"keyword":        {Slot: SlotTodaysPlan, Key: "x", Label: "X", Tags: []string{"<script>"}},
	}
	for name, it := range bad {
		if err := Validate(Normalize(it), knownArea); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	// A long guide prompt is fine.
	if err := Validate(Normalize(Item{Slot: SlotGuidePrompt, Key: "x", Label: strings.Repeat("a", MaxPromptLen)}), knownArea); err != nil {
		t.Errorf("long prompt: %v", err)
	}
}

func TestWindowAndServed(t *testing.T) {
	loc := time.FixedZone("SL", 5*3600+1800)
	today := time.Date(2027, 1, 12, 9, 0, 0, 0, loc)
	day := Day(today, loc)
	cases := []struct {
		name   string
		it     Item
		window int
		served bool
	}{
		{"open", Item{}, 0, true},
		{"on", Item{StartsOn: "2027-01-12", EndsOn: "2027-01-12"}, 0, true},
		{"tomorrow", Item{StartsOn: "2027-01-13"}, -1, true},
		{"next month", Item{StartsOn: "2027-02-13"}, -1, false},
		{"ended yesterday", Item{EndsOn: "2027-01-11"}, 1, true},
		{"ended last week", Item{EndsOn: "2027-01-05"}, 1, false},
		{"hidden", Item{Hidden: true}, 0, false},
	}
	for _, c := range cases {
		if got := c.it.Window(day); got != c.window {
			t.Errorf("%s: window %d, want %d", c.name, got, c.window)
		}
		if got := c.it.Served(today, 3); got != c.served {
			t.Errorf("%s: served %v, want %v", c.name, got, c.served)
		}
	}
	// Late evening in Sri Lanka is still the same day there.
	late := time.Date(2027, 1, 12, 18, 45, 0, 0, time.UTC) // 00:15 on the 13th in SL
	if Day(late, loc) != "2027-01-13" {
		t.Errorf("day in SL: %s", Day(late, loc))
	}
}

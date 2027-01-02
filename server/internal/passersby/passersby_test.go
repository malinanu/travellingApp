package passersby

import "testing"

func TestDefaultsValid(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

func TestValidate(t *testing.T) {
	bad := []func(*Config){
		func(c *Config) { c.MinPeople = 2 },
		func(c *Config) { c.CountLevel = "gold" },
		func(c *Config) { c.CountLevel, c.OfferLevel = LevelFull, LevelBasic },
		func(c *Config) { c.WindowDays = 0 },
		func(c *Config) { c.VisitMinMinutes = 0 },
		func(c *Config) { c.Ideas = []Idea{{Tag: "surf", Text: "  "}} },
	}
	for i, f := range bad {
		c := Defaults()
		f(&c)
		if c.Validate() == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
	c := Defaults()
	c.MinPeople = 2
	if got := c.Normalize(); got.MinPeople != Defaults().MinPeople {
		t.Fatalf("a broken saved minimum must fall back to the default, got %d", got.MinPeople)
	}
}

func TestBuildHidesSmallNumbers(t *testing.T) {
	c := Defaults()
	c.MinPeople = 10
	r := c.Build(Counts{PassedBy: 9, StoppedIn: 9}, "cafe", "food_and_drink", true)
	if r.PassedBy != nil || r.StoppedIn != nil || r.TopType != nil || r.Offer != nil {
		t.Fatalf("under the minimum nothing shows: %+v", r)
	}
	r = c.Build(Counts{PassedBy: 30, StoppedIn: 4, Types: []TypeCount{
		{ID: "a", Label: "Surf & coffee", TopTags: []string{"surf", "specialty-coffee"}, People: 9},
	}}, "cafe", "food_and_drink", true)
	if r.PassedBy == nil || *r.PassedBy != 30 {
		t.Fatalf("passed by should show: %+v", r)
	}
	if r.StoppedIn != nil {
		t.Fatalf("stopped in under the minimum must be hidden")
	}
	if r.TopType != nil || r.Offer != nil {
		t.Fatalf("a type with fewer than the minimum must be hidden: %+v", r)
	}
}

func TestBuildPicksTopTypeAndOffer(t *testing.T) {
	c := Defaults()
	counts := Counts{PassedBy: 40, StoppedIn: 12, Types: []TypeCount{
		{ID: "b", Label: "Night owls", TopTags: []string{"nightlife"}, People: 11},
		{ID: "a", Label: "Surf & coffee", TopTags: []string{"surf", "specialty-coffee"}, People: 20},
	}}
	r := c.Build(counts, "cafe", "food_and_drink", true)
	if r.TopType == nil || r.TopType.Label != "Surf & coffee" || r.TopType.SharePct != 50 {
		t.Fatalf("top type: %+v", r.TopType)
	}
	if r.Offer == nil || r.Offer.Text != "A post-surf breakfast or smoothie bowl at a set price before 10am" {
		t.Fatalf("offer: %+v", r.Offer)
	}
	// Without the offer level, only the counts.
	r = c.Build(counts, "cafe", "food_and_drink", false)
	if r.TopType != nil || r.Offer != nil || r.PassedBy == nil {
		t.Fatalf("counts only: %+v", r)
	}
}

func TestPickIdeaOrder(t *testing.T) {
	ideas := []Idea{
		{Tag: "", For: "", Text: "any"},
		{Tag: "", For: "shopping", Text: "shop generic"},
		{Tag: "surf", For: "", Text: "surf any"},
		{Tag: "surf", For: "things_to_do", Text: "surf activity"},
		{Tag: "surf", For: "surf_school", Text: "surf school"},
	}
	cases := []struct {
		tags          []string
		cat, seg, out string
	}{
		{[]string{"surf"}, "surf_school", "things_to_do", "surf school"},
		{[]string{"surf"}, "tour", "things_to_do", "surf activity"},
		{[]string{"surf"}, "gift_shop", "shopping", "surf any"},
		{[]string{"tea"}, "gift_shop", "shopping", "shop generic"},
		{[]string{"tea"}, "", "", "any"},
		{nil, "x", "y", "any"},
	}
	for _, tc := range cases {
		if got := PickIdea(ideas, tc.tags, tc.cat, tc.seg); got != tc.out {
			t.Errorf("PickIdea(%v,%s,%s) = %q, want %q", tc.tags, tc.cat, tc.seg, got, tc.out)
		}
	}
	if got := PickIdea(nil, []string{"surf"}, "a", "b"); got != "" {
		t.Errorf("no ideas: %q", got)
	}
}

func TestTypePlaceholder(t *testing.T) {
	c := Defaults()
	c.Ideas = []Idea{{Text: "Hello {type}"}}
	r := c.Build(Counts{PassedBy: 20, Types: []TypeCount{{Label: "Slow travellers", People: 15}}}, "", "", true)
	if r.Offer == nil || r.Offer.Text != "Hello Slow travellers" {
		t.Fatalf("placeholder: %+v", r.Offer)
	}
}

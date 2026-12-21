package domain

import "testing"

func TestSlugifySignupLabel(t *testing.T) {
	cases := map[string]string{
		"Digital Nomad":       "digital-nomad",
		"  Live Music!  ":     "live-music",
		"Vegan / Plant-based": "vegan-plant-based",
		"Café & Brunch":       "caf-brunch",
		"!!!":                 "",
	}
	for in, want := range cases {
		if got := SlugifySignupLabel(in); got != want {
			t.Errorf("SlugifySignupLabel(%q) = %q, want %q", in, got, want)
		}
	}
	long := SlugifySignupLabel("a very long label that keeps going and going well past the limit")
	if len(long) > 48 || !ValidSignupSlug(long) {
		t.Errorf("long label slug %q is invalid", long)
	}
}

func TestSignupOptionValidate(t *testing.T) {
	ok := SignupOption{Kind: SignupInterest, Slug: "wellness", Label: "Wellness", Category: "activity",
		Translations: map[string]SignupOptionTranslation{"si": {Label: "සුවතාව"}}}
	ok.Normalize()
	if msg := ok.Validate(); msg != "" {
		t.Fatalf("valid interest rejected: %s", msg)
	}
	bad := []SignupOption{
		{Kind: SignupInterest, Label: "", Category: "activity"},
		{Kind: SignupInterest, Label: "X", Category: "nope"},
		{Kind: SignupTravelStyle, Label: "X", Category: "activity"},
		{Kind: SignupTravelStyle, Label: "X", Translations: map[string]SignupOptionTranslation{"xx": {Label: "Y"}}},
	}
	for i, o := range bad {
		o.Normalize()
		if o.Validate() == "" {
			t.Errorf("case %d: invalid option accepted: %+v", i, o)
		}
	}
	// Empty translations are dropped, not rejected.
	o := SignupOption{Kind: SignupTravelStyle, Label: "X", Translations: map[string]SignupOptionTranslation{"xx": {}}}
	o.Normalize()
	if len(o.Translations) != 0 || o.Validate() != "" {
		t.Errorf("empty translation should be dropped: %+v", o)
	}
}

func TestValidSignupSlug(t *testing.T) {
	for _, s := range []string{"nomad", "gluten-free", "a", "4x4"} {
		if !ValidSignupSlug(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"", "-x", "Nomad", "a_b", "a b"} {
		if ValidSignupSlug(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

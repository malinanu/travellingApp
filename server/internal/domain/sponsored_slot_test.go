package domain

import (
	"math"
	"testing"
)

func TestSponsoredSlotDefaultsValid(t *testing.T) {
	if err := SponsoredSlotDefaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

func TestSponsoredSlotValidate(t *testing.T) {
	for name, mutate := range map[string]func(c *SponsoredSlotConfig){
		"negative slots":   func(c *SponsoredSlotConfig) { c.Slots = -1 },
		"too many slots":   func(c *SponsoredSlotConfig) { c.Slots = SponsoredSlotsMax + 1 },
		"bad position":     func(c *SponsoredSlotConfig) { c.Position = SponsoredPositionMax + 1 },
		"match 100":        func(c *SponsoredSlotConfig) { c.MinMatchPercent = 100 },
		"rating above 5":   func(c *SponsoredSlotConfig) { c.MinRating = 5.1 },
		"rating NaN":       func(c *SponsoredSlotConfig) { c.MinRating = math.NaN() },
		"negative reviews": func(c *SponsoredSlotConfig) { c.MinReviews = -1 },
		"distance too far": func(c *SponsoredSlotConfig) { c.MaxDistanceKm = SponsoredMaxDistanceKm + 1 },
	} {
		c := SponsoredSlotDefaults()
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	off := SponsoredSlotDefaults()
	off.Slots = 0
	if err := off.Validate(); err != nil {
		t.Fatalf("slots 0 (off) should be valid: %v", err)
	}
}

func TestSponsoredFloor(t *testing.T) {
	cfg := SponsoredSlotDefaults()
	cfg.MaxDistanceKm = 20
	cases := []struct {
		name string
		cfg  SponsoredSlotConfig
		in   SponsoredSignals
		ok   bool
		why  string
	}{
		{"nothing known passes", cfg, SponsoredSignals{}, true, SponsoredOK},
		{"good place", cfg, SponsoredSignals{HasMatch: true, MatchPercent: 72, Rating: 4.4, Reviews: 120, HasDistance: true, DistanceKm: 3}, true, SponsoredOK},
		{"low match", cfg, SponsoredSignals{HasMatch: true, MatchPercent: 39}, false, SponsoredLowMatch},
		{"match at floor", cfg, SponsoredSignals{HasMatch: true, MatchPercent: 40}, true, SponsoredOK},
		{"low rating, enough reviews", cfg, SponsoredSignals{Rating: 3.1, Reviews: 30}, false, SponsoredLowRating},
		{"low rating, few reviews", cfg, SponsoredSignals{Rating: 2.0, Reviews: 4}, true, SponsoredOK},
		{"rating at floor", cfg, SponsoredSignals{Rating: 3.5, Reviews: 30}, true, SponsoredOK},
		{"too far", cfg, SponsoredSignals{HasDistance: true, DistanceKm: 25}, false, SponsoredTooFar},
		{"no distance limit", SponsoredSlotDefaults(), SponsoredSignals{HasDistance: true, DistanceKm: 250}, true, SponsoredOK},
		{"slot off", SponsoredSlotConfig{}, SponsoredSignals{}, false, SponsoredOff},
	}
	for _, c := range cases {
		ok, why := c.cfg.SponsoredFloor(c.in)
		if ok != c.ok || why != c.why {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", c.name, ok, why, c.ok, c.why)
		}
	}
}

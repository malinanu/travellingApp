package matching

import (
	"fmt"
	"math"
	"sort"

	"github.com/spotto/server/internal/domain"
)

// Weights are the Stage 3 part weights (spec section 8):
// Match = 100 × (Occasion·O + Vibe·V + Distance·D + Value·P + Quality·Q) + W.
type Weights struct {
	Occasion float64 `json:"occasion"`
	Vibe     float64 `json:"vibe"`
	Distance float64 `json:"distance"`
	Value    float64 `json:"value"`
	Quality  float64 `json:"quality"`
}

// Sum is the total of the five weights; Validate keeps it at 1.
func (w Weights) Sum() float64 { return w.Occasion + w.Vibe + w.Distance + w.Value + w.Quality }

// Config is everything staff can tune without an app release ("The weights
// live in config so they can be tuned without an app release"). It is kept
// in platform_settings under SettingsKey and edited on the admin home page.
type Config struct {
	Weights Weights `json:"weights"`
	// WeatherPoints is W: added for air-conditioned places and taken off
	// open-air ones while it is raining.
	WeatherPoints float64 `json:"weatherPoints"`
	// WeatherEnabled switches the rain checks (prediction step 5 and W) on
	// or off. The spec leaves "weather API at launch or later?" open.
	WeatherEnabled bool `json:"weatherEnabled"`
	// RadiusStepsKm is R and how it widens: 5 km, then 10, then 20.
	RadiusStepsKm []float64 `json:"radiusStepsKm"`
	// MinCandidates is how many places must pass Stage 2 before R stops
	// widening.
	MinCandidates int `json:"minCandidates"`
	// StillOpenMinutes is how long the mode must still be on after the
	// target time, so nobody arrives at closing time.
	StillOpenMinutes int `json:"stillOpenMinutes"`
	// RoadFactor turns straight-line km into a rough travel distance.
	RoadFactor float64 `json:"roadFactor"`
	// MaxResults is how many cards (and map pins) come back.
	MaxResults int `json:"maxResults"`
	// GuestVibe is how post-visit answers correct a vendor mode's energy.
	// Zero fields (an older stored config) mean the defaults.
	GuestVibe GuestVibe `json:"guestVibe"`
	// Learning is learning from behaviour (learning.go), off by default.
	Learning Learning `json:"learning"`
}

// GuestVibe is spec section 10 "Correcting vendor vibe": after MinAnswers
// post-visit answers for a mode, the energy matching uses is
// (1-GuestShare) × the vendor's value + GuestShare × the guest-reported
// value; from StrongAnswers on, StrongGuestShare is used instead.
type GuestVibe struct {
	MinAnswers       int     `json:"minAnswers"`
	StrongAnswers    int     `json:"strongAnswers"`
	GuestShare       float64 `json:"guestShare"`
	StrongGuestShare float64 `json:"strongGuestShare"`
}

// DefaultGuestVibe is the spec's 50/50 after 10 answers, 30/70 after 30.
func DefaultGuestVibe() GuestVibe {
	return GuestVibe{MinAnswers: 10, StrongAnswers: 30, GuestShare: 0.5, StrongGuestShare: 0.7}
}

// withDefaults fills zero fields from DefaultGuestVibe.
func (g GuestVibe) withDefaults() GuestVibe {
	d := DefaultGuestVibe()
	if g.MinAnswers == 0 {
		g.MinAnswers = d.MinAnswers
	}
	if g.StrongAnswers == 0 {
		g.StrongAnswers = d.StrongAnswers
	}
	if g.GuestShare == 0 {
		g.GuestShare = d.GuestShare
	}
	if g.StrongGuestShare == 0 {
		g.StrongGuestShare = d.StrongGuestShare
	}
	return g
}

// validate checks g after zero fields are filled in.
func (g GuestVibe) validate() error {
	g = g.withDefaults()
	if g.MinAnswers < 1 || g.MinAnswers > 1000 {
		return fmt.Errorf("guest answers before the vibe is corrected must be between 1 and 1000")
	}
	if g.StrongAnswers < g.MinAnswers || g.StrongAnswers > 10000 {
		return fmt.Errorf("guest answers for the stronger correction must be at least the first threshold and at most 10000")
	}
	if math.IsNaN(g.GuestShare) || g.GuestShare < 0 || g.GuestShare > 1 ||
		math.IsNaN(g.StrongGuestShare) || g.StrongGuestShare < 0 || g.StrongGuestShare > 1 {
		return fmt.Errorf("guest shares must be between 0%% and 100%%")
	}
	if g.StrongGuestShare < g.GuestShare {
		return fmt.Errorf("the stronger guest share can't be smaller than the first")
	}
	return nil
}

// Energy is the energy matching uses for a mode whose vendor set
// vendorEnergy (1-5), given answers post-visit answers averaging
// avgAnswer (-1 quieter .. +1 livelier). Under MinAnswers it is the
// vendor's own value.
func (g GuestVibe) Energy(vendorEnergy, avgAnswer float64, answers int) float64 {
	g = g.withDefaults()
	guest := domain.GuestEnergy(vendorEnergy, avgAnswer)
	share := 0.0
	switch {
	case answers >= g.StrongAnswers:
		share = g.StrongGuestShare
	case answers >= g.MinAnswers:
		share = g.GuestShare
	}
	return (1-share)*vendorEnergy + share*guest
}

// SettingsKey is the platform_settings key the config is stored under.
const SettingsKey = "matching"

// Defaults are the spec's values.
func Defaults() Config {
	return Config{
		Weights:          Weights{Occasion: 0.35, Vibe: 0.25, Distance: 0.15, Value: 0.15, Quality: 0.10},
		WeatherPoints:    5,
		WeatherEnabled:   true,
		RadiusStepsKm:    []float64{5, 10, 20},
		MinCandidates:    5,
		StillOpenMinutes: 45,
		RoadFactor:       1.3,
		MaxResults:       10,
		GuestVibe:        DefaultGuestVibe(),
		Learning:         DefaultLearning(),
	}
}

// MaxRadiusKm is the widest search radius.
func (c Config) MaxRadiusKm() float64 {
	if len(c.RadiusStepsKm) == 0 {
		return 0
	}
	return c.RadiusStepsKm[len(c.RadiusStepsKm)-1]
}

// Validate checks a config staff want to save. Messages are safe to show.
func (c Config) Validate() error {
	for name, w := range map[string]float64{
		"Occasion fit": c.Weights.Occasion, "Vibe fit": c.Weights.Vibe, "Distance": c.Weights.Distance,
		"Value": c.Weights.Value, "Quality": c.Weights.Quality,
	} {
		if math.IsNaN(w) || w < 0 || w > 1 {
			return fmt.Errorf("%s weight must be between 0 and 1", name)
		}
	}
	if s := c.Weights.Sum(); math.Abs(s-1) > 0.005 {
		return fmt.Errorf("the five weights must add up to 100%% (now %.1f%%)", s*100)
	}
	if math.IsNaN(c.WeatherPoints) || c.WeatherPoints < 0 || c.WeatherPoints > 20 {
		return fmt.Errorf("weather points must be between 0 and 20")
	}
	if len(c.RadiusStepsKm) == 0 || len(c.RadiusStepsKm) > 5 {
		return fmt.Errorf("give 1 to 5 search radius steps")
	}
	for i, r := range c.RadiusStepsKm {
		if math.IsNaN(r) || r < 0.5 || r > 50 {
			return fmt.Errorf("each search radius must be between 0.5 and 50 km")
		}
		if i > 0 && r <= c.RadiusStepsKm[i-1] {
			return fmt.Errorf("search radius steps must get wider, smallest first")
		}
	}
	if c.MinCandidates < 1 || c.MinCandidates > 50 {
		return fmt.Errorf("places needed before widening must be between 1 and 50")
	}
	if c.StillOpenMinutes < 0 || c.StillOpenMinutes > 180 {
		return fmt.Errorf("still-open minutes must be between 0 and 180")
	}
	if math.IsNaN(c.RoadFactor) || c.RoadFactor < 1 || c.RoadFactor > 3 {
		return fmt.Errorf("road factor must be between 1 and 3")
	}
	if c.MaxResults < 1 || c.MaxResults > 30 {
		return fmt.Errorf("results shown must be between 1 and 30")
	}
	if err := c.GuestVibe.validate(); err != nil {
		return err
	}
	if err := c.Learning.validate(); err != nil {
		return err
	}
	return nil
}

// Normalize fills anything missing (an older stored config) from the
// defaults and sorts the radius steps. A config that still doesn't validate
// falls back to the defaults, so matching never runs on broken settings.
func (c Config) Normalize() Config {
	d := Defaults()
	if c.Weights == (Weights{}) {
		c.Weights = d.Weights
	}
	if len(c.RadiusStepsKm) == 0 {
		c.RadiusStepsKm = d.RadiusStepsKm
	}
	c.RadiusStepsKm = append([]float64(nil), c.RadiusStepsKm...)
	sort.Float64s(c.RadiusStepsKm)
	if c.MinCandidates == 0 {
		c.MinCandidates = d.MinCandidates
	}
	if c.RoadFactor == 0 {
		c.RoadFactor = d.RoadFactor
	}
	if c.MaxResults == 0 {
		c.MaxResults = d.MaxResults
	}
	c.GuestVibe = c.GuestVibe.withDefaults()
	c.Learning = c.Learning.withDefaults()
	if c.Validate() != nil {
		return d
	}
	return c
}

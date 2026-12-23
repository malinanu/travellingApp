package matching

import (
	"fmt"
	"math"
	"sort"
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
	if c.Validate() != nil {
		return d
	}
	return c
}

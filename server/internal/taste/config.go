// Package taste is the traveller taste profile and traveller types:
//
//   - Taste profile: per traveller, Core Engine tag slug -> weight, in two
//     layers. Usual is who they usually are: what they told us (their
//     interests) plus what they do, learned slowly and decayed weekly.
//     Mood is what they're into right now: learned fast from the same
//     actions and halving every MoodHalfLifeHours, so one clubbing night
//     doesn't change their beach days.
//   - Dwell time: the phone reports how long the traveller stayed at a
//     saved place (nearby-alert geofence enter to exit). A long stay
//     teaches more than a tap.
//   - Traveller types: travellers with a similar usual taste are grouped
//     by clustering (k-means on the tag vectors), so new types appear on
//     their own as the data changes. Every type has at least MinGroupSize
//     members, so a type never points to a few people.
//   - Heat maps: each type's favourite places, from its members' saves,
//     visits, stays and "would go back" answers. A place is listed only
//     once MinPlaceVisitors different members were there.
//
// Suggestions blend what the traveller likes (TastePoints), what their
// type loves (TypePoints) and what's near (the matching engine's own
// distance part).
//
// Everything is opt-in (users.taste_learning) and switched off as a whole
// until an admin turns it on (Config.Enabled). The tag list is the Core
// Engine tags admins edit (Settings > Core Engine tags); every number here
// is on the admin Traveller types page.
//
// The package has no database or HTTP code.
package taste

import (
	"fmt"
	"math"
)

// SettingsKey is the platform_settings key the config is stored under.
const SettingsKey = "taste"

// Config is everything admins tune. Zero numbers (an older stored config)
// mean the defaults.
type Config struct {
	// Enabled switches learning, grouping and the suggestions blend on.
	Enabled bool `json:"enabled"`

	// InterestWeight is what each interest the traveller picked counts
	// for in their usual taste (0..1).
	InterestWeight float64 `json:"interestWeight"`

	// Steps per action, added to the visited place's tags.
	OpenStep        float64 `json:"openStep"`
	SaveStep        float64 `json:"saveStep"`
	DirectionsStep  float64 `json:"directionsStep"`
	ReservationStep float64 `json:"reservationStep"`
	RedeemStep      float64 `json:"redeemStep"`
	LovedStep       float64 `json:"lovedStep"`    // "would go back", 4-5 stars
	LikedStep       float64 `json:"likedStep"`    // "would go back", fewer stars
	NotForMeStep    float64 `json:"notForMeStep"` // "wouldn't go back" (taken off)
	DwellStep       float64 `json:"dwellStep"`    // a stay of DwellMinMinutes or more

	// Dwell: a stay shorter than DwellMinMinutes teaches nothing; from
	// DwellLongMinutes it counts double; a report over DwellMaxMinutes is
	// dropped (a phone left behind, a missed exit).
	DwellMinMinutes  int `json:"dwellMinMinutes"`
	DwellLongMinutes int `json:"dwellLongMinutes"`
	DwellMaxMinutes  int `json:"dwellMaxMinutes"`

	// MaxUsual caps one tag's learned usual weight at ±MaxUsual;
	// WeeklyDecay is the share it loses each week.
	MaxUsual    float64 `json:"maxUsual"`
	WeeklyDecay float64 `json:"weeklyDecay"`

	// Mood: steps are MoodFactor times the usual ones, capped at
	// ±MaxMood, and halve every MoodHalfLifeHours. MoodShare is mood's
	// share of the taste suggestions use right now.
	MoodFactor        float64 `json:"moodFactor"`
	MaxMood           float64 `json:"maxMood"`
	MoodHalfLifeHours float64 `json:"moodHalfLifeHours"`
	MoodShare         float64 `json:"moodShare"`

	// Grouping. MaxTypes is the most traveller types; fewer are made when
	// there aren't MinGroupSize travellers for each. MinPlaceVisitors is
	// how many different members must have been to a place before it is
	// on their type's heat map; WindowDays is how far back the heat maps
	// read; MaxPlacesPerType caps each heat map; GroupEveryHours is how
	// often the types are worked out again.
	MinGroupSize     int `json:"minGroupSize"`
	MaxTypes         int `json:"maxTypes"`
	MinPlaceVisitors int `json:"minPlaceVisitors"`
	WindowDays       int `json:"windowDays"`
	MaxPlacesPerType int `json:"maxPlacesPerType"`
	GroupEveryHours  int `json:"groupEveryHours"`
	// PerPersonCap caps what one member adds to one place's heat, so one
	// regular can't make a place a type's favourite.
	PerPersonCap float64 `json:"perPersonCap"`

	// Suggestions: points added to a match (out of 100) for taste fit
	// (0..1) and for how much the traveller's type loves the place
	// (0..1). A place the type loves at least ReasonMinScore gets the
	// "Loved by travellers like you" chip.
	TastePoints    float64 `json:"tastePoints"`
	TypePoints     float64 `json:"typePoints"`
	ReasonMinScore float64 `json:"reasonMinScore"`
}

// Defaults: off, small steps, mood fades in two days, groups of at least
// 20 and places seen by at least 5 different members.
func Defaults() Config {
	return Config{
		InterestWeight: 0.5,
		OpenStep:       0.01, SaveStep: 0.04, DirectionsStep: 0.03, ReservationStep: 0.06, RedeemStep: 0.06,
		LovedStep: 0.08, LikedStep: 0.04, NotForMeStep: 0.08, DwellStep: 0.05,
		DwellMinMinutes: 20, DwellLongMinutes: 90, DwellMaxMinutes: 720,
		MaxUsual: 1, WeeklyDecay: 0.05,
		MoodFactor: 3, MaxMood: 0.6, MoodHalfLifeHours: 48, MoodShare: 0.3,
		MinGroupSize: 20, MaxTypes: 12, MinPlaceVisitors: 5, WindowDays: 90, MaxPlacesPerType: 300,
		GroupEveryHours: 24, PerPersonCap: 0.5,
		TastePoints: 4, TypePoints: 6, ReasonMinScore: 0.5,
	}
}

// WithDefaults fills zero numbers from Defaults.
func (c Config) WithDefaults() Config {
	d := Defaults()
	for _, f := range []struct{ v, d *float64 }{
		{&c.InterestWeight, &d.InterestWeight}, {&c.OpenStep, &d.OpenStep}, {&c.SaveStep, &d.SaveStep},
		{&c.DirectionsStep, &d.DirectionsStep}, {&c.ReservationStep, &d.ReservationStep}, {&c.RedeemStep, &d.RedeemStep},
		{&c.LovedStep, &d.LovedStep}, {&c.LikedStep, &d.LikedStep}, {&c.NotForMeStep, &d.NotForMeStep},
		{&c.DwellStep, &d.DwellStep}, {&c.MaxUsual, &d.MaxUsual}, {&c.WeeklyDecay, &d.WeeklyDecay},
		{&c.MoodFactor, &d.MoodFactor}, {&c.MaxMood, &d.MaxMood}, {&c.MoodHalfLifeHours, &d.MoodHalfLifeHours},
		{&c.MoodShare, &d.MoodShare}, {&c.PerPersonCap, &d.PerPersonCap}, {&c.TastePoints, &d.TastePoints},
		{&c.TypePoints, &d.TypePoints}, {&c.ReasonMinScore, &d.ReasonMinScore},
	} {
		if *f.v == 0 {
			*f.v = *f.d
		}
	}
	for _, f := range []struct{ v, d *int }{
		{&c.DwellMinMinutes, &d.DwellMinMinutes}, {&c.DwellLongMinutes, &d.DwellLongMinutes},
		{&c.DwellMaxMinutes, &d.DwellMaxMinutes}, {&c.MinGroupSize, &d.MinGroupSize}, {&c.MaxTypes, &d.MaxTypes},
		{&c.MinPlaceVisitors, &d.MinPlaceVisitors}, {&c.WindowDays, &d.WindowDays},
		{&c.MaxPlacesPerType, &d.MaxPlacesPerType}, {&c.GroupEveryHours, &d.GroupEveryHours},
	} {
		if *f.v == 0 {
			*f.v = *f.d
		}
	}
	return c
}

// Validate checks a config admins want to save (zero numbers count as
// their defaults). Messages are safe to show.
func (c Config) Validate() error {
	c = c.WithDefaults()
	between := func(v, lo, hi float64) bool { return !math.IsNaN(v) && v >= lo && v <= hi }
	if !between(c.InterestWeight, 0, 1) {
		return fmt.Errorf("the weight of a picked interest must be between 0 and 1")
	}
	for _, s := range []float64{c.OpenStep, c.SaveStep, c.DirectionsStep, c.ReservationStep, c.RedeemStep,
		c.LovedStep, c.LikedStep, c.NotForMeStep, c.DwellStep} {
		if !between(s, 0, 0.5) {
			return fmt.Errorf("learning steps must be between 0 and 0.5")
		}
	}
	if c.DwellMinMinutes < 1 || c.DwellMinMinutes > 600 {
		return fmt.Errorf("the shortest stay that counts must be between 1 and 600 minutes")
	}
	if c.DwellLongMinutes < c.DwellMinMinutes || c.DwellLongMinutes > 1440 {
		return fmt.Errorf("a long stay must be at least the shortest stay that counts, and at most 1440 minutes")
	}
	if c.DwellMaxMinutes < c.DwellLongMinutes || c.DwellMaxMinutes > 2880 {
		return fmt.Errorf("the longest stay accepted must be at least a long stay, and at most 2880 minutes")
	}
	if !between(c.MaxUsual, 0.05, 2) {
		return fmt.Errorf("the cap on a learned tag must be between 0.05 and 2")
	}
	if !between(c.WeeklyDecay, 0, 1) {
		return fmt.Errorf("weekly decay must be between 0%% and 100%%")
	}
	if !between(c.MoodFactor, 0, 20) {
		return fmt.Errorf("how much faster mood learns must be between 0 and 20 times")
	}
	if !between(c.MaxMood, 0.05, 2) {
		return fmt.Errorf("the cap on a mood tag must be between 0.05 and 2")
	}
	if !between(c.MoodHalfLifeHours, 1, 24*30) {
		return fmt.Errorf("mood half-life must be between 1 hour and 30 days")
	}
	if !between(c.MoodShare, 0, 1) {
		return fmt.Errorf("mood's share must be between 0%% and 100%%")
	}
	if c.MinGroupSize < 5 || c.MinGroupSize > 100000 {
		return fmt.Errorf("the smallest traveller type must have at least 5 members (and at most 100000)")
	}
	if c.MaxTypes < 2 || c.MaxTypes > 50 {
		return fmt.Errorf("the most traveller types must be between 2 and 50")
	}
	if c.MinPlaceVisitors < 3 || c.MinPlaceVisitors > c.MinGroupSize {
		return fmt.Errorf("members who must have been to a place must be at least 3 and at most the smallest type")
	}
	if c.WindowDays < 7 || c.WindowDays > 400 {
		return fmt.Errorf("heat maps must read between 7 and 400 days back")
	}
	if c.MaxPlacesPerType < 10 || c.MaxPlacesPerType > 5000 {
		return fmt.Errorf("places per heat map must be between 10 and 5000")
	}
	if c.GroupEveryHours < 1 || c.GroupEveryHours > 24*14 {
		return fmt.Errorf("grouping must run between every hour and every 14 days")
	}
	if !between(c.PerPersonCap, 0.05, 10) {
		return fmt.Errorf("one member's share of a place must be between 0.05 and 10")
	}
	if !between(c.TastePoints, 0, 20) || !between(c.TypePoints, 0, 20) {
		return fmt.Errorf("points for taste and for traveller type must be between 0 and 20")
	}
	if !between(c.ReasonMinScore, 0.05, 1) {
		return fmt.Errorf("the score for the \"travellers like you\" chip must be between 0.05 and 1")
	}
	return nil
}

// Normalize fills defaults; a stored config that still doesn't validate
// falls back to the defaults (switched off), so nothing runs on broken
// settings.
func (c Config) Normalize() Config {
	c = c.WithDefaults()
	if c.Validate() != nil {
		return Defaults()
	}
	return c
}

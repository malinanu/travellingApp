package matching

// Learning from behaviour (Matching & Onboarding Spec section 7 step 6 and
// section 10, the "LATER" items of Core engine 8/9): affinity updates per
// action, slider drift, weekly decay and the personal occasion order.
//
// It is meant to be switched on about four weeks after launch, once there
// is data, so it ships switched OFF (Learning.Enabled false) and with
// conservative rates, all editable on the admin matching settings. While it
// is off nothing learned is used: matching reads only the onboarding
// profile, and the engine_learning job doesn't consume events (so turning it
// on later learns from the events logged since launch).
//
// The spec text isn't in the repo, so this is a documented version:
//
//   - Affinity per action: each save, directions tap, reservation, QR
//     redeem and post-visit answer moves the user's learned affinity for the
//     place's tags by a small step (negative for "wouldn't go back"),
//     clamped to ±MaxLearned. Onboarding affinity is never changed; matching
//     adds the learned delta and clamps the sum to 0..1.
//   - Slider drift: a visit the user liked (a QR redeem, or "would go back")
//     moves their energy / style / crowd SliderRate of the way towards the
//     visited mode's values, the total drift capped at ±MaxSliderDrift.
//   - Weekly decay: once a week every learned value (affinity, drift and
//     occasion picks) shrinks by WeeklyDecay, so old behaviour fades.
//   - Personal occasion order: occasion chips the user picks are counted per
//     time block; occasions picked at least OccasionMinPicks times in the
//     current block move to the front of the predicted order, most picked
//     first. Only predicted occasions are reordered, never added.

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// Learning tunes learning from behaviour. Zero rates (an older stored
// config) mean the defaults; Enabled has no default but off.
type Learning struct {
	Enabled bool `json:"enabled"`
	// Affinity steps per action, added to the place's tags.
	SaveStep        float64 `json:"saveStep"`
	DirectionsStep  float64 `json:"directionsStep"`
	ReservationStep float64 `json:"reservationStep"`
	RedeemStep      float64 `json:"redeemStep"`
	// LovedStep: "would go back" with 4-5 stars; LikedStep: "would go
	// back" otherwise; NotForMeStep: "wouldn't go back" (taken off).
	LovedStep    float64 `json:"lovedStep"`
	LikedStep    float64 `json:"likedStep"`
	NotForMeStep float64 `json:"notForMeStep"`
	// MaxLearned caps one tag's learned affinity at ±MaxLearned.
	MaxLearned float64 `json:"maxLearned"`
	// SliderRate is the share of the distance to a liked mode's slider
	// value one visit moves the user's slider; MaxSliderDrift caps the
	// total drift from the onboarding value.
	SliderRate     float64 `json:"sliderRate"`
	MaxSliderDrift float64 `json:"maxSliderDrift"`
	// WeeklyDecay is the share every learned value loses each week.
	WeeklyDecay float64 `json:"weeklyDecay"`
	// OccasionMinPicks is how many picks of an occasion in a time block
	// before it moves up the user's order there.
	OccasionMinPicks int `json:"occasionMinPicks"`
}

// DefaultLearning is off, with small steps: about 10 saves of a tag add as
// much as one onboarding photo tile (0.25).
func DefaultLearning() Learning {
	return Learning{
		SaveStep: 0.03, DirectionsStep: 0.02, ReservationStep: 0.05, RedeemStep: 0.05,
		LovedStep: 0.08, LikedStep: 0.04, NotForMeStep: 0.08,
		MaxLearned: 0.5, SliderRate: 0.05, MaxSliderDrift: 0.5, WeeklyDecay: 0.1, OccasionMinPicks: 3,
	}
}

func (l Learning) withDefaults() Learning {
	d := DefaultLearning()
	for _, f := range []struct{ v, d *float64 }{
		{&l.SaveStep, &d.SaveStep}, {&l.DirectionsStep, &d.DirectionsStep}, {&l.ReservationStep, &d.ReservationStep},
		{&l.RedeemStep, &d.RedeemStep}, {&l.LovedStep, &d.LovedStep}, {&l.LikedStep, &d.LikedStep},
		{&l.NotForMeStep, &d.NotForMeStep}, {&l.MaxLearned, &d.MaxLearned}, {&l.SliderRate, &d.SliderRate},
		{&l.MaxSliderDrift, &d.MaxSliderDrift}, {&l.WeeklyDecay, &d.WeeklyDecay},
	} {
		if *f.v == 0 {
			*f.v = *f.d
		}
	}
	if l.OccasionMinPicks == 0 {
		l.OccasionMinPicks = d.OccasionMinPicks
	}
	return l
}

func (l Learning) validate() error {
	l = l.withDefaults()
	for _, s := range []float64{l.SaveStep, l.DirectionsStep, l.ReservationStep, l.RedeemStep, l.LovedStep, l.LikedStep, l.NotForMeStep} {
		if math.IsNaN(s) || s < 0 || s > 0.25 {
			return fmt.Errorf("learning steps must be between 0 and 0.25")
		}
	}
	if math.IsNaN(l.MaxLearned) || l.MaxLearned <= 0 || l.MaxLearned > 1 {
		return fmt.Errorf("the learned affinity cap must be above 0 and at most 1")
	}
	if math.IsNaN(l.SliderRate) || l.SliderRate < 0 || l.SliderRate > 0.5 {
		return fmt.Errorf("slider drift per visit must be between 0%% and 50%%")
	}
	if math.IsNaN(l.MaxSliderDrift) || l.MaxSliderDrift < 0 || l.MaxSliderDrift > 2 {
		return fmt.Errorf("the slider drift cap must be between 0 and 2")
	}
	if math.IsNaN(l.WeeklyDecay) || l.WeeklyDecay < 0 || l.WeeklyDecay > 1 {
		return fmt.Errorf("weekly decay must be between 0%% and 100%%")
	}
	if l.OccasionMinPicks < 1 || l.OccasionMinPicks > 100 {
		return fmt.Errorf("occasion picks before reordering must be between 1 and 100")
	}
	return nil
}

// Learning-relevant actions (the engine event kinds the job learns from).
const (
	ActionSave        = "save"
	ActionDirections  = "directions_tap"
	ActionReservation = "reservation"
	ActionRedeem      = "qr_redeem"
)

// Step is the affinity step for an action (0 for one that teaches
// nothing).
func (l Learning) Step(action string) float64 {
	l = l.withDefaults()
	switch action {
	case ActionSave:
		return l.SaveStep
	case ActionDirections:
		return l.DirectionsStep
	case ActionReservation:
		return l.ReservationStep
	case ActionRedeem:
		return l.RedeemStep
	}
	return 0
}

// FeedbackStep is the affinity step for a post-visit answer.
func (l Learning) FeedbackStep(wouldReturn bool, rating int) float64 {
	l = l.withDefaults()
	switch {
	case !wouldReturn:
		return -l.NotForMeStep
	case rating >= 4:
		return l.LovedStep
	}
	return l.LikedStep
}

// AddAffinity adds step to each of tags in learned, clamped to ±MaxLearned.
func (l Learning) AddAffinity(learned map[string]float64, tags []string, step float64) {
	l = l.withDefaults()
	for _, t := range tags {
		v := learned[t] + step
		learned[t] = round4(math.Max(-l.MaxLearned, math.Min(l.MaxLearned, v)))
	}
}

// Drift moves the drift of one slider for a liked visit: the user's
// current value (onboarding + drift) goes SliderRate of the way to the
// mode's value, the total drift capped at ±MaxSliderDrift.
func (l Learning) Drift(onboarding, drift, modeValue float64) float64 {
	l = l.withDefaults()
	current := onboarding + drift
	d := drift + l.SliderRate*(modeValue-current)
	return round4(math.Max(-l.MaxSliderDrift, math.Min(l.MaxSliderDrift, d)))
}

// Decay shrinks every value by WeeklyDecay once, dropping ones that have
// become negligible (under 0.01).
func (l Learning) Decay(values map[string]float64) map[string]float64 {
	l = l.withDefaults()
	out := map[string]float64{}
	for k, v := range values {
		if nv := round4(v * (1 - l.WeeklyDecay)); math.Abs(nv) >= 0.01 {
			out[k] = nv
		}
	}
	return out
}

// PersonalOccasionOrder reorders predicted: occasions picked at least
// OccasionMinPicks times (picks, for the current time block) first, most
// picked first; the rest keep their order. Nothing is added.
func (l Learning) PersonalOccasionOrder(predicted []string, picks map[string]float64) []string {
	l = l.withDefaults()
	if len(picks) == 0 || len(predicted) < 2 {
		return predicted
	}
	min := float64(l.OccasionMinPicks)
	out := append([]string(nil), predicted...)
	rank := func(o string) float64 {
		if n := picks[o]; n >= min {
			return n
		}
		return 0
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) > rank(out[j]) })
	return out
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

// withLearning is the profile matching uses: with learning off, the
// onboarding profile alone; with it on, learned affinity, slider drift and
// occasion picks too. Applied once per profile.
func (p Profile) withLearning(l Learning) Profile {
	if p.learningApplied {
		return p
	}
	p.learningApplied = true
	if !l.Enabled {
		p.LearnedAffinity, p.SliderDrift, p.OccasionPicks = nil, nil, nil
		return p
	}
	l = l.withDefaults()
	clamp := func(onboarding, drift float64) float64 {
		drift = math.Max(-l.MaxSliderDrift, math.Min(l.MaxSliderDrift, drift))
		return math.Max(1, math.Min(5, onboarding+drift))
	}
	p.Energy = clamp(p.Energy, p.SliderDrift["energy"])
	p.Style = clamp(p.Style, p.SliderDrift["style"])
	p.Crowd = clamp(p.Crowd, p.SliderDrift["crowd"])
	return p
}

// LearnedProfile is what learning reads and writes for one user: the
// onboarding sliders (read only) and the learned values.
type LearnedProfile struct {
	Energy, Style, Crowd float64
	Affinity             map[string]float64
	Sliders              map[string]float64
	OccasionPicks        map[string]map[string]float64
}

// LearnEvent is one engine event as learning sees it.
type LearnEvent struct {
	Kind string
	At   time.Time
	// Tags are the visited mode's occasions and vibe tags (or the place's
	// known taxonomy tags with no mode).
	Tags []string
	// ModeSliders are the mode's energy / style / crowd (nil with no mode).
	ModeSliders map[string]float64
	Data        map[string]any
}

// appOccasions maps the app's occasion chip ids to the engine's, for
// chip_change events that carry only the app's id.
var appOccasions = map[string]string{
	"drinks_friends": "occ_drinks",
	"dinner_date":    "occ_date_night",
	"family_dinner":  "occ_family_meal",
	"coffee_work":    "occ_work_cafe",
	"live_music":     "occ_live_music",
	"explore":        "occ_activity",
}

// chipOccasion is the engine occasion a chip_change picked, or "".
func chipOccasion(data map[string]any) string {
	for _, k := range []string{"occasion", "to"} {
		v, _ := data[k].(string)
		if taxonomy.Kind(v) == taxonomy.KindOccasion {
			return v
		}
		if id, ok := appOccasions[v]; ok {
			return id
		}
	}
	return ""
}

// Learn applies one event to p.
func (l Learning) Learn(p *LearnedProfile, e LearnEvent) {
	l = l.withDefaults()
	if p.Affinity == nil {
		p.Affinity = map[string]float64{}
	}
	if p.Sliders == nil {
		p.Sliders = map[string]float64{}
	}
	if p.OccasionPicks == nil {
		p.OccasionPicks = map[string]map[string]float64{}
	}
	liked := false
	switch e.Kind {
	case ActionSave, ActionDirections, ActionReservation:
		l.AddAffinity(p.Affinity, e.Tags, l.Step(e.Kind))
	case ActionRedeem:
		l.AddAffinity(p.Affinity, e.Tags, l.Step(e.Kind))
		liked = true
	case "feedback_submitted":
		wouldReturn, _ := e.Data["wouldReturn"].(bool)
		rating := 0
		if r, ok := e.Data["rating"].(float64); ok {
			rating = int(r)
		}
		l.AddAffinity(p.Affinity, e.Tags, l.FeedbackStep(wouldReturn, rating))
		liked = wouldReturn
	case "chip_change":
		if occ := chipOccasion(e.Data); occ != "" {
			block := taxonomy.TimeBlockAt(e.At)
			if p.OccasionPicks[block] == nil {
				p.OccasionPicks[block] = map[string]float64{}
			}
			p.OccasionPicks[block][occ]++
		}
	}
	if liked && len(e.ModeSliders) > 0 {
		for slider, onboarding := range map[string]float64{"energy": p.Energy, "style": p.Style, "crowd": p.Crowd} {
			if v, ok := e.ModeSliders[slider]; ok && v >= 1 && v <= 5 {
				p.Sliders[slider] = l.Drift(onboarding, p.Sliders[slider], v)
			}
		}
	}
}

// DecayProfile is one week's decay of everything learned.
func (l Learning) DecayProfile(p *LearnedProfile) {
	p.Affinity = l.Decay(p.Affinity)
	p.Sliders = l.Decay(p.Sliders)
	for block, picks := range p.OccasionPicks {
		if d := l.Decay(picks); len(d) > 0 {
			p.OccasionPicks[block] = d
		} else {
			delete(p.OccasionPicks, block)
		}
	}
}

// LearnKinds are the engine event kinds learning reads.
var LearnKinds = []string{ActionSave, ActionDirections, ActionReservation, ActionRedeem, "feedback_submitted", "chip_change"}

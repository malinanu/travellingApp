package taste

import (
	"math"
	"sort"
	"time"
)

// Event kinds the taste profile learns from. They are the engine event
// kinds (domain.Engine*), spelled out here so the package stays free of
// the rest of the server.
const (
	KindOpen        = "open_vendor"
	KindSave        = "save"
	KindDirections  = "directions_tap"
	KindReservation = "reservation"
	KindRedeem      = "qr_redeem"
	KindFeedback    = "feedback_submitted"
	KindDwell       = "dwell"
)

// LearnKinds are the event kinds the taste job reads.
var LearnKinds = []string{KindOpen, KindSave, KindDirections, KindReservation, KindRedeem, KindFeedback, KindDwell}

// Event is one action of a traveller at a place: its kind, when, the
// place's tags (Core Engine tag slugs) and the event's data (feedback's
// wouldReturn and rating; dwell's minutes).
type Event struct {
	Kind string
	At   time.Time
	Tags []string
	Data map[string]any
}

// Profile is one traveller's learned taste. Usual and Mood are tag slug ->
// learned weight (negative for "not for me"); MoodAt is when Mood was last
// brought up to date (its decay is worked out from there).
type Profile struct {
	Usual  map[string]float64
	Mood   map[string]float64
	MoodAt time.Time
}

// Step is how much one event teaches: the usual-layer step for its kind
// (negative for "wouldn't go back"), 0 for an event that teaches nothing
// (a short or broken stay, an unknown kind).
func (c Config) Step(e Event) float64 {
	c = c.WithDefaults()
	switch e.Kind {
	case KindOpen:
		return c.OpenStep
	case KindSave:
		return c.SaveStep
	case KindDirections:
		return c.DirectionsStep
	case KindReservation:
		return c.ReservationStep
	case KindRedeem:
		return c.RedeemStep
	case KindFeedback:
		wouldReturn, _ := e.Data["wouldReturn"].(bool)
		rating := 0
		if r, ok := num(e.Data["rating"]); ok {
			rating = int(r)
		}
		switch {
		case !wouldReturn:
			return -c.NotForMeStep
		case rating >= 4:
			return c.LovedStep
		default:
			return c.LikedStep
		}
	case KindDwell:
		m, ok := num(e.Data["minutes"])
		if !ok || m < float64(c.DwellMinMinutes) || m > float64(c.DwellMaxMinutes) {
			return 0
		}
		if m >= float64(c.DwellLongMinutes) {
			return 2 * c.DwellStep
		}
		return c.DwellStep
	}
	return 0
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// Learn adds one event to the profile: a small step to the usual layer
// and a MoodFactor times bigger one to the mood layer, after the mood
// has faded to the event's time. Events older than MoodAt still teach the
// usual layer but not the mood (they are not "right now").
func (c Config) Learn(p *Profile, e Event) {
	c = c.WithDefaults()
	step := c.Step(e)
	if step == 0 || len(e.Tags) == 0 {
		return
	}
	if p.Usual == nil {
		p.Usual = map[string]float64{}
	}
	if p.Mood == nil {
		p.Mood = map[string]float64{}
	}
	for _, t := range uniq(e.Tags) {
		p.Usual[t] = clamp(p.Usual[t]+step, c.MaxUsual)
	}
	if !p.MoodAt.IsZero() && e.At.Before(p.MoodAt) {
		return
	}
	c.FadeMood(p, e.At)
	for _, t := range uniq(e.Tags) {
		p.Mood[t] = clamp(p.Mood[t]+step*c.MoodFactor, c.MaxMood)
	}
}

// FadeMood brings the mood layer to time at: every value halves every
// MoodHalfLifeHours since MoodAt; values that have faded out are dropped.
func (c Config) FadeMood(p *Profile, at time.Time) {
	c = c.WithDefaults()
	if p.MoodAt.IsZero() || at.Before(p.MoodAt) {
		if p.MoodAt.IsZero() {
			p.MoodAt = at
		}
		return
	}
	hours := at.Sub(p.MoodAt).Hours()
	f := math.Pow(0.5, hours/c.MoodHalfLifeHours)
	for k, v := range p.Mood {
		if nv := round4(v * f); math.Abs(nv) >= 0.01 {
			p.Mood[k] = nv
		} else {
			delete(p.Mood, k)
		}
	}
	p.MoodAt = at
}

// DecayWeekly shrinks the usual layer by WeeklyDecay once, dropping values
// that have become negligible.
func (c Config) DecayWeekly(p *Profile) {
	c = c.WithDefaults()
	for k, v := range p.Usual {
		if nv := round4(v * (1 - c.WeeklyDecay)); math.Abs(nv) >= 0.01 {
			p.Usual[k] = nv
		} else {
			delete(p.Usual, k)
		}
	}
}

// Usual is who the traveller usually is: each picked interest counts
// InterestWeight, plus what was learned, clamped to 0..1. Only active tags
// (when active is non-nil) are kept, so a retired tag drops out.
func (c Config) Usual(interests []string, p Profile, active map[string]bool) map[string]float64 {
	c = c.WithDefaults()
	out := map[string]float64{}
	for _, t := range uniq(interests) {
		out[t] += c.InterestWeight
	}
	for t, v := range p.Usual {
		out[t] += v
	}
	return keep(out, active)
}

// Now is the taste suggestions use right now: the usual taste blended
// with the mood (faded to now) by MoodShare.
func (c Config) Now(interests []string, p Profile, active map[string]bool, now time.Time) map[string]float64 {
	c = c.WithDefaults()
	usual := c.Usual(interests, p, active)
	mood := Profile{Mood: copyMap(p.Mood), MoodAt: p.MoodAt}
	c.FadeMood(&mood, now)
	if len(mood.Mood) == 0 {
		return usual
	}
	out := map[string]float64{}
	for t, v := range usual {
		out[t] = (1 - c.MoodShare) * v
	}
	for t, v := range mood.Mood {
		// Mood is on a 0..MaxMood scale; bring it to 0..1 like usual.
		out[t] += c.MoodShare * (v / c.MaxMood)
	}
	return keep(out, active)
}

// Fit is how well a place's tags fit a taste (0..1): the mean of its three
// best-fitting tags, so a place with many tags isn't favoured or punished.
func Fit(taste map[string]float64, placeTags []string) float64 {
	if len(taste) == 0 || len(placeTags) == 0 {
		return 0
	}
	var vs []float64
	for _, t := range uniq(placeTags) {
		vs = append(vs, taste[t])
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(vs)))
	if len(vs) > 3 {
		vs = vs[:3]
	}
	var sum float64
	for _, v := range vs {
		sum += v
	}
	return round4(math.Max(0, math.Min(1, sum/float64(len(vs)))))
}

// Top is the n strongest positive tags of a taste, strongest first (ties
// by slug), for showing the traveller what was learned.
func Top(taste map[string]float64, n int) []string {
	type kv struct {
		k string
		v float64
	}
	var all []kv
	for k, v := range taste {
		if v > 0.005 {
			all = append(all, kv{k, v})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].v != all[j].v {
			return all[i].v > all[j].v
		}
		return all[i].k < all[j].k
	})
	if len(all) > n {
		all = all[:n]
	}
	out := make([]string, len(all))
	for i, e := range all {
		out[i] = e.k
	}
	return out
}

func keep(m map[string]float64, active map[string]bool) map[string]float64 {
	for t, v := range m {
		if active != nil && !active[t] {
			delete(m, t)
			continue
		}
		v = round4(math.Max(0, math.Min(1, v)))
		if v == 0 {
			delete(m, t)
		} else {
			m[t] = v
		}
	}
	return m
}

func clamp(v, max float64) float64 { return round4(math.Max(-max, math.Min(max, v))) }

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func uniq(ss []string) []string {
	seen := map[string]bool{}
	out := ss[:0:0]
	for _, s := range ss {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func copyMap(m map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

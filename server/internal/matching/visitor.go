package matching

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// Visitor scoring: points added on top of Stage 3's match % when, and only
// when, the request carries a trip. Each weight is the most points its part
// can add or take off.
type VisitorWeights struct {
	// Highlight is added for a must-see place (visit.highlight).
	Highlight float64 `json:"highlight"`
	// BestTime: the slot is the place's best time (full points), next to
	// it (a quarter), or clearly not (minus half). "any" or none is 0.
	BestTime float64 `json:"bestTime"`
	// VisitLength is taken off, in proportion, when the visit needs more
	// time than the slot has (a 3-hour hike in a 1-hour slot).
	VisitLength float64 `json:"visitLength"`
	// Season: added in the place's best months, taken off outside them.
	Season float64 `json:"season"`
	// Interest is added when the place carries a tag of the trip's
	// interests.
	Interest float64 `json:"interest"`
	// Avoid is taken off when the place carries a tag the trip avoids.
	Avoid float64 `json:"avoid"`
	// NoRepeat is taken off when the place's main occasion was already
	// picked earlier the same day (two temples in a row).
	NoRepeat float64 `json:"noRepeat"`
	// DistanceFromBase is added for places near the day's base, halving
	// every DistanceHalfLifeKm.
	DistanceFromBase float64 `json:"distanceFromBase"`
	// Picked is added when the place shares a tag with the places the
	// traveller picked on this trip (TripContext.PickedTags).
	Picked float64 `json:"picked"`
}

// VisitorParts shows what visitor scoring did to one result.
type VisitorParts struct {
	Highlight        float64 `json:"highlight"`
	BestTime         float64 `json:"bestTime"`
	VisitLength      float64 `json:"visitLength"`
	Season           float64 `json:"season"`
	Interest         float64 `json:"interest"`
	Avoid            float64 `json:"avoid"`
	NoRepeat         float64 `json:"noRepeat"`
	DistanceFromBase float64 `json:"distanceFromBase"`
	Picked           float64 `json:"picked"`
	// Points is the total added to the match % (before the 0–100 clamp).
	Points float64 `json:"points"`
	// BaseMatchPercent is the locals' match % before visitor points.
	BaseMatchPercent int `json:"baseMatchPercent"`
}

// Best-time words (visit.bestTime) in the order of the day; next to each
// other counts as a near fit.
var bestTimeOrder = []string{"early", "morning", "afternoon", "sunset", "evening"}

// bestTimeFor is the best-time word a time block counts as.
var bestTimeFor = map[string]string{
	"tb_early":     "early",
	"tb_morning":   "morning",
	"tb_midday":    "afternoon",
	"tb_afternoon": "afternoon",
	"tb_sunset":    "sunset",
	"tb_evening":   "evening",
	"tb_late":      "evening",
}

// BestTimeFit is how well a place's best time suits a target time: 1 the
// same, 0.25 next to it, 0 for any or none, -0.5 otherwise.
func BestTimeFit(bestTime string, at time.Time) float64 {
	if bestTime == "" || bestTime == "any" {
		return 0
	}
	want := slices.Index(bestTimeOrder, bestTime)
	have := slices.Index(bestTimeOrder, bestTimeFor[taxonomy.TimeBlockAt(at)])
	switch {
	case want < 0 || have < 0:
		return 0
	case want == have:
		return 1
	case want-have == 1 || have-want == 1:
		return 0.25
	}
	return -0.5
}

// score adds visitor points to results (index-aligned with passed, the
// Stage 2 survivors they were scored from). It runs inside Run before the
// sort, so the order and labels take the points into account.
func (tc *TripContext) score(results []Result, passed []Active, m Moment) {
	if tc == nil || tc.Disabled {
		return
	}
	interest := InterestTags(tc.Interests)
	w := tc.Weights
	month := int(tc.Date.In(taxonomy.Colombo()).Month())
	if tc.Date.IsZero() {
		month = int(m.TargetTime.In(taxonomy.Colombo()).Month())
	}
	for i := range results {
		if i >= len(passed) {
			break
		}
		a := passed[i]
		v := PlaceVisit{}
		if a.Visit != nil {
			v = *a.Visit
		}
		tags := append(tagsOf(a, m), v.Occasions...)
		vp := VisitorParts{BaseMatchPercent: results[i].MatchPercent}

		if v.Highlight {
			vp.Highlight = w.Highlight
		}
		vp.BestTime = w.BestTime * BestTimeFit(v.BestTime, m.TargetTime)
		if v.VisitMinutes > 0 && tc.SlotMinutes > 0 && v.VisitMinutes > tc.SlotMinutes {
			over := float64(v.VisitMinutes-tc.SlotMinutes) / float64(tc.SlotMinutes)
			vp.VisitLength = -w.VisitLength * math.Min(1, over)
		}
		if len(v.BestMonths) > 0 {
			if slices.Contains(v.BestMonths, month) {
				vp.Season = w.Season
			} else {
				vp.Season = -w.Season
			}
		}
		if slices.ContainsFunc(tags, func(t string) bool { return slices.Contains(interest, t) }) {
			vp.Interest = w.Interest
		}
		if slices.ContainsFunc(tags, func(t string) bool { return slices.Contains(tc.AvoidTags, t) }) {
			vp.Avoid = -w.Avoid
		}
		if main := mainOccasion(a); main != "" && slices.Contains(tc.UsedOccasions, main) {
			vp.NoRepeat = -w.NoRepeat
		}
		if half := tc.DistanceHalfLifeKm; half > 0 {
			vp.DistanceFromBase = w.DistanceFromBase * math.Pow(0.5, a.DistanceKm/half)
		}

		if slices.ContainsFunc(tags, func(t string) bool { return slices.Contains(tc.PickedTags, t) }) {
			vp.Picked = w.Picked
		}

		vp.Points = vp.Highlight + vp.BestTime + vp.VisitLength + vp.Season + vp.Interest + vp.Avoid + vp.NoRepeat + vp.DistanceFromBase + vp.Picked
		pct := int(math.Round(float64(results[i].MatchPercent) + vp.Points))
		results[i].MatchPercent = max(0, min(100, pct))
		results[i].Visitor = &vp
	}
}

// mainOccasion is what a place mostly is for a visitor: its first visit
// occasion, else its active mode's first occasion.
func mainOccasion(a Active) string {
	if a.Visit != nil && len(a.Visit.Occasions) > 0 {
		return a.Visit.Occasions[0]
	}
	if len(a.Mode.Occasions) > 0 {
		return a.Mode.Occasions[0]
	}
	return ""
}

// mainOccasionOf is mainOccasion for a picked result, for the planner.
func mainOccasionOf(c *Candidate, r Result) string {
	if c != nil && c.Visit != nil && len(c.Visit.Occasions) > 0 {
		return c.Visit.Occasions[0]
	}
	if len(r.Mode.Occasions) > 0 {
		return r.Mode.Occasions[0]
	}
	return ""
}

// pickTagOK: the tags a pick teaches the planner. Visitor occasions and
// outings, vibes, cuisines and values; not meals (every restaurant is a
// dinner place) or facts (parking says little about taste).
func pickTagOK(id string) bool {
	if varietyOccasion(id) {
		return true
	}
	switch taxonomy.Kind(id) {
	case taxonomy.KindVibe, taxonomy.KindCuisine, taxonomy.KindValue:
		return true
	}
	return false
}

// CandidateTags are a place's lasting tags as pickTagOK counts them: its
// visit occasions, every mode's occasions and vibes (or the fallback
// mode's), cuisines and values. When staff set the place's own visit
// occasions, the fallback mode's guessed visitor occasions for its category
// are left out: the place's own data is the more precise, and the guesses
// would make every attraction share heritage and sightseeing tags (a picked
// market stall would then boost every temple).
func CandidateTags(c Candidate) []string {
	var all []string
	ownVisit := c.Visit != nil && len(c.Visit.Occasions) > 0
	if c.Visit != nil {
		all = append(all, c.Visit.Occasions...)
	}
	for _, m := range c.Modes {
		all = append(all, m.Occasions...)
		all = append(all, m.VibeTags...)
	}
	if c.Fallback != nil {
		for _, o := range c.Fallback.Occasions {
			if ownVisit && visitorFallbackOccasion(o) {
				continue
			}
			all = append(all, o)
		}
		all = append(all, c.Fallback.VibeTags...)
	}
	all = append(all, c.Cuisines...)
	all = append(all, c.Values...)
	out := []string{}
	for _, t := range all {
		if pickTagOK(t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// TopPickedTags are the n tags most of the picked places share (each place
// counts a tag once), most shared first, ties by name. Places are given
// as their CandidateTags.
func TopPickedTags(picked [][]string, n int) []string {
	if n <= 0 {
		return nil
	}
	count := map[string]int{}
	for _, tags := range picked {
		seen := map[string]bool{}
		for _, t := range tags {
			if !seen[t] {
				seen[t] = true
				count[t]++
			}
		}
	}
	out := make([]string, 0, len(count))
	for t := range count {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b string) int {
		if count[a] != count[b] {
			return count[b] - count[a]
		}
		return strings.Compare(a, b)
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

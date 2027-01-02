package matching

import "math"

// Reason kinds, in the spec's priority order for the reason chips (section
// 8, "Labels, order and reasons"). The wording is chosen when the card is
// built; a result carries every reason it qualifies for, best first.
const (
	ReasonMustHave = "must_have" // a must-have or event that matched
	ReasonDeal     = "deal"      // an active deal
	ReasonOccasion = "occasion"  // O ≥ 0.9
	ReasonVibe     = "vibe"      // V ≥ 0.7
	// ReasonTravellers: the traveller's type loves the place (taste
	// package's ReasonMinScore).
	ReasonTravellers = "travellers_like_you"
	ReasonDistance   = "distance" // minutes away
)

// Reason thresholds.
const (
	OccasionReasonMin = 0.9
	VibeReasonMin     = 0.7
)

// Reason is one reason a place matched.
type Reason struct {
	Kind string `json:"kind"`
	// Tag is the fact for must_have, the occasion for occasion.
	Tag string `json:"tag,omitempty"`
	// Minutes is the travel estimate for distance.
	Minutes int `json:"minutes,omitempty"`
	// Walk is true when Minutes is on foot (under 1 km).
	Walk bool `json:"walk,omitempty"`
}

// TravelMinutes estimates minutes away: 12 min per km on foot under 1 km,
// else 3 min per km by tuk-tuk or car. At least 1.
func TravelMinutes(km float64) (int, bool) {
	if km < 1 {
		return max(1, int(math.Ceil(km*12))), true
	}
	return max(1, int(math.Ceil(km*3))), false
}

func reasonsFor(r Result, m Moment) []Reason {
	out := []Reason{}
	for _, f := range m.MustHave {
		out = append(out, Reason{Kind: ReasonMustHave, Tag: f})
	}
	if r.Deal != nil {
		out = append(out, Reason{Kind: ReasonDeal})
	}
	if r.Parts.O >= OccasionReasonMin {
		out = append(out, Reason{Kind: ReasonOccasion, Tag: m.Selected})
	}
	if r.Parts.V >= VibeReasonMin {
		out = append(out, Reason{Kind: ReasonVibe})
	}
	mins, walk := TravelMinutes(r.DistanceKm)
	out = append(out, Reason{Kind: ReasonDistance, Minutes: mins, Walk: walk})
	return out
}

package domain

import (
	"errors"
	"math"
)

// SponsoredSlotSettingsKey is the platform_settings key for the sponsored
// slot config (admin: Ads > Sponsored slot).
const SponsoredSlotSettingsKey = "sponsored_slot"

// SponsoredSlotConfig decides which paid places get the labelled sponsored
// slot and where the app shows it. Sponsorship never changes a score or an
// organic position (build spec section 8, product scope 3A.5 and 19.4): a
// paid place that passes the relevance floor is labelled and shown in the
// slot; one that doesn't is served as an ordinary place, unlabelled, at the
// position it earned on its own.
type SponsoredSlotConfig struct {
	// Slots is how many sponsored places the slot holds (the Spots feed's
	// Featured Partners row; Today's plan shows one). 0 turns the slot off:
	// every paid place is then served as an ordinary place.
	Slots int `json:"slots"`
	// Position is how many Spots feed sections sit above the slot.
	Position int `json:"position"`
	// MinMatchPercent: where a list is ranked by match % (the /places vibe
	// sort, and /match, which feeds Today's plan), a paid place below this
	// doesn't get the slot.
	MinMatchPercent int `json:"minMatchPercent"`
	// MinRating / MinReviews: a paid place rated below MinRating by at least
	// MinReviews reviews doesn't get the slot. Places with fewer reviews
	// aren't judged on rating, so a new place isn't shut out.
	MinRating  float64 `json:"minRating"`
	MinReviews int     `json:"minReviews"`
	// MaxDistanceKm: where the traveller's distance is known, a paid place
	// further away than this doesn't get the slot. 0 = no limit.
	MaxDistanceKm float64 `json:"maxDistanceKm"`
}

// Limits on the admin form.
const (
	SponsoredSlotsMax      = 12
	SponsoredPositionMax   = 10
	SponsoredMinReviewsMax = 10000
	SponsoredMaxDistanceKm = 500
)

// SponsoredSlotDefaults is today's behaviour (8 Featured Partners, after
// two feed sections) plus a floor: match at least 40% (the app's own
// cut-off for matches), rated 3.5 or better once a place has 5 reviews.
func SponsoredSlotDefaults() SponsoredSlotConfig {
	return SponsoredSlotConfig{
		Slots:           8,
		Position:        2,
		MinMatchPercent: 40,
		MinRating:       3.5,
		MinReviews:      5,
		MaxDistanceKm:   0,
	}
}

// Validate reports the first out-of-range field.
func (c SponsoredSlotConfig) Validate() error {
	switch {
	case c.Slots < 0 || c.Slots > SponsoredSlotsMax:
		return errors.New("slots must be between 0 and 12")
	case c.Position < 0 || c.Position > SponsoredPositionMax:
		return errors.New("position must be between 0 and 10")
	case c.MinMatchPercent < 0 || c.MinMatchPercent > 99:
		return errors.New("minimum match must be between 0 and 99")
	case math.IsNaN(c.MinRating) || c.MinRating < 0 || c.MinRating > 5:
		return errors.New("minimum rating must be between 0 and 5")
	case c.MinReviews < 0 || c.MinReviews > SponsoredMinReviewsMax:
		return errors.New("minimum reviews must be between 0 and 10000")
	case math.IsNaN(c.MaxDistanceKm) || c.MaxDistanceKm < 0 || c.MaxDistanceKm > SponsoredMaxDistanceKm:
		return errors.New("maximum distance must be between 0 and 500 km")
	}
	return nil
}

// SponsoredSignals is what the floor looks at for one paid place. A field
// left unknown (Has* false) doesn't count against the place.
type SponsoredSignals struct {
	HasMatch     bool
	MatchPercent int
	HasDistance  bool
	DistanceKm   float64
	// Rating and Reviews: the rating source with the most reviews (the
	// place's listed rating or the in-app guest rating).
	Rating  float64
	Reviews int
}

// Floor reasons, for tests and logs.
const (
	SponsoredOK        = ""
	SponsoredOff       = "slot_off"
	SponsoredLowMatch  = "low_match"
	SponsoredLowRating = "low_rating"
	SponsoredTooFar    = "too_far"
)

// SponsoredFloor reports whether a paid place may take the sponsored slot,
// and if not, why.
func (c SponsoredSlotConfig) SponsoredFloor(s SponsoredSignals) (bool, string) {
	if c.Slots <= 0 {
		return false, SponsoredOff
	}
	if s.HasMatch && s.MatchPercent < c.MinMatchPercent {
		return false, SponsoredLowMatch
	}
	if c.MinRating > 0 && s.Reviews > 0 && s.Reviews >= c.MinReviews && s.Rating < c.MinRating {
		return false, SponsoredLowRating
	}
	if c.MaxDistanceKm > 0 && s.HasDistance && s.DistanceKm > c.MaxDistanceKm {
		return false, SponsoredTooFar
	}
	return true, SponsoredOK
}

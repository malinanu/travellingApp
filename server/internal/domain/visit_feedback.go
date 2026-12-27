package domain

import (
	"math"
	"time"
)

// Post-visit feedback (spec section 10, "Post-visit feedback" and
// "Correcting vendor vibe"). After a QR redeem or a reservation the app
// asks once: "How was [Vendor name]?" with the vibe question, "Would you go
// back?" and an optional 1-5 star rating.

// Visit kinds: what the feedback is about.
const (
	VisitKindClaim   = "claim"   // a deal QR code the vendor redeemed
	VisitKindBooking = "booking" // a reservation whose visit has started
)

// Vibe answers, worth -1 / 0 / +1 on the energy slider.
const (
	VibeQuieter    = "quieter"
	VibeAsExpected = "as_expected"
	VibeLivelier   = "livelier"
)

// VisitFeedbackDelay is how long after a visit the card can show
// ("next app open at least 1 hour after").
const VisitFeedbackDelay = time.Hour

// VisitFeedbackWindow is how far back the app still asks about a visit.
const VisitFeedbackWindow = 14 * 24 * time.Hour

// GuestEnergyMinAnswers is the number of answers before the guest-reported
// energy is shown and starts moving the matching energy.
const GuestEnergyMinAnswers = 10

// guestEnergyStrongAnswers is where guests get the larger say (0.7).
const guestEnergyStrongAnswers = 30

// VibeAnswerValue is an answer's value on the energy slider; ok is false
// for anything that isn't one of the three answers.
func VibeAnswerValue(answer string) (v int, ok bool) {
	switch answer {
	case VibeQuieter:
		return -1, true
	case VibeAsExpected:
		return 0, true
	case VibeLivelier:
		return 1, true
	}
	return 0, false
}

// GuestEnergy is the vendor's own energy (1-5) moved by the average guest
// answer (-1..+1), clamped to 1-5.
func GuestEnergy(vendorEnergy, avgAnswer float64) float64 {
	return math.Max(1, math.Min(5, vendorEnergy+avgAnswer))
}

// MatchingEnergy is the energy matching should use for a mode: the
// vendor's own value under 10 answers, then a blend that leans on guests
// (0.5 from 10 answers, 0.7 from 30).
func MatchingEnergy(vendorEnergy, avgAnswer float64, answers int) float64 {
	guest := GuestEnergy(vendorEnergy, avgAnswer)
	switch {
	case answers >= guestEnergyStrongAnswers:
		return 0.3*vendorEnergy + 0.7*guest
	case answers >= GuestEnergyMinAnswers:
		return 0.5*vendorEnergy + 0.5*guest
	}
	return vendorEnergy
}

// RatingQuality is Q from the matching score (spec section 8): ratings
// smoothed towards 4.0 as if every place started with ten 4-star ratings,
// mapped to 0-1. A place with no ratings gets 0.75.
func RatingQuality(sum float64, count int) float64 {
	if count <= 0 {
		return 0.75
	}
	raw := (10*4.0 + sum) / float64(10+count)
	return (raw - 1) / 4
}

// PendingVisitFeedback is one visit the signed-in user hasn't answered or
// dismissed yet.
type PendingVisitFeedback struct {
	VisitKind string    `json:"visitKind"`
	VisitRef  string    `json:"visitRef"`
	VisitTime time.Time `json:"visitTime"`
	PlaceID   string    `json:"placeId"`
	VendorID  string    `json:"vendorId,omitempty"`
	Name      string    `json:"name"`
	// Tags are the place's tags, so the app can tune its taste weights.
	Tags []string `json:"tags"`
	// DealClaimID is set when the visit came with a deal coupon the
	// customer hasn't been asked about yet (Deals 4/8): the card then also
	// asks "Did you use this deal?", so there is one prompt, not two.
	DealClaimID string `json:"dealClaimId,omitempty"`
	DealLabel   string `json:"dealLabel,omitempty"`
}

// VisitFeedback is one stored answer (or dismissal).
type VisitFeedback struct {
	ID          string     `json:"id"`
	UserID      string     `json:"-"`
	PlaceID     string     `json:"placeId"`
	VendorID    *string    `json:"vendorId,omitempty"`
	ModeID      *string    `json:"modeId,omitempty"`
	VisitKind   string     `json:"visitKind"`
	VisitRef    string     `json:"visitRef"`
	VisitTime   time.Time  `json:"visitTime"`
	VibeAnswer  *string    `json:"vibeAnswer,omitempty"`
	WouldReturn *bool      `json:"wouldReturn,omitempty"`
	Rating      *int       `json:"rating,omitempty"`
	Dismissed   bool       `json:"dismissed"`
	AnsweredAt  *time.Time `json:"answeredAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

// VibeFeedbackSummary is what guests reported about one place (or one of
// its modes): counts of each answer and the average energy correction.
type VibeFeedbackSummary struct {
	ModeID     string `json:"modeId,omitempty"`
	Answers    int    `json:"answers"`
	Quieter    int    `json:"quieter"`
	AsExpected int    `json:"asExpected"`
	Livelier   int    `json:"livelier"`
	// EnergyShift is the average answer, -1 (quieter) to +1 (livelier).
	EnergyShift float64 `json:"energyShift"`
	// GuestEnergyReady is true from 10 answers on, when the guest-reported
	// energy is shown and used.
	GuestEnergyReady bool `json:"guestEnergyReady"`
	WouldReturnYes   int  `json:"wouldReturnYes"`
	WouldReturnNo    int  `json:"wouldReturnNo"`
	Ratings          int  `json:"ratings"`
	// AvgRating is the average card star rating (0 with no ratings).
	AvgRating float64 `json:"avgRating"`
	Dismissed int     `json:"dismissed"`
}

// FinishVibeSummary fills the derived fields from the raw counts.
func (s *VibeFeedbackSummary) FinishVibeSummary(ratingSum float64) {
	if s.Answers > 0 {
		s.EnergyShift = math.Round(float64(s.Livelier-s.Quieter)/float64(s.Answers)*100) / 100
	}
	s.GuestEnergyReady = s.Answers >= GuestEnergyMinAnswers
	if s.Ratings > 0 {
		s.AvgRating = math.Round(ratingSum/float64(s.Ratings)*10) / 10
	}
}

// GuestRating combines a place's ratings in Spotto: written reviews plus
// star ratings from the post-visit card. Quality is Q for matching.
type GuestRating struct {
	Count   int     `json:"count"`
	Avg     float64 `json:"avg"`
	Quality float64 `json:"quality"`
}

// NewGuestRating builds a GuestRating from a rating sum and count.
func NewGuestRating(sum float64, count int) GuestRating {
	g := GuestRating{Count: count, Quality: math.Round(RatingQuality(sum, count)*1000) / 1000}
	if count > 0 {
		g.Avg = math.Round(sum/float64(count)*10) / 10
	}
	return g
}

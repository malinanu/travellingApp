package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/spotto/server/internal/taxonomy"
)

// PlaceVisit is what a visitor needs to plan a stop at an attraction. It
// lives inside places.data under "visit" (no columns of its own); staff
// edit it on the admin Spots page or approve it from the attraction
// import's review queue. Every field is optional. The trip planner
// (internal/matching) reads it; keep the JSON names in step with the
// shared trip-layer spec.
type PlaceVisit struct {
	// Highlight marks a must-see.
	Highlight bool `json:"highlight,omitempty"`
	// BestTime is when to go: one of VisitBestTimes, "" when unknown.
	BestTime string `json:"bestTime,omitempty"`
	// VisitMinutes is a typical visit, 0 when unknown.
	VisitMinutes int `json:"visitMinutes,omitempty"`
	// EntryPriceLKR is the foreign adult ticket in rupees; 0 is free and
	// nil unknown.
	EntryPriceLKR *int `json:"entryPriceLkr,omitempty"`
	// Occasions are visitor occasion IDs (taxonomy occ_*), best first.
	Occasions []string `json:"occasions,omitempty"`
	// BestMonths are the months worth visiting, 1-12, ascending.
	BestMonths []int `json:"bestMonths,omitempty"`
}

// PlaceVisitDataKey is the places.data key PlaceVisit is stored under.
const PlaceVisitDataKey = "visit"

// VisitBestTimes are the allowed PlaceVisit.BestTime values.
var VisitBestTimes = []string{"early", "morning", "afternoon", "sunset", "evening", "any"}

// Limits on PlaceVisit values.
const (
	MaxVisitMinutes      = 24 * 60
	MaxVisitEntryLKR     = 1_000_000
	MaxVisitOccasions    = 5
	maxVisitMonthEntries = 12
)

// ErrBadPlaceVisit is returned by PlaceVisit.Clean for a value out of range.
var ErrBadPlaceVisit = errors.New("invalid visit details")

// Clean trims and checks v: unknown occasion IDs and duplicate months are
// dropped, months are sorted, and a best time, length or price out of
// range is an error (wrapping ErrBadPlaceVisit) with a message for staff.
func (v PlaceVisit) Clean() (PlaceVisit, error) {
	out := PlaceVisit{Highlight: v.Highlight}
	out.BestTime = strings.ToLower(strings.TrimSpace(v.BestTime))
	if out.BestTime != "" && !slices.Contains(VisitBestTimes, out.BestTime) {
		return PlaceVisit{}, badVisit("best time must be early, morning, afternoon, sunset, evening or any")
	}
	if v.VisitMinutes < 0 || v.VisitMinutes > MaxVisitMinutes {
		return PlaceVisit{}, badVisit("visit length must be 0 to 1440 minutes")
	}
	out.VisitMinutes = v.VisitMinutes
	if v.EntryPriceLKR != nil {
		if *v.EntryPriceLKR < 0 || *v.EntryPriceLKR > MaxVisitEntryLKR {
			return PlaceVisit{}, badVisit("entry price must be 0 to 1,000,000 rupees")
		}
		p := *v.EntryPriceLKR
		out.EntryPriceLKR = &p
	}
	for _, id := range taxonomy.FilterKnown(v.Occasions) {
		if taxonomy.Kind(id) == taxonomy.KindOccasion && len(out.Occasions) < MaxVisitOccasions {
			out.Occasions = append(out.Occasions, id)
		}
	}
	for _, m := range v.BestMonths {
		if m < 1 || m > 12 {
			return PlaceVisit{}, badVisit("months must be 1 to 12")
		}
		if !slices.Contains(out.BestMonths, m) && len(out.BestMonths) < maxVisitMonthEntries {
			out.BestMonths = append(out.BestMonths, m)
		}
	}
	slices.Sort(out.BestMonths)
	return out, nil
}

type visitError string

func (e visitError) Error() string { return string(e) }
func (e visitError) Unwrap() error { return ErrBadPlaceVisit }

func badVisit(msg string) error { return visitError(msg) }

// IsZero reports whether v holds nothing.
func (v PlaceVisit) IsZero() bool {
	return !v.Highlight && v.BestTime == "" && v.VisitMinutes == 0 && v.EntryPriceLKR == nil &&
		len(v.Occasions) == 0 && len(v.BestMonths) == 0
}

// PlaceVisitFromData reads the visit details from a place's data JSON.
// ok is false when there are none or they can't be read.
func PlaceVisitFromData(data json.RawMessage) (PlaceVisit, bool) {
	if len(data) == 0 {
		return PlaceVisit{}, false
	}
	var doc struct {
		Visit *PlaceVisit `json:"visit"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Visit == nil {
		return PlaceVisit{}, false
	}
	return *doc.Visit, true
}

// WithPlaceVisit returns data with its visit details replaced by v (or
// removed when v is zero), every other key kept as it was.
func WithPlaceVisit(data json.RawMessage, v PlaceVisit) (json.RawMessage, error) {
	doc := map[string]json.RawMessage{}
	if len(data) > 0 && string(data) != "null" {
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
	}
	if v.IsZero() {
		delete(doc, PlaceVisitDataKey)
	} else {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		doc[PlaceVisitDataKey] = raw
	}
	return json.Marshal(doc)
}

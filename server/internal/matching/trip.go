package matching

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// The trip layer: the same engine, scoring a tourist's day at one stop of
// their trip. A request carries a TripContext only when it is for a trip
// day; locals' requests never do, and without one nothing here runs.

// PlaceVisit is a place's tourist visit data, kept inside places.data as
// "visit" (no columns of its own). Every field is optional. It has the same
// JSON as domain.PlaceVisit, which the attraction import writes.
type PlaceVisit struct {
	Highlight bool `json:"highlight,omitempty"`
	// BestTime is early, morning, afternoon, sunset, evening or any.
	BestTime      string   `json:"bestTime,omitempty"`
	VisitMinutes  int      `json:"visitMinutes,omitempty"`
	EntryPriceLKR int      `json:"entryPriceLkr,omitempty"`
	Occasions     []string `json:"occasions,omitempty"`
	BestMonths    []int    `json:"bestMonths,omitempty"`
}

// ParsePlaceVisit reads a place's "visit" value (already decoded JSON, as
// it sits in the place's traveller map). nil when there is none or it
// doesn't parse.
func ParsePlaceVisit(v any) *PlaceVisit {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var pv PlaceVisit
	if json.Unmarshal(raw, &pv) != nil {
		return nil
	}
	return &pv
}

// Visitor occasions and interests (shared IDs in the trip spec). The
// taxonomy gains them with the attraction import; until then they are
// plain strings the engine still matches on.
var (
	VisitorOccasions = []string{
		"occ_sightseeing", "occ_heritage", "occ_nature_hike", "occ_beach_day", "occ_wildlife",
		"occ_surf", "occ_tea_country", "occ_viewpoint", "occ_market", "occ_culture_show", "occ_wellness",
	}
	// visitorInterestTags stands in for the taxonomy's interest chips for
	// the visitor interests while the taxonomy doesn't have them yet.
	visitorInterestTags = map[string][]string{
		"int_heritage_temples":  {"occ_heritage"},
		"int_wildlife":          {"occ_wildlife"},
		"int_beaches":           {"occ_beach_day"},
		"int_hiking":            {"occ_nature_hike"},
		"int_surfing":           {"occ_surf"},
		"int_tea_country":       {"occ_tea_country"},
		"int_viewpoints":        {"occ_viewpoint"},
		"int_markets":           {"occ_market"},
		"int_culture_shows":     {"occ_culture_show"},
		"int_wellness_ayurveda": {"occ_wellness"},
		"int_food_trails":       {"cui_sri_lankan", "cui_street_food"},
	}
)

// Trip party and pace values.
const (
	PartySolo    = "solo"
	PartyCouple  = "couple"
	PartyFamily  = "family"
	PartyFriends = "friends"

	PaceRelaxed  = "relaxed"
	PaceBalanced = "balanced"
	PacePacked   = "packed"
)

// partyCompany is the company a trip party is matched as.
var partyCompany = map[string]string{
	PartySolo:    "comp_solo",
	PartyCouple:  "comp_couple",
	PartyFamily:  "comp_family_kids",
	PartyFriends: "comp_friends",
}

// PartyCompany returns the comp_* a party is matched as ("" for none).
func PartyCompany(party string) string { return partyCompany[party] }

// TripContext is a visitor's trip day: where they're based, who's going,
// what they like, and what's already in the trip. The day planner fills
// the slot fields for each slot it plans.
type TripContext struct {
	// Date is the trip day (any time on it; Sri Lanka date is used).
	Date             time.Time
	DestinationID    string
	BaseLat, BaseLng float64
	Party            string
	Interests        []string // int_*
	BudgetTier       int      // 1–4, 0 = the profile's
	Pace             string
	ExcludePlaceIDs  []string
	BoostTags        []string
	AvoidTags        []string
	// PickedTags are the top tags of the places the traveller picked on
	// this trip (TopPickedTags); places sharing them get Weights.Picked.
	PickedTags []string

	// Set per slot by PlanDay (or by a caller scoring one slot).
	Slot string
	// SlotMinutes is the time the slot has before the next one.
	SlotMinutes int
	// UsedOccasions are the main occasions of places already picked
	// earlier the same day (variety).
	UsedOccasions []string
	// Weights are the visitor scoring points; Disabled switches visitor
	// scoring off (the planner still plans with the locals' scoring).
	Weights            VisitorWeights
	DistanceHalfLifeKm float64
	Disabled           bool
}

// InterestTags are the tags a trip's interests boost: each interest chip's
// tags from the taxonomy, or the built-in visitor ones until the taxonomy
// has the chip.
func InterestTags(interests []string) []string {
	chips := map[string][]string{}
	for _, c := range taxonomy.Get().InterestChips {
		chips[c.ID] = c.Tags
	}
	out := []string{}
	for _, id := range interests {
		tags, ok := chips[id]
		if !ok {
			tags = visitorInterestTags[id]
		}
		for _, t := range tags {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// KnownInterest reports whether id is an interest chip (taxonomy or the
// built-in visitor ones).
func KnownInterest(id string) bool {
	if _, ok := visitorInterestTags[id]; ok {
		return true
	}
	return slices.ContainsFunc(taxonomy.Get().InterestChips, func(c taxonomy.InterestChip) bool { return c.ID == id })
}

// TripTagOK reports whether a boost or avoid tag can be used: a taxonomy
// tag or a visitor occasion.
func TripTagOK(id string) bool {
	id = strings.TrimSpace(id)
	return taxonomy.Has(id) || slices.Contains(VisitorOccasions, id)
}

// TripCandidates prepares candidates for a trip day: drops the excluded
// places, and matches a place on its opening-hours fallback on its visit
// occasions (staff-reviewed) instead of the ones its category guesses, so a
// dance show isn't offered as a sunset spot because it's an "attraction".
// Places with complete vendor modes keep their modes as the vendor set
// them. The input is not changed.
func TripCandidates(cands []Candidate, exclude []string) []Candidate {
	skip := make(map[string]bool, len(exclude))
	for _, id := range exclude {
		skip[id] = true
	}
	out := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if skip[c.PlaceID] {
			continue
		}
		if c.Fallback != nil && c.Visit != nil && len(c.Visit.Occasions) > 0 {
			fb := *c.Fallback
			occ := []string{}
			for _, id := range c.Visit.Occasions {
				if taxonomy.Kind(id) == taxonomy.KindOccasion && !slices.Contains(occ, id) {
					occ = append(occ, id)
				}
			}
			if len(occ) > 0 {
				fb.Occasions = occ
				c.Fallback = &fb
			}
		}
		out = append(out, c)
	}
	return out
}

// TripInput turns a trip context into the engine's input for one target
// time and occasion: based at the trip's base, as the trip's party, on the
// trip's budget, with the interests' tags and the boost tags boosted.
func TripInput(tc TripContext, at time.Time, occasion string, rain bool) MomentInput {
	boost := append(InterestTags(tc.Interests), tc.BoostTags...)
	in := MomentInput{
		TargetTime: at,
		Lat:        tc.BaseLat, Lng: tc.BaseLng,
		Occasion:  occasion,
		Company:   PartyCompany(tc.Party),
		BoostTags: boost,
		Rain:      rain,
	}
	if tc.BudgetTier >= 1 && tc.BudgetTier <= 4 {
		in.BudgetTier = tc.BudgetTier
	}
	ctx := tc
	in.Trip = &ctx
	return in
}

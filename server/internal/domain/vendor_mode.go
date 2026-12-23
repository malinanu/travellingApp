package domain

import "time"

// VendorMode is one part of a vendor's day that gets matched on its own
// (Matching & Onboarding Spec, section 2 "VendorMode"): a café in the
// morning, a bar at night. Tag fields hold taxonomy IDs.
//
// Days are weekday keys "mon".."sun" naming the day each window starts.
// End before Start means the window runs past midnight into the next day.
// Times are "HH:MM" in Sri Lanka time.
type VendorMode struct {
	ID                string    `json:"id"`
	VendorID          string    `json:"vendorId"`
	Name              string    `json:"name"`
	Days              []string  `json:"days"`
	Start             string    `json:"start"`
	End               string    `json:"end"`
	Occasions         []string  `json:"occasions"` // occ_*, ranked, best first
	Company           []string  `json:"company"`   // comp_*
	Energy            int       `json:"energy"`    // 1–5
	Style             int       `json:"style"`     // 1–5
	Crowd             int       `json:"crowd"`     // 1–5
	VibeTags          []string  `json:"vibeTags"`  // vibe_*
	ModeFacts         []string  `json:"modeFacts"` // feat_* with level "mode"
	SpendPerPersonLKR int       `json:"spendPerPersonLkr"`
	BudgetTier        int       `json:"budgetTier"` // 1–4 from spend; 0 = no spend yet
	Position          int       `json:"position"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// VendorPlaceFacts are the facts that hold for the whole place, whichever
// mode is on (spec V6 place checklist and V7 cuisines/dietary), plus the
// values the place stands for. They live in the vendor profile JSON as
// facts, cuisines, dietaryOptions and values; profile.facts is also what
// the field team's fact check reads.
type VendorPlaceFacts struct {
	Facts          []string `json:"facts"`          // feat_* with level "place"
	Cuisines       []string `json:"cuisines"`       // cui_*, up to 3
	DietaryOptions []string `json:"dietaryOptions"` // diet_*
	Values         []string `json:"values"`         // val_*
}

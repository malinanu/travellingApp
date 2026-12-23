package matching

import "github.com/spotto/server/internal/taxonomy"

// fallbackOccasions guesses a place's occasions from its category until its
// vendor sets up modes (best first, at most 3, like a real mode).
// Categories that aren't somewhere to go out (shops, services, hotels) get
// none and so never match an occasion.
var fallbackOccasions = map[string][]string{
	"restaurants": {"occ_dinner", "occ_lunch_long", "occ_family_meal"},
	"takeout":     {"occ_lunch_quick", "occ_late_bite"},
	"coffee":      {"occ_coffee", "occ_work_cafe", "occ_dessert"},
	"bars":        {"occ_drinks", "occ_after_work", "occ_live_music"},
	"nightlife":   {"occ_party", "occ_drinks", "occ_live_music"},
	"live-music":  {"occ_live_music", "occ_drinks", "occ_party"},
	"attractions": {"occ_activity", "occ_sunset"},
	"parks":       {"occ_activity", "occ_hangout"},
	"museums":     {"occ_activity"},
	"art":         {"occ_activity"},
	"gyms":        {"occ_activity"},
}

// FallbackOccasions returns the guessed occasions for a category.
func FallbackOccasions(category string) []string {
	return append([]string{}, fallbackOccasions[category]...)
}

// FallbackMode is the mode a place without vendor modes is matched on
// (FallbackModeName): occasions from its category, sliders at the middle
// (3), no company list, and the budget tier from its spend per person when
// known (0 otherwise).
func FallbackMode(category string, spendLKR int) Mode {
	tier := 0
	if spendLKR > 0 {
		tier = taxonomy.BudgetTierForSpend(spendLKR)
	}
	return Mode{
		ID:        "fallback",
		Name:      FallbackModeName,
		Occasions: FallbackOccasions(category),
		Company:   []string{},
		Energy:    3, Style: 3, Crowd: 3,
		VibeTags:   []string{},
		ModeFacts:  []string{},
		BudgetTier: tier,
		SpendLKR:   spendLKR,
		Fallback:   true,
	}
}

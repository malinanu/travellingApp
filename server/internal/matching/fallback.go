package matching

import (
	"slices"

	"github.com/spotto/server/internal/taxonomy"
)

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

// visitorFallbackOccasions are the trip layer's visitor occasions a
// category's places are guessed to suit. They come after the category's
// local occasions above, so those keep their rank (and score) and a
// visitor occasion matches at the lowest rank score (0.8). A place's own
// visit data (domain.PlaceVisit, set by staff) is more precise than this.
var visitorFallbackOccasions = map[string][]string{
	"attractions":     {"occ_sightseeing", "occ_heritage", "occ_viewpoint"},
	"parks":           {"occ_nature_hike", "occ_wildlife", "occ_sightseeing"},
	"museums":         {"occ_heritage", "occ_sightseeing"},
	"art":             {"occ_sightseeing"},
	"city-tours":      {"occ_sightseeing", "occ_heritage", "occ_market"},
	"safari-wildlife": {"occ_wildlife", "occ_nature_hike"},
	"whale-watching":  {"occ_wildlife"},
	"boat-trips":      {"occ_wildlife", "occ_sightseeing"},
	"surf":            {"occ_surf", "occ_beach_day"},
	"wild-camping":    {"occ_nature_hike"},
}

// visitorFallbackOccasion reports whether occ is one of the visitor
// occasions guessed for some category.
func visitorFallbackOccasion(occ string) bool {
	for _, occs := range visitorFallbackOccasions {
		if slices.Contains(occs, occ) {
			return true
		}
	}
	return false
}

// FallbackOccasions returns the guessed occasions for a category: its
// local occasions first, then its visitor occasions.
func FallbackOccasions(category string) []string {
	out := append([]string{}, fallbackOccasions[category]...)
	return append(out, visitorFallbackOccasions[category]...)
}

// VisitorCategories lists the categories whose places can suit a visitor
// occasion (the attraction import works on these), sorted.
func VisitorCategories() []string {
	out := make([]string, 0, len(visitorFallbackOccasions))
	for c := range visitorFallbackOccasions {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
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

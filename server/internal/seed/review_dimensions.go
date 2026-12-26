package seed

// initialReviewDimensions are the review sub-rating questions a fresh
// database's seed categories start with (the same sets migration 183 gives
// existing rows). Admins change them on the Categories page; a seed category
// not listed here gets domain.DefaultReviewDimensions.
var initialReviewDimensions = map[string][]string{
	"coffee":      {"wifi", "food", "atmosphere", "service", "value"},
	"coworking":   {"wifi", "atmosphere", "service", "value"},
	"restaurants": {"food", "service", "atmosphere", "value"},
	"takeout":     {"food", "service", "atmosphere", "value"},
	"street-food": {"food", "service", "atmosphere", "value"},
	"desserts":    {"food", "service", "atmosphere", "value"},
	"bars":        {"atmosphere", "service", "value", "food"},
	"nightlife":   {"atmosphere", "service", "value", "food"},
	"rooftop":     {"atmosphere", "service", "value", "food"},
	"hotels":      {"wifi", "service", "atmosphere", "value"},
	"hostels":     {"wifi", "service", "atmosphere", "value"},
	"villas":      {"wifi", "service", "atmosphere", "value"},
	"stays":       {"wifi", "service", "atmosphere", "value"},
}

func init() {
	for i, c := range InitialCategories {
		if dims, ok := initialReviewDimensions[c.ID]; ok && len(c.ReviewDimensions) == 0 {
			InitialCategories[i].ReviewDimensions = dims
		}
	}
}

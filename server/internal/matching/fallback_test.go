package matching

import (
	"slices"
	"testing"

	"github.com/spotto/server/internal/taxonomy"
)

// Visitor occasions are appended after a category's local occasions, so
// the local ones keep their rank and score.
func TestFallbackOccasionsAddVisitorOccasions(t *testing.T) {
	for cat, want := range map[string][]string{
		"attractions":     {"occ_activity", "occ_sunset", "occ_sightseeing", "occ_heritage", "occ_viewpoint"},
		"parks":           {"occ_activity", "occ_hangout", "occ_nature_hike", "occ_wildlife", "occ_sightseeing"},
		"museums":         {"occ_activity", "occ_heritage", "occ_sightseeing"},
		"safari-wildlife": {"occ_wildlife", "occ_nature_hike"},
		"surf":            {"occ_surf", "occ_beach_day"},
		"restaurants":     {"occ_dinner", "occ_lunch_long", "occ_family_meal"},
		"hotels":          {},
	} {
		if got := FallbackOccasions(cat); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", cat, got, want)
		}
	}
	// Every guessed occasion is in the taxonomy.
	for cat := range fallbackOccasions {
		for _, id := range FallbackOccasions(cat) {
			if _, ok := taxonomy.OccasionByID(id); !ok {
				t.Errorf("%s: unknown occasion %s", cat, id)
			}
		}
	}
	for _, cat := range VisitorCategories() {
		for _, id := range FallbackOccasions(cat) {
			if _, ok := taxonomy.OccasionByID(id); !ok {
				t.Errorf("%s: unknown occasion %s", cat, id)
			}
		}
	}
	// Callers can't change the shared map through the result.
	got := FallbackOccasions("attractions")
	got[0] = "x"
	if FallbackOccasions("attractions")[0] != "occ_activity" {
		t.Error("FallbackOccasions leaked its backing array")
	}
}

func TestFallbackVisitorOccasionScores(t *testing.T) {
	occ := FallbackMode("attractions", 0).Occasions
	if s := occasionMatch(occ, "occ_activity"); s != 1.0 {
		t.Errorf("activity = %v, want 1.0 (rank kept)", s)
	}
	if s := occasionMatch(occ, "occ_heritage"); s != 0.8 {
		t.Errorf("heritage = %v, want 0.8", s)
	}
	if s := occasionMatch(FallbackMode("restaurants", 0).Occasions, "occ_sightseeing"); s != 0 {
		t.Errorf("restaurant sightseeing = %v, want 0", s)
	}
}

func TestVisitorCategories(t *testing.T) {
	got := VisitorCategories()
	if !slices.IsSorted(got) || !slices.Contains(got, "attractions") || !slices.Contains(got, "museums") || slices.Contains(got, "restaurants") {
		t.Errorf("VisitorCategories = %v", got)
	}
}

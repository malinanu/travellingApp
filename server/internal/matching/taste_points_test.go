package matching

import (
	"slices"
	"testing"
)

func TestScoreTastePoints(t *testing.T) {
	cfg := Defaults()
	base := Score(Active{Candidate: &Candidate{PlaceID: "a"}, DistanceKm: 1}, Moment{}, Profile{}, cfg, 5)
	with := Score(Active{Candidate: &Candidate{PlaceID: "a", TastePoints: 7, LovedByType: true}, DistanceKm: 1}, Moment{}, Profile{}, cfg, 5)
	if with.MatchPercent != min(100, base.MatchPercent+7) || with.Parts.X != 7 {
		t.Fatalf("taste points not added: %d vs %d (X %v)", with.MatchPercent, base.MatchPercent, with.Parts.X)
	}
	kinds := []string{}
	for _, r := range with.Reasons {
		kinds = append(kinds, r.Kind)
	}
	if !slices.Contains(kinds, ReasonTravellers) || kinds[len(kinds)-1] != ReasonDistance {
		t.Fatalf("reasons %v", kinds)
	}
	if got := reasonText(with, Reason{Kind: ReasonTravellers}); got != "Loved by travellers like you" {
		t.Fatal(got)
	}
	if slices.ContainsFunc(base.Reasons, func(r Reason) bool { return r.Kind == ReasonTravellers }) {
		t.Fatal("no chip without the type")
	}
}

package httpapi

import "testing"

func TestGuideNearQueryIsBounded(t *testing.T) {
	km := 5.0
	q := guideNearQuery(guideLocation{Known: true, Lat: 7.29, Lng: 80.63}, &km, 200)
	if !q.HasLoc || q.Lat != 7.29 || q.Lng != 80.63 || q.MaxKm != 5 || q.Limit != 200 || q.WithEmbedding {
		t.Fatalf("known location: %+v", q)
	}
	q = guideNearQuery(guideLocation{}, &km, 200)
	if q.HasLoc || q.MaxKm != 0 || q.Limit != 200 {
		t.Fatalf("unknown location must still be capped: %+v", q)
	}
	t.Setenv("GUIDE_SEARCH_CANDIDATES", "50")
	if n := guideSearchCandidatesSetting(); n != 50 {
		t.Fatalf("GUIDE_SEARCH_CANDIDATES=50 gave %d", n)
	}
	t.Setenv("GUIDE_SEARCH_CANDIDATES", "999999")
	if n := guideSearchCandidatesSetting(); n != guideSearchCandidatesDefault {
		t.Fatalf("out-of-range value gave %d, want the default", n)
	}
}

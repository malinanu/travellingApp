package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
)

func TestApplySponsoredSlotFloorKeepsOrder(t *testing.T) {
	cfg := domain.SponsoredSlotDefaults()
	cfg.Slots = 2
	out := []map[string]any{
		{"id": "o1"},
		{"id": "lowRated", "isSponsored": true, "rating": 2.8, "reviews": float64(40)},
		{"id": "s1", "isSponsored": true, "rating": 4.6, "reviews": float64(200), "sponsoredSlot": true},
		{"id": "newPlace", "sponsored": true, "rating": 1.0, "reviews": float64(2)},
		{"id": "lowMatch", "isSponsored": true, "matchPercent": 31},
		{"id": "s3", "isSponsored": true, "vibeMatchPercent": 80},
		{"id": "o2"},
	}
	ApplySponsoredSlot(out, cfg)

	for i, want := range []string{"o1", "lowRated", "s1", "newPlace", "lowMatch", "s3", "o2"} {
		if out[i]["id"] != want {
			t.Fatalf("order changed at %d: got %v, want %s", i, out[i]["id"], want)
		}
	}
	for _, i := range []int{1, 4} {
		m := out[i]
		if m["isSponsored"] != false || m["sponsored"] != false {
			t.Errorf("%v below the floor should be served unlabelled: %v", m["id"], m)
		}
		if _, ok := m["sponsoredSlot"]; ok {
			t.Errorf("%v below the floor got a slot", m["id"])
		}
	}
	// s1 and newPlace take the two slots, in list order; s3 stays labelled
	// but has no slot of its own.
	if out[2]["sponsoredSlot"] != true || out[2]["sponsoredSlotRank"] != 1 {
		t.Errorf("s1: %v", out[2])
	}
	if out[3]["sponsoredSlot"] != true || out[3]["sponsoredSlotRank"] != 2 {
		t.Errorf("newPlace (too few reviews to judge): %v", out[3])
	}
	if out[5]["isSponsored"] != true {
		t.Errorf("s3 passes the floor and keeps its label: %v", out[5])
	}
	if _, ok := out[5]["sponsoredSlot"]; ok {
		t.Errorf("s3 is past the slot count: %v", out[5])
	}
	for _, i := range []int{0, 6} {
		if _, ok := out[i]["isSponsored"]; ok {
			t.Errorf("organic place %v touched: %v", out[i]["id"], out[i])
		}
	}
}

func TestApplySponsoredSlotOff(t *testing.T) {
	cfg := domain.SponsoredSlotDefaults()
	cfg.Slots = 0
	out := []map[string]any{{"id": "s1", "isSponsored": true, "rating": 4.9, "reviews": float64(500)}}
	ApplySponsoredSlot(out, cfg)
	if out[0]["isSponsored"] != false {
		t.Fatalf("slot off: paid places are served as ordinary places, got %v", out[0])
	}
}

func TestApplySponsoredSlotDistanceAndGuestRating(t *testing.T) {
	cfg := domain.SponsoredSlotDefaults()
	cfg.MaxDistanceKm = 10
	out := []map[string]any{
		{"id": "far", "isSponsored": true, "distanceKm": 14.2},
		// The in-app guest rating has more reviews than the listed one, so
		// it decides: struct form (built here) and map form (from Redis).
		{"id": "guestLow", "isSponsored": true, "rating": 4.8, "reviews": float64(3),
			"guestRating": domain.GuestRating{Avg: 2.9, Count: 12}},
		{"id": "guestLowMap", "isSponsored": true,
			"guestRating": map[string]any{"avg": 3.0, "count": float64(9)}},
		{"id": "listedWins", "isSponsored": true, "rating": 4.5, "reviews": float64(300),
			"guestRating": map[string]any{"avg": 2.0, "count": float64(6)}},
		{"id": "near", "isSponsored": true, "distanceKm": 2.0},
	}
	ApplySponsoredSlot(out, cfg)
	want := map[string]bool{"far": false, "guestLow": false, "guestLowMap": false, "listedWins": true, "near": true}
	for _, m := range out {
		if got := m["isSponsored"] == true; got != want[m["id"].(string)] {
			t.Errorf("%v: labelled=%v, want %v", m["id"], got, want[m["id"].(string)])
		}
	}
}

func TestSponsoredFloorOnMatches(t *testing.T) {
	cfg := domain.SponsoredSlotDefaults()
	results := []matchResultJSON{
		{Result: matching.Result{PlaceID: "a", MatchPercent: 82}, Place: map[string]any{"id": "a"}},
		{Result: matching.Result{PlaceID: "b", MatchPercent: 35}, Place: map[string]any{"id": "b", "isSponsored": true}},
		{Result: matching.Result{PlaceID: "c", MatchPercent: 61}, Place: map[string]any{"id": "c", "isSponsored": true}},
		// The result's own % wins over a stale one on the map.
		{Result: matching.Result{PlaceID: "d", MatchPercent: 20}, Place: map[string]any{"id": "d", "isSponsored": true, "matchPercent": 90}},
		{Result: matching.Result{PlaceID: "e", MatchPercent: 70}},
	}
	applySponsoredFloorToMatches(results, cfg)
	if results[1].Place["isSponsored"] != false || results[3].Place["isSponsored"] != false {
		t.Errorf("low matches should lose the label: %v / %v", results[1].Place, results[3].Place)
	}
	if results[2].Place["isSponsored"] != true {
		t.Errorf("c passes: %v", results[2].Place)
	}
	for i, want := range []string{"a", "b", "c", "d", "e"} {
		if results[i].PlaceID != want {
			t.Fatalf("order changed at %d", i)
		}
	}
}

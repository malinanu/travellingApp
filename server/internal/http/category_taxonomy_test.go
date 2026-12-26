package httpapi

import (
	"slices"
	"testing"

	"github.com/spotto/server/internal/domain"
)

func TestCheckCategoryTaxonomy(t *testing.T) {
	segs := []domain.VendorSegmentInfo{{ID: "food_and_drink"}, {ID: "markets"}}
	dims := []domain.ReviewDimension{{ID: "wifi"}, {ID: "value"}, {ID: "service"}}

	c := domain.VendorCategory{Segment: "markets", RelevantVibeDimensions: []string{" loud", "loud", "crowded"}, ReviewDimensions: []string{"value", "wifi", "value"}}
	if msg := checkCategoryTaxonomy(&c, segs, dims); msg != "" {
		t.Fatalf("valid category rejected: %s", msg)
	}
	if !slices.Equal(c.RelevantVibeDimensions, []string{"loud", "crowded"}) || !slices.Equal(c.ReviewDimensions, []string{"value", "wifi"}) {
		t.Fatalf("not normalised: %+v", c)
	}

	empty := domain.VendorCategory{Segment: "food_and_drink", ReviewDimensions: []string{}}
	if msg := checkCategoryTaxonomy(&empty, segs, dims); msg != "" || empty.ReviewDimensions == nil || len(empty.ReviewDimensions) != 0 {
		t.Fatalf("no review questions must be allowed: %q %+v", msg, empty)
	}

	for name, bad := range map[string]domain.VendorCategory{
		"unknown segment":          {Segment: "nope"},
		"unknown vibe dimension":   {Segment: "markets", RelevantVibeDimensions: []string{"quiet"}},
		"unknown review dimension": {Segment: "markets", ReviewDimensions: []string{"parking"}},
		"sort out of range":        {Segment: "markets", Sort: 10000},
	} {
		if msg := checkCategoryTaxonomy(&bad, segs, dims); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSegmentFromRequest(t *testing.T) {
	no := false
	sg, msg := segmentFromRequest(segmentRequest{ID: "markets", Label: " Markets ", Sort: 60}, nil)
	if msg != "" || sg.Label != "Markets" || sg.PinTone != "teal" || !sg.Active || !sg.Onboardable {
		t.Fatalf("create defaults: %q %+v", msg, sg)
	}

	existing := domain.VendorSegmentInfo{ID: "future", Label: "Future", PinTone: "clay", Onboardable: false, Active: true}
	sg, msg = segmentFromRequest(segmentRequest{ID: "future", Label: "Partners", Active: &no}, &existing)
	if msg != "" || sg.Onboardable || sg.Active || sg.PinTone != "clay" {
		t.Fatalf("update keeps omitted fields: %q %+v", msg, sg)
	}

	for name, req := range map[string]segmentRequest{
		"bad id":   {ID: "Bad-ID", Label: "x"},
		"no label": {ID: "ok_id"},
		"bad tone": {ID: "ok_id", Label: "x", PinTone: "pink"},
		"bad sort": {ID: "ok_id", Label: "x", Sort: -10000},
		"short id": {ID: "a", Label: "x"},
	} {
		if _, msg := segmentFromRequest(req, nil); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

package domain

import (
	"encoding/json"
	"testing"
)

func TestVendorCategoryActiveJSON(t *testing.T) {
	b, err := json.Marshal(VendorCategory{ID: "x", Inactive: true, ReviewDimensions: []string{"value"}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["active"] != false || m["id"] != "x" {
		t.Fatalf("marshal: %s", b)
	}
	if _, ok := m["Inactive"]; ok {
		t.Fatalf("Inactive leaked: %s", b)
	}

	var c VendorCategory
	if err := json.Unmarshal([]byte(`{"id":"y","label":"Y","active":false,"sort":3,"reviewDimensions":["wifi"]}`), &c); err != nil {
		t.Fatal(err)
	}
	if !c.Inactive || c.ID != "y" || c.Sort != 3 || len(c.ReviewDimensions) != 1 {
		t.Fatalf("unmarshal: %+v", c)
	}
	var d VendorCategory
	if err := json.Unmarshal([]byte(`{"id":"z"}`), &d); err != nil || d.Inactive || d.ReviewDimensions != nil {
		t.Fatalf("missing active must mean active, missing reviewDimensions nil: %+v %v", d, err)
	}
}

func TestSegmentRegistry(t *testing.T) {
	prevCats := VendorCategories
	t.Cleanup(func() { InitVendorCategories(prevCats); InitVendorSegments(nil) })

	InitVendorSegments(nil)
	InitVendorCategories([]VendorCategory{
		{ID: "cafe", Segment: SegmentFoodAndDrink},
		{ID: "old", Segment: SegmentFoodAndDrink, Inactive: true},
		{ID: "flights", Segment: SegmentFuture},
		{ID: "pop-up", Segment: "markets"},
	})

	// No segments loaded: built-in rule (everything but future).
	if !ValidCategoryID("cafe") || ValidCategoryID("flights") || ValidCategoryID("old") {
		t.Fatal("fallback rule")
	}
	if PinColorForSegment(SegmentFoodAndDrink) != "coral" || PinColorForSegment("markets") != "teal" {
		t.Fatal("fallback pin colours")
	}

	InitVendorSegments([]VendorSegmentInfo{
		{ID: SegmentFoodAndDrink, Label: "Food", PinTone: "sun", Onboardable: true, Active: true},
		{ID: SegmentFuture, Label: "Future", PinTone: "teal", Onboardable: false, Active: true},
		{ID: "markets", Label: "Markets", PinTone: "plum", Onboardable: true, Active: true},
	})
	if !ValidCategoryID("pop-up") || PinColorForSegment("markets") != "plum" || PinColorForSegment(SegmentFoodAndDrink) != "sun" {
		t.Fatal("admin segment should be onboardable with its own pin tone")
	}
	if got := len(OnboardableCategories()); got != 2 {
		t.Fatalf("onboardable: got %d want 2 (cafe, pop-up)", got)
	}

	PutVendorSegment(VendorSegmentInfo{ID: "markets", Label: "Markets", PinTone: "plum", Onboardable: true, Active: false})
	if ValidCategoryID("pop-up") {
		t.Fatal("hidden segment's categories must not be valid for new writes")
	}
	if s, ok := SegmentByID("markets"); !ok || s.Active {
		t.Fatal("PutVendorSegment should replace")
	}
}

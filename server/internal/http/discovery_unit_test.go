package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/discovery"
)

func TestBuildPublicDiscovery(t *testing.T) {
	// 00:15 on 13 Jan in Sri Lanka is still the 12th in UTC.
	now := time.Date(2027, 1, 12, 18, 45, 0, 0, time.UTC)
	rows := []discovery.Item{
		{Slot: discovery.SlotTodaysPlan, Key: "poya_temples", Label: "Poya day temples", Moment: "explore",
			StartsOn: "2027-01-13", EndsOn: "2027-01-13", Areas: []string{"area_kandy"}, SortOrder: -10},
		{Slot: discovery.SlotTodaysPlan, Key: "gone_area", Label: "Atlantis", Areas: []string{"area_atlantis"}},
		{Slot: discovery.SlotTodaysPlan, Key: "vesak", Label: "Vesak lanterns", StartsOn: "2027-05-20"},
		{Slot: discovery.SlotTodaysPlan, Key: "xmas", Label: "Christmas", EndsOn: "2026-12-26"},
		{Slot: discovery.SlotSearchSuggestion, Key: "tips", Label: "Tips", Query: "tips", Icon: "lightbulb", SortOrder: 40, Hidden: true},
	}
	doc := buildPublicDiscovery(rows, now)
	if doc.Today != "2027-01-13" || doc.TZOffsetMinutes != 330 {
		t.Errorf("today %s offset %d", doc.Today, doc.TZOffsetMinutes)
	}
	plan := doc.Slots[discovery.SlotTodaysPlan]
	if len(plan) == 0 || plan[0].Key != "poya_temples" {
		t.Fatalf("poya first: %+v", plan)
	}
	if a := plan[0].Areas; len(a) != 1 || a[0].ID != "area_kandy" || a[0].RadiusKm <= 0 || a[0].Lat == 0 {
		t.Errorf("area with its centre: %+v", a)
	}
	for _, it := range plan {
		switch it.Key {
		case "gone_area", "vesak", "xmas":
			t.Errorf("%s should not be served", it.Key)
		case "drinks_friends":
			if !it.BuiltIn || it.Edited || it.Moment != "drinks_friends" {
				t.Errorf("built-in: %+v", it)
			}
		}
	}
	if len(plan) != 7 {
		t.Errorf("want the 6 built-ins and poya, got %d", len(plan))
	}
	for _, it := range doc.Slots[discovery.SlotSearchSuggestion] {
		if it.Key == "tips" {
			t.Error("hidden item served")
		}
	}
	for _, slot := range discovery.Slots {
		if _, ok := doc.Slots[slot]; !ok {
			t.Errorf("slot %s missing", slot)
		}
	}
}

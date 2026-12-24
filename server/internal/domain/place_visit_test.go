package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestPlaceVisitRoundTrip(t *testing.T) {
	free := 0
	v := PlaceVisit{Highlight: true, BestTime: "early", VisitMinutes: 90, EntryPriceLKR: &free,
		Occasions: []string{"occ_heritage"}, BestMonths: []int{1, 2, 3}}
	data := json.RawMessage(`{"name":"x","lat":7.29,"tags":["temple"],"visit":{"bestTime":"any"}}`)
	out, err := WithPlaceVisit(data, v)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := PlaceVisitFromData(out)
	if !ok || !reflect.DeepEqual(got, v) {
		t.Fatalf("round trip = %+v %v, want %+v", got, ok, v)
	}
	// Other keys are kept.
	var doc map[string]any
	_ = json.Unmarshal(out, &doc)
	if doc["name"] != "x" || doc["lat"] != 7.29 || len(doc["tags"].([]any)) != 1 {
		t.Errorf("other keys changed: %s", out)
	}
	// The JSON names are the shared spec's, and a free entry (0) is kept.
	visit, _ := json.Marshal(doc["visit"])
	want := `{"bestMonths":[1,2,3],"bestTime":"early","entryPriceLkr":0,"highlight":true,"occasions":["occ_heritage"],"visitMinutes":90}`
	if string(visit) != want {
		t.Errorf("visit JSON = %s, want %s", visit, want)
	}
	// A zero value removes the key.
	out, _ = WithPlaceVisit(out, PlaceVisit{})
	if _, ok := PlaceVisitFromData(out); ok {
		t.Errorf("zero visit kept: %s", out)
	}
	// Empty or missing data.
	if _, ok := PlaceVisitFromData(nil); ok {
		t.Error("nil data has a visit")
	}
	if out, err := WithPlaceVisit(nil, PlaceVisit{VisitMinutes: 30}); err != nil || string(out) != `{"visit":{"visitMinutes":30}}` {
		t.Errorf("from nil = %s %v", out, err)
	}
}

func TestPlaceVisitClean(t *testing.T) {
	price := 5000
	got, err := PlaceVisit{BestTime: " Sunset ", VisitMinutes: 60, EntryPriceLKR: &price,
		Occasions:  []string{"occ_viewpoint", "occ_nope", "feat_wifi", "occ_viewpoint", "occ_sunset"},
		BestMonths: []int{12, 1, 12, 2}}.Clean()
	if err != nil {
		t.Fatal(err)
	}
	want := PlaceVisit{BestTime: "sunset", VisitMinutes: 60, EntryPriceLKR: &price,
		Occasions: []string{"occ_viewpoint", "occ_sunset"}, BestMonths: []int{1, 2, 12}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Clean = %+v, want %+v", got, want)
	}
	neg := -1
	for name, v := range map[string]PlaceVisit{
		"best time": {BestTime: "noon"},
		"minutes":   {VisitMinutes: 2000},
		"price":     {EntryPriceLKR: &neg},
		"month":     {BestMonths: []int{13}},
	} {
		if _, err := v.Clean(); !errors.Is(err, ErrBadPlaceVisit) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

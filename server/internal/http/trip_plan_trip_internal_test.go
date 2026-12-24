package httpapi

import (
	"slices"
	"testing"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
)

func fptr(v float64) *float64 { return &v }

func testStoredTrip() domain.UserTrip {
	tier := 3
	return domain.UserTrip{
		ID: "trp_1", Party: "family", Interests: []string{"int_wildlife"}, BudgetTier: &tier, Pace: "packed",
		Stops: []domain.TripStop{
			{ID: "s0", DestinationID: "kandy", Lat: fptr(7.29), Lng: fptr(80.63), StartDate: "2027-03-08", EndDate: "2027-03-10"},
			{ID: "s1", DestinationID: "ella", StartDate: "2027-03-11", EndDate: "2027-03-13"},
			{ID: "s2", DestinationID: "galle", Lat: fptr(6.05), Lng: fptr(80.22), StartDate: "2027-03-14"},
		},
		Items: []domain.TripItem{
			{ID: "i1", Date: "2027-03-08", PlaceID: "plc_temple"},
			{ID: "i2", Date: "2027-03-09", Custom: "Cooking class"},
			{ID: "i3", Date: "2027-03-12", PlaceID: "plc_rock", Skipped: true},
		},
	}
}

func TestTripDayFromPicksTheStopByDate(t *testing.T) {
	trip := testStoredTrip()
	for date, want := range map[string]string{
		"2027-03-08": "kandy", "2027-03-10": "kandy", "2027-03-11": "ella", "2027-03-13": "ella",
		"2027-03-14": "galle", "2027-03-15": "", "2027-03-07": "",
	} {
		td := tripDayFrom(trip, nil, date)
		if td.DestinationID != want || td.HasStop != (want != "") {
			t.Errorf("%s: stop %q (has %v), want %q", date, td.DestinationID, td.HasStop, want)
		}
	}
	if td := tripDayFrom(trip, nil, "2027-03-09"); td.Lat == nil || *td.Lat != 7.29 {
		t.Errorf("kandy stop coords = %v", td.Lat)
	}
	if td := tripDayFrom(trip, nil, "2027-03-12"); td.Lat != nil {
		t.Errorf("ella stop has no coords of its own, got %v", *td.Lat)
	}
	td := tripDayFrom(trip, nil, "2027-03-09")
	if td.Party != "family" || td.Pace != "packed" || td.BudgetTier != 3 || !slices.Equal(td.Interests, []string{"int_wildlife"}) {
		t.Errorf("trip defaults = %+v", td)
	}
}

func TestTripDayFromExclusionsAndFeedback(t *testing.T) {
	fb := []domain.TripFeedback{
		{PlaceID: "plc_lake", Action: "skip"},
		{PlaceID: "plc_market", Action: "pick"},
		{PlaceID: "plc_falls", Action: "swap"},
		{PlaceID: "plc_lake", Action: "pick"}, // changed their mind: last wins
		{PlaceID: "plc_market", Action: "skip"},
		{PlaceID: "plc_spice", Action: "pick"},
		{PlaceID: "plc_temple", Action: "pick"}, // already an item
	}
	td := tripDayFrom(testStoredTrip(), fb, "2027-03-09")
	wantEx := []string{"plc_temple", "plc_rock", "plc_market", "plc_falls"}
	if !slices.Equal(td.Exclude, wantEx) {
		t.Errorf("exclude = %v, want %v (items, then last-action skips and swaps)", td.Exclude, wantEx)
	}
	if want := []string{"plc_lake", "plc_spice", "plc_temple"}; !slices.Equal(td.Picked, want) {
		t.Errorf("picked = %v, want %v", td.Picked, want)
	}
}

func TestPickedPlaceTagsFromNearbyAndCatalog(t *testing.T) {
	fb := matching.FallbackMode("restaurants", 0)
	cands := []matching.Candidate{{PlaceID: "near", Fallback: &fb, Cuisines: []string{"cui_sri_lankan"}}}
	maps := map[string]map[string]any{
		"far": {"categoryId": "attractions", "visit": map[string]any{"occasions": []any{"occ_heritage"}}},
	}
	got := pickedPlaceTags(cands, maps, []string{"near", "far", "gone"}, 6)
	if !slices.Contains(got, "cui_sri_lankan") || !slices.Contains(got, "occ_heritage") {
		t.Errorf("picked tags = %v", got)
	}
	if pickedPlaceTags(cands, maps, nil, 6) != nil {
		t.Error("no picks should give no tags")
	}
}

func TestAreaDestination(t *testing.T) {
	list := []domain.Destination{{ID: "kandy", Name: "Kandy"}, {ID: "nuwara-eliya", Name: "Nuwara Eliya"}}
	for area, want := range map[string]string{
		"Kandy": "kandy", "Nuwara Eliya, Sri Lanka": "nuwara-eliya", " nuwara-eliya ": "nuwara-eliya", "Paris": "", "": "",
	} {
		d, ok := areaDestination(list, area)
		if d.ID != want || ok != (want != "") {
			t.Errorf("%q = %q %v, want %q", area, d.ID, ok, want)
		}
	}
}

func TestMergeDayPicks(t *testing.T) {
	stop := func(ref, placeID, at, note string) guidePlanStop {
		return guidePlanStop{Time: at, Note: note, DurationMin: 45, Place: guidePlanPlace{Ref: ref, PlaceID: placeID, Name: ref}}
	}
	stops := []guidePlanStop{
		stop("g:fort", "", "09:00", "model fort"),            // Google place, catalog has morning picks
		stop("p:plc_cafe", "plc_cafe", "12:30", "own lunch"), // the planner's top lunch place too
		stop("p:plc_meh", "plc_meh", "10:00", "own morning"), // the planner ranks it below another
		stop("g:show", "", "19:30", "model show"),            // catalog has nothing at dinner
		stop("p:plc_old", "plc_old", "17:45", "old sunset"),  // already used on an earlier day
		stop("p:plc_x", "plc_x", "", "no time"),              // no slot
	}
	slots := []string{"slot_morning", "slot_lunch", "slot_morning", "slot_dinner", "slot_sunset", ""}
	picks := map[string][]string{
		"slot_morning": {"plc_bad", "plc_temple", "plc_lake", "plc_meh"},
		"slot_lunch":   {"plc_cafe", "plc_rice"},
	}
	used := map[string]bool{"plc_old": true}
	resolve := func(id string) (plannerPick, bool) {
		if id == "plc_bad" {
			return plannerPick{}, false
		}
		return plannerPick{Place: guidePlanPlace{Ref: "p:" + id, PlaceID: id, Name: id}, Note: "why " + id, DurationMin: 90}, true
	}
	got := mergeDayPicks(stops, slots, picks, used, resolve)
	refs := []string{}
	for _, st := range got {
		refs = append(refs, st.Place.Ref)
	}
	if want := []string{"p:plc_temple", "p:plc_cafe", "p:plc_lake", "g:show", "p:plc_x"}; !slices.Equal(refs, want) {
		t.Fatalf("stops = %v, want %v", refs, want)
	}
	if got[0].Note != "why plc_temple" || got[0].Time != "09:00" || got[0].DurationMin != 90 {
		t.Errorf("planner stop = %+v", got[0])
	}
	if got[1].Note != "own lunch" || got[3].Note != "model show" {
		t.Errorf("kept stops lost their notes: %q %q", got[1].Note, got[3].Note)
	}
	for _, id := range []string{"plc_temple", "plc_cafe", "plc_x"} {
		if !used[id] {
			t.Errorf("%s not marked used", id)
		}
	}
	// The same place isn't offered twice in a plan.
	again := mergeDayPicks([]guidePlanStop{stop("g:a", "", "09:00", ""), stop("g:b", "", "09:30", "")},
		[]string{"slot_morning", "slot_morning"}, picks, used, resolve)
	if again[0].Place.Ref != "p:plc_meh" || again[1].Place.Ref != "g:b" {
		t.Errorf("second day = %v %v, want the one unused morning place then the model's", again[0].Place.Ref, again[1].Place.Ref)
	}
}

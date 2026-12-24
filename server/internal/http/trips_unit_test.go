package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestValidateTripStopsIDs(t *testing.T) {
	stops := []domain.TripStop{
		{ID: "tst_keep", DestinationID: "Kandy", StartDate: "2027-01-10", EndDate: "2027-01-12"},
		{ID: "tst_from_another_trip", BaseLabel: "Knuckles"},
		{ID: "tst_keep", DestinationID: "ella"},
	}
	if msg := validateTripStops(stops, map[string]bool{"tst_keep": true}); msg != "" {
		t.Fatal(msg)
	}
	if stops[0].ID != "tst_keep" || stops[0].DestinationID != "kandy" {
		t.Errorf("first stop = %+v, want its own id kept and the id lowercased", stops[0])
	}
	if stops[1].ID == "tst_from_another_trip" || stops[2].ID == "tst_keep" {
		t.Errorf("ids not regenerated: %q %q", stops[1].ID, stops[2].ID)
	}

	lat := 7.0
	for name, bad := range map[string]domain.TripStop{
		"no place":       {},
		"lat only":       {DestinationID: "kandy", Lat: &lat},
		"backward dates": {DestinationID: "kandy", StartDate: "2027-01-10", EndDate: "2027-01-09"},
		"bad dest id":    {DestinationID: "kandy/../x"},
	} {
		if msg := validateTripStops([]domain.TripStop{bad}, nil); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidateTripItem(t *testing.T) {
	it, msg := validateTripItem(addTripItemReq{Date: "2027-01-10", Slot: "slot_lunch", PlaceID: "plc_1"})
	if msg != "" || it.Time == nil || *it.Time != 12*60+30 {
		t.Fatalf("item = %+v, %q; want slot_lunch's 12:30", it, msg)
	}
	if it, _ := validateTripItem(addTripItemReq{Date: "2027-01-10", Custom: "Pack snacks"}); it.Time != nil {
		t.Errorf("no slot, no time: got %v", *it.Time)
	}
	late := 1440
	for name, req := range map[string]addTripItemReq{
		"two kinds": {Date: "2027-01-10", PlaceID: "p", Custom: "x"},
		"no kind":   {Date: "2027-01-10"},
		"bad date":  {Date: "10/01/2027", PlaceID: "p"},
		"bad slot":  {Date: "2027-01-10", Slot: "Morning!", PlaceID: "p"},
		"late time": {Date: "2027-01-10", PlaceID: "p", Time: &late},
	} {
		if _, msg := validateTripItem(req); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidateTripDetails(t *testing.T) {
	tier := 5
	for name, tr := range map[string]domain.UserTrip{
		"party":    {Party: "crowd"},
		"pace":     {Pace: "fast"},
		"budget":   {BudgetTier: &tier},
		"interest": {Interests: []string{"Hiking Trips"}},
		"too long": {StartDate: "2027-01-01", EndDate: "2029-01-01"},
	} {
		tr := tr
		if msg := validateTripDetails(&tr); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := domain.UserTrip{Name: " Hills ", Party: "couple", Pace: "relaxed", Interests: []string{"int_hiking", "int_hiking"}}
	if msg := validateTripDetails(&ok); msg != "" || ok.Name != "Hills" || len(ok.Interests) != 1 {
		t.Fatalf("valid trip: %q %+v", msg, ok)
	}
}

func TestStopOnDate(t *testing.T) {
	stops := []domain.TripStop{
		{ID: "a", StartDate: "2027-01-10", EndDate: "2027-01-12"},
		{ID: "b", StartDate: "2027-01-13"},
		{ID: "c"},
	}
	for date, want := range map[string]string{"2027-01-10": "a", "2027-01-12": "a", "2027-01-13": "b", "2027-01-14": "", "2027-01-09": ""} {
		got := stopOnDate(stops, date)
		if (got == nil && want != "") || (got != nil && got.ID != want) {
			t.Errorf("%s: got %+v, want %q", date, got, want)
		}
	}
}

func TestWeeklyServiceRunsOn(t *testing.T) {
	monday := time.Date(2027, 1, 11, 0, 0, 0, 0, sriLankaLocation)
	avail := domain.ServiceAvailabilityDoc{"monday": {{Start: "07:00", End: "09:00"}}}
	svc := domain.BookableService{Availability: &avail}
	if runs, w := weeklyServiceRunsOn(svc, monday); !runs || len(w) != 1 {
		t.Errorf("monday: runs=%v windows=%v", runs, w)
	}
	if runs, _ := weeklyServiceRunsOn(svc, monday.AddDate(0, 0, 1)); runs {
		t.Error("tuesday: runs, want not")
	}
	svc.BlackoutDates = []string{"2027-01-11"}
	if runs, _ := weeklyServiceRunsOn(svc, monday); runs {
		t.Error("blacked-out monday: runs, want not")
	}
	if runs, _ := weeklyServiceRunsOn(domain.BookableService{}, monday); !runs {
		t.Error("no availability rule: want runs (vendor hours decide)")
	}
}

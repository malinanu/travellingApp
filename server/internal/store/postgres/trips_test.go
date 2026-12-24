package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func stopSummary(st domain.TripStop) string {
	s := st.DestinationID + "|" + st.BaseLabel + "|" + st.StartDate + ".." + st.EndDate
	if st.Lat != nil {
		s += "|geo"
	}
	return s
}

func TestDeriveTripStops(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want []string
	}{
		{
			name: "back-to-back days in one place make one stop; a day with no place ends it",
			doc: `{"startDate":"2027-01-10","days":[
				{"id":"d1","stops":[],"location":"Kandy","regionId":"kandy"},
				{"id":"d2","stops":[],"location":"Kandy","regionId":"kandy"},
				{"id":"d3","stops":[]},
				{"id":"d4","stops":[],"location":"Nuwara Eliya"}]}`,
			want: []string{"kandy|Kandy|2027-01-10..2027-01-11|geo", "nuwara-eliya|Nuwara Eliya|2027-01-13..2027-01-13|geo"},
		},
		{
			name: "segments win over day locations and can run past the days list",
			doc: `{"startDate":"2027-02-01","days":[
				{"id":"d1","stops":[],"location":"Galle","regionId":"galle"},
				{"id":"d2","stops":[]}],
				"segments":[
				{"id":"s1","location":"Colombo","regionId":"colombo","startDay":1,"endDay":2},
				{"id":"s2","location":"Ella","startDay":3,"endDay":4}]}`,
			want: []string{"colombo|Colombo|2027-02-01..2027-02-02|geo", "ella|Ella|2027-02-03..2027-02-04|geo"},
		},
		{
			name: "an unknown typed place keeps its label; the same place later is a new stop",
			doc: `{"startDate":"2027-03-01","days":[
				{"id":"d1","stops":[],"location":"Knuckles Range"},
				{"id":"d2","stops":[],"location":"knuckles range"},
				{"id":"d3","stops":[],"regionId":"kandy"},
				{"id":"d4","stops":[],"location":"Knuckles Range"}]}`,
			want: []string{"|Knuckles Range|2027-03-01..2027-03-02", "kandy||2027-03-03..2027-03-03|geo", "|Knuckles Range|2027-03-04..2027-03-04"},
		},
		{
			name: "no real start date: stops without dates",
			doc:  `{"startDate":"2026-02-30","days":[{"id":"d1","stops":[],"regionId":"mirissa"}]}`,
			want: []string{"mirissa||..|geo"},
		},
		{
			name: "junk days and segments are ignored",
			doc:  `{"startDate":"2027-01-01","days":{},"segments":[{"location":"Ella","startDay":0,"endDay":2}]}`,
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DeriveTripStops("trp_x", json.RawMessage(tc.doc))
			if len(got) != len(tc.want) {
				t.Fatalf("got %d stops %+v, want %v", len(got), got, tc.want)
			}
			for i, st := range got {
				if s := stopSummary(st); s != tc.want[i] {
					t.Errorf("stop %d = %q, want %q", i, s, tc.want[i])
				}
				if wantID := "trp_x-s" + string(rune('0'+i)); st.ID != wantID {
					t.Errorf("stop %d id = %q, want %q", i, st.ID, wantID)
				}
			}
		})
	}
}

func TestSummarizeTripDoc(t *testing.T) {
	sum := SummarizeTripDoc(json.RawMessage(`{"name":"Hills","startDate":"2027-01-10","days":[{},{}],
		"segments":[{"location":"Ella","startDay":2,"endDay":5}]}`))
	if sum.Name != "Hills" || sum.StartDate != "2027-01-10" || sum.EndDate != "2027-01-14" || sum.Days != 5 {
		t.Fatalf("summary = %+v", sum)
	}
	if bad := SummarizeTripDoc(json.RawMessage(`{"startDate":"soon","days":[{}]}`)); bad.StartDate != "" || bad.EndDate != "" {
		t.Fatalf("bad start date summary = %+v", bad)
	}
}

func makeTripUsers(t *testing.T, store *Store, ids ...string) {
	t.Helper()
	ctx := context.Background()
	for _, id := range ids {
		if err := store.CreateUser(ctx, domain.User{ID: id, Email: id + "@tripstest.dev", PasswordHash: "x",
			Role: domain.RoleTraveller, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, id)
		}
	})
}

// Only the owner can read or change a trip; for anyone else it doesn't
// exist.
func TestUserTripOwnership(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	owner, other := "usr_trips_own_a", "usr_trips_own_b"
	_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, owner, other)
	makeTripUsers(t, store, owner, other)

	lat, lng := 7.29, 80.63
	trip, err := store.CreateUserTrip(ctx, domain.UserTrip{ID: "trp_own_test", OwnerID: owner, Name: "Hills",
		StartDate: "2027-01-10", EndDate: "2027-01-12",
		Stops: []domain.TripStop{{ID: "tst_own_1", DestinationID: "kandy", Lat: &lat, Lng: &lng, StartDate: "2027-01-10", EndDate: "2027-01-12"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(trip.Stops) != 1 || trip.IsCurrent {
		t.Fatalf("created trip = %+v", trip)
	}
	item, err := store.AddTripItem(ctx, owner, trip.ID, domain.TripItem{ID: "tit_own_1", Date: "2027-01-10", Slot: "slot_morning", PlaceID: "plc_1", By: owner})
	if err != nil {
		t.Fatal(err)
	}

	notFound := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s by another user: err = %v, want ErrNotFound", what, err)
		}
	}
	_, err = store.UserTripByID(ctx, other, trip.ID)
	notFound("get", err)
	_, err = store.UpdateUserTrip(ctx, domain.UserTrip{ID: trip.ID, OwnerID: other, Name: "Mine now"}, nil, nil)
	notFound("update", err)
	_, err = store.ReplaceTripStops(ctx, other, trip.ID, []domain.TripStop{})
	notFound("replace stops", err)
	_, err = store.AddTripItem(ctx, other, trip.ID, domain.TripItem{ID: "tit_own_2", Date: "2027-01-10", Custom: "x", By: other})
	notFound("add item", err)
	skip := true
	_, err = store.UpdateTripItem(ctx, other, trip.ID, item.ID, false, nil, &skip)
	notFound("update item", err)
	notFound("delete item", store.DeleteTripItem(ctx, other, trip.ID, item.ID))
	_, err = store.AddTripFeedback(ctx, other, domain.TripFeedback{TripID: trip.ID, PlaceID: "plc_1", Action: "pick"})
	notFound("feedback", err)
	notFound("delete", store.DeleteUserTrip(ctx, other, trip.ID))
	if list, err := store.ListUserTrips(ctx, other); err != nil || len(list) != 0 {
		t.Errorf("other user's list = %v, %v; want empty", list, err)
	}

	got, err := store.UserTripByID(ctx, owner, trip.ID)
	if err != nil || got.Name != "Hills" || len(got.Stops) != 1 || len(got.Items) != 1 {
		t.Fatalf("owner's trip after others' attempts = %+v, %v", got, err)
	}
	if got.Items[0].Time != nil || got.Items[0].PlaceID != "plc_1" {
		t.Errorf("item = %+v", got.Items[0])
	}
	if _, err := store.AddTripFeedback(ctx, owner, domain.TripFeedback{TripID: trip.ID, PlaceID: "plc_1", Action: "skip", Slot: "slot_morning", Date: "2027-01-10"}); err != nil {
		t.Fatalf("owner feedback: %v", err)
	}
	if err := store.DeleteUserTrip(ctx, owner, trip.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
}

// PUT /me/trip's store path keeps the whole document, derives stops, keeps
// one current trip and still writes the old single-trip row.
func TestSaveCurrentTripDocRoundTrip(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	owner := "usr_trips_doc_a"
	_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, owner)
	makeTripUsers(t, store, owner)

	doc := json.RawMessage(`{"name":"Island loop","code":"TRP-Z9Z","startDate":"2027-01-10","collaborators":["u2"],
		"days":[{"id":"d1","stops":[{"id":"x1","placeId":"p1","time":540}]},{"id":"d2","stops":[]},{"id":"d3","stops":[]}],
		"segments":[{"id":"seg1","location":"Kandy","regionId":"kandy","startDay":1,"endDay":2},
		            {"id":"seg2","location":"Ella","regionId":"ella","startDay":3,"endDay":3}],
		"inspirations":[{"id":"i1","url":"https://example.com/a","title":"A","platform":"web","note":"","addedAt":"2026-12-01"}],
		"futureField":{"kept":true}}`)
	var legacy domain.Trip
	if err := json.Unmarshal(doc, &legacy); err != nil {
		t.Fatal(err)
	}
	saved, err := store.SaveCurrentTripDoc(ctx, owner, "trp_doc_first", doc, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.IsCurrent || saved.Name != "Island loop" || saved.StartDate != "2027-01-10" || saved.EndDate != "2027-01-12" {
		t.Fatalf("saved = %+v", saved)
	}
	if len(saved.Stops) != 2 || saved.Stops[0].DestinationID != "kandy" || saved.Stops[1].EndDate != "2027-01-12" {
		t.Fatalf("stops = %+v", saved.Stops)
	}

	got, err := store.CurrentTripDoc(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	var want, have any
	_ = json.Unmarshal(doc, &want)
	_ = json.Unmarshal(got, &have)
	wb, _ := json.Marshal(want)
	hb, _ := json.Marshal(have)
	if string(wb) != string(hb) {
		t.Fatalf("doc changed:\n got %s\nwant %s", hb, wb)
	}

	// A second save updates the same current trip; a doc without places
	// leaves the stops alone.
	doc2 := json.RawMessage(`{"name":"Renamed","code":"TRP-Z9Z","startDate":"2027-01-11","collaborators":[],"days":[{"id":"d1","stops":[]}]}`)
	saved2, err := store.SaveCurrentTripDoc(ctx, owner, "trp_doc_second", doc2, domain.Trip{Name: "Renamed", Code: "TRP-Z9Z", StartDate: "2027-01-11"})
	if err != nil {
		t.Fatal(err)
	}
	if saved2.ID != saved.ID || saved2.Name != "Renamed" || len(saved2.Stops) != 2 {
		t.Fatalf("second save = %+v", saved2)
	}
	var legacyName string
	if err := store.Pool.QueryRow(ctx, `SELECT name FROM trips WHERE owner_id=$1`, owner).Scan(&legacyName); err != nil || legacyName != "Renamed" {
		t.Fatalf("legacy trips row = %q, %v", legacyName, err)
	}

	// Making another trip current moves the flag; deleting the current
	// trip leaves none and clears the legacy row.
	other, err := store.CreateUserTrip(ctx, domain.UserTrip{ID: "trp_doc_other", OwnerID: owner, Name: "Next", IsCurrent: true})
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.ListUserTrips(ctx, owner)
	if err != nil || len(list) != 2 || list[0].ID != other.ID || !list[0].IsCurrent || list[1].IsCurrent {
		t.Fatalf("list after switching current = %+v, %v", list, err)
	}
	if err := store.DeleteUserTrip(ctx, owner, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CurrentTripDoc(ctx, owner); !errors.Is(err, ErrNotFound) {
		t.Fatalf("current doc after deleting current trip: %v", err)
	}
	var n int
	_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM trips WHERE owner_id=$1`, owner).Scan(&n)
	if n != 0 {
		t.Fatalf("legacy row still there after deleting the current trip")
	}
}

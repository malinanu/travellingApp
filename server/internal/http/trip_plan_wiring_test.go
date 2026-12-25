package httpapi_test

// POST /api/v1/trip-plan/day with a stored trip (tripId) and with a
// destination instead of lat/lng, against the real store (skips without a
// database, see mustConnect).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/taxonomy"
)

// Two clusters far from other tests' places: the trip's first stop (a
// destination) and its second stop (lat/lng only), 110 km apart.
const wtLat, wtLng = 9.3000, 80.9000
const wtNorthLat = 10.3000

func allPicks(out map[string]any) []string {
	ids := []string{}
	for _, list := range tripSlotsNoT(out) {
		ids = append(ids, list...)
	}
	return ids
}

func tripSlotsNoT(out map[string]any) map[string][]string {
	got := map[string][]string{}
	slots, _ := out["slots"].([]any)
	for _, s := range slots {
		sm, _ := s.(map[string]any)
		picks, _ := sm["picks"].([]any)
		for _, p := range picks {
			pm, _ := p.(map[string]any)
			got[sm["slot"].(string)] = append(got[sm["slot"].(string)], pm["placeId"].(string))
		}
	}
	return got
}

// pickVisitor is a planned place's visitor scoring parts, nil when absent.
func pickVisitor(out map[string]any, placeID string) map[string]any {
	slots, _ := out["slots"].([]any)
	for _, s := range slots {
		sm, _ := s.(map[string]any)
		picks, _ := sm["picks"].([]any)
		for _, p := range picks {
			pm, _ := p.(map[string]any)
			if pm["placeId"] == placeID {
				v, _ := pm["visitor"].(map[string]any)
				return v
			}
		}
	}
	return nil
}

func TestTripPlanDayWithStoredTrip(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close) // registered first, so it runs after purge
	ctx := context.Background()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32)}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		// The visitor settings at their defaults (another test may have
		// left its own).
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='matching_visitor'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_wt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_wt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM destinations WHERE id = 'wt-dest'`)
	}
	purge()
	t.Cleanup(purge)

	place := func(id string, lat0, km float64, data string) {
		var m map[string]any
		must(t, json.Unmarshal([]byte(data), &m))
		m["lat"], m["lng"] = lat0+km/111.2, wtLng
		raw, _ := json.Marshal(m)
		must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: id, Data: raw}))
	}
	place("plc_wt_temple", wtLat, 1, `{"categoryId":"attractions","openNow":true,
		"visit":{"highlight":true,"bestTime":"morning","occasions":["occ_heritage","occ_sightseeing"]}}`)
	place("plc_wt_fort", wtLat, 2, `{"categoryId":"attractions","openNow":true,
		"visit":{"highlight":true,"bestTime":"morning","occasions":["occ_heritage"]}}`)
	place("plc_wt_ruins", wtLat, 3, `{"categoryId":"attractions","openNow":true,
		"visit":{"bestTime":"morning","occasions":["occ_heritage"]}}`)
	place("plc_wt_stall", wtLat, 1.5, `{"categoryId":"attractions","openNow":true,
		"visit":{"bestTime":"afternoon","occasions":["occ_market"]}}`)
	place("plc_wt_bazaar", wtLat, 4, `{"categoryId":"attractions","openNow":true,
		"visit":{"bestTime":"afternoon","occasions":["occ_market"]}}`)
	place("plc_wt_rice", wtLat, 0.5, `{"categoryId":"restaurants","openNow":true}`)
	place("plc_wt_north", wtNorthLat, 1, `{"categoryId":"attractions","openNow":true,
		"visit":{"highlight":true,"bestTime":"morning","occasions":["occ_heritage","occ_sightseeing"]}}`)
	_, err := store.CreateDestination(ctx, domain.Destination{ID: "wt-dest", Name: "Wiring Test", Region: "north",
		Lat: wtLat, Lng: wtLng, RadiusKm: 12, Active: true, BestMonths: []int{}, Tags: []string{}, AreaIDs: []string{}})
	must(t, err)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_wt_a", Email: "a@wt.dev", Role: domain.RoleTraveller},
		{ID: "usr_wt_b", Email: "b@wt.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	tokA := loginAs(t, srv, "a@wt.dev", "testpass123")
	tokB := loginAs(t, srv, "b@wt.dev", "testpass123")

	today := time.Now().In(taxonomy.Colombo())
	day := func(n int) string { return today.AddDate(0, 0, 200+n).Format("2006-01-02") }
	north, northLng := wtNorthLat, wtLng
	tier := 2
	trip, err := store.CreateUserTrip(ctx, domain.UserTrip{
		ID: "trp_wt_a", OwnerID: "usr_wt_a", Name: "North", StartDate: day(0), EndDate: day(4),
		Party: "couple", Interests: []string{"int_heritage_temples"}, BudgetTier: &tier, Pace: "balanced",
		Stops: []domain.TripStop{
			{ID: "trp_wt_a-s0", DestinationID: "wt-dest", StartDate: day(0), EndDate: day(1)},
			{ID: "trp_wt_a-s1", Lat: &north, Lng: &northLng, StartDate: day(2), EndDate: day(4)},
		},
	})
	must(t, err)
	_, err = store.AddTripItem(ctx, "usr_wt_a", trip.ID, domain.TripItem{ID: "itm_wt_1", Date: day(0), Slot: "slot_morning", PlaceID: "plc_wt_temple", By: "usr_wt_a"})
	must(t, err)
	for _, fb := range []domain.TripFeedback{
		{TripID: trip.ID, PlaceID: "plc_wt_fort", Action: "skip", Slot: "slot_morning", Date: day(0)},
		{TripID: trip.ID, PlaceID: "plc_wt_stall", Action: "pick", Slot: "slot_afternoon", Date: day(0)},
	} {
		_, err := store.AddTripFeedback(ctx, "usr_wt_a", fb)
		must(t, err)
	}
	const path = "/api/v1/trip-plan/day"

	// The owner, no lat/lng: the first stop (a destination) on day 0, the
	// item and the skip left out, the pick's market tag boosted.
	code, out := matchCall(t, srv, tokA, http.MethodPost, path, map[string]any{"date": day(0), "tripId": trip.ID})
	if code != http.StatusOK {
		t.Fatalf("plan with trip: %d %v", code, out)
	}
	if out["tripId"] != trip.ID || out["destinationId"] != "wt-dest" {
		t.Errorf("echo = %v %v", out["tripId"], out["destinationId"])
	}
	picks := allPicks(out)
	for _, id := range []string{"plc_wt_temple", "plc_wt_fort", "plc_wt_north"} {
		if slices.Contains(picks, id) {
			t.Errorf("%s planned on day 0 (in the trip, skipped, or at the other stop): %v", id, tripSlotsNoT(out))
		}
	}
	if m := tripSlotsNoT(out)["slot_morning"]; len(m) == 0 || m[0] != "plc_wt_ruins" {
		t.Errorf("morning = %v, want the ruins once the temple and fort are out", m)
	}
	if v := pickVisitor(out, "plc_wt_bazaar"); v == nil || v["picked"].(float64) <= 0 {
		t.Errorf("bazaar (a market, like the picked stall) visitor = %v, want picked points", v)
	}
	if v := pickVisitor(out, "plc_wt_ruins"); v == nil || v["picked"].(float64) != 0 {
		t.Errorf("ruins visitor = %v, want no picked points", v)
	}

	// Day 3 is at the second stop, by its own lat/lng.
	code, out = matchCall(t, srv, tokA, http.MethodPost, path, map[string]any{"date": day(3), "tripId": trip.ID})
	if code != http.StatusOK {
		t.Fatalf("plan day 3: %d %v", code, out)
	}
	if p := allPicks(out); !slices.Contains(p, "plc_wt_north") || slices.Contains(p, "plc_wt_ruins") {
		t.Errorf("day 3 picks = %v, want the north stop's place only", p)
	}

	// Request fields win over the trip's stop.
	code, out = matchCall(t, srv, tokA, http.MethodPost, path, map[string]any{"date": day(3), "tripId": trip.ID, "lat": wtLat, "lng": wtLng})
	if p := allPicks(out); code != http.StatusOK || slices.Contains(p, "plc_wt_north") || slices.Contains(p, "plc_wt_temple") {
		t.Errorf("lat/lng over the trip's stop: %d %v (the trip's item still left out)", code, p)
	}

	// Another traveller's trip id is ignored: nothing from it is used.
	code, out = matchCall(t, srv, tokB, http.MethodPost, path, map[string]any{"date": day(0), "tripId": trip.ID, "lat": wtLat, "lng": wtLng})
	if code != http.StatusOK || out["tripId"] != nil {
		t.Fatalf("foreign trip: %d tripId=%v", code, out["tripId"])
	}
	if p := allPicks(out); !slices.Contains(p, "plc_wt_temple") || !slices.Contains(p, "plc_wt_fort") {
		t.Errorf("foreign trip's item or skip leaked into the plan: %v", p)
	}
	if v := pickVisitor(out, "plc_wt_bazaar"); v != nil && v["picked"].(float64) != 0 {
		t.Errorf("foreign trip's picks boosted the bazaar: %v", v)
	}
	if code, out := matchCall(t, srv, tokB, http.MethodPost, path, map[string]any{"date": day(0), "tripId": trip.ID}); code != http.StatusBadRequest {
		t.Errorf("foreign trip without lat/lng: %d %v, want 400", code, out)
	}
	// A guest's trip id is ignored too.
	if code, out := matchCall(t, srv, "", http.MethodPost, path, map[string]any{"date": day(0), "tripId": trip.ID}); code != http.StatusBadRequest {
		t.Errorf("guest with a trip id and no lat/lng: %d %v, want 400", code, out)
	}

	// A destination stands in for lat/lng.
	code, out = matchCall(t, srv, "", http.MethodPost, path, map[string]any{"date": day(0), "destinationId": "wt-dest"})
	if code != http.StatusOK || out["destinationId"] != "wt-dest" {
		t.Fatalf("destination only: %d %v", code, out)
	}
	if m := tripSlotsNoT(out)["slot_morning"]; len(m) == 0 || m[0] != "plc_wt_temple" {
		t.Errorf("destination morning = %v, want the temple first", m)
	}
	if code, out := matchCall(t, srv, "", http.MethodPost, path, map[string]any{"date": day(0), "destinationId": "nowhere"}); code != http.StatusBadRequest {
		t.Errorf("unknown destination: %d %v, want 400", code, out)
	}
}

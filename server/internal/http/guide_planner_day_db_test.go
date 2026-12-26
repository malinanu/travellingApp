package httpapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/taxonomy"
)

// propose_trip_plan takes its catalog places from the day planner: a weak
// catalog pick of the model's is replaced by the planner's top place for
// the slot, and a Google place stays where the catalog has nothing.
func TestProposeTripPlanUsesTheDayPlanner(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='matching_visitor'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_gpd_%'`)
		store.Pool.Exec(ctx, `DELETE FROM geo_places WHERE id = 'geo_gpd_show'`)
	}
	purge()
	t.Cleanup(purge)

	const lat, lng = 9.0500, 81.6500
	place := func(id string, km float64, data string) {
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatal(err)
		}
		m["lat"], m["lng"] = lat+km/111.2, lng
		raw, _ := json.Marshal(m)
		if err := store.UpsertPlace(ctx, domain.Place{ID: id, Name: id, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	place("plc_gpd_temple", 1, `{"categoryId":"attractions","openNow":true,
		"visit":{"highlight":true,"bestTime":"morning","visitMinutes":75,"occasions":["occ_heritage","occ_sightseeing"]}}`)
	place("plc_gpd_shed", 8, `{"categoryId":"attractions","openNow":true}`)
	geoID, err := store.UpsertGeoPlace(ctx, domain.GeoPlace{ID: "geo_gpd_show", GooglePlaceID: "gpd-test-show", Name: "Night Show", Lat: lat, Lng: lng})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32)}
	s := New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	turn := newGuideTurn(nil, guideLocation{})
	start := time.Now().In(taxonomy.Colombo()).AddDate(0, 0, 120).Format("2006-01-02")
	args, _ := json.Marshal(map[string]any{
		"message": "Here you go", "title": "A day out", "startDate": start,
		"days": []map[string]any{{"title": "Day 1", "stops": []map[string]any{
			{"ref": "p:plc_gpd_shed", "time": "09:00", "note": "model's pick"},
			{"ref": "g:" + geoID, "time": "21:30", "note": "evening show"},
		}}},
	})
	res, handled := s.runPlannerTool(ctx, gemini.ToolCall{Function: gemini.FunctionCall{Name: "propose_trip_plan", Arguments: string(args)}}, turn, nil)
	if !handled || turn.payload == nil || turn.payload.Plan == nil {
		t.Fatalf("propose_trip_plan = %s", res)
	}
	stops := turn.payload.Plan.Days[0].Stops
	if len(stops) != 2 {
		t.Fatalf("stops = %+v", stops)
	}
	if stops[0].Place.PlaceID != "plc_gpd_temple" || stops[0].Time != "09:00" || stops[0].DurationMin != 75 || stops[0].Note == "model's pick" {
		t.Errorf("morning stop = %+v, want the planner's temple at the model's time", stops[0])
	}
	if stops[1].Place.GeoPlaceID != geoID || stops[1].Note != "evening show" {
		t.Errorf("evening stop = %+v, want the model's Google place kept (no catalog dinner place)", stops[1])
	}
}

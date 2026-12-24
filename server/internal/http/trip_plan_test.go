package httpapi_test

// POST /api/v1/trip-plan/day and /admin/settings/matching-visitor against
// the real store (skips without a database, see mustConnect).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/taxonomy"
)

// Far from the places other tests make, so only ours are near.
const tpLat, tpLng = 8.6000, 80.2000

func tripSlots(t *testing.T, out map[string]any) map[string][]string {
	t.Helper()
	got := map[string][]string{}
	slots, _ := out["slots"].([]any)
	for _, s := range slots {
		sm, _ := s.(map[string]any)
		picks, _ := sm["picks"].([]any)
		ids := []string{}
		for _, p := range picks {
			pm, _ := p.(map[string]any)
			ids = append(ids, pm["placeId"].(string))
		}
		got[sm["slot"].(string)] = ids
	}
	return got
}

func TestTripPlanDayEndpoint(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close) // registered first so it runs after purge
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@tptest.dev"},
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='matching_visitor'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id='matching_visitor'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_tptest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_tptest_%'`)
	}
	purge()
	t.Cleanup(purge)

	place := func(id, name string, km float64, data string) {
		lat := tpLat + km/111.2
		var m map[string]any
		must(t, json.Unmarshal([]byte(data), &m))
		m["lat"], m["lng"] = lat, tpLng
		raw, _ := json.Marshal(m)
		must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: name, Data: raw}))
	}
	// Shut right now (openNow false) but a day months ahead isn't today:
	// the temple must still be planned.
	place("plc_tptest_temple", "Test Temple", 1, `{"categoryId":"attractions","openNow":false,
		"visit":{"highlight":true,"bestTime":"morning","visitMinutes":90,"occasions":["occ_heritage","occ_sightseeing"]}}`)
	place("plc_tptest_ruins", "Test Ruins", 3, `{"categoryId":"attractions","openNow":true,
		"visit":{"bestTime":"morning","occasions":["occ_heritage"]}}`)
	place("plc_tptest_tank", "Test Tank Bund", 2, `{"categoryId":"parks","openNow":true,
		"visit":{"bestTime":"sunset","occasions":["occ_sunset","occ_viewpoint"]}}`)
	place("plc_tptest_rice1", "Test Rice 1", 0.5, `{"categoryId":"restaurants","openNow":true}`)
	place("plc_tptest_rice2", "Test Rice 2", 1.5, `{"categoryId":"restaurants","openNow":true}`)
	place("plc_tptest_rice3", "Test Rice 3", 4, `{"categoryId":"restaurants","openNow":true}`)

	today := time.Now().In(taxonomy.Colombo())
	far := today.AddDate(0, 0, 300).Format("2006-01-02")
	req := map[string]any{"date": far, "destinationId": "anuradhapura", "lat": tpLat, "lng": tpLng,
		"party": "couple", "interests": []string{"int_heritage_temples"}, "pace": "balanced"}

	code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", req)
	if code != http.StatusOK {
		t.Fatalf("plan day 300 days ahead: %d %v", code, out)
	}
	if out["date"] != far || out["destinationId"] != "anuradhapura" || out["profileUsed"] != "defaults" {
		t.Errorf("echo = %v %v %v", out["date"], out["destinationId"], out["profileUsed"])
	}
	if out["weather"] != nil {
		t.Errorf("weather on a day far past the forecast: %v", out["weather"])
	}
	slots := tripSlots(t, out)
	if len(slots) != 5 {
		t.Fatalf("slots = %v, want the 5 balanced ones", slots)
	}
	if m := slots["slot_morning"]; len(m) == 0 || m[0] != "plc_tptest_temple" {
		t.Errorf("morning = %v, want the highlighted temple first", m)
	}
	seen := map[string]bool{}
	for slot, ids := range slots {
		if len(ids) > 3 {
			t.Errorf("%s has %d picks", slot, len(ids))
		}
		for _, id := range ids {
			if seen[id] {
				t.Errorf("%s repeated in the day (%s)", id, slot)
			}
			seen[id] = true
		}
	}
	first, _ := out["slots"].([]any)[0].(map[string]any)
	if first["time"] != "09:00" || first["occasion"] == "" {
		t.Errorf("morning slot = %v %v", first["time"], first["occasion"])
	}
	pick, _ := first["picks"].([]any)[0].(map[string]any)
	if pl, _ := pick["place"].(map[string]any); pl["name"] != "Test Temple" || pick["matchPercent"] == nil || pick["visitor"] == nil || pick["occasion"] == "" {
		t.Errorf("pick = %v", pick)
	}

	// Places already in the trip are left out.
	req["excludePlaceIds"] = []string{"plc_tptest_temple"}
	code, out = matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", req)
	if code != http.StatusOK {
		t.Fatalf("plan with exclusions: %d %v", code, out)
	}
	for slot, ids := range tripSlots(t, out) {
		for _, id := range ids {
			if id == "plc_tptest_temple" {
				t.Errorf("excluded temple planned in %s", slot)
			}
		}
	}
	delete(req, "excludePlaceIds")

	// Relaxed drops the afternoon; asked-for slots win.
	req["pace"] = "relaxed"
	if _, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", req); len(tripSlots(t, out)) != 4 || tripSlots(t, out)["slot_afternoon"] != nil {
		t.Errorf("relaxed slots = %v", tripSlots(t, out))
	}
	req["slots"] = []string{"slot_dinner"}
	if _, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", req); len(tripSlots(t, out)) != 1 {
		t.Errorf("asked-for slots = %v", tripSlots(t, out))
	}
	delete(req, "slots")
	req["pace"] = "balanced"

	// Bad input.
	for name, body := range map[string]map[string]any{
		"past day":      {"date": today.AddDate(0, 0, -1).Format("2006-01-02"), "lat": tpLat, "lng": tpLng},
		"too far ahead": {"date": today.AddDate(0, 0, 402).Format("2006-01-02"), "lat": tpLat, "lng": tpLng},
		"bad date":      {"date": "14/02/2027", "lat": tpLat, "lng": tpLng},
		"no lat/lng":    {"date": far},
		"bad party":     {"date": far, "lat": tpLat, "lng": tpLng, "party": "crowd"},
		"bad pace":      {"date": far, "lat": tpLat, "lng": tpLng, "pace": "fast"},
		"unknown slots": {"date": far, "lat": tpLat, "lng": tpLng, "slots": []string{"slot_brunch"}},
	} {
		if code, got := matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, got)
		}
	}
	// Plain /match keeps its week.
	at := today.AddDate(0, 0, 30).Format(time.RFC3339)
	if code, _ := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", map[string]any{"lat": tpLat, "lng": tpLng, "at": at}); code != http.StatusBadRequest {
		t.Errorf("/match 30 days ahead: %d, want 400", code)
	}

	// Admin settings: settings.view reads, settings.edit writes.
	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_tptest_super", Email: "super@tptest.dev", Role: domain.RoleAdmin},
		{ID: "usr_tptest_admin", Email: "admin@tptest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	super := loginAs(t, srv, "super@tptest.dev", "testpass123")
	admin := loginAs(t, srv, "admin@tptest.dev", "testpass123")
	code, got := matchCall(t, srv, super, http.MethodGet, "/admin/settings/matching-visitor", nil)
	if code != http.StatusOK {
		t.Fatalf("GET visitor settings: %d %v", code, got)
	}
	conf, _ := got["config"].(map[string]any)
	if conf["enabled"] != true || conf["picksPerSlot"] != 3.0 {
		t.Errorf("default visitor config = %v", conf)
	}
	if code, _ := matchCall(t, srv, admin, http.MethodGet, "/admin/settings/matching-visitor", nil); code != http.StatusForbidden {
		t.Errorf("admin without settings.view GET: %d", code)
	}
	conf["picksPerSlot"] = 1
	if code, _ := matchCall(t, srv, admin, http.MethodPut, "/admin/settings/matching-visitor", conf); code != http.StatusForbidden {
		t.Errorf("admin without settings.edit PUT: %d", code)
	}
	bad := map[string]any{}
	for k, v := range conf {
		bad[k] = v
	}
	bad["slots"] = []map[string]any{
		{"id": "slot_dinner", "time": "19:30", "occasions": []string{"occ_dinner"}, "paces": []string{"relaxed", "balanced", "packed"}},
		{"id": "slot_lunch", "time": "12:30", "occasions": []string{"occ_lunch_long"}, "paces": []string{"relaxed", "balanced", "packed"}},
	}
	if code, got := matchCall(t, srv, super, http.MethodPut, "/admin/settings/matching-visitor", bad); code != http.StatusBadRequest {
		t.Errorf("slots out of order: %d %v", code, got)
	}
	if code, got := matchCall(t, srv, super, http.MethodPut, "/admin/settings/matching-visitor", conf); code != http.StatusOK {
		t.Fatalf("PUT visitor settings: %d %v", code, got)
	}
	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='settings.matching_visitor' AND target_id='matching_visitor'`).Scan(&audits))
	if audits != 1 {
		t.Errorf("audit rows = %d, want 1", audits)
	}
	_, out = matchCall(t, srv, "", http.MethodPost, "/api/v1/trip-plan/day", req)
	for slot, ids := range tripSlots(t, out) {
		if len(ids) > 1 {
			t.Errorf("%s has %d picks after picksPerSlot=1", slot, len(ids))
		}
	}
}

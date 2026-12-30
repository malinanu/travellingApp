package httpapi_test

// Taste profiles, dwell time and traveller types (taste.go) against the
// real store (skips without a database, see mustConnect).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taste"
)

func TestTasteFlow(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@tastetest.dev"},
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'taste'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id = 'taste'`)
		store.Pool.Exec(ctx, `DELETE FROM traveller_type_places`)
		store.Pool.Exec(ctx, `DELETE FROM user_traveller_types`)
		store.Pool.Exec(ctx, `DELETE FROM traveller_types`)
		store.Pool.Exec(ctx, `UPDATE taste_state SET last_event_id = 0, last_decay_at = NULL, last_grouped_at = NULL`)
		store.Pool.Exec(ctx, `DELETE FROM engine_events WHERE user_id LIKE 'usr_tt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM user_taste_profiles WHERE user_id LIKE 'usr_tt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_tt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_tt_%'`)
	}
	purge()
	t.Cleanup(purge)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	mkUser := func(id, email string, role domain.Role, interests []string) {
		u := domain.User{ID: id, Email: email, Role: role, Interests: interests, PasswordHash: pw, CreatedAt: now}
		must(t, store.CreateUser(ctx, u))
	}
	mkUser("usr_tt_super", "super@tastetest.dev", domain.RoleAdmin, nil)
	mkUser("usr_tt_me", "me@tastetest.dev", domain.RoleTraveller, []string{"surf"})

	place := func(id string, tags ...string) {
		b, _ := json.Marshal(map[string]any{"lat": 6.9, "lng": 79.85, "tags": tags})
		must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: "Taste test " + id, Data: b}))
	}
	place("plc_tt_beachbar", "surf", "nightlife")
	place("plc_tt_surfshack", "surf", "beach")
	place("plc_tt_trail", "hiking", "chill")
	place("plc_tt_lonely", "hiking")

	me := loginAs(t, srv, "me@tastetest.dev", "testpass123")

	// 1. Off by default: a stay is dropped, the profile says off.
	code, out := matchCall(t, srv, me, http.MethodGet, "/me/taste-profile", nil)
	if code != http.StatusOK || out["on"] != false {
		t.Fatalf("GET profile: %d %v", code, out)
	}
	dwell := map[string]any{"events": []map[string]any{{"kind": "dwell", "placeId": "plc_tt_surfshack", "data": map[string]any{"minutes": 45, "lat": 6.9}}}}
	if code, out := matchCall(t, srv, me, http.MethodPost, "/me/engine-events", dwell); code != http.StatusOK {
		t.Fatalf("POST dwell: %d %v", code, out)
	}
	if n := countRows(t, store, `SELECT count(*) FROM engine_events WHERE user_id = 'usr_tt_me' AND kind = 'dwell'`); n != 0 {
		t.Fatalf("a stay must not be kept with Learn my taste off: %d", n)
	}

	// 2. Turn it on: stays are kept with only their minutes.
	if code, out := matchCall(t, srv, me, http.MethodPut, "/me/taste-profile", map[string]any{"on": true}); code != http.StatusOK || out["on"] != true {
		t.Fatalf("PUT on: %d %v", code, out)
	}
	if code, _ := matchCall(t, srv, me, http.MethodPut, "/me/taste-profile", map[string]any{}); code != http.StatusBadRequest {
		t.Errorf("PUT without on: %d", code)
	}
	matchCall(t, srv, me, http.MethodPost, "/me/engine-events", dwell)
	bad := map[string]any{"events": []map[string]any{
		{"kind": "dwell", "placeId": "plc_tt_surfshack", "data": map[string]any{"minutes": 0}},
		{"kind": "dwell", "placeId": "", "data": map[string]any{"minutes": 30}},
		{"kind": "dwell", "placeId": "plc_tt_surfshack", "data": map[string]any{"minutes": 99999}},
	}}
	matchCall(t, srv, me, http.MethodPost, "/me/engine-events", bad)
	var data string
	must(t, store.Pool.QueryRow(ctx, `SELECT data::text FROM engine_events WHERE user_id = 'usr_tt_me' AND kind = 'dwell'`).Scan(&data))
	if data != `{"minutes": 45}` {
		t.Fatalf("stay data %s (bad ones must be dropped, extra keys stripped)", data)
	}

	// 3. Twelve beach people and twelve hikers, all opted in, with saves.
	var beach, hikers []string
	for i := 0; i < 12; i++ {
		b, h := fmt.Sprintf("usr_tt_b%02d", i), fmt.Sprintf("usr_tt_h%02d", i)
		mkUser(b, b+"@tastetest.dev", domain.RoleTraveller, []string{"surf"})
		mkUser(h, h+"@tastetest.dev", domain.RoleTraveller, []string{"hiking"})
		must(t, store.SetTasteLearning(ctx, b, true))
		must(t, store.SetTasteLearning(ctx, h, true))
		beach, hikers = append(beach, b), append(hikers, h)
	}
	at := time.Now()
	for _, u := range beach {
		_, err := store.InsertEngineEvents(ctx, u, []domain.EngineEvent{
			{Kind: domain.EngineSave, PlaceID: "plc_tt_beachbar", At: at},
			{Kind: domain.EngineDwell, PlaceID: "plc_tt_beachbar", At: at, Data: map[string]any{"minutes": 120}},
		})
		must(t, err)
	}
	for i, u := range hikers {
		evs := []domain.EngineEvent{{Kind: domain.EngineSave, PlaceID: "plc_tt_trail", At: at}}
		if i == 0 { // only one hiker went here: never on a heat map
			evs = append(evs, domain.EngineEvent{Kind: domain.EngineQRRedeem, PlaceID: "plc_tt_lonely", At: at})
		}
		_, err := store.InsertEngineEvents(ctx, u, evs)
		must(t, err)
	}
	// Someone who never opted in is not learned about.
	mkUser("usr_tt_out", "out@tastetest.dev", domain.RoleTraveller, []string{"beach"})
	_, err := store.InsertEngineEvents(ctx, "usr_tt_out", []domain.EngineEvent{{Kind: domain.EngineSave, PlaceID: "plc_tt_beachbar", At: at}})
	must(t, err)

	// 4. Off at the admin switch: the job does nothing.
	later := time.Now().Add(2 * time.Minute)
	if n, err := api.RunTasteProfiles(ctx, later); err != nil || n != 0 {
		t.Fatalf("switched off: %d %v", n, err)
	}
	tc := taste.Defaults()
	tc.Enabled, tc.MinGroupSize, tc.MinPlaceVisitors = true, 5, 3
	must(t, store.SetTasteSettings(ctx, tc))
	n, err := api.RunTasteProfiles(ctx, later)
	if err != nil || n < 36 {
		t.Fatalf("run: %d %v", n, err)
	}
	if c := countRows(t, store, `SELECT count(*) FROM user_taste_profiles WHERE user_id = 'usr_tt_out'`); c != 0 {
		t.Fatal("a traveller who didn't opt in must not have a profile")
	}
	types, err := store.TravellerTypes(ctx)
	must(t, err)
	if len(types) != 2 {
		t.Fatalf("want 2 traveller types, got %+v", types)
	}
	for _, ty := range types {
		if ty.MemberCount < tc.MinGroupSize {
			t.Fatalf("type %s has %d members", ty.Label, ty.MemberCount)
		}
		places, err := store.TravellerTypePlaces(ctx, ty.ID, 100)
		must(t, err)
		for _, p := range places {
			if p.PlaceID == "plc_tt_lonely" {
				t.Fatal("a place one member went to must not be on a heat map")
			}
			if p.Visitors < tc.MinPlaceVisitors {
				t.Fatalf("place with %d visitors on heat map", p.Visitors)
			}
		}
	}
	// A second run soon after keeps the grouping (and its ids).
	if _, err := api.RunTasteProfiles(ctx, later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	again, _ := store.TravellerTypes(ctx)
	if len(again) != 2 || again[0].ID != types[0].ID {
		t.Fatalf("types changed without a regrouping: %+v", again)
	}

	// 5. What a beach member sees, and the suggestions blend.
	b0 := loginAs(t, srv, beach[0]+"@tastetest.dev", "testpass123")
	code, out = matchCall(t, srv, b0, http.MethodGet, "/me/taste-profile", nil)
	if code != http.StatusOK || out["type"] == "" || out["type"] == nil {
		t.Fatalf("member profile: %d %v", code, out)
	}
	usual, _ := out["usual"].([]any)
	if len(usual) == 0 || usual[0].(map[string]any)["slug"] != "surf" {
		t.Fatalf("usual taste: %v", usual)
	}
	tctx, err := store.UserTasteContext(ctx, beach[0])
	must(t, err)
	scores, err := store.TypePlaceScores(ctx, tctx.TypeID, []string{"plc_tt_beachbar", "plc_tt_trail"})
	must(t, err)
	if scores["plc_tt_beachbar"] != 1 || scores["plc_tt_trail"] != 0 {
		t.Fatalf("type favourites: %v", scores)
	}

	// 6. Admin pages.
	super := loginAs(t, srv, "super@tastetest.dev", "testpass123")
	if code, out := matchCall(t, srv, super, http.MethodGet, "/admin/traveller-types", nil); code != http.StatusOK || len(out["types"].([]any)) != 2 {
		t.Fatalf("admin types: %d %v", code, out)
	}
	if code, out := matchCall(t, srv, super, http.MethodGet, "/admin/traveller-types/"+types[0].ID+"/places", nil); code != http.StatusOK || len(out["places"].([]any)) == 0 {
		t.Fatalf("admin heat map: %d %v", code, out)
	}
	badCfg := tc
	badCfg.MinGroupSize = 2
	if code, _ := matchCall(t, srv, super, http.MethodPut, "/admin/settings/taste", badCfg); code != http.StatusBadRequest {
		t.Errorf("groups under 5 must be refused: %d", code)
	}
	if code, out := matchCall(t, srv, super, http.MethodPut, "/admin/settings/taste", tc); code != http.StatusOK {
		t.Errorf("PUT settings: %d %v", code, out)
	}
	if code, _ := matchCall(t, srv, me, http.MethodGet, "/admin/settings/taste", nil); code != http.StatusForbidden {
		t.Errorf("travellers must not read admin settings: %d", code)
	}

	// 7. Reset wipes what was learned and the stays; off wipes everything.
	if code, out := matchCall(t, srv, b0, http.MethodDelete, "/me/taste-profile", nil); code != http.StatusOK || out["on"] != true {
		t.Fatalf("reset: %d %v", code, out)
	}
	for _, q := range []string{
		`SELECT count(*) FROM user_taste_profiles WHERE user_id = $1`,
		`SELECT count(*) FROM user_traveller_types WHERE user_id = $1`,
		`SELECT count(*) FROM engine_events WHERE user_id = $1 AND kind = 'dwell'`,
	} {
		if c := countRows(t, store, q, beach[0]); c != 0 {
			t.Errorf("after reset %q = %d", q, c)
		}
	}
	matchCall(t, srv, me, http.MethodPut, "/me/taste-profile", map[string]any{"on": false})
	if c := countRows(t, store, `SELECT count(*) FROM engine_events WHERE user_id = 'usr_tt_me' AND kind = 'dwell'`); c != 0 {
		t.Errorf("turning off must delete stays: %d", c)
	}

	// 8. Stays expire sooner than the rest of the engine log.
	_, err = store.Pool.Exec(ctx, `UPDATE engine_events SET created_at = now() - interval '100 days' WHERE user_id = $1`, beach[1])
	must(t, err)
	deleted, err := store.PruneBefore(ctx, "engine_events:dwell", time.Now().AddDate(0, 0, -90), 100)
	must(t, err)
	if deleted < 1 {
		t.Fatal("old stays must be pruned")
	}
	if c := countRows(t, store, `SELECT count(*) FROM engine_events WHERE user_id = $1 AND kind = 'save'`, beach[1]); c != 1 {
		t.Errorf("the dwell rule must not touch other events: %d saves left", c)
	}
}

func countRows(t *testing.T, store *postgres.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := store.Pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

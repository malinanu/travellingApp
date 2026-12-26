package httpapi_test

// Areas manager (areas.go, destinations.go, migration 185) against real
// Postgres: the seeded aliases, signature tags, weather flags and region
// links; a new area reaching the public list, the weather picker flag and
// the ads-targeting regions; one area per region; the areas.manage
// permission. Skips without a database.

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
)

type areaPublic struct {
	ID            string   `json:"id"`
	Aliases       []string `json:"aliases"`
	SignatureTags []string `json:"signatureTags"`
	ShowInWeather bool     `json:"showInWeather"`
	BestMonths    []int    `json:"bestMonths"`
}

func TestAreasManager(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@areatest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	galle, err := store.GetDestination(ctx, "galle")
	must(t, err)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM destinations WHERE id LIKE 'zz-areatest-%'`)
		store.Pool.Exec(ctx, `DELETE FROM regions WHERE id LIKE 'zz-areatest-%'`)
		store.Pool.Exec(ctx, `UPDATE destinations SET best_months=$2, show_in_weather=$3 WHERE id=$1`, galle.ID, galle.BestMonths, galle.ShowInWeather)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='destination' AND (target_id LIKE 'zz-areatest-%' OR target_id='galle')`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_areatest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_areatest_super", Email: "super@areatest.dev", Role: domain.RoleAdmin},
		{ID: "usr_areatest_admin", Email: "admin@areatest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@areatest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@areatest.dev", "testpass123")

	public := func() map[string]areaPublic {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/v1/destinations")
		must(t, err)
		defer res.Body.Close()
		var out struct {
			Destinations []areaPublic `json:"destinations"`
		}
		must(t, json.NewDecoder(res.Body).Decode(&out))
		m := map[string]areaPublic{}
		for _, d := range out.Destinations {
			m[d.ID] = d
		}
		return m
	}

	t.Run("seeded from the app's catalog", func(t *testing.T) {
		got := public()
		if g := got["galle"]; !slices.Contains(g.Aliases, "galle fort") || !slices.Contains(g.SignatureTags, "walkable") || !g.ShowInWeather {
			t.Fatalf("galle: %+v", g)
		}
		if got["haputale"].ShowInWeather || got["ahangama"].ShowInWeather {
			t.Fatal("haputale and ahangama are not in the app's weather picker")
		}
		ne, err := store.GetDestination(ctx, "nuwara-eliya")
		must(t, err)
		if ne.RegionID != "nuwara" {
			t.Fatalf("nuwara-eliya region %q, want the legacy nuwara", ne.RegionID)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM regions WHERE id = 'mount-lavinia'`).Scan(&n))
		if n != 1 {
			t.Fatal("mount-lavinia has no regions row")
		}
	})

	t.Run("a new area reaches the app, the weather picker and ads targeting", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/admin/destinations", superTok, map[string]any{
			"id": "zz-areatest-knuckles", "name": "Knuckles", "region": "hill_country", "lat": 7.40, "lng": 80.80, "radiusKm": 15,
			"bestMonths": []int{1, 2, 3}, "aliases": []string{"Riverston"}, "signatureTags": []string{"hiking", "eco-lodge"},
		})
		if code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		a, ok := public()["zz-areatest-knuckles"]
		if !ok || !a.ShowInWeather || !slices.Contains(a.Aliases, "riverston") || len(a.SignatureTags) != 2 {
			t.Fatalf("public: %+v (found %v)", a, ok)
		}
		var regions struct {
			Regions []struct{ ID, Name string } `json:"regions"`
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/ads-regions", superTok, nil, &regions); code != http.StatusOK {
			t.Fatalf("ads regions: %d", code)
		}
		if !slices.ContainsFunc(regions.Regions, func(r struct{ ID, Name string }) bool {
			return r.ID == "zz-areatest-knuckles" && r.Name == "Knuckles"
		}) {
			t.Fatal("new area missing from the ads region list")
		}

		// Moving it moves its region too (geo analytics uses the row's centre).
		if code := doReq(t, srv, http.MethodPut, "/admin/destinations/zz-areatest-knuckles", superTok, map[string]any{
			"name": "Knuckles Range", "region": "hill_country", "lat": 7.45, "lng": 80.79, "radiusKm": 15, "showInWeather": false,
		}); code != http.StatusOK {
			t.Fatalf("update: %d", code)
		}
		var name string
		var lat float64
		must(t, store.Pool.QueryRow(ctx, `SELECT name, lat FROM regions WHERE id = 'zz-areatest-knuckles'`).Scan(&name, &lat))
		if name != "Knuckles Range" || lat != 7.45 {
			t.Fatalf("region not synced: %s %v", name, lat)
		}
		if public()["zz-areatest-knuckles"].ShowInWeather {
			t.Fatal("showInWeather false not saved")
		}
		if got := public()["zz-areatest-knuckles"].Aliases; !slices.Contains(got, "riverston") {
			t.Fatalf("aliases lost on an edit that left them out: %v", got)
		}
	})

	t.Run("one area per region", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/admin/destinations", superTok, map[string]any{
			"id": "zz-areatest-dup", "name": "Dup", "region": "hill_country", "lat": 7.0, "lng": 80.8, "radiusKm": 10, "regionId": "nuwara",
		})
		if code != http.StatusConflict {
			t.Fatalf("second area on nuwara: %d, want 409", code)
		}
	})

	t.Run("seasonality edits reach the public list", func(t *testing.T) {
		if code := doReq(t, srv, http.MethodPut, "/admin/destinations/galle", superTok, map[string]any{
			"name": galle.Name, "region": galle.Region, "lat": galle.Lat, "lng": galle.Lng, "radiusKm": galle.RadiusKm,
			"bestMonths": []int{6, 7},
		}); code != http.StatusOK {
			t.Fatalf("update: %d", code)
		}
		if got := public()["galle"].BestMonths; !slices.Equal(got, []int{6, 7}) {
			t.Fatalf("best months %v", got)
		}
	})

	t.Run("areas.manage can edit, areas.view can only read", func(t *testing.T) {
		must(t, store.SetAdminPermissions(ctx, "usr_areatest_admin", []string{"areas.view"}))
		if code := doReq(t, srv, http.MethodGet, "/admin/destinations", adminTok, nil); code != http.StatusOK {
			t.Fatalf("areas.view read: %d", code)
		}
		if code := doReq(t, srv, http.MethodDelete, "/admin/destinations/zz-areatest-knuckles", adminTok, nil); code != http.StatusForbidden {
			t.Fatalf("areas.view delete: %d, want 403", code)
		}
		must(t, store.SetAdminPermissions(ctx, "usr_areatest_admin", []string{"areas.manage"}))
		if code := doReq(t, srv, http.MethodDelete, "/admin/destinations/zz-areatest-knuckles", adminTok, nil); code != http.StatusOK {
			t.Fatalf("areas.manage delete: %d", code)
		}
	})
}

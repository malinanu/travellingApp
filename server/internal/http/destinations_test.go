package httpapi_test

// Destinations and trip ideas (destinations.go) against real Postgres:
// the seeded list, the public read with ETag, admin create / edit /
// deactivate with the permission gate, cache busting and the audit trail,
// and POST /api/v1/trip-ideas. Skips without a database.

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
)

type destinationsPayload struct {
	Destinations []domain.Destination `json:"destinations"`
}

func TestDestinations(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@desttest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	kandy, err := store.GetDestination(ctx, "kandy")
	must(t, err)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM destinations WHERE id LIKE 'zz-desttest-%'`)
		store.Pool.Exec(ctx, `UPDATE destinations SET name=$2, blurb=$3, active=true WHERE id=$1`, kandy.ID, kandy.Name, kandy.Blurb)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='destination' AND (target_id LIKE 'zz-desttest-%' OR target_id='kandy')`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_desttest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_desttest_super", Email: "super@desttest.dev", Role: domain.RoleAdmin},
		{ID: "usr_desttest_admin", Email: "admin@desttest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@desttest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@desttest.dev", "testpass123")

	public := func() (destinationsPayload, string) {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/v1/destinations")
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/destinations: %d", res.StatusCode)
		}
		var out destinationsPayload
		must(t, json.NewDecoder(res.Body).Decode(&out))
		return out, res.Header.Get("ETag")
	}
	find := func(p destinationsPayload, id string) (domain.Destination, bool) {
		for _, d := range p.Destinations {
			if d.ID == id {
				return d, true
			}
		}
		return domain.Destination{}, false
	}

	t.Run("seeded from the app catalog", func(t *testing.T) {
		p, etag := public()
		if len(p.Destinations) < 32 {
			t.Fatalf("got %d destinations, want the 32 seeded", len(p.Destinations))
		}
		if p.Destinations[0].ID != "colombo" || len(p.Destinations[0].AreaIDs) == 0 {
			t.Errorf("first destination = %+v, want colombo with taxonomy areas", p.Destinations[0])
		}
		ne, ok := find(p, "nuwara-eliya")
		if !ok || ne.Lat != 6.9497 || ne.Region != "hill_country" || len(ne.BestMonths) == 0 {
			t.Errorf("nuwara-eliya missing or changed: %+v", ne)
		}
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/destinations", nil)
		req.Header.Set("If-None-Match", etag)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		if etag == "" || res.StatusCode != http.StatusNotModified {
			t.Errorf("ETag %q, If-None-Match got %d, want 304", etag, res.StatusCode)
		}
	})

	t.Run("admins without the permission are refused", func(t *testing.T) {
		if code := doReq(t, srv, http.MethodGet, "/admin/destinations", adminTok, nil); code != http.StatusForbidden {
			t.Errorf("GET: %d", code)
		}
		if code := doReq(t, srv, http.MethodPut, "/admin/destinations/kandy", adminTok, map[string]any{"name": "x"}); code != http.StatusForbidden {
			t.Errorf("PUT: %d", code)
		}
		_, err := store.Pool.Exec(ctx, `UPDATE users SET admin_permissions='{settings.view}' WHERE id='usr_desttest_admin'`)
		must(t, err)
		if code := doReq(t, srv, http.MethodGet, "/admin/destinations", adminTok, nil); code != http.StatusOK {
			t.Errorf("GET with settings.view: %d", code)
		}
		if code := doReq(t, srv, http.MethodDelete, "/admin/destinations/kandy", adminTok, nil); code != http.StatusForbidden {
			t.Errorf("DELETE with only settings.view: %d", code)
		}
	})

	t.Run("create, edit and deactivate reach the public list at once", func(t *testing.T) {
		public() // warm the cache
		body := map[string]any{
			"id": "zz-desttest-knuckles", "name": "Knuckles", "region": "hill_country",
			"lat": 7.45, "lng": 80.79, "radiusKm": 15, "bestMonths": []int{3, 1, 2, 2},
			"tags": []string{"Hiking", "nature"}, "areaIds": []string{}, "blurb": "Cloud forest ridges.",
		}
		var created domain.Destination
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/destinations", superTok, body, &created); code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		if !created.Active || created.Sort == 0 || len(created.BestMonths) != 3 || created.BestMonths[0] != 1 || created.Tags[0] != "hiking" {
			t.Errorf("created = %+v", created)
		}
		if _, ok := find(func() destinationsPayload { p, _ := public(); return p }(), created.ID); !ok {
			t.Error("new destination not in the public list (cache not busted)")
		}
		if code := doReq(t, srv, http.MethodPost, "/admin/destinations", superTok, body); code != http.StatusConflict {
			t.Errorf("duplicate id: %d", code)
		}
		bad := map[string]any{"id": "zz-desttest-bad", "name": "Bad", "region": "hill_country", "lat": 51.5, "lng": -0.1, "radiusKm": 5}
		if code := doReq(t, srv, http.MethodPost, "/admin/destinations", superTok, bad); code != http.StatusBadRequest {
			t.Errorf("outside Sri Lanka: %d", code)
		}
		bad = map[string]any{"id": "zz-desttest-bad", "name": "Bad", "region": "hill_country", "lat": 7, "lng": 80, "radiusKm": 5, "areaIds": []string{"area_nowhere"}}
		if code := doReq(t, srv, http.MethodPost, "/admin/destinations", superTok, bad); code != http.StatusBadRequest {
			t.Errorf("unknown area id: %d", code)
		}

		edit := map[string]any{
			"name": "Kandy (edited)", "region": kandy.Region, "lat": kandy.Lat, "lng": kandy.Lng, "radiusKm": kandy.RadiusKm,
			"bestMonths": kandy.BestMonths, "tags": kandy.Tags, "areaIds": kandy.AreaIDs, "blurb": "Edited.",
		}
		var updated domain.Destination
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/destinations/kandy", superTok, edit, &updated); code != http.StatusOK {
			t.Fatalf("edit: %d", code)
		}
		if updated.Name != "Kandy (edited)" || !updated.Active || updated.Sort != kandy.Sort {
			t.Errorf("edit changed what it shouldn't: %+v", updated)
		}
		if d, _ := find(func() destinationsPayload { p, _ := public(); return p }(), "kandy"); d.Name != "Kandy (edited)" {
			t.Errorf("public list still shows %q", d.Name)
		}

		var gone domain.Destination
		if code := doReqJSON(t, srv, http.MethodDelete, "/admin/destinations/"+created.ID, superTok, nil, &gone); code != http.StatusOK || gone.Active {
			t.Fatalf("deactivate: %d %+v", code, gone)
		}
		if _, ok := find(func() destinationsPayload { p, _ := public(); return p }(), created.ID); ok {
			t.Error("deactivated destination still public")
		}
		var admin destinationsPayload
		doReqJSON(t, srv, http.MethodGet, "/admin/destinations", superTok, nil, &admin)
		if d, ok := find(admin, created.ID); !ok || d.Active {
			t.Error("admin list should keep the deactivated destination")
		}
		if code := doReq(t, srv, http.MethodDelete, "/admin/destinations/zz-desttest-missing", superTok, nil); code != http.StatusNotFound {
			t.Errorf("missing: %d", code)
		}

		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='destination' AND action IN ('destination.create','destination.update','destination.deactivate') AND (target_id='kandy' OR target_id=$1)`, created.ID).Scan(&n))
		if n != 3 {
			t.Errorf("%d audit entries, want 3", n)
		}
	})

	t.Run("trip ideas", func(t *testing.T) {
		var out struct {
			Routes []struct {
				Title string `json:"title"`
				Stops []struct {
					DestinationID string `json:"destinationId"`
					Nights        int    `json:"nights"`
				} `json:"stops"`
				Why string `json:"why"`
			} `json:"routes"`
		}
		code := doReqJSON(t, srv, http.MethodPost, "/api/v1/trip-ideas", "", map[string]any{"days": 14, "month": 3, "interests": []string{"int_heritage_temples"}, "party": "couple"}, &out)
		if code != http.StatusOK || len(out.Routes) == 0 || len(out.Routes) > 3 {
			t.Fatalf("trip ideas: %d %+v", code, out)
		}
		for _, r := range out.Routes {
			nights := 0
			for _, s := range r.Stops {
				nights += s.Nights
			}
			if nights != 13 || r.Why == "" {
				t.Errorf("%s: %d nights, why %q", r.Title, nights, r.Why)
			}
		}
		if code := doReq(t, srv, http.MethodPost, "/api/v1/trip-ideas", "", map[string]any{"days": 0}); code != http.StatusBadRequest {
			t.Errorf("days 0: %d", code)
		}
		if code := doReq(t, srv, http.MethodPost, "/api/v1/trip-ideas", "", map[string]any{"days": 5, "startDestinationId": "atlantis"}); code != http.StatusBadRequest {
			t.Errorf("unknown start: %d", code)
		}
	})
}

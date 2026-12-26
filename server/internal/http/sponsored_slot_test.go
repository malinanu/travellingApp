package httpapi_test

// Sponsored slot (sponsored_slot.go): admin settings, the /config block and
// the relevance floor on GET /places. Real Postgres; skips when it can't
// connect.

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

func TestAdminSponsoredSlot(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{"super@sstest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = $1`, domain.SponsoredSlotSettingsKey)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id LIKE 'usr_ss_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'p_ss_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_ss_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_ss_super", Email: "super@sstest.dev", Role: domain.RoleAdmin},
		{ID: "usr_ss_admin", Email: "admin@sstest.dev", Role: domain.RoleAdmin},
		{ID: "usr_ss_t1", Email: "t1@sstest.dev", Name: "T One", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@sstest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@sstest.dev", "testpass123")
	travTok := loginAs(t, srv, "t1@sstest.dev", "testpass123")

	place := func(id, name string, rating float64, reviews int) {
		data, _ := json.Marshal(map[string]any{
			"name": name, "category": "cafe", "town": "Weligama", "lat": 5.972, "lng": 80.428,
			"isSponsored": true, "sponsored": true, "rating": rating, "reviews": reviews,
		})
		must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: name, Data: data}))
	}
	place("p_ss_good", "Sslotzz Good Cafe", 4.6, 80)
	place("p_ss_low", "Sslotzz Poor Cafe", 2.4, 50)

	call := func(tok, method, path string, body any, out any) int {
		t.Helper()
		return doReqJSON(t, srv, method, path, tok, body, out)
	}
	places := func() map[string]map[string]any {
		t.Helper()
		var list []map[string]any
		if code := call(travTok, http.MethodGet, "/places?q=Sslotzz", nil, &list); code != http.StatusOK {
			t.Fatalf("GET /places = %d", code)
		}
		byID := map[string]map[string]any{}
		for _, m := range list {
			byID[m["id"].(string)] = m
		}
		if byID["p_ss_good"] == nil || byID["p_ss_low"] == nil {
			t.Fatalf("both test places should be listed (floor never hides a place): %v", list)
		}
		return byID
	}
	slotBlock := func() map[string]any {
		t.Helper()
		var out map[string]any
		if code := call("", http.MethodGet, "/config", nil, &out); code != http.StatusOK {
			t.Fatalf("GET /config = %d", code)
		}
		app, _ := out["app"].(map[string]any)
		ss, _ := app["sponsoredSlot"].(map[string]any)
		if ss == nil {
			t.Fatalf("/config app block has no sponsoredSlot: %v", out)
		}
		return ss
	}

	// Defaults: the well-rated paid place is labelled and takes the slot;
	// the poorly rated one is served as an ordinary place.
	got := places()
	if got["p_ss_good"]["isSponsored"] != true || got["p_ss_good"]["sponsoredSlot"] != true {
		t.Errorf("good paid place: %v", got["p_ss_good"])
	}
	if got["p_ss_low"]["isSponsored"] != false || got["p_ss_low"]["sponsored"] != false || got["p_ss_low"]["sponsoredSlot"] != nil {
		t.Errorf("low-rated paid place should be unlabelled: %v", got["p_ss_low"])
	}
	if ss := slotBlock(); ss["slots"] != float64(8) || ss["position"] != float64(2) {
		t.Errorf("default /config sponsoredSlot = %v", ss)
	}

	// Permissions.
	if code := call(adminTok, http.MethodGet, "/admin/settings/sponsored-slot", nil, nil); code != http.StatusForbidden {
		t.Errorf("admin without ads.view GET = %d, want 403", code)
	}
	if code := call(adminTok, http.MethodPut, "/admin/settings/sponsored-slot", map[string]any{}, nil); code != http.StatusForbidden {
		t.Errorf("admin without ads.manage PUT = %d, want 403", code)
	}
	var view struct {
		Config   domain.SponsoredSlotConfig `json:"config"`
		Defaults domain.SponsoredSlotConfig `json:"defaults"`
	}
	if code := call(superTok, http.MethodGet, "/admin/settings/sponsored-slot", nil, &view); code != http.StatusOK || view.Config != domain.SponsoredSlotDefaults() {
		t.Fatalf("GET = %d %+v", code, view)
	}

	// Validation.
	for _, body := range []map[string]any{{"slots": 13}, {"position": -1}, {"minRating": 6}, {"minMatchPercent": 100}, {"maxDistanceKm": 900}} {
		if code := call(superTok, http.MethodPut, "/admin/settings/sponsored-slot", body, nil); code != http.StatusBadRequest {
			t.Errorf("PUT %v = %d, want 400", body, code)
		}
	}

	// A stricter floor: the good place now falls below it too. The saving
	// server drops its cached copy at once.
	if code := call(superTok, http.MethodPut, "/admin/settings/sponsored-slot",
		map[string]any{"slots": 3, "position": 0, "minRating": 4.8, "minReviews": 10}, &view); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if view.Config.Slots != 3 || view.Config.MinRating != 4.8 || view.Config.MinMatchPercent != 40 {
		t.Errorf("saved %+v (left-out keys keep defaults)", view.Config)
	}
	if got := places(); got["p_ss_good"]["isSponsored"] != false {
		t.Errorf("good place below the stricter floor: %v", got["p_ss_good"])
	}
	if ss := slotBlock(); ss["slots"] != float64(3) || ss["position"] != float64(0) {
		t.Errorf("/config after save = %v", ss)
	}

	// Slot off: every paid place is an ordinary place.
	if code := call(superTok, http.MethodPut, "/admin/settings/sponsored-slot", map[string]any{"slots": 0}, nil); code != http.StatusOK {
		t.Fatalf("PUT slots 0 = %d", code)
	}
	if got := places(); got["p_ss_good"]["isSponsored"] != false {
		t.Errorf("slot off: %v", got["p_ss_good"])
	}

	var n int
	store.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM admin_audit_log WHERE actor_id = 'usr_ss_super' AND action = 'settings.sponsored_slot'`).Scan(&n)
	if n != 2 {
		t.Errorf("audit rows = %d, want 2", n)
	}
}

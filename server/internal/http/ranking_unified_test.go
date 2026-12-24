package httpapi_test

// The unified ranking switch (/admin/settings/ranking) and the /places
// "vibe" sort on the matching engine, against the real store (skips without
// a database, see mustConnect).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/recommend"
)

// Far from every other test's places.
const rkLat, rkLng = 8.3100, 80.4000

func placesList(t *testing.T, srv *httptest.Server, token, query string) []map[string]any {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/places?"+query, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /places?%s: %d", query, res.StatusCode)
	}
	var out []map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out
}

// ours keeps the rk test's places, in response order.
func ours(list []map[string]any) []map[string]any {
	var out []map[string]any
	for _, m := range list {
		if id, _ := m["id"].(string); len(id) > 9 && id[:9] == "plc_rktst" {
			out = append(out, m)
		}
	}
	return out
}

func idsOf(list []map[string]any) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m["id"].(string))
	}
	return out
}

func TestUnifiedRankingPlacesVibeSort(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@rktst.dev"},
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='ranking_unified'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id='ranking_unified'`)
		store.Pool.Exec(ctx, `DELETE FROM reviews WHERE place_id LIKE 'plc_rktst_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_rktst_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_rktst_%'`)
	}
	purge()
	t.Cleanup(purge)

	// near: 0.3 km away, no reviews. rated: 1 km away, fifty 5-star
	// reviews. far: 6 km away, no reviews. Same category, so the old vibe
	// sort scores them alike and keeps distance order.
	mk := func(id string, km float64) domain.Place {
		lat := rkLat + km/111.2
		return domain.Place{ID: id, Name: id, Data: json.RawMessage(fmt.Sprintf(
			`{"lat":%.6f,"lng":%.6f,"categoryId":"restaurants","type":"Restaurant"}`, lat, rkLng))}
	}
	places := []domain.Place{mk("plc_rktst_near", 0.3), mk("plc_rktst_rated", 1), mk("plc_rktst_far", 6)}
	for _, p := range places {
		must(t, store.UpsertPlace(ctx, p))
	}
	for i := 0; i < 50; i++ {
		_, err := store.Pool.Exec(ctx, `INSERT INTO reviews (id, place_id, traveller_id, rating) VALUES ($1, 'plc_rktst_rated', $2, 5)`,
			fmt.Sprintf("rev_rktst_%d", i), fmt.Sprintf("usr_rktst_r%d", i))
		must(t, err)
	}

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_rktst_user", Email: "user@rktst.dev", Role: domain.RoleTraveller},
		{ID: "usr_rktst_super", Email: "super@rktst.dev", Role: domain.RoleAdmin},
		{ID: "usr_rktst_admin", Email: "admin@rktst.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	user := loginAs(t, srv, "user@rktst.dev", "testpass123")
	super := loginAs(t, srv, "super@rktst.dev", "testpass123")
	admin := loginAs(t, srv, "admin@rktst.dev", "testpass123")
	q := fmt.Sprintf("sort=vibe&lat=%v&lng=%v", rkLat, rkLng)

	// Default: on. The engine puts the well-reviewed place first and every
	// place carries its match %.
	on := ours(placesList(t, srv, user, q))
	if ids := idsOf(on); !slices.Equal(ids, []string{"plc_rktst_rated", "plc_rktst_near", "plc_rktst_far"}) {
		t.Errorf("unified order = %v", ids)
	}
	for _, m := range on {
		if _, ok := m["matchPercent"].(float64); !ok || m["matchLabel"] == "" {
			t.Errorf("%v: no engine match: %v / %v", m["id"], m["matchPercent"], m["matchLabel"])
		}
	}

	// Admin: everyone with settings.view reads; settings.edit writes.
	code, got := matchCall(t, srv, super, http.MethodGet, "/admin/settings/ranking", nil)
	if c, _ := got["config"].(map[string]any); code != http.StatusOK || c["enabled"] != true || c["searchRelevanceWeight"] != 0.6 {
		t.Fatalf("GET ranking: %d %v", code, got)
	}
	if code, _ := matchCall(t, srv, admin, http.MethodPut, "/admin/settings/ranking", map[string]any{"enabled": false}); code != http.StatusForbidden {
		t.Errorf("admin without settings.edit PUT: %d", code)
	}
	if code, _ := matchCall(t, srv, super, http.MethodPut, "/admin/settings/ranking", map[string]any{"searchRelevanceWeight": 2}); code != http.StatusBadRequest {
		t.Errorf("bad weight: %d", code)
	}
	code, got = matchCall(t, srv, super, http.MethodPut, "/admin/settings/ranking", map[string]any{"enabled": false})
	if c, _ := got["config"].(map[string]any); code != http.StatusOK || c["enabled"] != false || c["searchRelevanceWeight"] != 0.6 {
		t.Fatalf("PUT off: %d %v (left-out keys keep their defaults)", code, got)
	}
	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='settings.ranking' AND target_id='ranking_unified'`).Scan(&audits))
	if audits == 0 {
		t.Error("PUT not audit-logged")
	}

	// Off: the old vibe sort (distance first, then recommend's vibe score,
	// stable) and no engine fields.
	off := ours(placesList(t, srv, user, q))
	want := append([]domain.Place(nil), places...) // already nearest first
	sort.SliceStable(want, func(i, j int) bool {
		return recommend.CalculateVibeMatch(want[i], nil, nil).Percentage > recommend.CalculateVibeMatch(want[j], nil, nil).Percentage
	})
	wantIDs := []string{}
	for _, p := range want {
		wantIDs = append(wantIDs, p.ID)
	}
	if ids := idsOf(off); !slices.Equal(ids, wantIDs) {
		t.Errorf("switched off: %v, want the old order %v", ids, wantIDs)
	}
	for _, m := range off {
		if _, ok := m["matchPercent"]; ok {
			t.Errorf("%v: engine match with the switch off", m["id"])
		}
	}

	// Plain distance order is untouched either way.
	if ids := idsOf(ours(placesList(t, srv, user, fmt.Sprintf("lat=%v&lng=%v", rkLat, rkLng)))); !slices.Equal(ids, []string{"plc_rktst_near", "plc_rktst_rated", "plc_rktst_far"}) {
		t.Errorf("distance order = %v", ids)
	}
}

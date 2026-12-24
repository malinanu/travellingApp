package httpapi_test

// Visit details on the admin Spots page and the attraction import's
// review endpoints (attraction_import.go). Real Postgres; skips when it
// can't connect.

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

func TestAdminPlaceVisitDetailsAndReview(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{"super@pvtest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id LIKE 'usr_pvt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM place_visit_proposals WHERE place_id LIKE 'plc_pvt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_pvt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_pvt_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_pvt_super", Email: "super@pvtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_pvt_admin", Email: "admin@pvtest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@pvtest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@pvtest.dev", "testpass123")
	call := func(tok, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var out map[string]any
		code := doReqJSON(t, srv, method, path, tok, body, &out)
		return code, out
	}

	for _, id := range []string{"plc_pvt_fort", "plc_pvt_rock"} {
		must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: "Spot " + id,
			Data: json.RawMessage(`{"categoryId":"attractions","lat":6.03,"lng":80.22,"tags":[]}`)}))
	}

	// Edit visit details on the Spots page.
	code, out := call(superTok, http.MethodPatch, "/admin/places/plc_pvt_fort", map[string]any{
		"visit": map[string]any{"highlight": true, "bestTime": "sunset", "visitMinutes": 120, "entryPriceLkr": 0,
			"occasions": []string{"occ_heritage", "occ_bogus"}, "bestMonths": []int{12, 1}},
	})
	if code != http.StatusOK {
		t.Fatalf("edit visit = %d %v", code, out)
	}
	visit, _ := out["visit"].(map[string]any)
	if visit["bestTime"] != "sunset" || visit["entryPriceLkr"] != float64(0) || visit["highlight"] != true ||
		len(visit["occasions"].([]any)) != 1 || visit["bestMonths"].([]any)[0] != float64(1) {
		t.Errorf("visit after edit = %v", visit)
	}
	if code, out := call(superTok, http.MethodPatch, "/admin/places/plc_pvt_fort", map[string]any{
		"visit": map[string]any{"bestTime": "noon"},
	}); code != http.StatusBadRequest {
		t.Errorf("bad best time = %d %v", code, out)
	}
	// An empty object clears them; other fields stay.
	if code, out := call(superTok, http.MethodPatch, "/admin/places/plc_pvt_fort", map[string]any{"visit": map[string]any{}}); code != http.StatusOK || out["visit"] != nil || out["categoryId"] != "attractions" {
		t.Errorf("clear visit = %d %v", code, out)
	}

	// The review queue.
	var rockID, fortID int64
	for id, dst := range map[string]*int64{"plc_pvt_rock": &rockID, "plc_pvt_fort": &fortID} {
		ok, err := store.InsertPlaceVisitProposal(ctx, id, domain.PlaceVisit{VisitMinutes: 60, Occasions: []string{"occ_sightseeing"}})
		if err != nil || !ok {
			t.Fatalf("insert proposal %s: %v %v", id, ok, err)
		}
		must(t, store.Pool.QueryRow(ctx, `SELECT id FROM place_visit_proposals WHERE place_id=$1 AND status='pending'`, id).Scan(dst))
	}
	code, out = call(superTok, http.MethodGet, "/admin/attraction-proposals", nil)
	if code != http.StatusOK || out["total"].(float64) < 2 {
		t.Fatalf("list = %d %v", code, out)
	}
	// Plain admins without the spots permissions can't review or import.
	if code, _ := call(adminTok, http.MethodPost, "/admin/attraction-proposals/approve", map[string]any{"ids": []int64{rockID}}); code != http.StatusForbidden {
		t.Errorf("admin approve = %d, want 403", code)
	}
	if code, _ := call(adminTok, http.MethodPost, "/admin/attraction-import", map[string]any{"limit": 5}); code != http.StatusForbidden {
		t.Errorf("admin import = %d, want 403", code)
	}
	// No Gemini key: the import can't start.
	if code, _ := call(superTok, http.MethodPost, "/admin/attraction-import", map[string]any{"limit": 5}); code != http.StatusServiceUnavailable {
		t.Errorf("import without Gemini = %d, want 503", code)
	}
	if code, _ := call(superTok, http.MethodPost, "/admin/attraction-proposals/approve", map[string]any{"ids": []int64{}}); code != http.StatusBadRequest {
		t.Errorf("approve nothing = %d, want 400", code)
	}

	code, out = call(superTok, http.MethodPost, "/admin/attraction-proposals/approve", map[string]any{"ids": []int64{rockID}})
	if code != http.StatusOK || out["approved"] != float64(1) {
		t.Fatalf("approve = %d %v", code, out)
	}
	p, err := store.AdminPlaceByID(ctx, "plc_pvt_rock")
	if err != nil || p.Visit == nil || p.Visit.VisitMinutes != 60 {
		t.Errorf("rock after approve = %+v %v", p.Visit, err)
	}
	var reviewer string
	must(t, store.Pool.QueryRow(ctx, `SELECT COALESCE(reviewed_by,'') FROM place_visit_proposals WHERE id=$1`, rockID).Scan(&reviewer))
	if reviewer != "usr_pvt_super" {
		t.Errorf("reviewed_by = %q", reviewer)
	}

	code, out = call(superTok, http.MethodPost, "/admin/attraction-proposals/reject", map[string]any{"ids": []int64{fortID}})
	if code != http.StatusOK || out["rejected"] != float64(1) {
		t.Fatalf("reject = %d %v", code, out)
	}
	if p, _ := store.AdminPlaceByID(ctx, "plc_pvt_fort"); p.Visit != nil {
		t.Errorf("fort after reject = %+v", p.Visit)
	}
	code, out = call(superTok, http.MethodGet, "/admin/attraction-proposals?status=rejected", nil)
	if code != http.StatusOK {
		t.Fatalf("list rejected = %d", code)
	}
	found := false
	for _, r := range out["proposals"].([]any) {
		if r.(map[string]any)["placeId"] == "plc_pvt_fort" {
			found = true
		}
	}
	if !found {
		t.Errorf("rejected list = %v", out)
	}
	if code, _ := call(superTok, http.MethodGet, "/admin/attraction-proposals?status=nope", nil); code != http.StatusBadRequest {
		t.Errorf("bad status = %d", code)
	}
}

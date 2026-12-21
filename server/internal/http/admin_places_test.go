package httpapi_test

// Admin spot management (admin_places.go): create, edit, hide/show and
// merge. Real Postgres like the other admin tests; skips when it can't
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

func TestAdminSpotsManagement(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{"super@spottest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	var created []string
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id LIKE 'plc_spt_%' OR target_id = ANY($1)`, created)
		store.Pool.Exec(ctx, `DELETE FROM saved_places WHERE id LIKE 'sav_spt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM reviews WHERE id LIKE 'rev_spt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_spt_%' OR id = ANY($1)`, created)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_spt_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id LIKE 'ven_spt_%'`)
	}
	purge()
	t.Cleanup(purge)

	category := ""
	for _, c := range domain.VendorCategories {
		if domain.ValidCategoryID(c.ID) {
			category = c.ID
			break
		}
	}
	if category == "" {
		t.Skip("no onboardable category configured")
	}

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	owned := "ven_spt_owned"
	for _, u := range []domain.User{
		{ID: "usr_spt_super", Email: "super@spottest.dev", Role: domain.RoleAdmin},
		{ID: "usr_spt_admin", Email: "admin@spottest.dev", Role: domain.RoleAdmin},
		{ID: "usr_spt_t1", Email: "t1@spottest.dev", Name: "T One", Role: domain.RoleTraveller},
		{ID: "usr_spt_t2", Email: "t2@spottest.dev", Name: "T Two", Role: domain.RoleTraveller},
		{ID: "usr_spt_owner", Email: "owner@spottest.dev", Role: domain.RoleVendor, VendorID: &owned},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@spottest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@spottest.dev", "testpass123")
	travTok := loginAs(t, srv, "t1@spottest.dev", "testpass123")

	call := func(tok, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var out map[string]any
		code := doReqJSON(t, srv, method, path, tok, body, &out)
		return code, out
	}
	inFeed := func(id string) bool {
		t.Helper()
		var list []map[string]any
		if code := doReqJSON(t, srv, http.MethodGet, "/places", travTok, nil, &list); code != http.StatusOK {
			t.Fatalf("GET /places: %d", code)
		}
		for _, p := range list {
			if p["id"] == id {
				return true
			}
		}
		return false
	}

	// Permission: an admin without spots.* is refused.
	if code, _ := call(adminTok, http.MethodGet, "/admin/places", nil); code != http.StatusForbidden {
		t.Fatalf("list without permission: %d, want 403", code)
	}

	// Create: validation, then a curated place that shows in the feed.
	if code, _ := call(superTok, http.MethodPost, "/admin/places", map[string]any{"name": "No location", "categoryId": category}); code != http.StatusBadRequest {
		t.Fatalf("create without location: %d, want 400", code)
	}
	code, a := call(superTok, http.MethodPost, "/admin/places", map[string]any{
		"name": "Spot Test Cafe", "categoryId": category, "lat": 6.9271, "lng": 79.8612,
		"blurb": "Good coffee", "tags": []string{"Coffee", "coffee", " wifi "},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, a)
	}
	aID := a["id"].(string)
	created = append(created, aID)
	if a["region"] == "" || a["region"] == nil {
		t.Fatalf("create did not set a region: %v", a)
	}
	if tags, _ := a["tags"].([]any); len(tags) != 2 {
		t.Fatalf("tags not cleaned: %v", a["tags"])
	}
	if !inFeed(aID) {
		t.Fatal("new spot is not in /places")
	}

	// Edit a curated place: name and location; region follows.
	code, edited := call(superTok, http.MethodPatch, "/admin/places/"+aID, map[string]any{
		"name": "Spot Test Cafe Galle", "lat": 6.0329, "lng": 80.2168,
	})
	if code != http.StatusOK || edited["name"] != "Spot Test Cafe Galle" {
		t.Fatalf("edit: %d %v", code, edited)
	}
	if edited["region"] == a["region"] {
		t.Fatalf("region did not follow the new location: %v -> %v", a["region"], edited["region"])
	}

	// Hide needs a reason; hidden spots leave the feed and detail 404s.
	if code, _ := call(superTok, http.MethodPost, "/admin/places/"+aID+"/hide", map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("hide without reason: %d, want 400", code)
	}
	if code, out := call(superTok, http.MethodPost, "/admin/places/"+aID+"/hide", map[string]any{"reason": "Closed for good"}); code != http.StatusOK || out["hiddenAt"] == nil {
		t.Fatalf("hide: %d %v", code, out)
	}
	if inFeed(aID) {
		t.Fatal("hidden spot still in /places")
	}
	if code, _ := call(travTok, http.MethodGet, "/places/"+aID, nil); code != http.StatusNotFound {
		t.Fatalf("hidden spot detail: %d, want 404", code)
	}
	var hiddenList map[string]any
	doReqJSON(t, srv, http.MethodGet, "/admin/places?status=hidden&q=Spot%20Test", superTok, nil, &hiddenList)
	if hiddenList["total"].(float64) != 1 {
		t.Fatalf("hidden filter: %v", hiddenList)
	}
	if code, _ := call(superTok, http.MethodPost, "/admin/places/"+aID+"/show", map[string]any{}); code != http.StatusOK || !inFeed(aID) {
		t.Fatalf("show: %d", code)
	}

	// Merge: B is a duplicate of A. t1 reviewed both (kept on B), t2 only B
	// (moves). t1 saved both (one save kept on A), t2 saved B (moves).
	code, b := call(superTok, http.MethodPost, "/admin/places", map[string]any{
		"name": "Spot Test Cafe (dup)", "categoryId": category, "lat": 6.0330, "lng": 80.2169,
	})
	if code != http.StatusCreated {
		t.Fatalf("create dup: %d %v", code, b)
	}
	bID := b["id"].(string)
	created = append(created, bID)
	for _, q := range []struct{ id, place, user string }{
		{"rev_spt_1", aID, "usr_spt_t1"}, {"rev_spt_2", bID, "usr_spt_t1"}, {"rev_spt_3", bID, "usr_spt_t2"},
	} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO reviews (id, place_id, traveller_id, rating, text) VALUES ($1,$2,$3,4,'ok')`, q.id, q.place, q.user); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []struct{ id, place, user string }{
		{"sav_spt_1", aID, "usr_spt_t1"}, {"sav_spt_2", bID, "usr_spt_t1"}, {"sav_spt_3", bID, "usr_spt_t2"},
	} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO saved_places (id, user_id, place_id) VALUES ($1,$2,$3)`, q.id, q.user, q.place); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := call(superTok, http.MethodPost, "/admin/places/"+bID+"/merge", map[string]any{"intoId": bID, "reason": "dup"}); code != http.StatusBadRequest {
		t.Fatalf("merge into itself: %d, want 400", code)
	}
	code, merged := call(superTok, http.MethodPost, "/admin/places/"+bID+"/merge", map[string]any{"intoId": aID, "reason": "Same cafe"})
	if code != http.StatusOK {
		t.Fatalf("merge: %d %v", code, merged)
	}
	moved := merged["moved"].(map[string]any)
	if moved["reviews"].(float64) != 1 || moved["reviewsKept"].(float64) != 1 || moved["saves"].(float64) != 1 {
		t.Fatalf("merge moved: %v", moved)
	}
	var saves int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM saved_places WHERE place_id = $1`, aID).Scan(&saves)
	if saves != 2 {
		t.Fatalf("saves on survivor = %d, want 2", saves)
	}
	if inFeed(bID) {
		t.Fatal("merged spot still in /places")
	}
	// Old links open the spot that stayed.
	code, detail := call(travTok, http.MethodGet, "/places/"+bID, nil)
	if code != http.StatusOK || detail["id"] != aID || detail["mergedFrom"] != bID {
		t.Fatalf("merged link: %d id=%v mergedFrom=%v", code, detail["id"], detail["mergedFrom"])
	}
	if code, _ := call(superTok, http.MethodPost, "/admin/places/"+bID+"/merge", map[string]any{"intoId": aID, "reason": "again"}); code != http.StatusBadRequest {
		t.Fatalf("merge twice: %d, want 400", code)
	}
	if code, _ := call(superTok, http.MethodPatch, "/admin/places/"+bID, map[string]any{"name": "x"}); code != http.StatusConflict {
		t.Fatalf("edit merged: %d, want 409", code)
	}

	// A business's place: edits go through the vendor and stick; it can't
	// be merged away while the business has a real owner.
	must(t, store.UpsertVendor(ctx, domain.Vendor{
		ID: owned, Name: "Spot Test Owned", Category: category, Status: domain.VendorApproved,
		Lat: 7.2906, Lng: 80.6337, Profile: json.RawMessage(`{"blurb":"old"}`),
	}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_spt_owned", Name: "Spot Test Owned", VendorID: &owned,
		Data: json.RawMessage(`{"lat":7.2906,"lng":80.6337}`)}))
	code, ve := call(superTok, http.MethodPatch, "/admin/places/plc_spt_owned", map[string]any{"name": "Spot Test Owned Renamed", "blurb": "new text"})
	if code != http.StatusOK || ve["name"] != "Spot Test Owned Renamed" || ve["blurb"] != "new text" {
		t.Fatalf("edit business place: %d %v", code, ve)
	}
	v, err := store.VendorByID(ctx, owned)
	if err != nil || v.Name != "Spot Test Owned Renamed" {
		t.Fatalf("vendor not renamed: %v %q", err, v.Name)
	}
	if code, _ := call(superTok, http.MethodPatch, "/admin/places/plc_spt_owned", map[string]any{"tags": []string{"x"}}); code != http.StatusBadRequest {
		t.Fatalf("tags on business place: %d, want 400", code)
	}
	if code, _ := call(superTok, http.MethodPost, "/admin/places/plc_spt_owned/merge", map[string]any{"intoId": aID, "reason": "dup"}); code != http.StatusConflict {
		t.Fatalf("merge owned business place: %d, want 409", code)
	}

	// Every write is in the audit log.
	var actions []string
	rows, err := store.Pool.Query(ctx, `SELECT action FROM admin_audit_log WHERE target_type = 'place' AND target_id = ANY($1) ORDER BY created_at`,
		append([]string{"plc_spt_owned"}, created...))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	want := map[string]bool{"place.create": false, "place.edit": false, "place.hide": false, "place.show": false, "place.merge": false}
	for _, a := range actions {
		want[a] = true
	}
	for a, seen := range want {
		if !seen {
			t.Errorf("audit log missing %s (have %v)", a, actions)
		}
	}
}

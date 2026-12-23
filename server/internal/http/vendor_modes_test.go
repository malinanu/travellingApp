package httpapi_test

// Vendor modes (vendor_modes.go): create / update / reorder / delete with
// the spec's limits and overlap rule, place facts kept across profile
// saves, submit for review, the owner/manager/staff gate, the admin view
// and edit with its permission and audit entry, and the place payload.
// Real Postgres; skips without one.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestVendorModesAPI(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@vmtest.dev"},
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id='ven_vmtest'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE vendor_id='ven_vmtest'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_vmtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id='ven_vmtest'`)
	}
	purge()
	t.Cleanup(purge)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendor := domain.Vendor{ID: "ven_vmtest", Name: "Modes Test Bar", Category: "coffee", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: 6.9, Lng: 79.85}
	must(t, store.UpsertVendor(ctx, vendor))
	for _, u := range []domain.User{
		{ID: "usr_vmtest_owner", Email: "owner@vmtest.dev", Role: domain.RoleVendor, VendorID: &vendor.ID, VendorRole: domain.VendorRoleOwner},
		{ID: "usr_vmtest_manager", Email: "manager@vmtest.dev", Role: domain.RoleVendor, VendorID: &vendor.ID, VendorRole: domain.VendorRoleManager},
		{ID: "usr_vmtest_staff", Email: "staff@vmtest.dev", Role: domain.RoleVendor, VendorID: &vendor.ID, VendorRole: domain.VendorRoleStaff},
		{ID: "usr_vmtest_super", Email: "super@vmtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_vmtest_admin", Email: "admin@vmtest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	owner := loginAs(t, srv, "owner@vmtest.dev", "testpass123")
	manager := loginAs(t, srv, "manager@vmtest.dev", "testpass123")
	staff := loginAs(t, srv, "staff@vmtest.dev", "testpass123")
	super := loginAs(t, srv, "super@vmtest.dev", "testpass123")
	plainAdmin := loginAs(t, srv, "admin@vmtest.dev", "testpass123")

	cafe := map[string]any{
		"name": "Café", "days": []string{"mon", "tue", "wed", "thu", "fri"}, "start": "08:00", "end": "17:00",
		"occasions": []string{"occ_coffee", "occ_work_cafe"}, "company": []string{"comp_solo"},
		"energy": 2, "style": 3, "crowd": 2, "vibeTags": []string{"vibe_chill"},
		"modeFacts": []string{"feat_laptop_ok"}, "spendPerPersonLkr": 1200,
	}
	bar := map[string]any{
		"name": "Bar", "days": []string{"thu", "fri", "sat"}, "start": "18:00", "end": "02:00",
		"occasions": []string{"occ_drinks", "occ_live_music"}, "company": []string{"comp_friends"},
		"energy": 4, "style": 2, "crowd": 3, "modeFacts": []string{"feat_alcohol"}, "spendPerPersonLkr": 4500,
	}

	modesOf := func(body map[string]any) []map[string]any {
		list, _ := body["modes"].([]any)
		out := make([]map[string]any, 0, len(list))
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}

	t.Run("staff can't write, manager needs a grant", func(t *testing.T) {
		if code := doReq(t, srv, http.MethodPost, "/vendor/modes", staff, cafe); code != http.StatusForbidden {
			t.Errorf("staff POST: want 403, got %d", code)
		}
		if code := doReq(t, srv, http.MethodPost, "/vendor/modes", manager, cafe); code != http.StatusForbidden {
			t.Errorf("manager without grant POST: want 403, got %d", code)
		}
		if code := doReq(t, srv, http.MethodPut, "/vendor/place-facts", staff, map[string]any{"facts": []string{"feat_wifi"}}); code != http.StatusForbidden {
			t.Errorf("staff place facts: want 403, got %d", code)
		}
		if code := doReq(t, srv, http.MethodGet, "/vendor/modes", staff, nil); code != http.StatusOK {
			t.Errorf("staff GET: want 200, got %d", code)
		}
	})

	var cafeID, barID string
	t.Run("owner creates two modes", func(t *testing.T) {
		code, body := call(t, srv, http.MethodPost, "/vendor/modes", owner, cafe)
		if code != http.StatusCreated {
			t.Fatalf("POST café: %d %v", code, body)
		}
		code, body = call(t, srv, http.MethodPost, "/vendor/modes", owner, bar)
		if code != http.StatusCreated {
			t.Fatalf("POST bar: %d %v", code, body)
		}
		ms := modesOf(body)
		if len(ms) != 2 || ms[0]["name"] != "Café" || ms[1]["name"] != "Bar" {
			t.Fatalf("modes %v", ms)
		}
		cafeID, _ = ms[0]["id"].(string)
		barID, _ = ms[1]["id"].(string)
		if ms[1]["budgetTier"] != float64(3) || ms[1]["complete"] != true || ms[1]["end"] != "02:00" {
			t.Errorf("bar %v", ms[1])
		}
	})

	t.Run("overlap rejected with the spec message", func(t *testing.T) {
		clash := map[string]any{"name": "Brunch", "days": []string{"sat"}, "start": "01:00", "end": "10:00"}
		code, body := call(t, srv, http.MethodPost, "/vendor/modes", owner, clash)
		if code != http.StatusBadRequest || body["error"] != "Two modes can't overlap on the same day." {
			t.Errorf("want 400 overlap, got %d %v", code, body)
		}
		// Editing the café into the bar's hours is caught too.
		edit := map[string]any{"name": "Café", "days": []string{"fri"}, "start": "08:00", "end": "19:00"}
		if code, body := call(t, srv, http.MethodPut, "/vendor/modes/"+cafeID, owner, edit); code != http.StatusBadRequest {
			t.Errorf("edit into overlap: want 400, got %d %v", code, body)
		}
	})

	t.Run("occasion outside the mode's time blocks rejected", func(t *testing.T) {
		bad := map[string]any{"name": "Café", "days": []string{"mon"}, "start": "08:00", "end": "11:00",
			"occasions": []string{"occ_dinner"}}
		code, body := call(t, srv, http.MethodPut, "/vendor/modes/"+cafeID, owner, bad)
		if code != http.StatusBadRequest || body["field"] != "occasions" {
			t.Errorf("want 400 on occasions, got %d %v", code, body)
		}
	})

	t.Run("at most 3 modes", func(t *testing.T) {
		third := map[string]any{"name": "Brunch", "days": []string{"sun"}, "start": "09:00", "end": "14:00"}
		if code, body := call(t, srv, http.MethodPost, "/vendor/modes", owner, third); code != http.StatusCreated {
			t.Fatalf("third mode: %d %v", code, body)
		}
		fourth := map[string]any{"name": "Late", "days": []string{"sun"}, "start": "20:00", "end": "23:00"}
		code, body := call(t, srv, http.MethodPost, "/vendor/modes", owner, fourth)
		if code != http.StatusBadRequest {
			t.Errorf("fourth mode: want 400, got %d %v", code, body)
		}
	})

	t.Run("submit needs complete modes", func(t *testing.T) {
		code, body := call(t, srv, http.MethodPost, "/vendor/modes/submit", owner, nil)
		if code != http.StatusBadRequest {
			t.Fatalf("submit with a half-done Brunch: want 400, got %d %v", code, body)
		}
		_, list := call(t, srv, http.MethodGet, "/vendor/modes", owner, nil)
		ms := modesOf(list)
		brunchID, _ := ms[2]["id"].(string)
		if code := doReq(t, srv, http.MethodDelete, "/vendor/modes/"+brunchID, owner, nil); code != http.StatusOK {
			t.Fatalf("delete: %d", code)
		}
		code, body = call(t, srv, http.MethodPost, "/vendor/modes/submit", owner, nil)
		if code != http.StatusOK || body["submittedAt"] == nil || body["changedSinceSubmit"] != false {
			t.Errorf("submit: %d %v", code, body)
		}
	})

	t.Run("reorder", func(t *testing.T) {
		code, body := call(t, srv, http.MethodPut, "/vendor/modes/order", owner, map[string]any{"ids": []string{barID, cafeID}})
		if code != http.StatusOK {
			t.Fatalf("reorder: %d %v", code, body)
		}
		if ms := modesOf(body); ms[0]["id"] != barID {
			t.Errorf("order %v", ms)
		}
		if code := doReq(t, srv, http.MethodPut, "/vendor/modes/order", owner, map[string]any{"ids": []string{barID}}); code != http.StatusConflict {
			t.Errorf("partial reorder: want 409, got %d", code)
		}
	})

	t.Run("place facts saved and kept across a profile save", func(t *testing.T) {
		code, body := call(t, srv, http.MethodPut, "/vendor/place-facts", owner, map[string]any{
			"facts":    []string{"feat_wifi", "feat_card_payment", "feat_alcohol", "feat_unknown"},
			"cuisines": []string{"cui_sri_lankan"}, "dietaryOptions": []string{"diet_vegan"}, "values": []string{"val_local_owned"},
		})
		if code != http.StatusOK {
			t.Fatalf("place facts: %d %v", code, body)
		}
		pf, _ := body["placeFacts"].(map[string]any)
		if facts, _ := pf["facts"].([]any); len(facts) != 2 {
			t.Errorf("only place-level known facts kept: %v", pf)
		}
		if code := doReq(t, srv, http.MethodPut, "/vendor/business", owner, map[string]any{"blurb": "New blurb"}); code != http.StatusOK {
			t.Fatalf("profile save: %d", code)
		}
		p := vendorProfile(t, api, vendor.ID)
		if facts, _ := p["facts"].([]any); len(facts) != 2 || p["blurb"] != "New blurb" {
			t.Errorf("profile after save: facts=%v blurb=%v", p["facts"], p["blurb"])
		}
	})

	t.Run("admin view and edit", func(t *testing.T) {
		if code := doReq(t, srv, http.MethodGet, "/admin/vendors/ven_vmtest/modes", plainAdmin, nil); code != http.StatusForbidden {
			t.Errorf("admin without vendors.view: want 403, got %d", code)
		}
		if code := doReq(t, srv, http.MethodPut, "/admin/vendors/ven_vmtest/modes", plainAdmin, map[string]any{"modes": []any{}}); code != http.StatusForbidden {
			t.Errorf("admin without vendors.edit: want 403, got %d", code)
		}
		code, body := call(t, srv, http.MethodGet, "/admin/vendors/ven_vmtest/modes", super, nil)
		if code != http.StatusOK || len(modesOf(body)) != 2 {
			t.Fatalf("admin GET: %d %v", code, body)
		}
		edited := map[string]any{"id": cafeID, "name": "Coffee bar", "days": []string{"mon"}, "start": "07:00", "end": "12:00",
			"occasions": []string{"occ_breakfast"}, "company": []string{"comp_solo"}, "spendPerPersonLkr": 900}
		code, body = call(t, srv, http.MethodPut, "/admin/vendors/ven_vmtest/modes", super, map[string]any{"modes": []any{edited}})
		if code != http.StatusOK {
			t.Fatalf("admin PUT: %d %v", code, body)
		}
		ms := modesOf(body)
		if len(ms) != 1 || ms[0]["id"] != cafeID || ms[0]["name"] != "Coffee bar" || ms[0]["budgetTier"] != float64(1) {
			t.Errorf("after admin edit %v", ms)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='vendor.modes_edit' AND target_id='ven_vmtest'`).Scan(&n))
		if n != 1 {
			t.Errorf("audit entries: %d", n)
		}
	})

	t.Run("place detail carries the modes", func(t *testing.T) {
		place, err := store.PlaceByVendorID(ctx, vendor.ID)
		if err != nil {
			t.Fatalf("no synced place: %v", err)
		}
		code, body := call(t, srv, http.MethodGet, "/places/"+place.ID, owner, nil)
		if code != http.StatusOK {
			t.Fatalf("GET place: %d %v", code, body)
		}
		ms := modesOf(map[string]any{"modes": body["vendorModes"]})
		if len(ms) != 1 || ms[0]["name"] != "Coffee bar" {
			t.Fatalf("vendorModes %v", body["vendorModes"])
		}
		if _, ok := ms[0]["activeNow"].(bool); !ok {
			t.Errorf("activeNow missing: %v", ms[0])
		}
		if pf, _ := body["placeFacts"].(map[string]any); pf == nil {
			t.Errorf("placeFacts missing on place: %v", body)
		}
	})

	t.Run("ActiveModesAt", func(t *testing.T) {
		mon := time.Date(2026, 12, 21, 8, 30, 0, 0, time.FixedZone("LK", 5*3600+1800))
		got, err := store.ActiveModesAt(ctx, []string{vendor.ID, "ven_none"}, mon)
		must(t, err)
		if m, ok := got[vendor.ID]; !ok || m.Name != "Coffee bar" {
			t.Errorf("Mon 08:30: %v", got)
		}
		got, err = store.ActiveModesAt(ctx, []string{vendor.ID}, mon.Add(6*time.Hour))
		must(t, err)
		if len(got) != 0 {
			t.Errorf("Mon 14:30 should have no active mode: %v", got)
		}
	})
}
